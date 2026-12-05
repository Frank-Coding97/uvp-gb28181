package dashboard

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	openapimodels "uvplatform.com/uvp-gb28181/app/openapi/models"
)

func openapiClientFixture(ak, name, status string) openapimodels.Client {
	return openapimodels.Client{
		AK: ak, Name: name, OwnerDeptID: 1, Status: status,
		SecretCiphertext: []byte{1}, SecretIV: []byte{1}, SecretKeyID: "k1",
		CreatedBy: 1, UpdatedBy: 1,
	}
}

func TestOpenAPISummaryCountsOnlyFinishedAuditsOfToday(t *testing.T) {
	db := newSummaryTestDB(t, &openapimodels.Client{}, &openapimodels.Audit{})
	require.NoError(t, db.Create(&[]openapimodels.Client{
		openapiClientFixture("ak-active-1", "对接方甲", openapimodels.StatusActive),
		openapiClientFixture("ak-active-2", "对接方乙", openapimodels.StatusActive),
		openapiClientFixture("ak-disabled", "对接方丙", openapimodels.StatusDisabled),
	}).Error)

	now := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	today := now.Add(-2 * time.Hour)
	yesterday := now.Add(-26 * time.Hour)
	clientID := int64(1)
	require.NoError(t, db.Create(&[]openapimodels.Audit{
		{RequestID: "r1", ClientID: &clientID, Result: "success", ReasonClass: "OK", LatencyMS: 100, CreatedAt: today},
		{RequestID: "r2", ClientID: &clientID, Result: "success", ReasonClass: "OK", LatencyMS: 300, CreatedAt: today},
		{RequestID: "r3", ClientID: &clientID, Result: "failed", ReasonClass: "RATE_LIMITED", LatencyMS: 50, CreatedAt: today},
		// 在途请求既不算成功也不算失败，算进去会让成功率随在途量抖动。
		{RequestID: "r4", ClientID: &clientID, Result: "started", ReasonClass: "", LatencyMS: 0, CreatedAt: today},
		// 昨天的失败不能进「今日」。
		{RequestID: "r5", ClientID: &clientID, Result: "failed", ReasonClass: "QUOTA_EXCEEDED", LatencyMS: 20, CreatedAt: yesterday},
	}).Error)

	service := NewOpenAPISummaryService(db, time.UTC)
	service.SetClock(func() time.Time { return now })
	summary, err := service.Summary(context.Background())
	require.NoError(t, err)
	require.Equal(t, 3, summary.ClientsTotal)
	require.Equal(t, 2, summary.ClientsActive)
	require.Equal(t, 1, summary.ClientsDisabled)
	require.Equal(t, int64(3), summary.TodayCalls)
	require.Equal(t, int64(2), summary.TodaySuccess)
	require.Equal(t, int64(1), summary.TodayFailed)
	require.InDelta(t, 2.0/3.0, summary.SuccessRate, 1e-9)
	require.InDelta(t, 150.0, summary.AvgLatencyMS, 1e-9)
	require.Len(t, summary.FailureReasons, 1)
	require.Equal(t, OpenAPIReasonCount{Key: "RATE_LIMITED", Count: 1}, summary.FailureReasons[0])
}

func TestOpenAPISummaryIsEmptyForAFreshInstall(t *testing.T) {
	db := newSummaryTestDB(t, &openapimodels.Client{}, &openapimodels.Audit{})
	summary, err := NewOpenAPISummaryService(db, time.UTC).Summary(context.Background())
	require.NoError(t, err)
	require.Zero(t, summary.ClientsTotal)
	require.Zero(t, summary.TodayCalls)
	require.Zero(t, summary.SuccessRate)
	require.Empty(t, summary.FailureReasons)
}
