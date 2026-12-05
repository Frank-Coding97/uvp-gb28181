package recording

import (
	"context"
	"time"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

type RecordMP4Event struct {
	VHost     string
	App       string
	Stream    string
	FileName  string
	FilePath  string
	Folder    string
	URL       string
	StartTime time.Time
	TimeLen   float64
	FileSize  uint64
}

type FileIndexer struct {
	repo      FileIndexRepository
	locations LocationLookup
}

type FileIndexRepository interface {
	FindSessionByMedia(context.Context, int64, string, string, string) (*models.GbRecordingSession, error)
	FindChannelByStream(context.Context, string) (*models.GbChannel, error)
	// FindPushIngestByMedia 按节点 + app/stream 反查推流接入。
	// 推流接入不是通道，流位置表里也查不到它，这是它唯一的归属来源。
	FindPushIngestByMedia(context.Context, int64, string, string) (*models.GbZLMPushIngest, error)
	UpsertCompleteFile(context.Context, RecordingFileAttribution, RecordMP4Event) error
}

type RecordingFileAttribution struct {
	NodeID    int64
	SessionID *uint64
	ChannelID uint
	DeviceID  string
	// OwnerType/OwnerID 说明这条录像归谁。空 OwnerType 由 UpsertCompleteFile
	// 兜底成 channel —— 老调用方不用改，但新调用方必须显式写。
	OwnerType string
	OwnerID   uint64
	// DisplayName 是非通道来源的展示名（推流接入的备注）。
	// 通道来源留空，由 loadRecordingSnapshots 从通道行取别名/名称。
	DisplayName string
}

func NewFileIndexer(repo FileIndexRepository, locations ...LocationLookup) *FileIndexer {
	indexer := &FileIndexer{repo: repo}
	if len(locations) > 0 {
		indexer.locations = locations[0]
	}
	return indexer
}

// 归属解析顺序：录像会话（计划录像）→ 平台流位置表（点播/实况）→ 推流接入。
// 三条路都走不通（流在平台上、但不属于任何通道，也不是登记的推流接入）时**仍然入库**，
// 归属置零：这类行是录像缓存任务（设备录像下载）的分片产物 —— recordcache 靠本表拿
// 时长/大小推进度（见 recordcache/index.go），不能不写。
// ⛔ 它们不进云端录像列表的职责由列表查询承担（catalog_repo 里按 owner_type 过滤），
// 不在这里靠"拒写"实现 —— 拒写会让缓存任务退化成按墙钟推进
// （2026-10-20 定位，老板实测云端录像列表混入下载分片）。
func (i *FileIndexer) IndexRecordMP4(ctx context.Context, nodeID int64, event RecordMP4Event) (bool, error) {
	session, err := i.repo.FindSessionByMedia(ctx, nodeID, event.VHost, event.App, event.Stream)
	if err != nil {
		return false, err
	}
	var attribution RecordingFileAttribution
	if session != nil {
		attribution = RecordingFileAttribution{
			NodeID: nodeID, SessionID: &session.ID, ChannelID: session.ChannelID, DeviceID: session.DeviceID,
			OwnerType: models.RecordingOwnerChannel, OwnerID: uint64(session.ChannelID),
		}
	} else if locatedNodeID, ok := i.lookupStreamNode(event.Stream); ok && locatedNodeID == nodeID {
		// ⭐ NodeID 必须无条件带上：零归属行也要能按节点定位文件
		attribution = RecordingFileAttribution{NodeID: nodeID, OwnerType: models.RecordingOwnerChannel}
		channel, findErr := i.repo.FindChannelByStream(ctx, event.Stream)
		if findErr != nil {
			return false, findErr
		}
		if channel != nil {
			attribution.ChannelID = channel.ID
			attribution.DeviceID = channel.DeviceID
			attribution.OwnerID = uint64(channel.ID)
		}
		// channel == nil：流在平台 RTP 注册表里但查不到通道 —— 缓存/回放流，零归属入库
	} else {
		// 流位置表里没有 ⇒ 可能是第三方推进来的。只有登记过且开了录制的才收，
		// 其余一律不入库（保持「不属于平台的东西不写目录」的原口径）。
		ingest, findErr := i.repo.FindPushIngestByMedia(ctx, nodeID, event.App, event.Stream)
		if findErr != nil {
			return false, findErr
		}
		if ingest == nil || !ingest.RecordEnabled {
			return false, nil
		}
		attribution = RecordingFileAttribution{
			NodeID: nodeID, OwnerType: models.RecordingOwnerPushIngest, OwnerID: ingest.ID,
			DisplayName: ingest.Name,
		}
	}
	if err := i.repo.UpsertCompleteFile(ctx, attribution, event); err != nil {
		return false, err
	}
	return true, nil
}

// lookupStreamNode 在流位置表里查这路流绑定的节点。没装配位置表时一律当查不到。
func (i *FileIndexer) lookupStreamNode(stream string) (int64, bool) {
	if i.locations == nil {
		return 0, false
	}
	return i.locations.Lookup(stream)
}
