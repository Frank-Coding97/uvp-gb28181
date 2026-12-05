package catalog

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/videoshare"
)

// CivilCodeLookup 行政区划字典查询接口(解耦 civilcode.Service)
type CivilCodeLookup interface {
	Lookup(code string) interface{} // 返回 *civilcode.SysCivilCode 或 nil
}

var (
	civilCodeLookup CivilCodeLookup // 注入点,bootstrap 阶段注入
)

// SetCivilCodeLookup 注入行政区划字典服务(给 bootstrap / 测试用)
func SetCivilCodeLookup(lookup CivilCodeLookup) {
	civilCodeLookup = lookup
}

// upsertDevice 设备节点:gb_device upsert + 在 catalog tree 建/找节点
//
// 设备节点直接挂在 civil_code 链下;若 item.ParentID 是另一个 device/biz_group,
// 用 ParentID 做 hint,优先归属;否则挂在 civil_code 末端
func upsertDevice(
	ctx context.Context,
	db *gorm.DB,
	ownerDeptID uint,
	sourceDeviceID string,
	item CatalogItem,
	cls Classification,
	parentNode *gbmodels.GbCatalogNode,
) (*gbmodels.GbCatalogNode, *gbmodels.GbDevice, error) {
	// 1. 物理设备 upsert(无 device 记录则建)
	var dev gbmodels.GbDevice
	res := db.WithContext(ctx).Where("device_id = ?", item.DeviceID).Limit(1).Find(&dev)
	if res.Error != nil {
		return nil, nil, res.Error
	}
	if res.RowsAffected == 0 {
		dev = gbmodels.GbDevice{
			DeviceID:            item.DeviceID,
			Name:                fallbackName(item.Name, item.DeviceID),
			Manufacturer:        item.Manufacturer,
			Model:               item.Model,
			OwnerDeptID:         ownerDeptID,
			SubscribeCapability: gbmodels.SubscribeUnknown,
		}
		if err := db.WithContext(ctx).Create(&dev).Error; err != nil {
			return nil, nil, err
		}
	} else {
		// 已存在仅更新可变字段(不动 keepalive_time / status,那是注册心跳的事)
		updates := map[string]any{}
		if dev.OwnerDeptID == 0 || dev.OwnerDeptID == ownerDeptID {
			if item.Name != "" && item.Name != dev.Name {
				updates["name"] = item.Name
			}
			if item.Manufacturer != "" && item.Manufacturer != dev.Manufacturer {
				updates["manufacturer"] = item.Manufacturer
			}
			if item.Model != "" && item.Model != dev.Model {
				updates["model"] = item.Model
			}
		}
		if ownerDeptID != 0 && dev.OwnerDeptID == 0 {
			updates["owner_dept_id"] = ownerDeptID
			dev.OwnerDeptID = ownerDeptID
		}
		if len(updates) > 0 {
			if err := db.WithContext(ctx).Model(&dev).Updates(updates).Error; err != nil {
				return nil, nil, err
			}
		}
	}

	// 2. catalog_node 建/找
	deviceIDCopy := dev.ID
	var pid *uint
	parentPath := "/"
	if parentNode != nil {
		pid = &parentNode.ID
		parentPath = parentNode.Path
	}
	node, err := findOrCreateSourceNode(db.WithContext(ctx), ownerDeptID, sourceDeviceID, gbmodels.NodeTypeDevice, item.DeviceID, pid, parentPath, item.Name)
	if err != nil {
		return nil, nil, err
	}
	// 回填 device_id 关联(首次创建时)
	if node.DeviceID == nil || *node.DeviceID != deviceIDCopy {
		if err := db.WithContext(ctx).Model(node).Update("device_id", deviceIDCopy).Error; err != nil {
			return nil, nil, err
		}
		node.DeviceID = &deviceIDCopy
	}
	_ = cls // 设备节点 anomaly 由 caller 处理
	return node, &dev, nil
}

// hasUsableCoordinate 判"设备本次到底报没报坐标"。
//
// ⛔ 0 一律当"未上报"，不是"坐标恰好在 0"：
//   - 标准里 <Longitude>/<Latitude> 是 minOccurs=0 的可选元素，设备缺省时 Go 解成 0；
//   - 前端 locationText() 也把 0 渲染成"无坐标"；
//   - 中国境内不存在经纬度任一分量为 0 的合法点位。
//
// 这条判据是本次修复的核心：原实现无条件把 item 的 0 值写进库，
// 于是一次不带坐标的目录刷新就会把设备上轮报过的坐标清零。
func hasUsableCoordinate(item CatalogItem) bool {
	return item.Longitude != 0 || item.Latitude != 0
}

