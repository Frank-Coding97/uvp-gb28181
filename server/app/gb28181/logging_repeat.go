package gb28181

import (
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
)

// playbackRecoveryIncompleteEvent 是「持久回放恢复尚未结清」这条巡检告警的事件名。
//
// ⛔ 必须是**编译期常量**：仓库有门禁（internal/loggingcontract 的 repository_policy）
//    要求 zap 的 event 字段是字符串字面量，写成 `repeatKey.Event` 会被判
//    dynamic_event 直接失败。所以事件名用常量，RepeatKey 也从它拼。
const playbackRecoveryIncompleteEvent = "gb28181.lifecycle.playback_recovery_incomplete"

// appLogRepeats 暴露日志运行时的「重复失败抑制器」。
//
// 用途：把「每秒巡检一次、但状态是持续性的」失败按状态机记录 —— 首次一条、
// 之后每分钟一条（带 suppressed_count / first_seen / last_seen）、恢复一条。
// 直接在这些回调里写 Error 会让一条长期未结清的状态刷满整个日志文件。
//
// 日志运行时未初始化时（单测、极早期启动）返回 nil，调用方应退回普通日志。
func appLogRepeats() *logging.Repeater {
	if runtime := app.LogRuntime; runtime != nil {
		return runtime.Repeats()
	}
	return nil
}
