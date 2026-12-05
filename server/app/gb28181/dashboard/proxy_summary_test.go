package dashboard

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func newSummaryTestDB(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(models...))
	return db
}

func TestProxySummaryMatchesEnabledConfigsAgainstLiveStreams(t *testing.T) {
	db := newSummaryTestDB(t, &gbmodels.GbZLMPullProxy{}, &gbmodels.GbZLMPushIngest{})
	require.NoError(t, db.Create(&[]gbmodels.GbZLMPullProxy{
		{Name: "在线拉流", NodeID: 1, App: "live", Stream: "pull-online", Enabled: true},
		{Name: "离线拉流", NodeID: 1, App: "live", Stream: "pull-offline", Enabled: true},
		// 停用的配置即使 ZLM 里还残留同名流，也不算这一路在线。
		{Name: "已停用", NodeID: 1, App: "live", Stream: "pull-disabled", Enabled: false},
	}).Error)
	require.NoError(t, db.Create(&gbmodels.GbZLMPushIngest{
		NodeID: 2, App: "push", Stream: "ingest-online", Enabled: true,
	}).Error)
	streams := []ProxyStreamKey{
		{NodeID: 1, App: "live", Stream: "pull-online", Readers: 3, BytesSpeed: 1000},
		{NodeID: 1, App: "live", Stream: "pull-disabled", Readers: 9, BytesSpeed: 9000},
		{NodeID: 2, App: "push", Stream: "ingest-online", Readers: 1, BytesSpeed: 500},
	}
	summary, err := NewProxySummaryService(db).Summary(context.Background(), streams, true)
	require.NoError(t, err)
	require.True(t, summary.RuntimeAvailable)
	require.Equal(t, ProxyKindStat{Total: 3, Enabled: 2, Online: 1, Readers: 3, BytesSpeed: 1000}, summary.Pull)
	require.Equal(t, ProxyKindStat{Total: 1, Enabled: 1, Online: 1, Readers: 1, BytesSpeed: 500}, summary.Ingest)
}

func TestProxySummaryReportsRuntimeUnavailableWithoutPretendingOffline(t *testing.T) {
	db := newSummaryTestDB(t, &gbmodels.GbZLMPullProxy{}, &gbmodels.GbZLMPushIngest{})
	require.NoError(t, db.Create(&gbmodels.GbZLMPullProxy{
		Name: "在线拉流", NodeID: 1, App: "live", Stream: "pull-online", Enabled: true,
	}).Error)
	summary, err := NewProxySummaryService(db).Summary(context.Background(), nil, false)
	require.NoError(t, err)
	// 配置量照常给；运行量必须留空，由前端显示「--」，不能写成 0。
	require.False(t, summary.RuntimeAvailable)
	require.Equal(t, 1, summary.Pull.Enabled)
	require.Zero(t, summary.Pull.Online)
	require.Zero(t, summary.Pull.Readers)
}

func TestProxySummarySetsAsOfFromInjectedClock(t *testing.T) {
	db := newSummaryTestDB(t, &gbmodels.GbZLMPullProxy{}, &gbmodels.GbZLMPushIngest{})
	service := NewProxySummaryService(db)
	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time { return now })
	summary, err := service.Summary(context.Background(), nil, true)
	require.NoError(t, err)
	require.Equal(t, now, summary.AsOf)
}