// upsertChannel 通道节点:gb_channel upsert + catalog_node 建 + gb_channel_mount 主挂载
//
// 通道节点的关键在于建立"通道在哪个目录下"的多挂载关系(plan §3.5),
// 主挂载 is_primary=1,挂在 parentNode 下。
func upsertChannel(
	ctx context.Context,
	db *gorm.DB,
	ownerDeptID uint,
	sourceDeviceID string,
	item CatalogItem,
	cls Classification,
	parentNode *gbmodels.GbCatalogNode,
) (*gbmodels.GbCatalogNode, *gbmodels.GbChannel, error) {
	// 1. 物理通道 upsert
	status := gbmodels.ChannelStatusOffline
	if item.StatusOn {
		status = gbmodels.ChannelStatusOnline
	}

	// 4 层兜底解析 CivilCode(L1:XML上报 → L2:DeviceID前6位 → L3:父节点 → L4:000000)
	parentCivilCode := ""
	if parentNode != nil {
		parentCivilCode = parentNode.CivilCode
	}
	resolvedCivilCode := resolveCivilCode(item.CivilCode, cls.CivilCode, parentCivilCode)

	var ch gbmodels.GbChannel
	res := db.WithContext(ctx).Unscoped().Where("device_id = ? AND channel_id = ? AND deleted_at IS NULL", sourceDeviceID, item.DeviceID).Limit(1).Find(&ch)
	if res.Error != nil {
		return nil, nil, res.Error
	}
	if res.RowsAffected == 0 {
		defaultAudioEnabled := gbconfig.DefaultChannelAudioEnabled()
		playbackDefaults := gbconfig.CurrentPlaybackSettings()
		recordingState := gbmodels.CloudRecordingStateDisabled
		if playbackDefaults.CloudRecordingEnabled {
			recordingState = gbmodels.CloudRecordingStateWaiting
		}
		// 坐标三通路里的"目录"这一路：新建通道时若设备声明了坐标，同时记下来源与时间。
		// 没声明就留空串 + NULL —— 与 longitude/latitude 为 0 互为充要。
		positionSource := ""
		var positionAt *time.Time
		if hasUsableCoordinate(item) {
			positionSource = gbmodels.ChannelPositionSourceCatalog
			now := time.Now()
			positionAt = &now
		}
		ch = gbmodels.GbChannel{
			ChannelID:       item.DeviceID,
			DeviceID:        sourceDeviceID,
			Name:            fallbackName(item.Name, item.DeviceID),
			Manufacturer:    item.Manufacturer,
			Model:           item.Model,
			Owner:           item.Owner,
			CivilCode:       resolvedCivilCode,
			ParentID:        item.ParentID,
			PTZType:         int8(item.PTZType),
			RoomType:        int8(item.RoomType),
			SupplyLightType: int8(item.SupplyLightType),
			DirectionType:   int8(item.DirectionType),
			Resolution:      item.Resolution,

			PositionType:             int8(item.PositionType),
			UseType:                  int8(item.UseType),
			PhotoelectricImagingType: item.PhotoelectricImagingType,
			CapturePositionType:      item.CapturePositionType,
			StreamNumberList:         item.StreamNumberList,

			IPAddress:             item.IPAddress,
			Port:                  item.Port,
			Longitude:             item.Longitude,
			Latitude:              item.Latitude,
			PositionSource:        positionSource,
			PositionUpdatedAt:     positionAt,
			Status:                status,
			StatusEvent:           item.StatusEvent,
			OnDemandLive:          playbackDefaults.OnDemandLive,
			AudioEnabled:          defaultAudioEnabled,
			CloudRecordingEnabled: playbackDefaults.CloudRecordingEnabled,
			CloudRecordingState:   recordingState,
			OwnerDeptID:           ownerDeptID,
			StreamTransport:       gbconfig.CurrentDefaultChannelStreamTransport(),
		}
		if err := db.WithContext(ctx).Create(&ch).Error; err != nil {
			return nil, nil, err
		}
		// GORM 会把带 default:true 标签的 false 零值替换为数据库默认值，
		// 因此新通道策略必须在 Create 后按列写入全局快照的精确值。
		postCreateUpdates := map[string]any{
			"on_demand_live":          playbackDefaults.OnDemandLive,
			"cloud_recording_enabled": playbackDefaults.CloudRecordingEnabled,
			"cloud_recording_state":   recordingState,
		}
		if !defaultAudioEnabled {
			postCreateUpdates["audio_enabled"] = false
		}
		if err := db.WithContext(ctx).Model(&ch).UpdateColumns(postCreateUpdates).Error; err != nil {
			return nil, nil, err
		}
		if db.Migrator().HasTable(&gbmodels.GbDeviceVideoSharePolicy{}) {
			var policy gbmodels.GbDeviceVideoSharePolicy
			if err := db.WithContext(ctx).Where("device_pk = (SELECT id FROM gb_device WHERE device_id = ?)", sourceDeviceID).Take(&policy).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, err
			} else if err == nil && policy.DefaultEnabled {
				var device struct {
					ID          uint
					DeviceID    string
					AccessEpoch uint64
				}
				if err := db.WithContext(ctx).Table("gb_device").Select("id, device_id, access_epoch").Where("device_id = ?", sourceDeviceID).Take(&device).Error; err != nil {
					return nil, nil, err
				}
				if err := videoshare.EnsurePendingInTx(ctx, db, ch.ID, device.ID, device.DeviceID, device.AccessEpoch, policy.PolicyActorID, policy.PolicyRevision); err != nil {
					return nil, nil, err
				}
			}
		}
	} else {
		updates := map[string]any{
			"catalog_present": true,
			"name":            fallbackName(item.Name, ch.Name),
			"manufacturer":    item.Manufacturer,
			"model":           item.Model,
			"owner":           item.Owner,
			"civil_code":      resolvedCivilCode,
			"status":          status,
			"status_event":    item.StatusEvent,
		}
		// 状态类 UPDATE 可能只带 DeviceID/Status，不能清空已知的物理父关系。
		if strings.TrimSpace(item.ParentID) != "" {
			updates["parent_id"] = strings.TrimSpace(item.ParentID)
		}
		// ⛔⛔ 坐标是三通路共用的落点，**不能无条件写** —— 原实现把 item.Longitude/Latitude
		// 直接放进 updates，造成两个丢数据点：
		//   ① 本轮目录没带 <Longitude>/<Latitude>（标准里是 minOccurs=0 的可选元素）
		//      → 解成 0 → 把设备上一轮报过的坐标清零；
		//   ② 人工录入 / 实时位置上写的坐标，被一次例行目录刷新静默抹掉。
		// 因此这里加两道门禁，与紧邻的 ptz_type/room_type 那批"0 = 未上报，不覆盖"同源。
		if hasUsableCoordinate(item) && ch.PositionSource != gbmodels.ChannelPositionSourceManual &&
			ch.PositionSource != gbmodels.ChannelPositionSourceMobile {
			updates["longitude"] = item.Longitude
			updates["latitude"] = item.Latitude
			updates["position_source"] = gbmodels.ChannelPositionSourceCatalog
			updates["position_updated_at"] = time.Now()
		}
		// ⛔ 通道属性只在设备**本次确实上报了**才覆盖:0 / "" 一律按"未上报"处理。
		// 无条件写会把上一次的已知属性清零 —— 设备这一轮没发 <Info>、或只带 Status 的
		// UPDATE 事件,都会把已有的云台类型/室内外/补光方式/分辨率抹掉。
		// (ptz_type 一并纳入:解析层修好 <Info> 之后它才第一次真能拿到值,原样无条件覆盖
		//  反而会变成新的丢数据点。)
		for column, value := range map[string]int8{
			"ptz_type":          int8(item.PTZType),
			"room_type":         int8(item.RoomType),
			"supply_light_type": int8(item.SupplyLightType),
			"direction_type":    int8(item.DirectionType),
			// 版本独有属性:2016 的 PositionType/UseType 与 2022 的
			// PhotoelectricImagingType/CapturePositionType 互斥,各自按"本次是否上报"覆盖。
			"position_type": int8(item.PositionType),
			"use_type":      int8(item.UseType),
		} {
			if value != 0 {
				updates[column] = value
			}
		}
		if item.PhotoelectricImagingType != "" {
			updates["photoelectric_imaging_type"] = item.PhotoelectricImagingType
		}
		if item.CapturePositionType != "" {
			updates["capture_position_type"] = item.CapturePositionType
		}
		// StreamNumberList 同理：只有本次真的带了这个元素才覆盖，
		// 否则一次只报 Status 的 UPDATE 事件会把已学到的码流清单抹掉。
		if item.StreamNumberList != "" {
			updates["stream_number_list"] = item.StreamNumberList
		}
		if item.Resolution != "" {
			updates["resolution"] = item.Resolution
		}
		if item.IPAddress != "" {
			updates["ip_address"] = item.IPAddress
		}
		if item.Port != 0 {
			updates["port"] = item.Port
		}
		if ownerDeptID != 0 && ch.OwnerDeptID == 0 {
			updates["owner_dept_id"] = ownerDeptID
			ch.OwnerDeptID = ownerDeptID
		}
		if err := db.WithContext(ctx).Model(&ch).Updates(updates).Error; err != nil {
			return nil, nil, err
		}
	}

	// 2. catalog_node(channel 类型)建/找
	chIDCopy := ch.ID
	var pid *uint
	parentPath := "/"
	if parentNode != nil {
		pid = &parentNode.ID
		parentPath = parentNode.Path
	}
	node, err := findOrCreateSourceNode(db.WithContext(ctx), ch.OwnerDeptID, sourceDeviceID, gbmodels.NodeTypeChannel, item.DeviceID, pid, parentPath, item.Name)
	if err != nil {
		return nil, nil, err
	}
	if node.ChannelID == nil || *node.ChannelID != chIDCopy {
		if err := db.WithContext(ctx).Model(node).Update("channel_id", chIDCopy).Error; err != nil {
			return nil, nil, err
		}
		node.ChannelID = &chIDCopy
	}
	if err := collapseDuplicateSourceChannelNodes(db.WithContext(ctx), node, sourceDeviceID); err != nil {
		return nil, nil, err
	}

	// 3. 主挂载 gb_channel_mount 建/找(parentNode = 该通道默认挂载点)
	if parentNode != nil {
		// ParentID/BusinessGroupID 是本次目录关系的权威声明；状态更新没有
		// 关系字段时只复用现有挂载，不能把合法人工挂载一起清掉。
		if strings.TrimSpace(item.ParentID) != "" || strings.TrimSpace(item.BusinessGroupID) != "" {
			if err := removeStaleCatalogMounts(ctx, db, ch.OwnerDeptID, ch.ID, parentNode.ID); err != nil {
				return nil, nil, err
			}
		}
		if err := ensurePrimaryMount(ctx, db, ch.OwnerDeptID, ch.ID, parentNode.ID, item.Name); err != nil {
			return nil, nil, err
		}
	}

	_ = cls
	return node, &ch, nil
}

