package ginhelper

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uvplatform.com/uvp-gb28181/app/utils/logging"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap/zapcore"
)

// infoLoggingRouter 与 loggingRouter 同构，但把 access 模块开到 info。
//
// ⛔ 必须显式调 access 模块：它的默认级别是 warn（logging/config.go:28），
//
//	只设 logs.level 是改不动它的 —— SSE 正常收尾的 Info 会被模块级过滤掉。
func infoLoggingRouter(t *testing.T) (*gin.Engine, *lockedLogBuffer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg, err := logging.ParseConfig(logValues{
		"logs.outputs":      []string{"stdout"},
		"logs.stdoutformat": "json",
		"logs.level":        "info",
		"logs.modules":      map[string]string{"access": "info"},
	}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &lockedLogBuffer{}
	runtime, err := logging.NewRuntime(logging.Options{Config: cfg, Sinks: map[string]zapcore.WriteSyncer{"stdout": b}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := runtime.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	g := gin.New()
	g.Use(RequestLogging(runtime.Root), CustomRecovery())
	return g, b
}

// SSE 连接开满 30 秒（现场日志里那排 duration_ms=30000）不能算「慢请求」。
//
// 补上超时豁免之后，一条正常的流会一直开到用户离开页面 —— 按 1 秒阈值打 WARN
// 等于把"一切正常"写成满屏告警，真慢请求反而被淹没。
func TestAccessLogTreatsFinishedSSEAsInfoNotSlowRequest(t *testing.T) {
	g, b := infoLoggingRouter(t)
	g.GET("/api/gb28181/alarms", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		// 比 slowRequestThreshold 久，确保走的是"长连接"这条路径。
		time.Sleep(slowRequestThreshold + 10*time.Millisecond)
		c.Writer.Flush()
	})

	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/gb28181/alarms?stream=1", nil))

	var row map[string]interface{}
	for _, candidate := range b.rows(t) {
		if candidate["event"] == "http.access" {
			row = candidate
		}
	}
	if row == nil {
		t.Fatal("SSE 收尾没有留下任何访问记录，现场就查不到这条流开了多久")
	}
	if row["level"] != "info" {
		t.Errorf("SSE 正常收尾 level = %v, want info", row["level"])
	}
	if row["reason_code"] != "sse_closed" {
		t.Errorf("reason_code = %v, want sse_closed", row["reason_code"])
	}
}

// SSE 中途报错仍然要能被看见：这时候的 status 是 5xx，不能因为"它是 SSE"就静音。
func TestAccessLogStillReportsFailingSSE(t *testing.T) {
	g, b := infoLoggingRouter(t)
	g.GET("/api/gb28181/security/stream", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusServiceUnavailable)
	})

	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/gb28181/security/stream", nil))

	var row map[string]interface{}
	for _, candidate := range b.rows(t) {
		if candidate["event"] == "http.access" {
			row = candidate
		}
	}
	if row == nil {
		t.Fatal("失败的 SSE 没有留下访问记录")
	}
	if row["level"] != "warn" {
		t.Errorf("失败 SSE level = %v, want warn", row["level"])
	}
	if row["http_status"] != float64(http.StatusServiceUnavailable) {
		t.Errorf("http_status = %v", row["http_status"])
	}
}

// 反向断言：普通接口的慢请求必须继续按 slow_request 报 WARN。
// 这条门是"别图省事把整类慢请求都静音"的守卫。
func TestAccessLogKeepsSlowRequestForOrdinaryHandlers(t *testing.T) {
	g, b := infoLoggingRouter(t)
	g.GET("/api/gb28181/device/list", func(c *gin.Context) {
		time.Sleep(slowRequestThreshold + 10*time.Millisecond)
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/gb28181/device/list", nil))

	var row map[string]interface{}
	for _, candidate := range b.rows(t) {
		if candidate["event"] == "http.access" {
			row = candidate
		}
	}
	if row == nil {
		t.Fatal("普通慢请求没有留下访问记录")
	}
	if row["level"] != "warn" || row["reason_code"] != "slow_request" {
		t.Errorf("普通慢请求 level/reason = %v/%v, want warn/slow_request", row["level"], row["reason_code"])
	}
}
