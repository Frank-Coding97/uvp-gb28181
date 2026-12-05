package ginhelper

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/global/consts"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

const slowRequestThreshold = time.Second

func validClientID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range []byte(s) {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// RequestLogging keeps Gin's writer untouched, including Flush and Hijack.
func RequestLogging(root *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		id := uuid.NewString()
		fields := []zap.Field{zap.String("request_id", id)}
		if external := c.GetHeader("X-Request-ID"); validClientID(external) {
			fields = append(fields, zap.String("client_request_id", external))
		}
		logger := logging.WithIdentity(root, fields...)
		c.Request = c.Request.WithContext(logging.WithContext(c.Request.Context(), logger))
		c.Header("X-Request-ID", id)
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "<unmatched>"
		}
		method := c.Request.Method
		switch method {
		case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "CONNECT", "TRACE":
		default:
			method = "OTHER"
		}
		size := c.Writer.Size()
		if size < 0 {
			size = 0
		}
		status := c.Writer.Status()
		duration := time.Since(started)
		fields = []zap.Field{zap.String("event", "http.access"), zap.String("method", method), zap.String("route", route), zap.Int("http_status", status), zap.Float64("duration_ms", float64(duration)/float64(time.Millisecond)), zap.Int("response_bytes", size)}
		businessFailed := false
		if result, ok := response.BusinessResult(c); ok {
			code := zap.Int("business_code", result.Code)
			if result.StringCode != "" {
				code = zap.String("business_code", result.StringCode)
			}
			fields = append(fields, code, zap.Bool("business_success", result.Success))
			businessFailed = !result.Success
		}
		// 兜底：5xx 但没有走过 Fail/ErrorSystem 的埋点（有人直接 c.JSON(503, ...)
		// 或 c.Status(500)）。至少把这个事实标出来，否则现场只看到一行
		// http_status=500，连「原因压根没记」都判断不了。
		if status >= http.StatusInternalServerError && !response.FailureLogged(c) {
			fields = append(fields, zap.String("reason_code", "failure_not_logged"))
		}
		access := logger.Named("access")
		// SSE 长连接不能用 slow_request 判：它本来就要开到用户离开页面为止。
		// 补上超时豁免之后，一条正常的流能跑几十分钟甚至几小时 —— 按 1 秒阈值
		// 打 WARN 等于把「一切都正常」写成满屏告警，真慢请求反而淹没了。
		//
		// 所以正常收尾按 Info + `sse_closed` 记。注意 access 模块的默认级别是
		// **warn**（logging/config.go:28）⇒ 默认配置下这条根本不输出，日志干净；
		// 现场要追"这条流开了多久"时把 logs.modules.access 调到 info 就有。
		// 失败（>=4xx）仍按 Warn，不能因为"它是 SSE"就把异常一起静音。
		if isEventStreamResponse(c.Writer) {
			fields = append(fields, zap.String("reason_code", "sse_closed"))
			if status >= http.StatusBadRequest {
				access.Warn("HTTP request completed", fields...)
				return
			}
			access.Info("HTTP request completed", fields...)
			return
		}
		switch {
		case status >= http.StatusInternalServerError:
			access.Error("HTTP request completed", fields...)
		case status >= http.StatusBadRequest || businessFailed:
			access.Warn("HTTP request completed", fields...)
		case duration >= slowRequestThreshold:
			fields = append(fields, zap.String("reason_code", "slow_request"))
			access.Warn("HTTP request completed", fields...)
		default:
			return
		}
	}
}

// isEventStreamResponse 判断这次响应是不是 SSE。
//
// ⛔ 只能看响应头，不能看路径：告警那条 SSE 与「列表查询」共用同一条路由
// （`?stream=1` 分流），路径区分不出来。
func isEventStreamResponse(w gin.ResponseWriter) bool {
	return strings.Contains(w.Header().Get("Content-Type"), "text/event-stream")
}

// CustomRecovery captures the original panic stack before returning to access
// logging. It never formats the recovered value or dumps the request.
func CustomRecovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			value := recover()
			if value == nil {
				return
			}
			c.Abort()
			if text, ok := value.(string); ok && text == consts.RequestAborted {
				return
			}
			app.Log(c.Request.Context()).Named("http").Error("HTTP handler panicked", zap.String("event", "http.panic"), zap.String("panic_type", logging.TypeName(value)),
				zap.String("route", c.FullPath()), zap.String("method", c.Request.Method),
				zap.String("source_ip", c.ClientIP()), zap.StackSkip("stack", 1))
			if isBrokenConnection(value) || c.Writer.Written() {
				return
			}
			// panic 这条已经带堆栈了，比「请求失败」信息量大得多；标记一下，
			// 免得 response.ErrorSystem 再补一条同一请求的 operation_failed。
			response.MarkFailureLogged(c)
			response.ErrorSystem(c, "", nil)
		}()
		c.Next()
	}
}
func isBrokenConnection(value interface{}) bool {
	// Inspect known wrappers only; never invoke a user supplied Error/Unwrap.
	if op, ok := value.(*net.OpError); ok && op != nil {
		value = op.Err
	}
	if op, ok := value.(*os.SyscallError); ok && op != nil {
		value = op.Err
	}
	if errno, ok := value.(syscall.Errno); ok {
		return errno == syscall.EPIPE || errno == syscall.ECONNRESET
	}
	return false
}