// collapseDuplicateSourceChannelNodes 收敛历史上按父节点重复创建的 Catalog 通道节点。
// 只软删相同 owner/source/type/code 的活动目录节点，人工节点及其他上报来源不受影响。
func collapseDuplicateSourceChannelNodes(db *gorm.DB, keep *gbmodels.GbCatalogNode, sourceDeviceID string) error {
	var duplicates []gbmodels.GbCatalogNode
	if err := db.Where("owner_dept_id = ? AND source_device_id = ? AND node_type = ? AND code = ? AND id <> ?",
		keep.OwnerDeptID, strings.TrimSpace(sourceDeviceID), gbmodels.NodeTypeChannel, keep.Code, keep.ID).
		Where("(source = ? OR source = ?)", gbmodels.NodeSourceCatalog, "").
		Find(&duplicates).Error; err != nil {
		return err
	}
	if len(duplicates) == 0 {
		return nil
	}
	return db.Delete(&duplicates).Error
}

// ensurePrimaryMount 保证主挂载存在。
//
// ⛔⛔ 这个函数曾经是「先 SELECT 这一行在不在，不在就 INSERT」，2026-11-09
// 万级压测证明那种写法在高并发下必炸：
//
//   - MySQL 默认隔离级别 REPEATABLE-READ 下，对**不存在的行**做等值查询会加
//     间隙锁（gap lock）。10000 台设备同时上报目录时，所有事务都锁在同一段
//     尾间隙上，再各自申请 insert intention lock ⇒ 互相等待 ⇒ 死锁。
//   - 实测：`gb_channel_mount` insert 死锁 6311 条（15 秒新增 1563），慢查询
//     p50 38 秒，128 条连接全被锁等待占死，通道覆盖率只有 836/10002 = 8.4%
//     —— 表现是「设备在线但页面看不到摄像头」。
//   - InnoDB 死锁快照里两个事务插的是**不同的行**，却都持着 supremum 的 X 锁，
//     是典型的间隙锁死锁，不是数据冲突。
//
// 现在的写法：把判重交给数据库的唯一键 uk_channel_parent，用一条 INSERT 完成。
// 即使配成 RC 之外的隔离级别也不会再产生「查询加锁」这一类死锁。
func ensurePrimaryMount(ctx context.Context, db *gorm.DB, ownerDeptID, channelID, parentNodeID uint, displayName string) error {
	// 该 channel 是否已有主挂载，决定这次插入要不要标主。
	// 这是 COUNT 聚合而不是「查某一行存不存在」，不会对特定行加锁。
	var primaryCount int64
	if err := db.WithContext(ctx).Model(&gbmodels.GbChannelMount{}).
		Where("owner_dept_id = ? AND channel_id = ? AND is_primary = ?", ownerDeptID, channelID, true).
		Count(&primaryCount).Error; err != nil {
		return err
	}

	m := &gbmodels.GbChannelMount{
		OwnerDeptID:  ownerDeptID,
		ChannelID:    channelID,
		ParentNodeID: parentNodeID,
		DisplayName:  strings.TrimSpace(displayName),
		IsPrimary:    primaryCount == 0,
		MountSource:  gbmodels.MountSourceCatalog,
	}
	// DoNothing 让冲突由唯一键判定：MySQL 生成 ON DUPLICATE KEY UPDATE，
	// SQLite 生成 ON CONFLICT DO NOTHING，两边都是单条语句、无间隙锁读。
	res := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(m)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil // 新建成功
	}

	// 已存在：保持原语义「已存在不动(避免 is_primary 抖动)，只在没有主挂载时补标主」。
	var existed gbmodels.GbChannelMount
	if err := db.WithContext(ctx).
		Where("owner_dept_id = ? AND channel_id = ? AND parent_node_id = ?", ownerDeptID, channelID, parentNodeID).
		Limit(1).Find(&existed).Error; err != nil {
		return err
	}
	if existed.ID == 0 {
		// 冲突来自唯一键上的另一行(同 channel+parent 但 owner_dept 不同)，
		// 按原语义不处理，避免把别人的挂载改掉。
		return nil
	}
	if primaryCount == 0 {
		updates := map[string]any{"is_primary": true}
		if ownerDeptID != 0 && existed.OwnerDeptID == 0 {
			updates["owner_dept_id"] = ownerDeptID
		}
		return db.WithContext(ctx).Model(&existed).Updates(updates).Error
	}
	if ownerDeptID != 0 && existed.OwnerDeptID == 0 {
		return db.WithContext(ctx).Model(&existed).Update("owner_dept_id", ownerDeptID).Error
	}
	return nil
}

