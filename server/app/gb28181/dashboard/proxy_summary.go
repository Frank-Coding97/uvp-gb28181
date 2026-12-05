package dashboard

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

/**
 * ProxyStreamKey 描述媒体总览里的一路在线流（节点 + app + stream）。
 *
 * ⛔ 拉流代理 / 推流接入的「在线」不是配置表里的列：ZLM 侧推流方断开时不会回调平台，
 *    只有媒体列表能回答，所以配置表只存 enabled，运行态一律实时问 ZLM。
 *    汇总卡因此只能拿「配置行」和「总览流」做交集，不能在 gb_zlm_pull_proxy /
 *    gb_zlm_push_ingest 里找一个状态字段 —— 那张表里根本没有。
 */
type ProxyStreamKey struct {
	NodeID     int64
	App        string
	Stream     string
	Readers    int
	BytesSpeed uint64
}

// ProxyKindStat 是一类接入（拉流代理 / 推流接入）的配置量 + 运行量。
//
// Total/Enabled 来自配置表；Online/Readers/BytesSpeed 只在
// ProxySummary.RuntimeAvailable 为 true 时才可信。
type ProxyKindStat struct {
	Total      int    `json:"total"`
	Enabled    int    `json:"enabled"`
	Online     int    `json:"online"`
	Readers    int    `json:"readers"`
	BytesSpeed uint64 `json:"bytesSpeed"`
}

type ProxySummary struct {
	Pull   ProxyKindStat `json:"pull"`
	Ingest ProxyKindStat `json:"ingest"`
	// RuntimeAvailable=false 表示这次没拿到媒体总览（无权限 / 未装配 / 全部节点失败），
	// 此时 Online 恒为 0 —— 前端必须显示「--」，不能当成「真的一个都不在线」。
	RuntimeAvailable bool      `json:"runtimeAvailable"`
	AsOf             time.Time `json:"asOf"`
}

type ProxySummaryService struct {
	db  *gorm.DB
	now func() time.Time
}

func NewProxySummaryService(db *gorm.DB) *ProxySummaryService {
	return &ProxySummaryService{db: db, now: time.Now}
}

func (service *ProxySummaryService) SetClock(now func() time.Time) {
	if now != nil {
		service.now = now
	}
}

// Summary 汇总拉流代理与推流接入。streams 为媒体总览里的全部在线流。
func (service *ProxySummaryService) Summary(ctx context.Context, streams []ProxyStreamKey, runtimeAvailable bool) (ProxySummary, error) {
	if service == nil || service.db == nil {
		return ProxySummary{}, gorm.ErrInvalidDB
	}
	index := make(map[string]ProxyStreamKey, len(streams))
	for _, item := range streams {
		index[proxyStreamKey(item.NodeID, item.App, item.Stream)] = item
	}
	pull, err := service.kindStat(ctx, &gbmodels.GbZLMPullProxy{}, index, runtimeAvailable)
	if err != nil {
		return ProxySummary{}, err
	}
	ingest, err := service.kindStat(ctx, &gbmodels.GbZLMPushIngest{}, index, runtimeAvailable)
	if err != nil {
		return ProxySummary{}, err
	}
	return ProxySummary{Pull: pull, Ingest: ingest, RuntimeAvailable: runtimeAvailable, AsOf: service.now()}, nil
}

type proxyIdentityRow struct {
	NodeID int64  `gorm:"column:node_id"`
	App    string `gorm:"column:app"`
	Stream string `gorm:"column:stream"`
}

func (service *ProxySummaryService) kindStat(ctx context.Context, model any, index map[string]ProxyStreamKey, runtimeAvailable bool) (ProxyKindStat, error) {
	var totals struct {
		Total   int
		Enabled int
	}
	if err := service.db.WithContext(ctx).Model(model).
		Select("COUNT(*) AS total, COALESCE(SUM(CASE WHEN enabled = ? THEN 1 ELSE 0 END), 0) AS enabled", true).
		Scan(&totals).Error; err != nil {
		return ProxyKindStat{}, err
	}
	result := ProxyKindStat{Total: totals.Total, Enabled: totals.Enabled}
	if !runtimeAvailable || totals.Enabled == 0 {
		return result, nil
	}
	// 只取启用行做交集：停用的配置即使 ZLM 里还残留同名流，也不算「这一路在线」。
	rows := make([]proxyIdentityRow, 0, totals.Enabled)
	if err := service.db.WithContext(ctx).Model(model).
		Select("node_id, app, stream").
		Where("enabled = ?", true).
		Scan(&rows).Error; err != nil {
		return ProxyKindStat{}, err
	}
	for _, row := range rows {
		stream, ok := index[proxyStreamKey(row.NodeID, row.App, row.Stream)]
		if !ok {
			continue
		}
		result.Online++
		result.Readers += max(0, stream.Readers)
		result.BytesSpeed += stream.BytesSpeed
	}
	return result, nil
}

func proxyStreamKey(nodeID int64, app, stream string) string {
	return fmt.Sprintf("%d\x1f%s\x1f%s", nodeID, app, stream)
}
