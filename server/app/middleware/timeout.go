package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"
	"uvplatform.com/uvp-gb28181/app/global/app"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// TimeoutMiddleware 超时中间件
// 为每个请求设置全局超时时间，防止长时间运行的请求阻塞服务器
func TimeoutMiddleware(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		// SSE streams own their lifetime and emit application-level heartbeats.
		// The upgrade import endpoint owns a bounded multipart upload. Its
		// handler returns as soon as the file is durably handed to the updater;
		// applying the ordinary request deadline would cancel slower, valid
		// uploads before the asynchronous verifier can take over.
		if isUploadRequestPath(c.Request.URL.Path) {
			setRequestIODeadline(c.Writer, time.Now().Add(upgradeUploadTimeout))
			c.Next()
			return
		}
		if isRealtimeRequestPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		// 创建带超时的上下文
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()

		// 替换请求的上下文
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

const upgradeUploadTimeout = 30 * time.Minute

func isUploadRequestPath(path string) bool {
	return path == "/api/system/upgrade/import" || path == "/api/system/upgrade/import/"
}

// realtimeStreamPaths 是**全部** SSE 端点的白名单（唯一真源）。
//
// ⛔⛔ 每新增一条 SSE 路由都必须登记进来，否则连接每 handler_timeout(30s) 被服务端
// 主动关一次：SSE 的处理循环都是 `for { select { case <-ctx.Done(): return ... } }`，
// context 到期就等于正常收尾 —— 不报错、不告警，前端 EventSource 4 秒后自动重连，
// 从浏览器看"一切正常"，实际在丢事件。2026-12-04 现场就是靠日志里**整齐的
// 30000ms + http_status=200** 才认出来的（见 `topics/http-sse-timeout.md`）。
//
// ⛔ 告警那条只能整条放行：`/api/gb28181/alarms` 是 SSE 与「列表查询」共用的**同一条
// 路由**（靠 `?stream=1` 分流，为的是不动 casbin 策略，见 alarm.go 的注释），中间件
// 这里只看 URL.Path、看不到查询参数。代价是普通告警分页查询也失去 30 秒上限 ——
// 可接受：单表 count+分页在毫秒级；而不放行的代价是实时弹窗漏报（alarmpopup
// 纯广播无重放，断连期间的报警永久丢失）。
var realtimeStreamPaths = map[string]struct{}{
	"/api/gb28181/logs/stream":          {},
	"/api/gb28181/alarms":               {},
	"/api/gb28181/sip/dashboard/stream": {},
	"/api/gb28181/sip-traces/stream":    {},
	"/api/gb28181/security/stream":      {},
}

func isRealtimeRequestPath(path string) bool {
	if _, ok := realtimeStreamPaths[path]; ok {
		return true
	}
	// 容忍尾部斜杠（gin 默认重定向，但 RedirectTrailingSlash 关掉时原样到达）。
	if trimmed := strings.TrimSuffix(path, "/"); trimmed != path {
		_, ok := realtimeStreamPaths[trimmed]
		return ok
	}
	return false
}

func setRequestIODeadline(writer http.ResponseWriter, deadline time.Time) {
	controller := http.NewResponseController(writer)
	// ⛔ 不能静默吞错：中间件链上任何一层包装如果没转发 Unwrap，这里就是
	// ErrNotSupported，读超时仍停留在 httpserver.read_timeout(30s)，慢速上传
	// 会被掐断成一句看不出原因的 400。宁可留下一条告警。
	if err := controller.SetReadDeadline(deadline); err != nil && app.ZapLog != nil {
		app.ZapLog.Warn("升级包上传读超时延长失败", zap.String("event", "http.upgrade_upload_read_deadline_failed"), zap.Error(err))
	}
	if err := controller.SetWriteDeadline(deadline); err != nil && app.ZapLog != nil {
		app.ZapLog.Warn("升级包上传写超时延长失败", zap.String("event", "http.upgrade_upload_write_deadline_failed"), zap.Error(err))
	}
}