// removeStaleCatalogMounts 清理同一来源通道已经失效的 Catalog 挂载。
// 来源由 gb_channel(device_id) 隔离；人工挂载 mount_source=manual 永不触碰。
func removeStaleCatalogMounts(ctx context.Context, db *gorm.DB, ownerDeptID, channelID, keepParentID uint) error {
	return db.WithContext(ctx).
		Where("owner_dept_id = ? AND channel_id = ? AND parent_node_id <> ?", ownerDeptID, channelID, keepParentID).
		Where("mount_source = ? OR mount_source = ?", gbmodels.MountSourceCatalog, "").
		Delete(&gbmodels.GbChannelMount{}).Error
}

// fallbackName 名称为空时给个兜底
func fallbackName(name, fallback string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return fallback
}

// resolveCivilCode 4 层兜底策略解析行政区划码
//
// L1: XML 显式上报的 CivilCode(item.CivilCode)
// L2: 从 20 位国标 DeviceID 前 6 位提取(cls.CivilCode,classifier 已算出)
// L3: 从父节点继承(parentCivilCode,调用方传入父设备/父节点的 civil_code)
// L4: 归"未分配"兜底桶(000000)
//
// L1/L2 结果需校验 sys_civil_code 字典存在性,查不到降级下一层
func resolveCivilCode(
	itemCivilCode string, // L1: XML 上报
	clsCivilCode string, // L2: classifier 从 DeviceID 提取
	parentCivilCode string, // L3: 父节点
) string {
	const unassigned = "000000" // L4 兜底

	// L1: XML 显式上报优先
	if itemCivilCode != "" && len(itemCivilCode) == 6 && isAllDigit(itemCivilCode) {
		if civilCodeLookup != nil && civilCodeLookup.Lookup(itemCivilCode) != nil {
			return itemCivilCode
		}
		// 上报了但字典查不到(厂商私有编码/错误编码),降级 L2
	}

	// L2: DeviceID 前 6 位提取(classifier 已算出)
	if clsCivilCode != "" && len(clsCivilCode) == 6 {
		if civilCodeLookup != nil && civilCodeLookup.Lookup(clsCivilCode) != nil {
			return clsCivilCode
		}
		// classifier 提取了但字典查不到,降级 L3
	}

	// L3: 父节点继承(父子同行政区大概率成立)
	if parentCivilCode != "" && len(parentCivilCode) == 6 {
		// 父节点已经过前 3 层兜底,直接信任(不再校验字典)
		return parentCivilCode
	}

	// L4: 归"未分配"兜底桶
	return unassigned
}
