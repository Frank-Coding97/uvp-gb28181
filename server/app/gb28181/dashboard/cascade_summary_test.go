package dashboard

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cascademodel "uvplatform.com/uvp-gb28181/app/gb28181/cascade/model"
)

type summaryFixedClock struct{ now time.Time }

func (clock summaryFixedClock) Now() time.Time { return clock.now }

func cascadePlatformFixture(name string, port int, enabled bool) cascademodel.GbCascadePlatform {
	return cascademodel.GbCascadePlatform{
		Name:             name,
		UpstreamServerID: "34020000002000000001",
		UpstreamDomain:   "3402000000",
		Host:             "127.0.0.1",
		Port:             port,
		LocalDeviceID:    "34020000002000000002",
		LocalDomain:      "3402000000",
		LocalSIPIP:       "127.0.0.1",
		LocalSIPPort:     5060,
		Transport:        "UDP",
		Enabled:          enabled,
	}
}

func TestCascadeSummaryDerivesStateWithTheSharedPureFunction(t *testing.T) {
	db := newSummaryTestDB(t,
		&cascademodel.GbCascadePlatform{},
		&cascademodel.GbCascadeDeviceProjection{},
		&cascademodel.GbCascadeChannelProjection{},
	)
	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	registeredAt := now.Add(-10 * time.Minute)
	expiresAt := now.Add(50 * time.Minute)
	staleHeartbeat := now.Add(-10 * time.Minute)
	freshHeartbeat := now.Add(-30 * time.Second)

	online := cascadePlatformFixture("在线平台", 15060, true)
	online.RegisterAt, online.RegisterExpiresAt, online.HeartbeatAt = &registeredAt, &expiresAt, &freshHeartbeat
	stale := cascadePlatformFixture("心跳超时", 15061, true)
	stale.RegisterAt, stale.RegisterExpiresAt, stale.HeartbeatAt = &registeredAt, &expiresAt, &staleHeartbeat
	// 停用平台即使注册过也不算在线；从未上报心跳的走 unknown。
	disabled := cascadePlatformFixture("已停用", 15062, false)
	errAt := now.Add(-time.Minute)
	disabled.LastErrorCode, disabled.LastErrorMessage, disabled.LastErrorAt = "REGISTER_FAILED", "上级拒绝注册", &errAt
	neverSeen := cascadePlatformFixture("从未注册", 15063, true)
	require.NoError(t, db.Create(&[]cascademodel.GbCascadePlatform{online, stale, disabled, neverSeen}).Error)

	require.NoError(t, db.Create(&[]cascademodel.GbCascadeChannelProjection{
		{PlatformID: online.ID, SourceChannelID: 1, PublishedChannelID: "34020000001320000001", Active: true},
		{PlatformID: online.ID, SourceChannelID: 2, PublishedChannelID: "34020000001320000002", Active: true},
		{PlatformID: online.ID, SourceChannelID: 3, PublishedChannelID: "34020000001320000003", Active: true},
	}).Error)
	// ⛔ active 列带 `default:true` 标签，GORM 插入时会跳过零值 ⇒
	//    直接 Create(Active:false) 会被数据库默认值改回 1。撤下必须显式 Update。
	require.NoError(t, db.Model(&cascademodel.GbCascadeChannelProjection{}).
		Where("source_channel_id = ?", 3).Update("active", false).Error)
	require.NoError(t, db.Create(&cascademodel.GbCascadeDeviceProjection{
		PlatformID: online.ID, SourceDeviceID: 1, PublishedDeviceID: "34020000001320000001", Active: true,
	}).Error)

	service := NewCascadeSummaryService(db)
	service.SetClock(summaryFixedClock{now: now})
	summary, err := service.Summary(context.Background())
	require.NoError(t, err)
	require.Equal(t, 4, summary.Total)
	require.Equal(t, 3, summary.Enabled)
	require.Equal(t, 2, summary.Registered)
	require.Equal(t, 1, summary.Online)
	require.Equal(t, 1, summary.HeartbeatStale)
	// 「从未注册」和「已停用但上报过」都不算 unknown 的重复来源：只有从未上报过的才是 unknown。
	require.Equal(t, 2, summary.HeartbeatUnknown)
	require.Equal(t, 2, summary.PublishedChannels)
	require.Equal(t, 1, summary.PublishedDevices)
	require.NotNil(t, summary.LastError)
	require.Equal(t, "已停用", summary.LastError.PlatformName)
	require.Equal(t, "REGISTER_FAILED", summary.LastError.Code)
	require.Equal(t, now, summary.AsOf)
}

func TestCascadeSummaryIsEmptyWithoutPlatforms(t *testing.T) {
	db := newSummaryTestDB(t, &cascademodel.GbCascadePlatform{}, &cascademodel.GbCascadeDeviceProjection{}, &cascademodel.GbCascadeChannelProjection{})
	summary, err := NewCascadeSummaryService(db).Summary(context.Background())
	require.NoError(t, err)
	require.Zero(t, summary.Total)
	require.Nil(t, summary.LastError)
}
