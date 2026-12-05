package models

import "time"

// 无人观看处理策略。落点是 ZLM 的 auto_close 参数 + 平台 on_stream_none_reader 回调。
const (
	// PullProxyNoneReaderKeep 表示无人观看时保持拉流（常驻保流）。
	PullProxyNoneReaderKeep = "keep"
	// PullProxyNoneReaderOnDemand 表示无人观看时关流，有人观看时由
	// on_stream_not_found 回调按本表配置重新拉起（按需拉流）。
	PullProxyNoneReaderOnDemand = "ondemand"
)

// GbZLMPullProxy 是平台创建的拉流代理配置。
//
// ZLM 的 listStreamProxy 只返回运行态（在线、速率、读者数），不返回创建参数，
// 所以「超时、传输模式、无人观看策略、是否录音录像」这些必须由平台自己持久化。
//
// ⛔ 这张表是拉流代理的**配置真源**，运行态一律实时问 ZLM，不落库：
// 落库的运行态会在节点重启、流被回收后变成假数据。
//
// SourceURL 含 RTSP 明文口令，json tag 故意为 "-"：
// 对外一律返回脱敏摘要，只有创建/重建代理时才从库里取全量地址。
//
// ⛔⛔ 这些字段**故意不写 gorm 的 `default:` 标签**，默认值只保留在建表 SQL 里。
// 原因：GORM 插入时对「带 default 标签」的字段会**无条件跳过零值**（Select 也救不回），
// 于是「创建时就勾了停用」（enabled=false）会被数据库默认值改成 1 —— 配置与 ZLM 运行态
// 从此不一致。默认值交给 DDL，写入值一律以 Go 结构体为准。
type GbZLMPullProxy struct {
	ID uint64 `gorm:"primaryKey;column:id" json:"id"`
	// Name 是用户给这路代理起的名字（例如「大门口 4G 球机」）。
	// 流 ID 是源地址的指纹，对人不可读，界面上以名称为主标识、流 ID 作副行。
	Name       string `gorm:"column:name;size:128;not null" json:"name"`
	NodeID     int64  `gorm:"column:node_id;not null;uniqueIndex:uk_gb_zlm_pull_proxy_identity,priority:1;index:idx_gb_zlm_pull_proxy_enabled,priority:1" json:"nodeId"`
	App        string `gorm:"column:app;size:64;not null;uniqueIndex:uk_gb_zlm_pull_proxy_identity,priority:2" json:"app"`
	Stream     string `gorm:"column:stream;size:128;not null;uniqueIndex:uk_gb_zlm_pull_proxy_identity,priority:3" json:"stream"`
	SourceURL  string `gorm:"column:source_url;size:1024;not null" json:"-"`
	TimeoutSec int    `gorm:"column:timeout_sec;not null" json:"timeoutSec"`
	// RTPType 透传 ZLM rtp_type：0 = TCP，1 = UDP。
	RTPType    int    `gorm:"column:rtp_type;not null" json:"rtpType"`
	NoneReader string `gorm:"column:none_reader;size:16;not null" json:"noneReader"`
	// RetryCount 是断线重拉次数，-1 表示无限重试（ZLM 上游默认值）。
	RetryCount  int  `gorm:"column:retry_count;not null" json:"retryCount"`
	EnableAudio bool `gorm:"column:enable_audio;not null" json:"enableAudio"`
	EnableMP4   bool `gorm:"column:enable_mp4;not null" json:"enableMp4"`
	Enabled     bool `gorm:"column:enabled;not null;index:idx_gb_zlm_pull_proxy_enabled,priority:2" json:"enabled"`
	// OwnerDeptID 是归属部门，数据权限的唯一依据（列表、详情、全部写操作都按它过滤）。
	// 创建时取创建人当时的部门快照；用户后续调岗不回溯，避免历史配置在部门间漂移。
	OwnerDeptID uint64    `gorm:"column:owner_dept_id;not null;index:idx_gb_zlm_pull_proxy_dept,priority:1" json:"ownerDeptId"`
	CreatedBy   uint64    `gorm:"column:created_by;not null" json:"createdBy"`
	CreatedAt   time.Time `gorm:"column:created_at;not null" json:"createdAt"`
	UpdatedAt   time.Time `gorm:"column:updated_at;not null" json:"updatedAt"`
}

func (GbZLMPullProxy) TableName() string { return "gb_zlm_pull_proxy" }
