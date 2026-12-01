package controllers

import (
	"errors"
	"strconv"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	gbcascaderepo "uvplatform.com/uvp-gb28181/app/gb28181/cascade/repository"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/videoshare"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

// DeleteDevice 单个设备硬删除(dept-scoped)
// DELETE /device-mgmt/device/:id
//
// 级联:
//   - gb_channel(device_id 匹配设备国标 20 位编码)
//   - gb_channel_mount(channel_id 属于被删通道)
//   - gb_catalog_node(device_id 或 channel_id 引用被删设备/通道)
//   - gb_anomaly_record(catalog_node_id 引用被删节点)
//   - gb_cascade_device_projection / gb_cascade_channel_projection(源设备/通道的共享投影)
//
// 语义:用户主动删除设备 = 该设备本身消失,所有 mount/node 悬空引用一起清。
// 跟 catalog notify DEL 的 preserve-multi-mounted 不同(那是"从某目录移除")。
// 级联共享投影也要一起回收:源已经不存在,这些投影行再没有任何可解释的含义,
// 留着只会让上级目录里出现永不消失的幽灵资源,并且占死 published id 键位。
func (dc *DeviceMgmtController) DeleteDevice(c *gin.Context) {
	db := dc.db()
	if db == nil {
		dc.FailAndAbort(c, "DB 未就绪", nil)
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		dc.FailAndAbort(c, "ID 不合法", err)
		return
	}
	if err := dc.deleteDeviceByID(c, db, uint(id)); err != nil {
		dc.FailAndAbort(c, "删除失败", err)
		return
	}
	dc.Success(c, gin.H{"id": id, "ok": true})
}

// BatchDeleteDevices 批量删除设备
// POST /device-mgmt/device/batch-delete   body: {ids:[]}
func (dc *DeviceMgmtController) BatchDeleteDevices(c *gin.Context) {
	db := dc.db()
	if db == nil {
		dc.FailAndAbort(c, "DB 未就绪", nil)
		return
	}
	var body struct {
		IDs []uint `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		dc.FailAndAbort(c, "body 解析失败", err)
		return
	}
	if len(body.IDs) == 0 {
		dc.FailAndAbort(c, "ids 不能为空", nil)
		return
	}

	succeeded := make([]uint, 0, len(body.IDs))
	failed := make([]map[string]any, 0)
	for _, id := range body.IDs {
		if id == 0 {
			failed = append(failed, map[string]any{"id": id, "error": "ID 不合法"})
			continue
		}
		if err := dc.deleteDeviceByID(c, db, id); err != nil {
			failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			continue
		}
		succeeded = append(succeeded, id)
	}
	dc.Success(c, gin.H{"succeeded": succeeded, "failed": failed})
}

// DeleteChannel 单个通道硬删除(dept-scoped)
// DELETE /device-mgmt/channel/:id
//
// 级联:
//   - gb_channel_mount(所有引用该通道的挂载)
//   - gb_catalog_node(channel_id 引用该通道)
//   - gb_anomaly_record(catalog_node_id 引用被删节点)
//   - gb_cascade_channel_projection(源通道的共享投影)
func (dc *DeviceMgmtController) DeleteChannel(c *gin.Context) {
	db := dc.db()
	if db == nil {
		dc.FailAndAbort(c, "DB 未就绪", nil)
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		dc.FailAndAbort(c, "ID 不合法", err)
		return
	}
	if err := dc.deleteChannelByID(c, db, uint(id)); err != nil {
		dc.FailAndAbort(c, "删除失败", err)
		return
	}
	dc.Success(c, gin.H{"id": id, "ok": true})
}

// BatchDeleteChannels 批量删除通道
// POST /device-mgmt/channel/batch-delete   body: {ids:[]}
func (dc *DeviceMgmtController) BatchDeleteChannels(c *gin.Context) {
	db := dc.db()
	if db == nil {
		dc.FailAndAbort(c, "DB 未就绪", nil)
		return
	}
	var body struct {
		IDs []uint `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		dc.FailAndAbort(c, "body 解析失败", err)
		return
	}
	if len(body.IDs) == 0 {
		dc.FailAndAbort(c, "ids 不能为空", nil)
		return
	}

	succeeded := make([]uint, 0, len(body.IDs))
	failed := make([]map[string]any, 0)
	for _, id := range body.IDs {
		if id == 0 {
			failed = append(failed, map[string]any{"id": id, "error": "ID 不合法"})
			continue
		}
		if err := dc.deleteChannelByID(c, db, id); err != nil {
			failed = append(failed, map[string]any{"id": id, "error": err.Error()})
			continue
		}
		succeeded = append(succeeded, id)
	}
	dc.Success(c, gin.H{"succeeded": succeeded, "failed": failed})
}

// deleteDeviceByID 事务内物理删除单个设备及其级联数据
//
// 硬删除:gb_device / gb_channel / gb_catalog_node 都是 gorm.DeletedAt 软删模型,
// 必须用 .Unscoped() 才能真正 DELETE。否则被软删的 device_id 仍占用 uk_device_id
// 唯一索引,设备再次 REGISTER 时 Upsert 会撞索引报 Duplicate entry。
func (dc *DeviceMgmtController) deleteDeviceByID(c *gin.Context, db *gorm.DB, id uint) error {
	return db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := authoritytx.Acquire(c.Request.Context(), tx); err != nil {
			return err
		}
		// 1. 查设备(dept-scoped)
		var dev gbmodels.GbDevice
		res := tx.Scopes(ownerDeptScope(c)).Where("id = ?", id).Limit(1).Find(&dev)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("设备不存在或无权限")
		}
		if err := videoshare.RevokeDeletedTargetTx(c.Request.Context(), tx, dev.ID, 0); err != nil {
			return err
		}

		// 2. 查该设备下所有通道 ID(通过国标 device_id 关联,dept-scoped)
		var channelIDs []uint
		if err := tx.Unscoped().Model(&gbmodels.GbChannel{}).
			Scopes(visibleScope(c)).
			Where("device_id = ?", dev.DeviceID).
			Pluck("id", &channelIDs).Error; err != nil {
			return err
		}

		// 3. 删通道 mount(gb_channel_mount 无软删字段,Delete 就是物理删)
		if len(channelIDs) > 0 {
			if err := tx.Scopes(ownerDeptScope(c)).
				Where("channel_id IN ?", channelIDs).
				Delete(&gbmodels.GbChannelMount{}).Error; err != nil {
				return err
			}
		}

		// 4. 查所有涉及本设备的 catalog_node ID(设备节点 + 该设备名下通道节点)
		var nodeIDs []uint
		nodeQuery := tx.Model(&gbmodels.GbCatalogNode{}).
			Scopes(ownerDeptScope(c)).
			Where("device_id = ?", dev.ID)
		if len(channelIDs) > 0 {
			nodeQuery = nodeQuery.Or("channel_id IN ?", channelIDs)
		}
		if err := nodeQuery.Pluck("id", &nodeIDs).Error; err != nil {
			return err
		}

		// 5. 删 anomaly_record + catalog_node(catalog_node 是软删模型,必须 Unscoped)
		if len(nodeIDs) > 0 {
			if err := tx.Scopes(ownerDeptScope(c)).
				Where("catalog_node_id IN ?", nodeIDs).
				Delete(&gbmodels.GbAnomalyRecord{}).Error; err != nil {
				return err
			}
			if err := tx.Unscoped().Scopes(ownerDeptScope(c)).
				Where("id IN ?", nodeIDs).
				Delete(&gbmodels.GbCatalogNode{}).Error; err != nil {
				return err
			}
		}

		// 6. 删通道(gb_channel 是软删模型,必须 Unscoped)
		if len(channelIDs) > 0 {
			if err := tx.Unscoped().Scopes(ownerDeptScope(c)).
				Where("id IN ?", channelIDs).
				Delete(&gbmodels.GbChannel{}).Error; err != nil {
				return err
			}
		}

		// 7. 删订阅及其派生数据(设备删除不保留订阅、位置和报警)
		if err := tx.Where("device_id = ?", dev.ID).Delete(&gbmodels.GbDeviceSubscription{}).Error; err != nil {
			return err
		}
		if err := tx.Where("device_id = ?", dev.ID).Delete(&gbmodels.GbMobilePositionLatest{}).Error; err != nil {
			return err
		}
		if err := tx.Where("device_id = ?", dev.ID).Delete(&gbmodels.GbAlarmEvent{}).Error; err != nil {
			return err
		}

		// 8. 删设备状态事件(事件表不带设备 FK,由删除事务显式级联)
		if err := tx.Unscoped().Where("device_id = ?", dev.ID).Delete(&gbmodels.GbDeviceStatusEvent{}).Error; err != nil {
			return err
		}

		// 9. 仅平台硬删除设备时清理用户分组关系。离线和 Catalog 生命周期不走此路径。
		if err := tx.Where("device_id = ?", dev.ID).Delete(&gbmodels.GbCustomGroupDevice{}).Error; err != nil {
			return err
		}

		// 10. 删设备本身(gb_device 是软删模型,必须 Unscoped)
		if err := tx.Unscoped().Scopes(ownerDeptScope(c)).
			Where("id = ?", dev.ID).
			Delete(&gbmodels.GbDevice{}).Error; err != nil {
			return err
		}

		// 11. 回收该设备及其通道在各上级平台上的共享投影。
		// 硬删(不是 active=false),理由见 RetireDeletedSources:两张投影表的唯一索引
		// 不含 deleted_at,停用/软删的行仍然占着 (platform_id, published_*) 键位,
		// 设备重新接入后再共享会撞 1062 Duplicate entry,只能回 409。
		sourceChannelIDs := make([]uint64, 0, len(channelIDs))
		for _, id := range channelIDs {
			sourceChannelIDs = append(sourceChannelIDs, uint64(id))
		}
		retired, err := gbcascaderepo.RetireDeletedSources(tx, []uint64{uint64(dev.ID)}, sourceChannelIDs)
		if err != nil {
			return err
		}
		if retired > 0 {
			// 用请求 logger 而不是全局 app.ZapLog：这条挂在"某次删除操作"上，
			// 与这次 HTTP 请求的访问日志同一条链，排查时才对得上。
			app.Log(c.Request.Context()).Info("删除设备时回收了级联共享投影",
				zap.String("event", "gb28181.device.delete_shared_projections_retired"),
				zap.String("device_id", dev.DeviceID),
				zap.Int64("retired_projections", retired))
		}
		return nil
	})
}

