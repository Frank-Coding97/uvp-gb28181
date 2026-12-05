package response

import (
	"net/http"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/global/consts"
	"uvplatform.com/uvp-gb28181/app/utils/logging"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// 失败响应的「已记日志」标记与原始错误，放在 gin.Context 里。
//
// ⛔ 不要让 controllers 与 response 各自维护一份键名：改一个忘一个的结果就是
//
//	要么双记（同一请求两条 operation_rejected），要么漏记（回到"只有状态码"）。
const (
	failureLoggedKey      = "http.failure_logged"
	failureCauseKey       = "http.failure_cause"
	failureReasonMaxRunes = 160
)

// MarkFailureLogged 声明这次失败的日志调用方已经记过。
// 只有一个用途是防重复：controllers.Common.Fail 的 logFailure 拿得到 error
// 对象（信息量更大），所以以它为准，这里不再补一条。
func MarkFailureLogged(c *gin.Context) { c.Set(failureLoggedKey, true) }

// SetFailureCause 把原始错误交给失败响应日志，记录时会走 logging.Error 的脱敏。
func SetFailureCause(c *gin.Context, err error) {
	if err != nil {
		c.Set(failureCauseKey, err)
	}
}

func failureLogged(c *gin.Context) bool {
	value, ok := c.Get(failureLoggedKey)
	if !ok {
		return false
	}
	flagged, ok := value.(bool)
	return ok && flagged
}

// FailureLogged 供 access 中间件兜底：5xx 却没被标记，说明这条路径绕过了
// Fail/ErrorSystem（例如直接 c.JSON(503, ...)），需要单独提示一句。
func FailureLogged(c *gin.Context) bool { return failureLogged(c) }

// logFailureResponse 保证「每一次失败响应都在日志里留一条」。
//
// ⛔ 为什么必须在这里埋点：全仓有 40 处直接调 app.Response.Fail，绕过了
// controllers.Common.Fail 里唯一的 logFailure。这些分支以前只留下 access
// 中间件那一行（http_status=503、response_bytes=62），没有一个字说明为什么。
// 现场实例：/api/gb28181/record-cache/tasks 连续 32 次 503，真实原因是
// 「录像缓存服务未装配」，日志里查不到，只能靠 response_bytes 猜。
//
// 等级沿用 logFailure 的口径，两个 event 名各自等级唯一（见 event_level_divergence）：
//   - 4xx → INFO/http.operation_rejected：请求被拒是设计内行为，不该惊动值班
//   - 5xx → ERROR/http.operation_failed：这才是我方故障
func logFailureResponse(c *gin.Context, status int, msg string) {
	if failureLogged(c) {
		return
	}
	var causeError error
	if cause, ok := c.Get(failureCauseKey); ok {
		if err, ok := cause.(error); ok {
			causeError = err
		}
	}
	logger := app.Log(c.Request.Context())
	// ⛔ 这里刻意把 route / source_ip 写成字面量，不拼进变量再 append：
	//    internal/loggingcatalog 的门禁靠 AST 找定位字段，写在 slice 里它看不见，
	//    会报 locating_field_missing。
	if status >= http.StatusInternalServerError {
		// ⛔ message 只对 5xx 记录。4xx 的 message 常常由用户输入拼出来
		//    （"设备编码 xxx 不存在"），打日志等于把用户数据抄进日志文件；
		//    而 5xx 的 message 是我方固定的故障描述（"未装配"/"操作失败"），
		//    正是排障要的那句话。controllers 的日志契约测试也断言 4xx 不外泄 msg。
		logger.Error("请求失败(服务端)",
			zap.String("event", "http.operation_failed"),
			zap.String("route", c.FullPath()),
			zap.String("method", c.Request.Method),
			zap.String("source_ip", c.ClientIP()),
			zap.String("reason", clipFailureReason(msg)),
			logging.Error(causeError))
		return
	}
	logger.Info("请求被拒",
		zap.String("event", "http.operation_rejected"),
		zap.String("route", c.FullPath()),
		zap.String("method", c.Request.Method),
		zap.String("source_ip", c.ClientIP()),
		logging.Error(causeError))
}

func clipFailureReason(msg string) string {
	runes := []rune(msg)
	if len(runes) <= failureReasonMaxRunes {
		return msg
	}
	return string(runes[:failureReasonMaxRunes]) + "…"
}

// DefaultResponseHandler 默认响应处理器实现
type DefaultResponseHandler struct{}

// NewResponseHandler 创建新的响应处理器实例
func NewResponseHandler() app.ResponseHandler {
	return &DefaultResponseHandler{}
}

// DefaultResponseConfig 默认响应配置实现
type DefaultResponseConfig struct{}

// NewResponseConfig 创建新的响应配置实例
func NewResponseConfig() app.ResponseConfig {
	return &DefaultResponseConfig{}
}

func (r *DefaultResponseConfig) GetSuccessCode() int {
	return 0
}

func (r *DefaultResponseConfig) GetFailCode() int {
	return 1
}

func (r *DefaultResponseConfig) GetSystemErrorCode() int {
	return consts.ServerOccurredErrorCode
}

// ReturnJson 自定义返回JSON格式
// Context *gin.Context 上下文对象
// httpCode int HTTP状态码
// dataCode int 业务逻辑状态码
// msg string 业务逻辑消息
// data interface{} 业务逻辑数据
func (r *DefaultResponseHandler) ReturnJson(Context *gin.Context, httpCode int, dataCode int, msg string, data interface{}) {

	SetBusinessResult(Context, dataCode, dataCode == 0)
	Context.JSON(httpCode, gin.H{
		"code":    dataCode,
		"message": msg,
		"data":    data,
	})
}

// Success 直接返回成功 ，支持可变参数：第一个参数为响应数据，第二个参数为消息, 第三个参数为业务逻辑状态码
func (r *DefaultResponseHandler) Success(c *gin.Context, data ...interface{}) {
	var dataValue interface{} = nil
	if len(data) > 0 {
		dataValue = data[0]
	}

	var msg string
	if len(data) > 1 {
		if msgValue, ok := data[1].(string); ok {
			msg = msgValue
		}
	}
	code := 0
	if len(data) > 2 {
		if codeValue, ok := data[2].(int); ok {
			code = codeValue
		}
	}
	r.ReturnJson(c, http.StatusOK, code, msg, dataValue)
}

// Fail 失败的业务逻辑
// data第一个元素为HTTP状态码(可选，默认为http.StatusBadRequest, 其他常用如:参数验证失败 → 422, 权限不足 → 403 ,资源不存在 → 404， 服务器内部错误 → 500)
// data第二个元素为业务逻辑状态码
// data第三个元素为业务逻辑的数据
func (r *DefaultResponseHandler) Fail(c *gin.Context, msg string, data ...interface{}) {
	httpCode := http.StatusBadRequest // 请求参数格式错误
	dataCode := 1
	var dataValue interface{} = nil

	if len(data) > 0 {
		if code, ok := data[0].(int); ok {
			httpCode = code
		}
	}

	if len(data) > 1 {
		if code, ok := data[1].(int); ok {
			dataCode = code
		}
	}

	if len(data) > 2 {
		dataValue = data[2]
	}

	logFailureResponse(c, httpCode, msg)
	r.ReturnJson(c, httpCode, dataCode, msg, dataValue)
	c.Abort()
}

// ErrorSystem 系统错误
func (r *DefaultResponseHandler) ErrorSystem(c *gin.Context, msg string, data interface{}) {
	logFailureResponse(c, http.StatusInternalServerError, msg)
	r.ReturnJson(c, http.StatusInternalServerError, consts.ServerOccurredErrorCode, consts.ServerOccurredErrorMsg+msg, data)
	c.Abort()
}

// 为了保持向后兼容，提供全局函数
var defaultHandler = NewResponseHandler()

// ReturnJson 全局函数，保持向后兼容
func ReturnJson(Context *gin.Context, httpCode int, dataCode int, msg string, data interface{}) {
	defaultHandler.ReturnJson(Context, httpCode, dataCode, msg, data)
}

// Success 全局函数，保持向后兼容
func Success(c *gin.Context, data ...interface{}) {
	defaultHandler.Success(c, data...)
}

// Fail 全局函数，保持向后兼容
func Fail(c *gin.Context, msg string, data ...interface{}) {
	defaultHandler.Fail(c, msg, data...)
}

// ErrorSystem 全局函数，保持向后兼容
func ErrorSystem(c *gin.Context, msg string, data interface{}) {
	defaultHandler.ErrorSystem(c, msg, data)
}

// ResultMetadata records the declared business outcome without reading response bodies.
type ResultMetadata struct {
	Code       int
	Success    bool
	StringCode string
}

const resultMetadataKey = "uvp.logging.business_result"

func SetBusinessResult(c *gin.Context, code int, success bool) {
	c.Set(resultMetadataKey, ResultMetadata{Code: code, Success: success})
}
func BusinessResult(c *gin.Context) (ResultMetadata, bool) {
	value, ok := c.Get(resultMetadataKey)
	if !ok {
		return ResultMetadata{}, false
	}
	result, ok := value.(ResultMetadata)
	return result, ok
}

// SetBusinessStringResult preserves symbolic codes in existing management APIs.
func SetBusinessStringResult(c *gin.Context, code string, success bool) {
	c.Set(resultMetadataKey, ResultMetadata{StringCode: code, Success: success})
}
