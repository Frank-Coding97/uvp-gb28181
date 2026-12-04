package response

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
)

type responseTestConfig map[string]interface{}

func (c responseTestConfig) Get(k string) interface{} { return c[k] }

// 失败响应必须留痕：这是**全仓所有失败的唯一出口**，也是绕过 controllers.Common.Fail
// 的那 40 处调用唯一能留下日志的地方。
func TestFailLogsEveryRejectedResponse(t *testing.T) {
	run := func(t *testing.T, status int, msg string) string {
		t.Helper()
		logs, done := captureLogs(t)
		defer done()

		engine := gin.New()
		engine.GET("/api/gb28181/record-cache/tasks", func(c *gin.Context) {
			app.Response.Fail(c, msg, status, 1, nil)
		})
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/gb28181/record-cache/tasks", nil))
		return logs()
	}

	t.Run("5xx carries the reason", func(t *testing.T) {
		output := run(t, http.StatusServiceUnavailable, "录像缓存服务未装配")
		requireContains(t, output, `"event":"http.operation_failed"`)
		requireContains(t, output, `"level":"error"`)
		requireContains(t, output, `"reason":"录像缓存服务未装配"`)
		requireContains(t, output, `"route":"/api/gb28181/record-cache/tasks"`)
		requireContains(t, output, `"method":"GET"`)
	})

	t.Run("4xx stays info without echoing the message", func(t *testing.T) {
		output := run(t, http.StatusBadRequest, "设备编码 34020000001320000001 不合法")
		requireContains(t, output, `"event":"http.operation_rejected"`)
		requireContains(t, output, `"level":"info"`)
		// 4xx 的 msg 常由用户输入拼出来，不进日志。
		requireNotContains(t, output, "34020000001320000001")
		requireNotContains(t, output, `"reason"`)
	})

	// Common.Fail 自己已经记过（且带得出 error 对象），不能再来一条。
	t.Run("marked failure is not logged twice", func(t *testing.T) {
		logs, done := captureLogs(t)
		defer done()

		engine := gin.New()
		engine.GET("/api/gb28181/record-cache/tasks", func(c *gin.Context) {
			MarkFailureLogged(c)
			app.Response.Fail(c, "录像缓存服务未装配", http.StatusServiceUnavailable, 1, nil)
		})
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/gb28181/record-cache/tasks", nil))
		requireNotContains(t, logs(), "http.operation_failed")
	})

	// ErrorSystem 是 panic 兜底那条路，同样不能静默。
	t.Run("system error is logged", func(t *testing.T) {
		logs, done := captureLogs(t)
		defer done()

		engine := gin.New()
		engine.GET("/api/gb28181/record-cache/tasks", func(c *gin.Context) {
			app.Response.ErrorSystem(c, "数据库连接失败", nil)
		})
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/gb28181/record-cache/tasks", nil))
		output := logs()
		requireContains(t, output, `"event":"http.operation_failed"`)
		requireContains(t, output, "数据库连接失败")
	})
}

func requireContains(t *testing.T, output, want string) {
	t.Helper()
	if !strings.Contains(output, want) {
		t.Fatalf("log missing %q:\n%s", want, output)
	}
}

func requireNotContains(t *testing.T, output, want string) {
	t.Helper()
	if strings.Contains(output, want) {
		t.Fatalf("log must not contain %q:\n%s", want, output)
	}
}

// captureLogs 把应用日志接到内存里，返回「取当前输出」与「恢复」两个闭包。
func captureLogs(t *testing.T) (func() string, func()) {
	t.Helper()
	cfg, err := logging.ParseConfig(responseTestConfig{
		"logs.outputs":      []string{"stdout"},
		"logs.stdoutformat": "json",
	}, t.TempDir())
	if err != nil {
		t.Fatalf("parse logging config: %v", err)
	}
	var buffer bytes.Buffer
	runtime, err := logging.NewRuntime(logging.Options{
		Config: cfg,
		Sinks:  map[string]zapcore.WriteSyncer{"stdout": zapcore.AddSync(&buffer)},
	})
	if err != nil {
		t.Fatalf("new logging runtime: %v", err)
	}
	oldLog, oldResponse := app.ZapLog, app.Response
	app.ZapLog = runtime.Root
	app.Response = NewResponseHandler()

	// 每条日志带上 request_id，真实链路里由 access 中间件注入。
	base := logging.WithContext(context.Background(), logging.WithIdentity(runtime.Root, zap.String("request_id", "response-test")))
	_ = base

	return func() string { return buffer.String() }, func() {
		app.ZapLog, app.Response = oldLog, oldResponse
		_ = runtime.Close()
	}
}