// deleteChannelByID 事务内物理删除单个通道及其级联数据
func (dc *DeviceMgmtController) deleteChannelByID(c *gin.Context, db *gorm.DB, id uint) error {
	return db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := authoritytx.Acquire(c.Request.Context(), tx); err != nil {
			return err
		}
		// 1. 查通道(dept-scoped)
		var ch gbmodels.GbChannel
		res := tx.Scopes(ownerDeptScope(c)).Where("id = ?", id).Limit(1).Find(&ch)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("通道不存在或无权限")
		}
		if err := videoshare.RevokeDeletedTargetTx(c.Request.Context(), tx, 0, ch.ID); err != nil {
			return err
		}

		// 2. 删该通道所有 mount(无软删字段)
		if err := tx.Scopes(ownerDeptScope(c)).
			Where("channel_id = ?", ch.ID).
			Delete(&gbmodels.GbChannelMount{}).Error; err != nil {
			return err
		}

		// 3. 查涉及本通道的 catalog_node
		var nodeIDs []uint
		if err := tx.Model(&gbmodels.GbCatalogNode{}).
			Scopes(ownerDeptScope(c)).
			Where("channel_id = ?", ch.ID).
			Pluck("id", &nodeIDs).Error; err != nil {
			return err
		}

		// 4. 删 anomaly_record + catalog_node(catalog_node 软删模型,Unscoped)
		if len(nodeIDs) > 0 {
			if err := tx.Scopes(ownerDeptScope(c)).
				Where("catalog_node_id IN ?", nodeIDs).
				Delete(&gbmodels.GbAnomalyRecord{}).Error; err != nil {
				return err
			}
			if err := tx.Unscoped().Scopes(ownerDeptScope(c)).
				Where("id IN ?", nodeIDs).
				Delete(&gbmodels.GbCatalogNode{}).Error; err != nil {
				return err
			}
		}

		// 5. 通道删除清 latest，报警保留审计事实但取消通道关联。
		if err := tx.Where("channel_id = ?", ch.ID).Delete(&gbmodels.GbMobilePositionLatest{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&gbmodels.GbAlarmEvent{}).Where("channel_id = ?", ch.ID).Update("channel_id", nil).Error; err != nil {
			return err
		}

		// 6. 删通道(gb_channel 软删模型,Unscoped)
		if err := tx.Unscoped().Scopes(ownerDeptScope(c)).
			Where("id = ?", ch.ID).
			Delete(&gbmodels.GbChannel{}).Error; err != nil {
			return err
		}

		// 7. 回收该通道在各上级平台上的共享投影(同 deleteDeviceByID 第 11 步)
		retired, err := gbcascaderepo.RetireDeletedSources(tx, nil, []uint64{uint64(ch.ID)})
		if err != nil {
			return err
		}
		if retired > 0 {
			app.Log(c.Request.Context()).Info("删除通道时回收了级联共享投影",
				zap.String("event", "gb28181.channel.delete_shared_projections_retired"),
				zap.String("channel_id", ch.ChannelID),
				zap.Int64("retired_projections", retired))
		}
		return nil
	})
}
