package config

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"uvplatform.com/uvp-gb28181/app/global/app"
)

const (
	SDPExtensionConfigKey         = "gb28181.sdp.extension_enabled"
	SyncChannelsOnOnlineConfigKey = "gb28181.device.sync_channels_on_online"
	OnlineOnHeartbeatConfigKey    = "gb28181.device.online_on_heartbeat"
	SaveAlarmMessagesConfigKey    = "gb28181.alarm.save_messages"
	// AlarmPopupEnabledConfigKey 控制「设备告警实时弹出」：开启后平台把收到的报警
	// 通过 SSE 推给前端的右侧浮层。与 SaveAlarmMessagesConfigKey 完全独立 ——
	// 不存库也能提醒，存库也可以不弹窗。
	AlarmPopupEnabledConfigKey                = "gb28181.alarm.popup_enabled"
	SIPCommandTimeoutSecConfigKey             = "gb28181.sip_command_timeout_sec"
	DeviceTimeSyncEnabledConfigKey            = "gb28181.sip.device_time_sync.enabled"
	SIPUDPRecvBufferKBConfigKey               = "gb28181.sip.recvbuffer_kb"
	PreallocationModeConfigKey                = "gb28181.device.preallocation_mode"
	IgnoreChannelOfflineStatusNotifyConfigKey = "gb28181.catalog.ignore_channel_offline_status_notify"
	DefaultChannelStreamTransportConfigKey    = "gb28181.catalog.default_channel_stream_transport"
	DefaultPlaybackProtocolConfigKey          = "gb28181.playback.default_protocol"
	DefaultChannelAudioEnabledConfigKey       = "gb28181.catalog.default_channel_audio_enabled"
	PlayRequestTimeoutMsConfigKey             = "gb28181.play.request_timeout_ms"
	DefaultChannelOnDemandLiveConfigKey       = "gb28181.catalog.default_channel_on_demand_live"
	DefaultChannelCloudRecordingConfigKey     = "gb28181.catalog.default_channel_cloud_recording_enabled"
	FixedAddressEnabledConfigKey              = "gb28181.play.fixed_address_enabled"
	AutoOnDemandEnabledConfigKey              = "gb28181.play.auto_on_demand_enabled"
	PlayAuthEnabledConfigKey                  = "gb28181.play.auth.enabled"
	PlayAuthBindClientIPConfigKey             = "gb28181.play.auth.bind_client_ip"
	PlayAuthTTLSecondsConfigKey               = "gb28181.play.auth.ttl_seconds"
	PlayAuthActiveKeyConfigKey                = "gb28181.play.auth.active_key"
	PlayAuthPreviousKeyConfigKey              = "gb28181.play.auth.previous_key"
	PushAuthEnabledConfigKey                  = "gb28181.push.auth.enabled"
	VideoShareDefaultEnabledConfigKey         = "gb28181.video_share.default_enabled"
	VideoShareTTLSecondsConfigKey             = "gb28181.video_share.ttl_seconds"
	GlobalSubscriptionItemsConfigKey          = "gb28181.subscribe.global_items"
	SIPTraceEnabledConfigKey                  = "gb28181.trace.enabled"
	SIPTraceRetentionDaysConfigKey            = "gb28181.trace.retention_days"
	RecordCacheTailToleranceSecConfigKey      = "gb28181.record_cache.tail_tolerance_sec"

	DefaultRecordQueryTimezone           = "Asia/Shanghai"
	DefaultRecordQueryTimeoutSec         = 15
	DefaultRecordQueryMaxRangeHours      = 24
	DefaultRecordQueryMaxActiveQueries   = 128
	DefaultRecordQueryMaxRecordsPerQuery = 20000
	DefaultRecordQueryResultTTLSec       = 1800
	DefaultPlaybackMediaWaitSec          = 15
	DefaultPlaybackIdleTimeoutSec        = 60
	DefaultPlaybackMaxSessionSec         = 86400
	DefaultSIPCommandTimeoutSec          = 10
	DefaultChannelStreamTransport        = "TCP-Passive"
	DefaultPlaybackProtocol              = "ws-flv"
	DefaultChannelAudioEnabledValue      = true
	DefaultPlayRequestTimeoutMs          = 15000
	MinPlayRequestTimeoutMs              = 1000
	MaxPlayRequestTimeoutMs              = 300000
	DefaultChannelOnDemandLive           = true
	DefaultChannelCloudRecordingEnabled  = false
	DefaultSIPTraceRetentionDays         = 7
	MinSIPTraceRetentionDays             = 1
	MaxSIPTraceRetentionDays             = 365

	// DefaultSIPUDPRecvBufferKB / MaxSIPUDPRecvBufferKB 约束 SIP UDP socket 的
	// 内核接收缓冲区。Linux 默认 net.core.rmem_default 只有 208KB ≈ 300 个 SIP
	// 报文，千级设备同时注册时内核会直接丢包（实测 220 上累计 RcvbufErrors 5 万+）。
	// 4MB 可容纳约 5000 个注册报文；上限 64MB 仅为防止配置写成天文数字。
	DefaultSIPUDPRecvBufferKB = 4096
	MaxSIPUDPRecvBufferKB     = 65536

	MaxRecordQueryTimeoutSec           = 300
	MaxRecordQueryRangeHours           = 168
	MaxRecordQueryActive               = 1024
	MaxRecordsPerQuery                 = 100000
	MaxResultTTLSec                    = 86400
	MaxMediaWaitSec                    = 120
	MaxPlaybackIdleSec                 = 3600
	MaxPlaybackSessionSec              = 86400
	MaxSIPCommandTimeoutSec            = 300
	DefaultRecordCacheTailToleranceSec = 2
	MinRecordCacheTailToleranceSec     = 0
	MaxRecordCacheTailToleranceSec     = 30

	playAuthGeneratedKeyBytes = 32
	DefaultPlayAuthTTLSeconds = 120
	MinPlayAuthTTLSeconds     = 60
	MaxPlayAuthTTLSeconds     = 3600

	// DefaultPushAuthEnabled 推流鉴权默认开启：只有登记过、并带对密钥的第三方推流才被接受。
	// 需要兼容升级前就在推的未登记流时，由管理员在「国标服务配置」里显式关闭。
	DefaultPushAuthEnabled = true
)

var supportedGlobalSubscriptionItems = []string{"catalog", "mobile_position", "alarm", "ptz_precise_position"}

var fixedAddressPlaybackMu sync.RWMutex

