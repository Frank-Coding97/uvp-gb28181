package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 每一个 SSE 端点都必须免于 handler_timeout。
//
// 现场（2026-12-04）：`/api/gb28181/alarms` 与 `/api/gb28181/sip/dashboard/stream`
// 在访问日志里表现为**整齐的 30000ms + http_status=200 + slow_request**，
// 看着像"接口很慢"，实际是 context 到期把 SSE 连接正常收尾了 —— 不报错、不告警，
// 前端 EventSource 4 秒后自动重连，从浏览器看毫无异常。
// 而 alarmpopup 是纯广播、无重放，断连那几秒的报警**永久丢失**（实时弹窗漏报）。
func TestTimeoutMiddlewareLeavesEverySSEEndpointUnbounded(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for path := range realtimeStreamPaths {
		path := path
		t.Run(path, func(t *testing.T) {
			router := gin.New()
			router.Use(TimeoutMiddleware(time.Second))
			router.GET(path, func(c *gin.Context) {
				_, bounded := c.Request.Context().Deadline()
				require.False(t, bounded, "%s 是 SSE，连接不能被 handler_timeout 掐断", path)
				c.Status(http.StatusNoContent)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusNoContent, response.Code)
		})
	}
}

// 尾部斜杠也要豁免：gin 关掉 RedirectTrailingSlash 时原样到达中间件。
func TestTimeoutMiddlewareLeavesSSEEndpointWithTrailingSlashUnbounded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TimeoutMiddleware(time.Second))
	// gin 默认会 301 重定向带斜杠的路径，这里显式关掉，模拟真实到达中间件的形态。
	router.RedirectTrailingSlash = false
	router.GET("/api/gb28181/alarms/", func(c *gin.Context) {
		_, bounded := c.Request.Context().Deadline()
		require.False(t, bounded)
		c.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/gb28181/alarms/", nil))
	require.Equal(t, http.StatusNoContent, response.Code)
}

// sseHandlerFileToPath 把「产出 SSE 的控制器文件」映射到它的路由路径。
//
// ⛔ 这是防回归的锚点：新增一个 SSE handler 时，下面第一条断言会因"文件没登记"而失败，
// 逼开发者同时把它加进 realtimeStreamPaths。否则新端点会静默地每 30 秒被掐一次 ——
// 这种错在功能上表现得太像正常（前端自动重连），只有日志里那排 30000ms 能看出来。
var sseHandlerFileToPath = map[string]string{
	"alarm.go":        "/api/gb28181/alarms", // 靠 ?stream=1 分流，与列表查询共用路由
	"dashboard.go":    "/api/gb28181/sip/dashboard/stream",
	"realtime_log.go": "/api/gb28181/logs/stream",
	"security.go":     "/api/gb28181/security/stream",
	"trace.go":        "/api/gb28181/sip-traces/stream",
}

func TestEverySSEControllerHasRegisteredTimeoutExemption(t *testing.T) {
	controllersDir := filepath.Join("..", "gb28181", "controllers")
	entries, err := os.ReadDir(controllersDir)
	require.NoError(t, err, "读不到 gb28181 controllers 目录，测试锚点失效")

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(controllersDir, name))
		require.NoError(t, readErr)
		if !strings.Contains(string(raw), "text/event-stream") {
			continue
		}
		path, ok := sseHandlerFileToPath[name]
		require.True(t, ok, "%s 产出 SSE，但没有登记到 sseHandlerFileToPath / realtimeStreamPaths", name)
		_, registered := realtimeStreamPaths[path]
		require.True(t, registered, "%s 的路径 %s 不在 realtimeStreamPaths 里，会被 30 秒掐断", name, path)
	}
}

// 反向断言：普通接口不许混进白名单。豁免是「SSE 专用」，一旦有人图省事把
// 某个慢查询塞进来，那条接口就彻底没有超时保护了。
func TestRealtimeStreamPathsOnlyContainsSSEEndpoints(t *testing.T) {
	for path := range realtimeStreamPaths {
		require.True(t,
			strings.Contains(path, "stream") || path == "/api/gb28181/alarms",
			"%s 看起来不是 SSE 端点，豁免要有理由", path)
	}
	require.Len(t, realtimeStreamPaths, len(sseHandlerFileToPath),
		"豁免名单与 SSE handler 清单数量不一致，说明有一边漏更新")
}
