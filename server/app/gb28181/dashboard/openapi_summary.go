package dashboard

import (
	"context"
	"time"

	"gorm.io/gorm"

	openapimodels "uvplatform.com/uvp-gb28181/app/openapi/models"
)

type OpenAPIReasonCount struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

type OpenAPISummary struct {
	ClientsTotal    int `json:"clientsTotal"`
	ClientsActive   int `json:"clientsActive"`
	ClientsDisabled int `json:"clientsDisabled"`
	ClientsRevoked  int `json:"clientsRevoked"`
	// 今日调用只统计**已终态**的审计行：还在跑的行 result=started，
	// 既不该算成功也不该算失败，算进去会让成功率随在途请求抖动。
	TodayCalls   int64   `json:"todayCalls"`
	TodaySuccess int64   `json:"todaySuccess"`
	TodayFailed  int64   `json:"todayFailed"`
	SuccessRate  float64 `json:"successRate"`
	AvgLatencyMS float64 `json:"avgLatencyMs"`
	// FailureReasons 是失败原因分布（按 reason_class），最多 3 条。
	FailureReasons []OpenAPIReasonCount `json:"failureReasons"`
	AsOf           time.Time            `json:"asOf"`
}

type OpenAPISummaryService struct {
	db       *gorm.DB
	location *time.Location
	now      func() time.Time
}

func NewOpenAPISummaryService(db *gorm.DB, location *time.Location) *OpenAPISummaryService {
	if location == nil {
		location = time.Local
	}
	return &OpenAPISummaryService{db: db, location: location, now: time.Now}
}

func (service *OpenAPISummaryService) SetClock(now func() time.Time) {
	if now != nil {
		service.now = now
	}
}

func (service *OpenAPISummaryService) Summary(ctx context.Context) (OpenAPISummary, error) {
	if service == nil || service.db == nil {
		return OpenAPISummary{}, gorm.ErrInvalidDB
	}
	now := service.now()
	localNow := now.In(service.location)
	dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, service.location)
	result := OpenAPISummary{AsOf: now, FailureReasons: make([]OpenAPIReasonCount, 0, 3)}

	statusRows := make([]struct {
		Status string
		Cnt    int64
	}, 0, 3)
	if err := service.db.WithContext(ctx).Model(&openapimodels.Client{}).
		Select("status, COUNT(*) AS cnt").Group("status").Scan(&statusRows).Error; err != nil {
		return OpenAPISummary{}, err
	}
	for _, row := range statusRows {
		switch row.Status {
		case openapimodels.StatusActive:
			result.ClientsActive = int(row.Cnt)
		case openapimodels.StatusDisabled:
			result.ClientsDisabled = int(row.Cnt)
		case openapimodels.StatusRevoked:
			result.ClientsRevoked = int(row.Cnt)
		}
		result.ClientsTotal += int(row.Cnt)
	}

	var totals struct {
		Success    int64
		Failed     int64
		AvgLatency float64
	}
	if err := service.db.WithContext(ctx).Model(&openapimodels.Audit{}).
		Select(
			"COALESCE(SUM(CASE WHEN result = ? THEN 1 ELSE 0 END), 0) AS success, "+
				"COALESCE(SUM(CASE WHEN result IN ? THEN 1 ELSE 0 END), 0) AS failed, "+
				"COALESCE(AVG(CASE WHEN result <> ? THEN latency_ms END), 0) AS avg_latency",
			"success", []string{"failed", "outcome_unknown"}, "started",
		).
		Where("created_at >= ?", dayStart.UTC()).
		Scan(&totals).Error; err != nil {
		return OpenAPISummary{}, err
	}
	result.TodaySuccess = totals.Success
	result.TodayFailed = totals.Failed
	result.TodayCalls = totals.Success + totals.Failed
	result.AvgLatencyMS = totals.AvgLatency
	if result.TodayCalls > 0 {
		result.SuccessRate = float64(result.TodaySuccess) / float64(result.TodayCalls)
	}

	reasonRows := make([]struct {
		ReasonClass string
		Cnt         int64
	}, 0, 3)
	if err := service.db.WithContext(ctx).Model(&openapimodels.Audit{}).
		Select("reason_class, COUNT(*) AS cnt").
		Where("created_at >= ? AND result IN ?", dayStart.UTC(), []string{"failed", "outcome_unknown"}).
		Group("reason_class").
		Order("cnt DESC").
		Limit(3).
		Scan(&reasonRows).Error; err != nil {
		return OpenAPISummary{}, err
	}
	for _, row := range reasonRows {
		result.FailureReasons = append(result.FailureReasons, OpenAPIReasonCount{Key: row.ReasonClass, Count: row.Cnt})
	}
	return result, nil
}
