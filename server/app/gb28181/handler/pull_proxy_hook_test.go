package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/gb28181/handler"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
)

type fakeIngressPolicy struct {
	keep          bool
	keepErr       error
	restoreHandled bool
	restoreErr    error
	restoreCalled int
	lastNodeID    int64
	lastApp       string
	lastStream    string
}

func (f *fakeIngressPolicy) NoneReaderDecision(_ context.Context, nodeID int64, app, stream string) (bool, error) {
	f.lastNodeID, f.lastApp, f.lastStream = nodeID, app, stream
	return f.keep, f.keepErr
}

func (f *fakeIngressPolicy) Restore(_ context.Context, nodeID int64, app, stream string) (bool, error) {
	f.restoreCalled++
	f.lastNodeID, f.lastApp, f.lastStream = nodeID, app, stream
	return f.restoreHandled, f.restoreErr
}

type fakeUUIDResolver struct {
	id   int64
	uuid string
}

func (f fakeUUIDResolver) IDForUUID(uuid string) (int64, bool) {
	if uuid == f.uuid {
		return f.id, true
	}
	return 0, false
}

func newPullProxyHookEngine(t *testing.T, policy handler.IngressSourcePolicy) (*gin.Engine, *handler.HookController) {
	t.Helper()
	h := handler.NewHookController(stream.NewNotifier())
	h.SetIngressSourcePolicy(policy)
	h.SetMultiNode(fakeUUIDResolver{id: 7, uuid: "ms-1"}, nil)
	return newHookEngine(t, h), h
}

func noneReaderClose(t *testing.T, rr *httptest.ResponseRecorder) bool {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("hook 响应不是 JSON: %v", err)
	}
	closeStream, ok := body["close"].(bool)
	if !ok {
		t.Fatalf("hook 响应缺少 close 字段: %v", body)
	}
	return closeStream
}

func TestPullProxyNoneReaderKeepsStreamWhenPolicyIsKeep(t *testing.T) {
	policy := &fakeIngressPolicy{keep: true}
	e, _ := newPullProxyHookEngine(t, policy)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app": management.PullProxyApp, "stream": "pull_12345678", "schema": "rtsp", "mediaServerId": "ms-1",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	if noneReaderClose(t, rr) {
		t.Fatal("keep 策略必须返回 close=false")
	}
	if policy.lastNodeID != 7 || policy.lastStream != "pull_12345678" {
		t.Fatalf("策略查询参数不符: node=%d app=%s stream=%s", policy.lastNodeID, policy.lastApp, policy.lastStream)
	}
}

func TestPullProxyNoneReaderReleasesStreamWhenPolicyIsOnDemand(t *testing.T) {
	policy := &fakeIngressPolicy{keep: false}
	e, _ := newPullProxyHookEngine(t, policy)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app": management.PullProxyApp, "stream": "pull_12345678", "mediaServerId": "ms-1",
	})
	if !noneReaderClose(t, rr) {
		t.Fatal("ondemand 策略必须返回 close=true")
	}
}

// 拉流代理不能落进国标停流分支：那里会发 BYE + closeRtpServer，对 pull 流无效，
// 还会把 close 改回 false，表现为「按需模式永远不回收」。
func TestPullProxyNoneReaderDoesNotUseGBStopper(t *testing.T) {
	stopper := &mockStopper{}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetIngressSourcePolicy(&fakeIngressPolicy{keep: false})
	h.SetMultiNode(fakeUUIDResolver{id: 7, uuid: "ms-1"}, nil)
	h.SetPlayStopper(stopper)
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app": management.PullProxyApp, "stream": "pull_12345678", "mediaServerId": "ms-1",
	})
	if !noneReaderClose(t, rr) {
		t.Fatal("拉流代理必须返回 close=true")
	}
	if stopper.calls.Load() != 0 {
		t.Fatalf("拉流代理不该调用国标 stopper，实际调用 %d 次", stopper.calls.Load())
	}
}

func TestPullProxyStreamNotFoundRestoresByConfig(t *testing.T) {
	policy := &fakeIngressPolicy{restoreHandled: true}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetIngressSourcePolicy(policy)
	h.SetMultiNode(fakeUUIDResolver{id: 7, uuid: "ms-1"}, nil)
	e := gin.New()
	e.POST("/index/hook/on_stream_not_found", h.OnStreamNotFound)

	rr := postJSON(t, e, "/index/hook/on_stream_not_found", gin.H{
		"mediaServerId": "ms-1", "vhost": "__defaultVhost__",
		"app": management.PullProxyApp, "stream": "pull_12345678", "schema": "rtsp",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["code"].(float64) != 0 {
		t.Fatalf("重建成功应返 code=0,实际 %v", body)
	}
	if policy.restoreCalled != 1 {
		t.Fatalf("Restore 调用次数=%d", policy.restoreCalled)
	}
	if policy.lastNodeID != 7 || policy.lastStream != "pull_12345678" {
		t.Fatalf("Restore 参数不符: node=%d app=%s stream=%s", policy.lastNodeID, policy.lastApp, policy.lastStream)
	}
}

func TestPullProxyStreamNotFoundRejectsUnmanagedStream(t *testing.T) {
	policy := &fakeIngressPolicy{restoreHandled: false}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetIngressSourcePolicy(policy)
	h.SetMultiNode(fakeUUIDResolver{id: 7, uuid: "ms-1"}, nil)
	e := gin.New()
	e.POST("/index/hook/on_stream_not_found", h.OnStreamNotFound)

	rr := postJSON(t, e, "/index/hook/on_stream_not_found", gin.H{
		"mediaServerId": "ms-1", "vhost": "__defaultVhost__",
		"app": management.PullProxyApp, "stream": "pull_99999999", "schema": "rtsp",
	})
	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["code"].(float64) == 0 {
		t.Fatal("未登记的 pull 流不该被放行")
	}
}