// GlobalSubscriptionItemsFrom returns the subscription kinds used as defaults
// for devices that do not yet have a device-level subscription row.
// Missing or invalid entries are ignored, and the result is de-duplicated.
func GlobalSubscriptionItemsFrom(c valueSource) []string {
	if c == nil || c.Get(GlobalSubscriptionItemsConfigKey) == nil {
		return []string{}
	}
	allowed := make(map[string]struct{}, len(supportedGlobalSubscriptionItems))
	for _, item := range supportedGlobalSubscriptionItems {
		allowed[item] = struct{}{}
	}
	seen := make(map[string]struct{})
	items := make([]string, 0, len(supportedGlobalSubscriptionItems))
	for _, item := range c.GetStringSlice(GlobalSubscriptionItemsConfigKey) {
		if _, ok := allowed[item]; !ok {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		items = append(items, item)
	}
	return items
}

func GlobalSubscriptionItems() []string {
	return GlobalSubscriptionItemsFrom(app.ConfigYml)
}

func IsSupportedGlobalSubscriptionItem(item string) bool {
	for _, supported := range supportedGlobalSubscriptionItems {
		if item == supported {
			return true
		}
	}
	return false
}

// DefaultChannelAudioEnabledFrom returns the audio default for newly created
// Catalog channels. Missing configuration preserves the historical behavior.
func DefaultChannelAudioEnabledFrom(c valueSource) bool {
	if c == nil || c.Get(DefaultChannelAudioEnabledConfigKey) == nil {
		return DefaultChannelAudioEnabledValue
	}
	return c.GetBool(DefaultChannelAudioEnabledConfigKey)
}

func DefaultChannelAudioEnabled() bool {
	return DefaultChannelAudioEnabledFrom(app.ConfigYml)
}

// PlaybackSettings contains global playback behavior used as defaults for
// new channels and as the live timeout budget for real-time play requests.
type PlaybackSettings struct {
	PlayTimeoutMs         int  `json:"playTimeoutMs"`
	OnDemandLive          bool `json:"onDemandLive"`
	CloudRecordingEnabled bool `json:"cloudRecordingEnabled"`
}

func (s PlaybackSettings) PlayTimeout() time.Duration {
	return time.Duration(s.PlayTimeoutMs) * time.Millisecond
}

// PlaybackSettingsFrom reads the current values on every call. Missing or
// invalid timeout values fall back to the documented default while boolean
// values preserve an explicitly saved false.
func PlaybackSettingsFrom(c valueSource) PlaybackSettings {
	settings := PlaybackSettings{
		PlayTimeoutMs:         DefaultPlayRequestTimeoutMs,
		OnDemandLive:          DefaultChannelOnDemandLive,
		CloudRecordingEnabled: DefaultChannelCloudRecordingEnabled,
	}
	if c == nil {
		return settings
	}
	if c.Get(PlayRequestTimeoutMsConfigKey) != nil {
		value := c.GetInt(PlayRequestTimeoutMsConfigKey)
		if value >= MinPlayRequestTimeoutMs && value <= MaxPlayRequestTimeoutMs {
			settings.PlayTimeoutMs = value
		}
	}
	if c.Get(DefaultChannelOnDemandLiveConfigKey) != nil {
		settings.OnDemandLive = c.GetBool(DefaultChannelOnDemandLiveConfigKey)
	}
	if c.Get(DefaultChannelCloudRecordingConfigKey) != nil {
		settings.CloudRecordingEnabled = c.GetBool(DefaultChannelCloudRecordingConfigKey)
	}
	return settings
}

func CurrentPlaybackSettings() PlaybackSettings {
	return PlaybackSettingsFrom(app.ConfigYml)
}

// RecordCacheTailToleranceSecFrom returns the short tail tolerance used when
// a device refuses the final, very short playback request. Zero disables the
// compatibility fallback; missing or invalid values use the documented default.
func RecordCacheTailToleranceSecFrom(c valueSource) int {
	if c == nil || c.Get(RecordCacheTailToleranceSecConfigKey) == nil {
		return DefaultRecordCacheTailToleranceSec
	}
	value := c.GetInt(RecordCacheTailToleranceSecConfigKey)
	if value < MinRecordCacheTailToleranceSec || value > MaxRecordCacheTailToleranceSec {
		return DefaultRecordCacheTailToleranceSec
	}
	return value
}

func CurrentRecordCacheTailToleranceSec() int {
	return RecordCacheTailToleranceSecFrom(app.ConfigYml)
}

func ValidateRecordCacheTailToleranceSec(value int) error {
	if value < MinRecordCacheTailToleranceSec || value > MaxRecordCacheTailToleranceSec {
		return invalid(RecordCacheTailToleranceSecConfigKey, value,
			fmt.Sprintf("must be between %d and %d", MinRecordCacheTailToleranceSec, MaxRecordCacheTailToleranceSec))
	}
	return nil
}

// ValidatePlaybackSettings validates the complete aggregate submitted by the
// service-config API before any of its values are persisted.
func ValidatePlaybackSettings(settings PlaybackSettings) error {
	if settings.PlayTimeoutMs < MinPlayRequestTimeoutMs || settings.PlayTimeoutMs > MaxPlayRequestTimeoutMs {
		return invalid(PlayRequestTimeoutMsConfigKey, settings.PlayTimeoutMs,
			fmt.Sprintf("must be between %d and %d", MinPlayRequestTimeoutMs, MaxPlayRequestTimeoutMs))
	}
	return nil
}

type SinglePortNode struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type FixedAddressPlaybackSettings struct {
	SinglePortNodes     []SinglePortNode `json:"singlePortNodes,omitempty"`
	FixedAddressEnabled bool             `json:"fixedAddressEnabled"`
	AutoOnDemandEnabled bool             `json:"autoOnDemandEnabled"`
}

// PlayAuthSettings is the public playback authorization policy. Key material
// is intentionally excluded from this DTO and is only read during bootstrap.
type PlayAuthSettings struct {
	Enabled      bool `json:"authEnabled"`
	BindClientIP bool `json:"authBindClientIP"`
	TTLSeconds   int  `json:"authTTLSeconds"`
}

func PlayAuthSettingsFrom(c valueSource) PlayAuthSettings {
	if c == nil {
		return PlayAuthSettings{TTLSeconds: DefaultPlayAuthTTLSeconds}
	}
	return PlayAuthSettings{
		Enabled:      c.Get(PlayAuthEnabledConfigKey) != nil && c.GetBool(PlayAuthEnabledConfigKey),
		BindClientIP: c.Get(PlayAuthBindClientIPConfigKey) != nil && c.GetBool(PlayAuthBindClientIPConfigKey),
		TTLSeconds:   playAuthTTLSecondsFrom(c),
	}
}

func playAuthTTLSecondsFrom(c valueSource) int {
	if c == nil || c.Get(PlayAuthTTLSecondsConfigKey) == nil {
		return DefaultPlayAuthTTLSeconds
	}
	ttl := c.GetInt(PlayAuthTTLSecondsConfigKey)
	if ttl < MinPlayAuthTTLSeconds || ttl > MaxPlayAuthTTLSeconds {
		return DefaultPlayAuthTTLSeconds
	}
	return ttl
}

func CurrentPlayAuthSettings() PlayAuthSettings {
	return PlayAuthSettingsFrom(app.ConfigYml)
}

// PushAuthSettings 是「推流鉴权」总开关。
//
// 与 PlayAuthSettings 方向相反：播放鉴权管「谁能看」，推流鉴权管「谁能推」。
// 它只管第三方推流；国标点播的 rtp 流与对讲流各有自己的鉴权路径，不受它影响。
type PushAuthSettings struct {
	Enabled bool `json:"authEnabled"`
}

// PushAuthSettingsFrom 缺省即开启。
//
// ⛔ 「键不存在」和「键=false」必须分开：前者是升级前的配置，要按安全默认开启；
// 后者是管理员显式关闭。用零值兜底会把两者混成一个 false，等于默认不设防。
func PushAuthSettingsFrom(c valueSource) PushAuthSettings {
	if c == nil || c.Get(PushAuthEnabledConfigKey) == nil {
		return PushAuthSettings{Enabled: DefaultPushAuthEnabled}
	}
	return PushAuthSettings{Enabled: c.GetBool(PushAuthEnabledConfigKey)}
}

func CurrentPushAuthSettings() PushAuthSettings {
	return PushAuthSettingsFrom(app.ConfigYml)
}

// PushAuthEnabled 是 hook 侧的轻量读取：每次 on_publish 都会调用，这里不做任何 I/O。
func PushAuthEnabled() bool {
	return PushAuthSettingsFrom(app.ConfigYml).Enabled
}

func ValidatePlayAuthSettings(settings PlayAuthSettings, fixed FixedAddressPlaybackSettings) error {
	if settings.TTLSeconds < MinPlayAuthTTLSeconds || settings.TTLSeconds > MaxPlayAuthTTLSeconds {
		return invalid(PlayAuthTTLSecondsConfigKey, settings.TTLSeconds,
			fmt.Sprintf("must be between %d and %d", MinPlayAuthTTLSeconds, MaxPlayAuthTTLSeconds))
	}
	if settings.BindClientIP && !settings.Enabled {
		return invalid(PlayAuthBindClientIPConfigKey, true, "requires play authorization enabled")
	}
	return nil
}

func SavePlayAuthSettings(c mutableValueSource, settings PlayAuthSettings) error {
	if c == nil {
		return fmt.Errorf("配置服务尚未初始化")
	}
	if err := ValidatePlayAuthSettings(settings, FixedAddressPlaybackSettingsFrom(c)); err != nil {
		return err
	}
	previous := PlayAuthSettingsFrom(c)
	c.Set(PlayAuthEnabledConfigKey, settings.Enabled)
	c.Set(PlayAuthBindClientIPConfigKey, settings.BindClientIP)
	c.Set(PlayAuthTTLSecondsConfigKey, settings.TTLSeconds)
	if err := c.SaveConfig(); err != nil {
		c.Set(PlayAuthEnabledConfigKey, previous.Enabled)
		c.Set(PlayAuthBindClientIPConfigKey, previous.BindClientIP)
		c.Set(PlayAuthTTLSecondsConfigKey, previous.TTLSeconds)
		return err
	}
	return nil
}

func PlayAuthKeyMaterialFrom(c valueSource) (active, previous string) {
	if c == nil {
		return "", ""
	}
	return strings.TrimSpace(c.GetString(PlayAuthActiveKeyConfigKey)), strings.TrimSpace(c.GetString(PlayAuthPreviousKeyConfigKey))
}

// EnsurePlayAuthActiveKey creates the server-owned playback authorization key
// on first initialization. The key is never exposed through the public config
// DTO and existing key material is preserved for rotation compatibility.
func EnsurePlayAuthActiveKey(c mutableValueSource) error {
	if c == nil {
		return fmt.Errorf("配置服务尚未初始化")
	}
	fixedAddressPlaybackMu.Lock()
	defer fixedAddressPlaybackMu.Unlock()
	return ensurePlayAuthActiveKey(c, rand.Reader)
}

func ensurePlayAuthActiveKey(c mutableValueSource, reader io.Reader) error {
	if strings.TrimSpace(c.GetString(PlayAuthActiveKeyConfigKey)) != "" {
		return nil
	}
	if reader == nil {
		return fmt.Errorf("生成播放鉴权密钥失败: 随机源为空")
	}

	keyBytes := make([]byte, playAuthGeneratedKeyBytes)
	if _, err := io.ReadFull(reader, keyBytes); err != nil {
		return fmt.Errorf("生成播放鉴权密钥失败: %w", err)
	}
	generated := base64.RawURLEncoding.EncodeToString(keyBytes)
	previous := c.Get(PlayAuthActiveKeyConfigKey)
	c.Set(PlayAuthActiveKeyConfigKey, generated)
	if err := c.SaveConfig(); err != nil {
		c.Set(PlayAuthActiveKeyConfigKey, previous)
		return fmt.Errorf("保存播放鉴权密钥失败: %w", err)
	}
	return nil
}

// FixedAddressPlaybackSettingsFrom reads the current values on every call.
// Missing configuration defaults to fixed-address playback enabled
// (2026-10-20 交付包口径: 固定点播地址默认开启).
func FixedAddressPlaybackSettingsFrom(c valueSource) FixedAddressPlaybackSettings {
	if c == nil {
		return FixedAddressPlaybackSettings{FixedAddressEnabled: true}
	}
	settings := FixedAddressPlaybackSettings{FixedAddressEnabled: true}
	if c.Get(FixedAddressEnabledConfigKey) != nil {
		settings.FixedAddressEnabled = c.GetBool(FixedAddressEnabledConfigKey)
	}
	if c.Get(AutoOnDemandEnabledConfigKey) != nil {
		settings.AutoOnDemandEnabled = c.GetBool(AutoOnDemandEnabledConfigKey)
	}
	return settings
}

func ValidateFixedAddressPlaybackSettings(settings FixedAddressPlaybackSettings) error {
	if settings.AutoOnDemandEnabled && !settings.FixedAddressEnabled {
		return invalid(AutoOnDemandEnabledConfigKey, true, "requires fixed_address_enabled=true")
	}
	return nil
}

// CurrentFixedAddressPlaybackSettings shares the same lock as the aggregate
// save path, so runtime consumers can only observe a complete old or new pair.
func CurrentFixedAddressPlaybackSettings() FixedAddressPlaybackSettings {
	fixedAddressPlaybackMu.RLock()
	defer fixedAddressPlaybackMu.RUnlock()
	return FixedAddressPlaybackSettingsFrom(app.ConfigYml)
}

// UseDynamicPlaybackUntilConfigRepair keeps existing single-port installations
// playable when startup reconciliation cannot persist the corrected flags.
// The caller must report the persistence failure; this does not claim a disk save.
func UseDynamicPlaybackUntilConfigRepair() {
	fixedAddressPlaybackMu.Lock()
	defer fixedAddressPlaybackMu.Unlock()
	if app.ConfigYml != nil {
		app.ConfigYml.Set(FixedAddressEnabledConfigKey, false)
		app.ConfigYml.Set(AutoOnDemandEnabledConfigKey, false)
	}
}

type mutableValueSource interface {
	valueSource
	Set(string, interface{})
	SaveConfig() error
}

func SaveFixedAddressPlaybackSettings(c mutableValueSource, settings FixedAddressPlaybackSettings) error {
	if err := ValidateFixedAddressPlaybackSettings(settings); err != nil {
		return err
	}
	if c == nil {
		return fmt.Errorf("配置服务尚未初始化")
	}

	fixedAddressPlaybackMu.Lock()
	defer fixedAddressPlaybackMu.Unlock()
	previous := FixedAddressPlaybackSettingsFrom(c)
	c.Set(FixedAddressEnabledConfigKey, settings.FixedAddressEnabled)
	c.Set(AutoOnDemandEnabledConfigKey, settings.AutoOnDemandEnabled)
	if err := c.SaveConfig(); err != nil {
		c.Set(FixedAddressEnabledConfigKey, previous.FixedAddressEnabled)
		c.Set(AutoOnDemandEnabledConfigKey, previous.AutoOnDemandEnabled)
		return err
	}
	return nil
}

// SIPTraceEnabledFrom returns whether raw SIP trace collection is enabled.
// Missing configuration intentionally defaults to false because trace storage
// may contain sensitive signaling payloads and can incur business-database writes.
func SIPTraceEnabledFrom(c valueSource) bool {
	return c != nil && c.Get(SIPTraceEnabledConfigKey) != nil && c.GetBool(SIPTraceEnabledConfigKey)
}

// SIPTraceEnabled reads the live configuration used by the service-config API.
func SIPTraceEnabled() bool {
	return SIPTraceEnabledFrom(app.ConfigYml)
}

func SIPTraceRetentionDaysFrom(c valueSource) int {
	if c == nil || c.Get(SIPTraceRetentionDaysConfigKey) == nil {
		return DefaultSIPTraceRetentionDays
	}
	days := c.GetInt(SIPTraceRetentionDaysConfigKey)
	if days < MinSIPTraceRetentionDays || days > MaxSIPTraceRetentionDays {
		return DefaultSIPTraceRetentionDays
	}
	return days
}

// SIPUDPRecvBufferKBFrom 解析 SIP UDP 接收缓冲配置(KB)。
//
// 越界一律回落默认值而不是截断：这个值直接决定内核丢不丢注册包，
// 配错时"用一个看起来合理的值"比"静默按上限跑"更容易排查。
func SIPUDPRecvBufferKBFrom(c valueSource) int {
	if c == nil || c.Get(SIPUDPRecvBufferKBConfigKey) == nil {
		return DefaultSIPUDPRecvBufferKB
	}
	kb := c.GetInt(SIPUDPRecvBufferKBConfigKey)
	if kb <= 0 || kb > MaxSIPUDPRecvBufferKB {
		return DefaultSIPUDPRecvBufferKB
	}
	return kb
}

func SIPTraceRetentionDays() int {
	days := SIPTraceRetentionDaysFrom(app.ConfigYml)
	if app.ConfigYml != nil && app.ConfigYml.Get(SIPTraceRetentionDaysConfigKey) != nil {
		configured := app.ConfigYml.GetInt(SIPTraceRetentionDaysConfigKey)
		if configured < MinSIPTraceRetentionDays || configured > MaxSIPTraceRetentionDays {
			app.Log(context.Background()).Named("gb28181.config").Warn(
				"SIP trace retention days is invalid; using default",
				zap.String("event", "gb28181.config.trace_retention_invalid"),
				zap.Int("configured", configured), zap.Int("default", days),
			)
		}
	}
	return days
}

// SDPExtensionEnabledFrom returns the current SDP compatibility setting.
// Missing configuration intentionally defaults to false.
func SDPExtensionEnabledFrom(c valueSource) bool {
	return c != nil && c.Get(SDPExtensionConfigKey) != nil && c.GetBool(SDPExtensionConfigKey)
}

// SDPExtensionEnabled reads the live configuration so newly created INVITEs
// pick up a saved setting without rebuilding the GB28181 runtime.
func SDPExtensionEnabled() bool {
	return SDPExtensionEnabledFrom(app.ConfigYml)
}

// SyncChannelsOnOnlineFrom returns whether device registration/recovery should
// trigger a Catalog query. Missing configuration intentionally defaults to true
// to preserve the historical behavior.
func SyncChannelsOnOnlineFrom(c valueSource) bool {
	return c == nil || c.Get(SyncChannelsOnOnlineConfigKey) == nil || c.GetBool(SyncChannelsOnOnlineConfigKey)
}

// SyncChannelsOnOnline reads the live configuration so the next online event
// observes a saved setting without rebuilding the GB28181 runtime.
func SyncChannelsOnOnline() bool {
	return SyncChannelsOnOnlineFrom(app.ConfigYml)
}

// OnlineOnHeartbeatFrom returns whether a Keepalive should restore an offline
// device to online. Missing configuration defaults to true to preserve the
// historical behavior.
func OnlineOnHeartbeatFrom(c valueSource) bool {
	return c == nil || c.Get(OnlineOnHeartbeatConfigKey) == nil || c.GetBool(OnlineOnHeartbeatConfigKey)
}

// OnlineOnHeartbeat reads the live setting for the next device Keepalive.
func OnlineOnHeartbeat() bool {
	return OnlineOnHeartbeatFrom(app.ConfigYml)
}

// SaveAlarmMessagesFrom returns whether received alarm notifications should be
// persisted. Missing configuration defaults to false (2026-10-20 交付包口径:
// 报警消息默认不落库，仅接收和解析).
func SaveAlarmMessagesFrom(c valueSource) bool {
	return c != nil && c.Get(SaveAlarmMessagesConfigKey) != nil && c.GetBool(SaveAlarmMessagesConfigKey)
}

// SaveAlarmMessages reads the live setting for the next alarm notification.
func SaveAlarmMessages() bool {
	return SaveAlarmMessagesFrom(app.ConfigYml)
}

// VideoShareDefaultEnabled reads the global default used only when a device
// completes its first successful registration.
func VideoShareDefaultEnabled() bool {
	return app.ConfigYml != nil && app.ConfigYml.GetBool(VideoShareDefaultEnabledConfigKey)
}

const DefaultVideoShareTTLSeconds = 300

func ValidVideoShareTTLSeconds(seconds int) bool {
	return seconds > 0 && seconds%60 == 0 && int64(seconds) <= int64(^uint64(0)>>1)/int64(time.Second)
}

// CurrentVideoShareTTLSeconds also supplies the default for upgraded config files.
func CurrentVideoShareTTLSeconds() int {
	if app.ConfigYml != nil {
		if seconds := app.ConfigYml.GetInt(VideoShareTTLSecondsConfigKey); ValidVideoShareTTLSeconds(seconds) {
			return seconds
		}
	}
	return DefaultVideoShareTTLSeconds
}

// AlarmPopupEnabledFrom 返回是否把收到的报警实时推给前端浮层。
//
// 默认**开启**（缺省或未配置该键一律视为开启）：这是一条纯提示、不改任何数据，
// 现场值班最需要的就是"报警进来马上看得见"；不想要的人到国标服务配置页关掉即可。
// 与 SaveAlarmMessagesFrom 的默认值相反（那个默认关），两者别混。
func AlarmPopupEnabledFrom(c valueSource) bool {
	return c == nil || c.Get(AlarmPopupEnabledConfigKey) == nil || c.GetBool(AlarmPopupEnabledConfigKey)
}

// AlarmPopupEnabled 每次收到报警现读配置，保存后立即生效、无需重启。
func AlarmPopupEnabled() bool {
	return AlarmPopupEnabledFrom(app.ConfigYml)
}

// SIPCommandTimeoutSecFrom returns the default timeout for outbound SIP
// transactions. Missing or invalid configuration falls back to ten seconds.
func SIPCommandTimeoutSecFrom(c valueSource) int {
	if c == nil || c.Get(SIPCommandTimeoutSecConfigKey) == nil {
		return DefaultSIPCommandTimeoutSec
	}
	value := c.GetInt(SIPCommandTimeoutSecConfigKey)
	if value < 1 || value > MaxSIPCommandTimeoutSec {
		return DefaultSIPCommandTimeoutSec
	}
	return value
}

func SIPCommandTimeoutSec() int {
	return SIPCommandTimeoutSecFrom(app.ConfigYml)
}

func SIPCommandTimeout() time.Duration {
	return time.Duration(SIPCommandTimeoutSec()) * time.Second
}

// DeviceTimeSyncEnabledFrom 返回是否在 SIP 成功应答里附带 Date 头，供设备校时。
//
// 国标校时没有独立命令：设备靠注册/心跳应答里的 Date 头与本地时钟比对，超过自身
// 阈值就**改自己的系统时间**。平台一开这个头，等于把"改设备时间"的开关交给现场，
// 而设备时间被改动会影响录像时间轴、报警时间等，因此：
//   - 默认关闭（缺省或不认识该键一律视为关闭），关闭时行为与历史版本完全一致；
//   - 只有显式写入 true 才下发，属加法变更，回退只需关开关、无需重启。
func DeviceTimeSyncEnabledFrom(c valueSource) bool {
	return c != nil && c.Get(DeviceTimeSyncEnabledConfigKey) != nil && c.GetBool(DeviceTimeSyncEnabledConfigKey)
}

// DeviceTimeSyncEnabled 每次应答现读配置，保存后立即生效。
func DeviceTimeSyncEnabled() bool {
	return DeviceTimeSyncEnabledFrom(app.ConfigYml)
}

// PreallocationModeFrom returns whether REGISTER may only update devices that
// were created in advance. Missing configuration defaults to false.
func PreallocationModeFrom(c valueSource) bool {
	return c != nil && c.Get(PreallocationModeConfigKey) != nil && c.GetBool(PreallocationModeConfigKey)
}

func PreallocationMode() bool {
	return PreallocationModeFrom(app.ConfigYml)
}

// IgnoreChannelOfflineStatusNotifyFrom returns whether negative channel
// status events from Catalog NOTIFY should be ignored. Missing configuration
// defaults to false so standards-compliant status notifications remain active.
func IgnoreChannelOfflineStatusNotifyFrom(c valueSource) bool {
	return c != nil && c.Get(IgnoreChannelOfflineStatusNotifyConfigKey) != nil && c.GetBool(IgnoreChannelOfflineStatusNotifyConfigKey)
}

// IgnoreChannelOfflineStatusNotify reads the live compatibility setting.
func IgnoreChannelOfflineStatusNotify() bool {
	return IgnoreChannelOfflineStatusNotifyFrom(app.ConfigYml)
}

func IsSupportedChannelStreamTransport(transport string) bool {
	switch transport {
	case "UDP", "TCP-Active", "TCP-Passive":
		return true
	default:
		return false
	}
}

// DefaultChannelStreamTransportFrom returns the transport assigned when a
// Catalog response creates a channel. Existing channels keep their saved value.
func DefaultChannelStreamTransportFrom(c valueSource) string {
	if c == nil || c.Get(DefaultChannelStreamTransportConfigKey) == nil {
		return DefaultChannelStreamTransport
	}
	transport := c.GetString(DefaultChannelStreamTransportConfigKey)
	if !IsSupportedChannelStreamTransport(transport) {
		return DefaultChannelStreamTransport
	}
	return transport
}

func CurrentDefaultChannelStreamTransport() string {
	return DefaultChannelStreamTransportFrom(app.ConfigYml)
}

func IsSupportedPlaybackProtocol(protocol string) bool {
	switch protocol {
	case "ws-flv", "http-flv", "hls", "webrtc":
		return true
	default:
		return false
	}
}

// DefaultPlaybackProtocolFrom returns the preferred protocol for newly
// created playback sessions. Existing sessions keep their selected protocol.
func DefaultPlaybackProtocolFrom(c valueSource) string {
	if c == nil || c.Get(DefaultPlaybackProtocolConfigKey) == nil {
		return DefaultPlaybackProtocol
	}
	protocol := c.GetString(DefaultPlaybackProtocolConfigKey)
	if !IsSupportedPlaybackProtocol(protocol) {
		return DefaultPlaybackProtocol
	}
	return protocol
}

func CurrentDefaultPlaybackProtocol() string {
	return DefaultPlaybackProtocolFrom(app.ConfigYml)
}

// Config GB28181 国标平台配置
type Config struct {
	Enabled     bool
	SIP         SIPConfig
	Trace       TraceConfig
	Device      DeviceConfig
	ZLM         ZLMConfig
	Media       MediaConfig
	Play        PlayConfig
	Recording   RecordingConfig
	RecordQuery RecordQueryConfig
	Playback    PlaybackConfig
}

// RecordQueryConfig controls device-local RecordInfo queries.
type RecordQueryConfig struct {
	Timezone   string
	Location   *time.Location
	TimeoutSec int
	// MaxRangeHours 是「常规时间跨度」而非硬上限：超出只在日志里告警一次，
	// 仍然照常查询。真正的保护是 TimeoutSec 与 MaxRecordsPerQuery ——
	// 跨度只是条目数的粗略代理（凌晨查一周可能只有几条，白天查 2 小时可能上千条），
	// 拿它当拒绝条件会让上级/用户的合法请求（今天 0 点到现在、最近三天）
	// 变成「录像查询失败」，误判成设备不支持。
	MaxRangeHours      int
	MaxActiveQueries   int
	MaxRecordsPerQuery int
	ResultTTLSec       int
}

func (c RecordQueryConfig) Timeout() time.Duration { return time.Duration(c.TimeoutSec) * time.Second }
func (c RecordQueryConfig) ResultTTL() time.Duration {
	return time.Duration(c.ResultTTLSec) * time.Second
}

// PlaybackConfig controls device-local playback session lifetimes.
type PlaybackConfig struct {
	// MediaWaitSec 是「等设备把回放媒体送上来」的固定预算，**与回放窗口
	// 长短无关**（国标回放是从起点按 1x 顺序推，起流只取决于起点定位和
	// 设备本身快慢，终点有多远不影响首包到达）。
	// 等不到就判收流超时并拆会话，所以在同步请求里必须小于前端请求超时。
	MediaWaitSec   int
	IdleTimeoutSec int
	MaxSessionSec  int
}

func (c PlaybackConfig) MediaWait() time.Duration {
	return time.Duration(c.MediaWaitSec) * time.Second
}

func (c PlaybackConfig) IdleTimeout() time.Duration {
	return time.Duration(c.IdleTimeoutSec) * time.Second
}
func (c PlaybackConfig) MaxSession() time.Duration {
	return time.Duration(c.MaxSessionSec) * time.Second
}

// ValidationError identifies the exact configuration field that prevents
// record query/playback runtime assembly.
type ValidationError struct {
	Field  string
	Value  interface{}
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid GB28181 configuration %s=%v: %s", e.Field, e.Value, e.Reason)
}

// TraceConfig controls the optional SIP trace module.
type TraceConfig struct {
	Enabled          bool
	QueueCapacity    int
	BatchSize        int
	FlushIntervalMS  int
	EncryptionKeyEnv string
	RetentionDays    int
}

// ZLMConfig ZLMediaKit 媒体服务器配置(数据面)
type ZLMConfig struct {
	Host         string // ZLM API 地址
	SDPIP        string // 设备收流地址,写入 SDP 的 c= 地址(唯一来源,原 receive_host 已并入)
	PlaybackHost string // 播放访问地址,返回给浏览器/客户端
	HTTPPort     int    // ZLM HTTP API 端口
	Secret       string // API secret
	RTPPort      int    // RTP 单端口收流
	// MediaServerID 节点身份标识,写入 ZLM 的 general.mediaServerId。
	//
	// ⛔⛔ 绿色包必须**固定值**,不能留空让 seed 随机生成
	// (uuid.NewString()),原因有三:
	//   1) 它同时写进 meta_node.media_server_uuid 与 ZLM 的
	//      general.mediaServerId,是 hook 归属校验的依据
	//      (hook.go 用 MediaServerUUID != body.MediaServerID 认节点);
	//   2) ZLM 的 setServerConfig 会把值**持久化回 config.ini**
	//      (见 zlm/apply.go),所以它一旦随机就固化进磁盘了,
	//      之后再改配置也不会重新对齐;
	//   3) 客户重装/升级包时,固定值保证 ZLM 与平台的节点身份仍然匹配,
	//      不需要手工清 meta_node。
	//
	// ⚠️ 留空时行为不变(随机生成),这是给非绿色包部署留的。
	MediaServerID string
}

// EffectiveSDPIP 返回写进 SDP c= 行的地址。
//
// 2026-10-20 起 receive_host 已并入 sdp_ip:两者原本都写同一个 c= 行、只是名字不同。
//
// ⛔⛔ 刻意不兜底到 c.Host:单机部署下 Host 是 127.0.0.1,写进 SDP 会让设备
// 把 RTP 推向平台自己(信令成功但没有画面)。留空让调用方显式失败。
func (c ZLMConfig) EffectiveSDPIP() string {
	if host := strings.TrimSpace(c.SDPIP); host != "" {
		return host
	}
	return strings.TrimSpace(c.PlaybackHost)
}

func (c ZLMConfig) EffectivePlaybackHost() string {
	if host := strings.TrimSpace(c.PlaybackHost); host != "" {
		return host
	}
	return c.Host
}

// MediaConfig 媒体/Hook 配置
type MediaConfig struct {
	HookBaseURL             string // 完整 Hook 回调根；非空时优先于旧 host/port
	HookRequireTLS          bool   // 公网部署要求 HTTPS
	HookHost                string // ZLM Hook 回调可达的本机地址
	HookPort                int    // 后端 HTTP 端口(Hook 端点)
	StreamNoneReaderTimeout int    // 无人观看断流秒数
	RTPServerTimeout        int    // RTP 收流超时(秒)
}

func (c MediaConfig) EffectiveHookBaseURL() (*url.URL, error) {
	raw := strings.TrimSpace(c.HookBaseURL)
	if raw == "" {
		host := strings.Trim(strings.TrimSpace(c.HookHost), "[]")
		if host == "" || c.HookPort <= 0 || c.HookPort > 65535 {
			return nil, errors.New("ZLM Hook 回调地址未完整配置")
		}
		raw = "http://" + net.JoinHostPort(host, strconv.Itoa(c.HookPort)) + "/index/hook"
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || !parsed.IsAbs() || parsed.Host == "" || parsed.Opaque != "" {
		return nil, errors.New("ZLM Hook 回调基址无效")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("ZLM Hook 回调基址仅支持 HTTP 或 HTTPS")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("ZLM Hook 回调基址不得包含用户信息、查询参数或片段")
	}
	if c.HookRequireTLS && parsed.Scheme != "https" {
		return nil, errors.New("ZLM Hook 回调已要求 TLS")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")
	return parsed, nil
}

// PlayConfig 点播运行时配置
type PlayConfig struct {
	// ReconcileIntervalSec 兜底对账 goroutine 扫描周期(秒).
	// 0 = 禁用 reconciler(适合开发/调试场景).
	// ⚠️ loadFrom 用 GetInt 直取，没有兜底值：YAML 不配就是 0(禁用)，
	// 想要 5 分钟对账必须在配置里显式写 300(deploy 模板已写)。
	ReconcileIntervalSec int
}

type RecordingConfig struct {
	// ReconcileIntervalSec 云端录像状态对账周期。0 仅禁用周期任务，手动开关仍可用。
	ReconcileIntervalSec        int
	PlanEnabled                 bool
	CatalogReconcileIntervalSec int
	CatalogPeriodicLookbackDays int
	CatalogManualLookbackDays   int
	CapabilityKeyEnv            string
}

// SIPConfig SIP 服务配置
type SIPConfig struct {
	ListenIP         string
	AdvertiseIP      string
	DynamicAdvertise bool
	Port             int
	Transport        []string // 信令传输: udp / tcp
	Domain           string   // SIP 域(前 10 位行政区划)
	ServerID         string   // 平台国标编码(20 位)
	Password         string   // 统一接入密码
	XGBVersion       string   // 平台 REGISTER 响应声明的 X-GB-Ver,为空时默认 3.0
	// UDPRecvBufferKB 是 SIP UDP socket 的内核接收缓冲区大小(KB)。
	// 不配=默认 4096(4MB)。见 sip/server.go 的 serveUDP 注释:
	// 默认 208KB 只能装约 300 个注册报文，千级以上设备同时注册会被内核丢包。
	UDPRecvBufferKB int
}

// DeviceConfig 设备相关配置
type DeviceConfig struct {
	KeepaliveInterval     int // 心跳周期(秒)
	KeepaliveTimeoutCount int // 连续丢失阈值
	KeepaliveGraceSeconds int // 离线判定宽限缓冲(秒),避开边界误判
	OfflineScanInterval   int // 离线扫描周期(秒)
}

// Load 从全局 ConfigYml 读取 gb28181 配置
type valueSource interface {
	Get(string) interface{}
	GetBool(string) bool
	GetString(string) string
	GetInt(string) int
	GetStringSlice(string) []string
}

func stringValue(c valueSource, key, fallback string) string {
	if c.Get(key) == nil {
		return fallback
	}
	return c.GetString(key)
}

func intValue(c valueSource, key string, fallback int) int {
	if c.Get(key) == nil {
		return fallback
	}
	return c.GetInt(key)
}

// LoadFrom reads GB28181 settings from a Viper-compatible value source.
func LoadFrom(c valueSource) Config {
	cfg, _ := loadFrom(c)
	return cfg
}

// LoadValidatedFrom loads and validates record query/playback settings. Callers
// assembling those runtimes must use this entry point and stop on error.
func LoadValidatedFrom(c valueSource) (Config, error) {
	return loadFrom(c)
}

func loadFrom(c valueSource) (Config, error) {
	listenIP := c.GetString("gb28181.sip.ip")
	advertiseIP := c.GetString("gb28181.sip.advertiseip")
	if advertiseIP == "" && listenIP != "0.0.0.0" {
		advertiseIP = listenIP
	}
	cfg := Config{
		Enabled: c.GetBool("gb28181.enabled"),
		SIP: SIPConfig{
			ListenIP:        listenIP,
			AdvertiseIP:     advertiseIP,
			Port:            c.GetInt("gb28181.sip.port"),
			Transport:       c.GetStringSlice("gb28181.sip.transport"),
			Domain:          c.GetString("gb28181.sip.domain"),
			ServerID:        c.GetString("gb28181.sip.serverid"),
			Password:        c.GetString("gb28181.sip.password"),
			XGBVersion:      c.GetString("gb28181.sip.x_gb_ver"),
			UDPRecvBufferKB: SIPUDPRecvBufferKBFrom(c),
		},
		Trace: TraceConfig{
			Enabled:          c.GetBool("gb28181.trace.enabled"),
			QueueCapacity:    c.GetInt("gb28181.trace.queue_capacity"),
			BatchSize:        c.GetInt("gb28181.trace.batch_size"),
			FlushIntervalMS:  c.GetInt("gb28181.trace.flush_interval_ms"),
			EncryptionKeyEnv: c.GetString("gb28181.trace.encryption_key_env"),
			RetentionDays:    SIPTraceRetentionDaysFrom(c),
		},
		Device: DeviceConfig{
			KeepaliveInterval:     c.GetInt("gb28181.device.keepalive_interval"),
			KeepaliveTimeoutCount: c.GetInt("gb28181.device.keepalive_timeout_count"),
			KeepaliveGraceSeconds: c.GetInt("gb28181.device.keepalive_grace_seconds"),
			OfflineScanInterval:   c.GetInt("gb28181.device.offline_scan_interval"),
		},
		ZLM: ZLMConfig{
			Host:          c.GetString("gb28181.zlm.host"),
			SDPIP:         c.GetString("gb28181.zlm.sdpip"),
			PlaybackHost:  c.GetString("gb28181.zlm.playbackhost"),
			HTTPPort:      c.GetInt("gb28181.zlm.httpport"),
			Secret:        c.GetString("gb28181.zlm.secret"),
			RTPPort:       c.GetInt("gb28181.zlm.rtpport"),
			MediaServerID: c.GetString("gb28181.zlm.mediaserverid"),
		},
		Media: MediaConfig{
			HookBaseURL:             c.GetString("gb28181.media.hookbaseurl"),
			HookRequireTLS:          c.GetBool("gb28181.media.hookrequiretls"),
			HookHost:                c.GetString("gb28181.media.hookhost"),
			HookPort:                c.GetInt("gb28181.media.hookport"),
			StreamNoneReaderTimeout: c.GetInt("gb28181.media.streamnonereadertimeout"),
			RTPServerTimeout:        c.GetInt("gb28181.media.rtpservertimeout"),
		},
		Play: PlayConfig{
			ReconcileIntervalSec: c.GetInt("gb28181.play.reconcile_interval_sec"),
		},
		Recording: RecordingConfig{
			ReconcileIntervalSec:        c.GetInt("gb28181.recording.reconcile_interval_sec"),
			PlanEnabled:                 c.Get("gb28181.recording.plan_enabled") == nil || c.GetBool("gb28181.recording.plan_enabled"),
			CatalogReconcileIntervalSec: intValue(c, "gb28181.recording.catalog_reconcile_interval_sec", 6*60*60),
			CatalogPeriodicLookbackDays: intValue(c, "gb28181.recording.catalog_periodic_lookback_days", 2),
			CatalogManualLookbackDays:   intValue(c, "gb28181.recording.catalog_manual_lookback_days", 7),
			CapabilityKeyEnv:            stringValue(c, "gb28181.recording.capability_key_env", "UVP_CLOUD_RECORDING_CAPABILITY_KEY"),
		},
		RecordQuery: RecordQueryConfig{
			Timezone:           stringValue(c, "gb28181.record_query.timezone", DefaultRecordQueryTimezone),
			TimeoutSec:         intValue(c, "gb28181.record_query.timeout_sec", DefaultRecordQueryTimeoutSec),
			MaxRangeHours:      intValue(c, "gb28181.record_query.max_range_hours", DefaultRecordQueryMaxRangeHours),
			MaxActiveQueries:   intValue(c, "gb28181.record_query.max_active_queries", DefaultRecordQueryMaxActiveQueries),
			MaxRecordsPerQuery: intValue(c, "gb28181.record_query.max_records_per_query", DefaultRecordQueryMaxRecordsPerQuery),
			ResultTTLSec:       intValue(c, "gb28181.record_query.result_ttl_sec", DefaultRecordQueryResultTTLSec),
		},
		Playback: PlaybackConfig{
			MediaWaitSec:   intValue(c, "gb28181.playback.media_wait_sec", DefaultPlaybackMediaWaitSec),
			IdleTimeoutSec: intValue(c, "gb28181.playback.idle_timeout_sec", DefaultPlaybackIdleTimeoutSec),
			MaxSessionSec:  intValue(c, "gb28181.playback.max_session_sec", DefaultPlaybackMaxSessionSec),
		},
	}
	if err := validateRecordRuntimeConfig(&cfg, c.GetInt("httpserver.handler_timeout")); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func validateRecordRuntimeConfig(cfg *Config, handlerTimeoutSec int) error {
	const timezoneKey = "gb28181.record_query.timezone"
	if cfg.RecordQuery.Timezone == "" || cfg.RecordQuery.Timezone == "Local" {
		return invalid(timezoneKey, cfg.RecordQuery.Timezone, "must be an explicit IANA time zone")
	}
	location, err := time.LoadLocation(cfg.RecordQuery.Timezone)
	if err != nil {
		// 这条几乎只会出现在「本机没有 Go 时区数据库」的场景：Windows 目标机上
		// LoadLocation 只认 ZONEINFO / 二进制内置的 tzdata / 编译机 GOROOT 里的
		// zoneinfo.zip。把原因写进报错，否则下游只能看到 invalid argument。
		return invalid(timezoneKey, cfg.RecordQuery.Timezone,
			"unknown IANA time zone (本机缺少 Go 时区数据库: 二进制需内置 time/tzdata，或设置 ZONEINFO 指向 zoneinfo.zip)")
	}
	cfg.RecordQuery.Location = location

	if err := bounded("gb28181.record_query.timeout_sec", cfg.RecordQuery.TimeoutSec, MaxRecordQueryTimeoutSec); err != nil {
		return err
	}
	if handlerTimeoutSec > 0 && cfg.RecordQuery.TimeoutSec >= handlerTimeoutSec {
		return invalid("gb28181.record_query.timeout_sec", cfg.RecordQuery.TimeoutSec, "must be below httpserver.handler_timeout")
	}
	checks := []struct {
		key   string
		value int
		max   int
	}{
		{"gb28181.record_query.max_range_hours", cfg.RecordQuery.MaxRangeHours, MaxRecordQueryRangeHours},
		{"gb28181.record_query.max_active_queries", cfg.RecordQuery.MaxActiveQueries, MaxRecordQueryActive},
		{"gb28181.record_query.max_records_per_query", cfg.RecordQuery.MaxRecordsPerQuery, MaxRecordsPerQuery},
		{"gb28181.record_query.result_ttl_sec", cfg.RecordQuery.ResultTTLSec, MaxResultTTLSec},
		{"gb28181.playback.media_wait_sec", cfg.Playback.MediaWaitSec, MaxMediaWaitSec},
		{"gb28181.playback.idle_timeout_sec", cfg.Playback.IdleTimeoutSec, MaxPlaybackIdleSec},
		{"gb28181.playback.max_session_sec", cfg.Playback.MaxSessionSec, MaxPlaybackSessionSec},
	}
	for _, check := range checks {
		if err := bounded(check.key, check.value, check.max); err != nil {
			return err
		}
	}
	if cfg.Playback.IdleTimeoutSec > cfg.Playback.MaxSessionSec {
		return invalid("gb28181.playback.idle_timeout_sec", cfg.Playback.IdleTimeoutSec, "must not exceed max_session_sec")
	}
	return nil
}

func bounded(field string, value, max int) error {
	if value <= 0 || value > max {
		return invalid(field, value, fmt.Sprintf("must be between 1 and %d", max))
	}
	return nil
}

func invalid(field string, value interface{}, reason string) error {
	return &ValidationError{Field: field, Value: value, Reason: reason}
}

// Load reads GB28181 settings from the global application configuration.
func Load() Config {
	return LoadFrom(app.ConfigYml)
}

// LoadValidated reads global configuration for record query/playback runtime assembly.
func LoadValidated() (Config, error) {
	return LoadValidatedFrom(app.ConfigYml)
}

// ValidateRecordRuntime 对**已加载**的配置补做一次录像查询/回放参数校验，并把解析出的
// 时区写回 RecordQuery.Location。
//
// 存在的理由：Load() 宁可返回半成品也不报错(大量调用方只用 SIP/ZLM 段)，但装配 runtime
// 的调用方如果直接用它的产物，失败的时区(典型：Windows 目标机没有 Go 时区库，见
// time.LoadLocation 的实现)或写成 0 的上限，最终只会表现成
// "invalid_argument: recordquery: invalid argument" —— 看不出该改哪个键。
func (c *Config) ValidateRecordRuntime(handlerTimeoutSec int) error {
	if c == nil {
		return invalid("gb28181", nil, "配置为空")
	}
	return validateRecordRuntimeConfig(c, handlerTimeoutSec)
}
