package dashboard

import (
	"context"
	"time"

	"gorm.io/gorm"

	cascademodel "uvplatform.com/uvp-gb28181/app/gb28181/cascade/model"
	cascadeservice "uvplatform.com/uvp-gb28181/app/gb28181/cascade/service"
)

// CascadeLastError 是级联汇总卡底部那一条「最近一次失败」，只取一条。
type CascadeLastError struct {
	PlatformName string    `json:"platformName"`
	Code         string    `json:"code"`
	Message      string    `json:"message"`
	At           time.Time `json:"at"`
}

type CascadeSummary struct {
	Total   int `json:"total"`
	Enabled int `json:"enabled"`
	// Registered 只统计「注册未过期」的平台，Expired 单独算在 HeartbeatUnknown 之外。
	Registered int `json:"registered"`
	// Online = 启用 + 已注册 + 心跳健康，口径与级联管理页的 overall 列一致。
	Online           int `json:"online"`
	HeartbeatStale   int `json:"heartbeatStale"`
	HeartbeatUnknown int `json:"heartbeatUnknown"`
	// PublishedChannels / PublishedDevices 是已下发（active 投影）的目录规模。
	PublishedChannels int               `json:"publishedChannels"`
	PublishedDevices  int               `json:"publishedDevices"`
	LastError         *CascadeLastError `json:"lastError,omitempty"`
	AsOf              time.Time         `json:"asOf"`
}

type CascadeSummaryService struct {
	db    *gorm.DB
	clock cascadeservice.Clock
}

func NewCascadeSummaryService(db *gorm.DB) *CascadeSummaryService {
	return &CascadeSummaryService{db: db, clock: wallClock{}}
}

func (service *CascadeSummaryService) SetClock(clock cascadeservice.Clock) {
	if clock != nil {
		service.clock = clock
	}
}

// Summary 复算级联平台状态。
//
// ⛔ 状态必须走 cascade/service.DerivePlatformState，不能在这里另写一套
//
//	「有心跳就是在线」的判断：级联管理页的 overall 列用的是同一个纯函数，
//	两处口径一旦分叉，卡片说「在线」而列表说「离线」就会出现。
func (service *CascadeSummaryService) Summary(ctx context.Context) (CascadeSummary, error) {
	if service == nil || service.db == nil {
		return CascadeSummary{}, gorm.ErrInvalidDB
	}
	platforms := make([]cascademodel.GbCascadePlatform, 0)
	if err := service.db.WithContext(ctx).Order("id ASC").Find(&platforms).Error; err != nil {
		return CascadeSummary{}, err
	}
	result := CascadeSummary{Total: len(platforms), AsOf: service.clock.Now()}
	for _, platform := range platforms {
		if platform.Enabled {
			result.Enabled++
		}
		state := cascadeservice.DerivePlatformState(platform, service.clock, 0)
		if state.Registration == cascadeservice.RegistrationStateRegistered {
			result.Registered++
		}
		switch state.Heartbeat {
		case cascadeservice.HeartbeatStateStale:
			result.HeartbeatStale++
		case cascadeservice.HeartbeatStateUnknown:
			result.HeartbeatUnknown++
		}
		if state.Overall == cascadeservice.PlatformStateOnline {
			result.Online++
		}
		if platform.LastErrorAt != nil && platform.LastErrorCode != "" {
			if result.LastError == nil || platform.LastErrorAt.After(result.LastError.At) {
				result.LastError = &CascadeLastError{
					PlatformName: platform.Name,
					Code:         platform.LastErrorCode,
					Message:      platform.LastErrorMessage,
					At:           *platform.LastErrorAt,
				}
			}
		}
	}
	var publishedChannels, publishedDevices int64
	if err := service.db.WithContext(ctx).Model(&cascademodel.GbCascadeChannelProjection{}).
		Where("active = ?", true).Count(&publishedChannels).Error; err != nil {
		return CascadeSummary{}, err
	}
	if err := service.db.WithContext(ctx).Model(&cascademodel.GbCascadeDeviceProjection{}).
		Where("active = ?", true).Count(&publishedDevices).Error; err != nil {
		return CascadeSummary{}, err
	}
	result.PublishedChannels = int(publishedChannels)
	result.PublishedDevices = int(publishedDevices)
	return result, nil
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
