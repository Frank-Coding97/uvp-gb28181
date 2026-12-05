package recording

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

var ErrChannelNotFound = errors.New("通道不存在")

type GormRepo struct {
	db  *gorm.DB
	now func() time.Time
}

func NewGormRepo(db *gorm.DB) *GormRepo {
	return &GormRepo{db: db, now: time.Now}
}

func (r *GormRepo) GetChannel(ctx context.Context, channelID uint) (*models.GbChannel, error) {
	var channel models.GbChannel
	result := r.db.WithContext(ctx).Unscoped().First(&channel, channelID)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, ErrChannelNotFound
	}
	if result.Error != nil {
		return nil, result.Error
	}
	return &channel, nil
}

func (r *GormRepo) FindChannelByStream(ctx context.Context, streamID string) (*models.GbChannel, error) {
	var channel models.GbChannel
	result := r.db.WithContext(ctx).Unscoped().Where("stream_id = ?", streamID).First(&channel)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if result.Error != nil {
		return nil, result.Error
	}
	return &channel, nil
}

// FindPushIngestByMedia 按节点 + app/stream 反查推流接入。
//
// ⛔ 用 Find 而不是 First：生产装了 MaskNotDataError，First 查不到会返回
// nil error + 零值结构体，调用方会把零值当"查到了"（见 topics/gorm-masked-notfound.md）。
// 这里用 RowsAffected 判存在性，查不到返回 (nil, nil)。
func (r *GormRepo) FindPushIngestByMedia(ctx context.Context, nodeID int64, app, stream string) (*models.GbZLMPushIngest, error) {
	if nodeID <= 0 || app == "" || stream == "" {
		return nil, nil
	}
	var row models.GbZLMPushIngest
	result := r.db.WithContext(ctx).
		Where("node_id = ? AND app = ? AND stream = ?", nodeID, app, stream).
		Limit(1).Find(&row)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, nil
	}
	return &row, nil
}

func (r *GormRepo) SetDesired(ctx context.Context, channelID uint, enabled bool) (*models.GbChannel, error) {
	now := time.Now()
	state := models.CloudRecordingStateStopping
	if enabled {
		state = models.CloudRecordingStateWaiting
	}
	result := r.db.WithContext(ctx).Model(&models.GbChannel{}).
		Where("id = ?", channelID).
		Updates(map[string]any{
			"cloud_recording_enabled":    enabled,
			"cloud_recording_state":      state,
			"cloud_recording_error":      "",
			"cloud_recording_updated_at": now,
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, ErrChannelNotFound
	}
	return r.GetChannel(ctx, channelID)
}

func (r *GormRepo) MarkState(ctx context.Context, channelID uint, expectedEnabled bool, state, message string) (bool, error) {
	now := time.Now()
	result := r.db.WithContext(ctx).Model(&models.GbChannel{}).
		Where("id = ? AND cloud_recording_enabled = ?", channelID, expectedEnabled).
		Updates(map[string]any{
			"cloud_recording_state":      state,
			"cloud_recording_error":      message,
			"cloud_recording_updated_at": now,
		})
	return result.RowsAffected > 0, result.Error
}

func (r *GormRepo) ListEnabledChannels(ctx context.Context) ([]models.GbChannel, error) {
	var channels []models.GbChannel
	err := r.db.WithContext(ctx).
		Where("cloud_recording_enabled = ?", true).
		Order("id").
		Find(&channels).Error
	return channels, err
}

func (r *GormRepo) UpsertSession(ctx context.Context, session *models.GbRecordingSession) error {
	row := *session
	row.ID = 0
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "node_id"}, {Name: "vhost"}, {Name: "app"}, {Name: "stream"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"channel_id", "device_id", "state", "started_at", "stopped_at",
			"last_checked_at", "last_error", "updated_at",
		}),
	}).Create(&row).Error
	if err != nil {
		return err
	}
	stored, err := r.FindSessionByMedia(ctx, row.NodeID, row.VHost, row.App, row.Stream)
	if err != nil {
		return err
	}
	*session = *stored
	return nil
}

func (r *GormRepo) FindSessionByMedia(ctx context.Context, nodeID int64, vhost, appName, stream string) (*models.GbRecordingSession, error) {
	var session models.GbRecordingSession
	result := r.db.WithContext(ctx).
		Where("node_id = ? AND vhost = ? AND app = ? AND stream = ?", nodeID, vhost, appName, stream).
		First(&session)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if result.Error != nil {
		return nil, result.Error
	}
	return &session, nil
}

func (r *GormRepo) FindSessionByID(ctx context.Context, sessionID uint64) (*models.GbRecordingSession, error) {
	var session models.GbRecordingSession
	result := r.db.WithContext(ctx).First(&session, sessionID)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if result.Error != nil {
		return nil, result.Error
	}
	return &session, nil
}

func (r *GormRepo) FindLatestSessionByChannel(ctx context.Context, channelID uint) (*models.GbRecordingSession, error) {
	var session models.GbRecordingSession
	result := r.db.WithContext(ctx).
		Where("channel_id = ?", channelID).
		Order("id DESC").
		First(&session)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if result.Error != nil {
		return nil, result.Error
	}
	return &session, nil
}

func (r *GormRepo) MarkSessionStopped(ctx context.Context, sessionID uint64, message string) error {
	now := time.Now()
	return r.db.WithContext(ctx).Model(&models.GbRecordingSession{}).
		Where("id = ?", sessionID).
		Updates(map[string]any{
			"state":           models.RecordingSessionStateStopped,
			"stopped_at":      now,
			"last_checked_at": now,
			"last_error":      message,
		}).Error
}

// ListUnfinishedSessions 返回还需要收尾的会话。
//
// 起录失败是终态，但停录失败不能丢给数据库里的孤儿会话：StopRecord 的失败
// 只说明这次请求没有得到确认，媒体服务器可能仍在录像，必须让周期对账继续重试。
// 用错误前缀区分两类 failed，避免把已确认起录失败的会话重新捞回对账。
func (r *GormRepo) ListUnfinishedSessions(ctx context.Context) ([]models.GbRecordingSession, error) {
	var sessions []models.GbRecordingSession
	err := r.db.WithContext(ctx).
		Where("state <> ? AND (state <> ? OR last_error LIKE ?)",
			models.RecordingSessionStateStopped,
			models.RecordingSessionStateFailed,
			"停止录像失败:%").
		Order("id").
		Find(&sessions).Error
	return sessions, err
}

func (r *GormRepo) InsertFile(ctx context.Context, file *models.GbRecordingFile) (bool, error) {
	created, _, err := r.UpsertCatalogFile(ctx, file)
	return created, err
}
