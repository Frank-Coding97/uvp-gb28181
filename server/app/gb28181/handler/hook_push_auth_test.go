package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/gb28181/handler"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

// setHookPushAuth 只动推流鉴权这一个开关，其余配置沿用当前值。
func setHookPushAuth(t *testing.T, enabled bool) {
	t.Helper()
	previous := app.ConfigYml
	app.ConfigYml = &hookAuthConfig{values: map[string]interface{}{
		gbconfig.PushAuthEnabledConfigKey: enabled,
	}}
	t.Cleanup(func() { app.ConfigYml = previous })
}

type fakePushIngestAuthorizer struct {
	configured bool
	allowed    bool
	err        error
	// 媒体开关：只有 applyProtocol 为 true 时才会写进 hook 应答。
	applyProtocol bool
	enableAudio   bool
	enableMP4     bool

	lastNodeID int64
	lastApp    string
	lastStream string
	lastKey    string
}

func (f *fakePushIngestAuthorizer) AuthorizePublish(_ context.Context, nodeID int64, appName, stream, key string) (management.PushIngestPublishDecision, error) {
	f.lastNodeID, f.lastApp, f.lastStream, f.lastKey = nodeID, appName, stream, key
	return management.PushIngestPublishDecision{
		Configured: f.configured, Allowed: f.allowed,
		ApplyProtocol: f.applyProtocol, EnableAudio: f.enableAudio, EnableMP4: f.enableMP4,
	}, f.err
}

func publishOnce(t *testing.T, engine *gin.Engine, payload gin.H) int {
	t.Helper()
	code, _ := publishBody(t, engine, payload)
	return int(code)
}

// publishBody 返回 hook 应答的完整 body，用来断言媒体开关有没有下发。
func publishBody(t *testing.T, engine *gin.Engine, payload gin.H) (float64, map[string]any) {
	t.Helper()
	response := postJSON(t, engine, "/index/hook/on_publish", payload)
	require.Equal(t, http.StatusOK, response.Code, "hook 永远返回 200，结论在 body.code 里")
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	code, _ := body["code"].(float64)
	return code, body
}

func newPushAuthEngine(authorizer handler.PushIngestAuthorizer) *gin.Engine {
	h := handler.NewHookController(stream.NewNotifier())
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	if authorizer != nil {
		h.SetPushIngestAuthorizer(authorizer)
	}
	return newTalkHookEngine(h)
}

// 开启后「没登记过」必须被拒 —— 这正是这个开关存在的意义。
// ⛔ 曾经的实现里 AuthorizePublish 对未登记返回 allowed=true（历史放行口径），
//
//	如果先判 allowed 再判 configured，开关会看起来生效、实际一路放行。
func TestPushAuthEnabledRejectsUnregisteredPublish(t *testing.T) {
	setHookPushAuth(t, true)
	authorizer := &fakePushIngestAuthorizer{configured: false, allowed: true}
	engine := newPushAuthEngine(authorizer)

	code := publishOnce(t, engine, gin.H{"app": "live", "stream": "stranger", "mediaServerId": "node-a"})
	require.Equal(t, -1, code, "未登记的推流在开启鉴权时必须被拒")
	require.EqualValues(t, 22, authorizer.lastNodeID, "必须按节点精确判定")
}

// 登记过、密钥也对 → 放行。
func TestPushAuthEnabledAcceptsRegisteredKey(t *testing.T) {
	setHookPushAuth(t, true)
	authorizer := &fakePushIngestAuthorizer{configured: true, allowed: true}
	engine := newPushAuthEngine(authorizer)

	code := publishOnce(t, engine, gin.H{
		"app": "live", "stream": "cam-1", "params": "?key=good", "mediaServerId": "node-a",
	})
	require.Equal(t, 0, code)
	require.Equal(t, "good", authorizer.lastKey, "密钥要从 params 里取出来再比")
}

// 登记过但密钥不对 → 拒绝。
func TestPushAuthEnabledRejectsWrongKey(t *testing.T) {
	setHookPushAuth(t, true)
	engine := newPushAuthEngine(&fakePushIngestAuthorizer{configured: true, allowed: false})

	code := publishOnce(t, engine, gin.H{
		"app": "live", "stream": "cam-1", "params": "?key=bad", "mediaServerId": "node-a",
	})
	require.Equal(t, -1, code)
}

// 关闭后完全回到「任何人都能推」，未登记也放行。
//
// ⚠️ 2026-12-05 起会**查库但不拦**：音频/录制开关是登记行上的媒体配置，
// 鉴权关闭只是「谁都能推」，不代表登记过的配置失效 —— 不查库就不知道该不该
// 给这路流下发 enable_audio / enable_mp4。所以这里断言的是「一定放行」，
// 而不再是「连查都不查」。
func TestPushAuthDisabledAllowsAnyone(t *testing.T) {
	setHookPushAuth(t, false)
	authorizer := &fakePushIngestAuthorizer{configured: false, allowed: false}
	engine := newPushAuthEngine(authorizer)

	code := publishOnce(t, engine, gin.H{"app": "live", "stream": "stranger", "mediaServerId": "node-a"})
	require.Equal(t, 0, code)
	require.Equal(t, "live", authorizer.lastApp, "关闭鉴权仍要查一次，才能知道这路流有没有媒体配置")
}

