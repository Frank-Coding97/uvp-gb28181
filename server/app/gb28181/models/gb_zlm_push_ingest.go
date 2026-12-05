package models

import "time"

// GbZLMPushIngest 是平台登记的「推流接入」配置。
//
// 推流接入不是「创建一路流」：ZLM 天生就在监听 RTMP/RTSP 端口，地址是固定的
// rtmp://<节点>:<端口>/<app>/<stream>，不需要任何对象。本表只解决两件事：
//
//  1. 给这路推流配一个固定密钥，地址以 `?key=` 携带，重置即换密钥；
//  2. 让 on_publish 能判断「这路推流是不是平台允许的」。
//
// ⛔ 没有配置行的 app/stream 仍按历史行为放行（向后兼容）；
// 配置了但 enabled=false 的一律拒绝 —— 这是「停用」的唯一语义。
//
// ⛔⛔ 字段同样**故意不写 gorm 的 `default:` 标签**：GORM 插入时对带 default
// 标签的字段会跳过零值，「建的时候就是停用」会被数据库默认值改成启用。
// 默认值只保留在建表 SQL 里。
type GbZLMPushIngest struct {
	ID     uint64 `gorm:"primaryKey;column:id" json:"id"`
	NodeID int64  `gorm:"column:node_id;not null;uniqueIndex:uk_gb_zlm_push_ingest_identity,priority:1;index:idx_gb_zlm_push_ingest_enabled,priority:1" json:"nodeId"`
	App    string `gorm:"column:app;size:64;not null;uniqueIndex:uk_gb_zlm_push_ingest_identity,priority:2" json:"app"`
	Stream string `gorm:"column:stream;size:128;not null;uniqueIndex:uk_gb_zlm_push_ingest_identity,priority:3" json:"stream"`
	// Name 是备注（谁在推），纯给人看，不参与任何判定。
	Name string `gorm:"column:name;size:128;not null" json:"name"`
	// Secret 是推流密钥。它由平台生成、要发给推流方，所以必须能再次展示，
	// 不做单向哈希 —— 否则「复制地址」这个核心用途就没了。
	Secret  string `gorm:"column:secret;size:64;not null" json:"secret"`
	Enabled bool   `gorm:"column:enabled;not null;index:idx_gb_zlm_push_ingest_enabled,priority:2" json:"enabled"`
	// EnableAudio 控制这路推流要不要音频轨。
	//
	// ⛔ 这不是「播放时静音」：on_publish 应答里回 enable_audio=0，ZLM 会在
	// MediaSink::addTrack 直接把音频轨丢掉（源码注释「Audio disabled, audio track ignored」），
	// 之后所有协议、所有观看者看到的都是纯视频流。和拉流代理的 enable_audio 同一语义。
	EnableAudio bool `gorm:"column:enable_audio;not null" json:"enableAudio"`
	// RecordEnabled 控制这路推流要不要自动录 MP4。
	// 实现同样在 on_publish 应答里回 enable_mp4，由 ZLM 自己起录并按
	// protocol.mp4_max_second 切片；平台只负责在 on_record_mp4 里把文件登记进云端录像。
	RecordEnabled bool `gorm:"column:record_enabled;not null" json:"recordEnabled"`
	// OwnerDeptID 是归属部门，数据权限的唯一依据。
	// ⛔ 只作用于**管理面**（列表 / 改配置 / 删 / 断流）；on_publish 回调按
	// app+stream+密钥放行，与部门无关 —— 推流方是外部设备，没有登录态。
	OwnerDeptID uint64    `gorm:"column:owner_dept_id;not null;index:idx_gb_zlm_push_ingest_dept,priority:1" json:"ownerDeptId"`
	CreatedBy   uint64    `gorm:"column:created_by;not null" json:"createdBy"`
	CreatedAt   time.Time `gorm:"column:created_at;not null" json:"createdAt"`
	UpdatedAt   time.Time `gorm:"column:updated_at;not null" json:"updatedAt"`
}

func (GbZLMPushIngest) TableName() string { return "gb_zlm_push_ingest" }
