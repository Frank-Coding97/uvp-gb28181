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

	lastNodeID int64
	lastApp    string
	lastStream string
	lastKey    string
}

func (f *fakePushIngestAuthorizer) AuthorizePublish(_ context.Context, nodeID int64, appName, stream, key string) (bool, bool, error) {
	f.lastNodeID, f.lastApp, f.lastStream, f.lastKey = nodeID, appName, stream, key
	return f.configured, f.allowed, f.err
}

func publishOnce(t *testing.T, engine *gin.Engine, payload gin.H) int {
	t.Helper()
	response := postJSON(t, engine, "/index/hook/on_publish", payload)
	require.Equal(t, http.StatusOK, response.Code, "hook 永远返回 200，结论在 body.code 里")
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	code, _ := body["code"].(float64)
	return int(code)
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
func TestPushAuthDisabledAllowsAnyone(t *testing.T) {
	setHookPushAuth(t, false)
	authorizer := &fakePushIngestAuthorizer{configured: false, allowed: false}
	engine := newPushAuthEngine(authorizer)

	code := publishOnce(t, engine, gin.H{"app": "live", "stream": "stranger", "mediaServerId": "node-a"})
	require.Equal(t, 0, code)
	require.Empty(t, authorizer.lastApp, "关闭时连鉴权都不该调用")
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