// 关闭鉴权时，即使登记过、密钥也不对，也必须放行 —— 否则开关名不副实。
func TestPushAuthDisabledAllowsRegisteredStreamWithWrongKey(t *testing.T) {
	setHookPushAuth(t, false)
	authorizer := &fakePushIngestAuthorizer{
		configured: true, allowed: false,
		applyProtocol: true, enableAudio: false, enableMP4: true,
	}
	engine := newPushAuthEngine(authorizer)

	code, body := publishBody(t, engine, gin.H{
		"app": "live", "stream": "cam-1", "params": "?key=bad", "mediaServerId": "node-a",
	})
	require.Equal(t, float64(0), code, "鉴权关闭时密钥不对也要放行")
	// 但这条配置的媒体开关不能生效：密钥没过，就不算「这条接入」。
	_, hasAudio := body["enable_audio"]
	_, hasMP4 := body["enable_mp4"]
	require.False(t, hasAudio, "密钥没过时不能下发 enable_audio")
	require.False(t, hasMP4, "密钥没过时不能下发 enable_mp4")
}

// ⛔ 国标点播/回放的 rtp 推流必须豁免：不豁免等于「一开推流鉴权，所有设备点播全挂」。
func TestPushAuthEnabledExemptsGB28181Rtp(t *testing.T) {
	setHookPushAuth(t, true)
	authorizer := &fakePushIngestAuthorizer{configured: false, allowed: false}
	engine := newPushAuthEngine(authorizer)

	code := publishOnce(t, engine, gin.H{"app": "rtp", "stream": "0200000001", "mediaServerId": "node-a"})
	require.Equal(t, 0, code)
	require.Empty(t, authorizer.lastApp, "rtp 不该进推流鉴权")
}

// 开启后定位不到节点不能猜着放行：那样只要伪造 mediaServerId 就能绕过鉴权。
func TestPushAuthEnabledRejectsUnknownNode(t *testing.T) {
	setHookPushAuth(t, true)
	engine := newPushAuthEngine(&fakePushIngestAuthorizer{configured: true, allowed: true})

	code := publishOnce(t, engine, gin.H{"app": "live", "stream": "cam-1", "params": "?key=good", "mediaServerId": "nope"})
	require.Equal(t, -1, code)
}

// 登记过、密钥也对 → 放行，并把这条接入的媒体开关写进应答。
//
// ⛔ 这两个键不是提示：ZLM 会用它构造 ProtocolOption，enable_audio=false 时
// 音频轨被直接丢弃、enable_mp4=true 时自动起录。少了这一步，页面上的开关就是假的。
func TestPushAuthEnabledCarriesMediaSwitches(t *testing.T) {
	setHookPushAuth(t, true)
	authorizer := &fakePushIngestAuthorizer{
		configured: true, allowed: true,
		applyProtocol: true, enableAudio: false, enableMP4: true,
	}
	engine := newPushAuthEngine(authorizer)

	code, body := publishBody(t, engine, gin.H{
		"app": "live", "stream": "cam-1", "params": "?key=good", "mediaServerId": "node-a",
	})
	require.Equal(t, float64(0), code)
	// ⛔ 必须是 "1"/"0"：ZLM 用 stringstream >> bool 解析，JSON 布尔 true
	// 会被解析成 false（音频被关掉、录制永远打不开，且不报错）。
	require.Equal(t, "0", body["enable_audio"], "关音频要让 ZLM 真的丢掉音频轨")
	require.Equal(t, "1", body["enable_mp4"], "开录制要让 ZLM 自己起录")
}

// 未登记的流即使被放行（鉴权关闭），也不能带媒体开关 —— 否则陌生推流会改掉全局默认。
func TestPushAuthDoesNotLeakMediaSwitchesToUnregisteredStreams(t *testing.T) {
	setHookPushAuth(t, false)
	engine := newPushAuthEngine(&fakePushIngestAuthorizer{configured: false, allowed: true})

	_, body := publishBody(t, engine, gin.H{
		"app": "live", "stream": "stranger", "mediaServerId": "node-a",
	})
	_, hasAudio := body["enable_audio"]
	_, hasMP4 := body["enable_mp4"]
	require.False(t, hasAudio)
	require.False(t, hasMP4)
}

// rtp 是国标点播/回放的收流口，媒体开关也不能碰它。
func TestPushAuthKeepsGB28181RtpFreeOfMediaSwitches(t *testing.T) {
	setHookPushAuth(t, true)
	engine := newPushAuthEngine(&fakePushIngestAuthorizer{
		configured: true, allowed: true, applyProtocol: true, enableAudio: false, enableMP4: true,
	})

	_, body := publishBody(t, engine, gin.H{
		"app": "rtp", "stream": "0200000001", "mediaServerId": "node-a",
	})
	_, hasAudio := body["enable_audio"]
	_, hasMP4 := body["enable_mp4"]
	require.False(t, hasAudio)
	require.False(t, hasMP4)
}
