package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/gb28181/handler"
	"uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/global/app"

	"go.uber.org/zap"
)

// mockStopper 计数版,验证 hook 是否触发停播
type mockStopper struct {
	calls atomic.Int32
	last  atomic.Value // string
	err   error
}

type mockGenerationStopper struct {
	mockStopper
	current         stream.LiveRef
	pending         stream.LiveRef
	conditional     atomic.Int32
	noneReaderCalls atomic.Int32
}

func (m *mockGenerationStopper) CurrentLiveRef(streamID string) (stream.LiveRef, bool) {
	return m.current, m.current.StreamID == streamID
}

func (m *mockGenerationStopper) CleanupPendingLiveRef(streamID string) (stream.LiveRef, bool) {
	return m.pending, m.pending.StreamID == streamID
}

func (m *mockGenerationStopper) StopIfCurrent(context.Context, stream.LiveRef) (bool, error) {
	m.conditional.Add(1)
	return true, nil
}

func (m *mockGenerationStopper) StopOnNoneReader(context.Context, stream.LiveRef) (bool, error) {
	m.noneReaderCalls.Add(1)
	return true, nil
}

type mockNodeResolver struct {
	uuid   string
	nodeID int64
}

func (m mockNodeResolver) IDForUUID(uuid string) (int64, bool) {
	return m.nodeID, uuid == m.uuid
}

type mockNoneReaderPolicy struct {
	close bool
	err   error
}

type mockSourceLeaseChecker struct{ active bool }

func (m mockSourceLeaseChecker) HasLease(string) bool { return m.active }

type mockStreamObserver struct {
	calls      atomic.Int32
	registered atomic.Bool
	received   chan struct{}
	release    chan struct{}
}

type mockPlaybackMediaSink struct {
	calls atomic.Int32
	last  atomic.Value
}

type mockFlowCollector struct {
	calls atomic.Int32
	last  handler.FlowReport
	err   error
}

func (m *mockFlowCollector) CollectFlow(_ context.Context, report handler.FlowReport) error {
	m.calls.Add(1)
	m.last = report
	return m.err
}

type mockFlowNodeResolver struct {
	node *node.Node
}

type mockHookLifecycleRecorder struct {
	mu      sync.Mutex
	streams []string
	events  []play.LifecycleEvent
}

func (recorder *mockHookLifecycleRecorder) RecordByStream(_ context.Context, streamID string, _ int64, event play.LifecycleEvent) bool {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.streams = append(recorder.streams, streamID)
	recorder.events = append(recorder.events, event)
	return true
}

func (m mockFlowNodeResolver) GetByUUID(uuid string) (*node.Node, bool) {
	if m.node == nil || m.node.MediaServerUUID != uuid {
		return nil, false
	}
	copy := *m.node
	return &copy, true
}

func (m *mockPlaybackMediaSink) OnPlaybackStreamEnded(_ context.Context, streamID, reason string) error {
	m.calls.Add(1)
	m.last.Store(streamID + ":" + reason)
	return nil
}

func (m *mockStreamObserver) ObserveStream(context.Context, string, bool) error {
	m.calls.Add(1)
	m.registered.Store(true)
	close(m.received)
	<-m.release
	return nil
}

func (m *mockNoneReaderPolicy) ShouldCloseOnNoneReader(context.Context, string) (bool, error) {
	return m.close, m.err
}

func (m *mockStopper) Stop(ctx context.Context, streamID, deviceID, channelID string) error {
	m.last.Store(streamID)
	m.calls.Add(1)
	return m.err
}

// newHookEngine 构造一个挂了 hook 路由的测试 engine
func newHookEngine(t *testing.T, h *handler.HookController) *gin.Engine {
	t.Helper()
	if app.ZapLog == nil {
		app.ZapLog = zap.NewNop()
	}
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.POST("/index/hook/on_stream_changed", h.OnStreamChanged)
	e.POST("/index/hook/on_stream_none_reader", h.OnStreamNoneReader)
	e.POST("/index/hook/on_rtp_server_timeout", h.OnRtpServerTimeout)
	e.POST("/index/hook/on_flow_report", h.OnFlowReport)
	return e
}

func TestHookOnFlowReportForwardsNormalizedPayloadAndFailsOpen(t *testing.T) {
	collector := &mockFlowCollector{err: context.DeadlineExceeded}
	h := handler.NewHookController(stream.NewNotifier())
	mediaNode := &node.Node{MediaServerUUID: "ms-1", Host: "192.0.2.1", APISecret: "zlm-secret"}
	h.SetFlowRuntime(mockFlowNodeResolver{node: mediaNode}, collector)
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_flow_report", map[string]interface{}{
		"id": "sid-1", "mediaServerId": "ms-1", "schema": "ws", "vhost": "__defaultVhost__",
		"app": "rtp", "stream": "stream-1", "player": true, "totalBytes": 1234,
		"duration": 9, "ip": "10.0.0.8", "port": 4567,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	assertHookCode(t, rr.Code, rr.Body.Bytes(), 0)
	if collector.last.ID != "sid-1" || !collector.last.Player || collector.last.TotalBytes != 1234 || collector.last.Duration != 9 {
		t.Fatalf("flow report 未正确转发: %#v", collector.last)
	}
}

func TestHookOnFlowReportRejectsPayloadNodeMismatchWithoutBlockingMedia(t *testing.T) {
	authNode := &node.Node{ID: 1, MediaServerUUID: "ms-auth", APISecret: "zlm-secret"}
	payloadNode := &node.Node{ID: 2, MediaServerUUID: "ms-payload", APISecret: "other-secret"}
	collector := &mockFlowCollector{}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetFlowRuntime(mockFlowNodeResolver{node: payloadNode}, collector)
	authenticator := handler.NewHookAuthenticator()
	authenticator.SetResolver(mockFlowNodeResolver{node: authNode})
	e := gin.New()
	e.POST("/index/hook/on_flow_report",
		authenticator.Middleware(playauth.HookOnFlowReport, handler.HookRejectNotification),
		h.OnFlowReport)
	capability, err := playauth.HookCapability(authNode.APISecret, authNode.MediaServerUUID, playauth.HookOnFlowReport)
	if err != nil {
		t.Fatal(err)
	}
	path := "/index/hook/on_flow_report?node=" + url.QueryEscape(authNode.MediaServerUUID) + "&cap=" + url.QueryEscape(capability)
	rr := postJSON(t, e, path, map[string]interface{}{
		"id": "sid-1", "mediaServerId": payloadNode.MediaServerUUID, "schema": "ws", "vhost": "__defaultVhost__",
		"app": "rtp", "stream": "stream-1", "player": true, "totalBytes": 1234,
	})
	assertHookCode(t, rr.Code, rr.Body.Bytes(), 0)
	if got := collector.calls.Load(); got != 0 {
		t.Fatalf("payload-node mismatch collected %d reports", got)
	}
}

func postJSON(t *testing.T, e *gin.Engine, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	buf, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	e.ServeHTTP(rr, req)
	return rr
}

// TestHookOnStreamNoneReaderTriggersStop T7-测1: GB 实时流无人观看 → close=false + 服务端受控停流
func TestHookOnStreamNoneReaderTriggersStop(t *testing.T) {
	n := stream.NewNotifier()
	stopper := &mockStopper{}
	h := handler.NewHookController(n)
	h.SetPlayStopper(stopper)
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app":    "rtp",
		"stream": "0123456781",
		"schema": "rtsp",
	})
	if rr.Code != 200 {
		t.Fatalf("hook 应返 200,实际 %d", rr.Code)
	}

	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["code"].(float64) != 0 {
		t.Errorf("应返 code=0,实际 %v", body["code"])
	}
	if close, ok := body["close"].(bool); !ok || close {
		t.Errorf("应返 close=false 由服务端先收尾录像再关流,实际 %v", body["close"])
	}

	// stopper 是 goroutine 调用,等一下
	if !waitInt32(&stopper.calls, 1, 500*time.Millisecond) {
		t.Fatalf("应触发 stopper.Stop 一次,实际 %d", stopper.calls.Load())
	}
	if got, _ := stopper.last.Load().(string); got != "0123456781" {
		t.Errorf("Stop 收到 streamID 不符: %q", got)
	}
}

func TestHookFixedNoneReaderDefersCloseToConditionalStop(t *testing.T) {
	streamID := "37010301021320000014_37010301021320000001"
	stopper := &mockGenerationStopper{current: stream.LiveRef{
		StreamID: streamID, SSRC: "0200000007", Generation: 7, NodeID: 22,
	}}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(stopper)
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: true})
	e := newHookEngine(t, h)
	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"app": "rtp", "stream": streamID, "schema": "fmp4"})
	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if closeStream, ok := body["close"].(bool); !ok || closeStream {
		t.Fatalf("fixed none-reader must return close=false: %v", body)
	}
	if !waitInt32(&stopper.noneReaderCalls, 1, 500*time.Millisecond) {
		t.Fatalf("conditional none-reader calls=%d", stopper.noneReaderCalls.Load())
	}
	if stopper.calls.Load() != 0 {
		t.Fatalf("fixed none-reader used unsafe Stop %d times", stopper.calls.Load())
	}
}

func TestHookFixedNoneReaderRetriesCleanupPendingGeneration(t *testing.T) {
	streamID := "37010301021320000014_37010301021320000001"
	stopper := &mockGenerationStopper{pending: stream.LiveRef{
		StreamID: streamID, SSRC: "0200000007", Generation: 7, NodeID: 22,
	}}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(stopper)
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: true})
	e := newHookEngine(t, h)
	response := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"app": "rtp", "stream": streamID})
	var body map[string]interface{}
	_ = json.Unmarshal(response.Body.Bytes(), &body)
	if closeStream, ok := body["close"].(bool); !ok || closeStream {
		t.Fatalf("fixed cleanup-pending none-reader must return close=false: %v", body)
	}
	if !waitInt32(&stopper.conditional, 1, 500*time.Millisecond) {
		t.Fatalf("cleanup-pending conditional calls=%d", stopper.conditional.Load())
	}
	if stopper.noneReaderCalls.Load() != 0 || stopper.calls.Load() != 0 {
		t.Fatalf("cleanup-pending used reader probe or unsafe stop: noneReader=%d unsafe=%d", stopper.noneReaderCalls.Load(), stopper.calls.Load())
	}
}

func TestHookStreamOfflineAndRTPTimeoutNotifyPlaybackFinalizer(t *testing.T) {
	h := handler.NewHookController(stream.NewNotifier())
	sink := &mockPlaybackMediaSink{}
	h.SetPlaybackMediaSink(sink)
	e := newHookEngine(t, h)
	postJSON(t, e, "/index/hook/on_stream_changed", gin.H{"app": "rtp", "stream": "pb-1", "regist": false})
	postJSON(t, e, "/index/hook/on_rtp_server_timeout", gin.H{"app": "rtp", "stream_id": "pb-2"})
	if !waitInt32(&sink.calls, 2, 500*time.Millisecond) {
		t.Fatalf("playback finalizer calls=%d", sink.calls.Load())
	}
}

// TestHookOnStreamNoneReaderNoStopper T7-测2: 未注入 stopper 也能正常返回(降级)
func TestHookOnStreamNoneReaderNoStopper(t *testing.T) {
	n := stream.NewNotifier()
	h := handler.NewHookController(n) // 不调 SetPlayStopper
	e := newHookEngine(t, h)
	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"stream": "any"})
	if rr.Code != 200 {
		t.Fatalf("hook 应 200,实际 %d", rr.Code)
	}
}

func TestHookOnStreamNoneReaderDisabledPolicyKeepsStream(t *testing.T) {
	n := stream.NewNotifier()
	stopper := &mockStopper{}
	h := handler.NewHookController(n)
	h.SetPlayStopper(stopper)
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: false})
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"stream": "stream-keep"})
	if rr.Code != 200 {
		t.Fatalf("hook 应 200,实际 %d", rr.Code)
	}
	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if close, ok := body["close"].(bool); !ok || close {
		t.Errorf("关闭按需直播时应返 close=false,实际 %v", body["close"])
	}
	time.Sleep(50 * time.Millisecond)
	if got := stopper.calls.Load(); got != 0 {
		t.Errorf("关闭按需直播时不应触发 Stop,实际 %d", got)
	}
}

func TestHookOnStreamNoneReaderKeepsCascadeLeaseBeforeBrowserPolicy(t *testing.T) {
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(&mockStopper{})
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: true})
	h.SetSourceLeaseChecker(mockSourceLeaseChecker{active: true})
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"app": "rtp", "stream": "cascade-stream"})
	if rr.Code != http.StatusOK {
		t.Fatalf("hook 应返 200,实际 %d", rr.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 hook 响应失败: %v", err)
	}
	if close, ok := body["close"].(bool); !ok || close {
		t.Fatalf("有级联 lease 时应保持 close=false,实际 %v", body["close"])
	}
}

func TestHookOnStreamNoneReaderPolicyErrorKeepsLegacyClose(t *testing.T) {
	n := stream.NewNotifier()
	h := handler.NewHookController(n)
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{err: context.Canceled})
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{"stream": "stream-error"})
	var body map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if close, ok := body["close"].(bool); !ok || !close {
		t.Errorf("策略查询失败时应保持 close=true,实际 %v", body["close"])
	}
}

// TestHookOnRtpServerTimeoutTriggersStop T7-测3: RTP 超时 hook → 自动清理会话
func TestHookOnRtpServerTimeoutTriggersStop(t *testing.T) {
	n := stream.NewNotifier()
	stopper := &mockStopper{}
	h := handler.NewHookController(n)
	h.SetPlayStopper(stopper)
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_rtp_server_timeout", gin.H{
		"stream_id": "0123456782",
		"app":       "rtp",
		"ssrc":      "0123456782",
	})
	if rr.Code != 200 {
		t.Fatalf("hook 应 200,实际 %d", rr.Code)
	}
	if !waitInt32(&stopper.calls, 1, 500*time.Millisecond) {
		t.Fatalf("RTP 超时应触发 Stop,实际 %d", stopper.calls.Load())
	}
	if got, _ := stopper.last.Load().(string); got != "0123456782" {
		t.Errorf("Stop 收到 stream_id 不符: %q", got)
	}
}

func TestHookFixedRTPTimeoutRequiresMatchingNodeAndNormalizedSSRC(t *testing.T) {
	streamID := "37010301021320000014_37010301021320000001"
	stopper := &mockGenerationStopper{current: stream.LiveRef{
		StreamID: streamID, SSRC: "0200000007", Generation: 7, NodeID: 22,
	}}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(stopper)
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	e := newHookEngine(t, h)
	postJSON(t, e, "/index/hook/on_rtp_server_timeout", gin.H{
		"stream_id": streamID, "app": "rtp", "ssrc": 200000007, "mediaServerId": "node-a",
	})
	if !waitInt32(&stopper.conditional, 1, 500*time.Millisecond) {
		t.Fatalf("matching timeout conditional calls=%d", stopper.conditional.Load())
	}
	postJSON(t, e, "/index/hook/on_rtp_server_timeout", gin.H{
		"stream_id": streamID, "app": "rtp", "ssrc": 200000008, "mediaServerId": "node-a",
	})
	time.Sleep(50 * time.Millisecond)
	if stopper.conditional.Load() != 1 || stopper.calls.Load() != 0 {
		t.Fatalf("mismatched timeout changed stream: conditional=%d unsafe=%d", stopper.conditional.Load(), stopper.calls.Load())
	}
}

func TestHookFixedRTPTimeoutRetriesMatchingCleanupPendingGeneration(t *testing.T) {
	streamID := "37010301021320000014_37010301021320000001"
	stopper := &mockGenerationStopper{pending: stream.LiveRef{
		StreamID: streamID, SSRC: "0200000007", Generation: 7, NodeID: 22,
	}}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(stopper)
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	e := newHookEngine(t, h)
	postJSON(t, e, "/index/hook/on_rtp_server_timeout", gin.H{
		"stream_id": streamID, "app": "rtp", "ssrc": 200000007, "mediaServerId": "node-a",
	})
	if !waitInt32(&stopper.conditional, 1, 500*time.Millisecond) {
		t.Fatalf("cleanup-pending timeout conditional calls=%d", stopper.conditional.Load())
	}
}

func TestHookStreamOfflineRetriesMatchingCleanupPendingGeneration(t *testing.T) {
	streamID := "37010301021320000014_37010301021320000001"
	stopper := &mockGenerationStopper{pending: stream.LiveRef{
		StreamID: streamID, SSRC: "0200000007", Generation: 7, NodeID: 22,
	}}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(stopper)
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	e := newHookEngine(t, h)
	postJSON(t, e, "/index/hook/on_stream_changed", gin.H{
		"app": "rtp", "stream": streamID, "regist": false, "mediaServerId": "node-a",
	})
	if !waitInt32(&stopper.conditional, 1, 500*time.Millisecond) {
		t.Fatalf("cleanup-pending offline conditional calls=%d", stopper.conditional.Load())
	}
}

// TestHookOnStreamChangedRegistPublishes T7 兼测: regist=true 触发 Notifier.Publish
func TestHookOnStreamChangedRegistPublishes(t *testing.T) {
	n := stream.NewNotifier()
	h := handler.NewHookController(n)
	e := newHookEngine(t, h)

	ch := n.Subscribe("stream-pub-test")
	defer n.Unsubscribe("stream-pub-test", ch)

	rr := postJSON(t, e, "/index/hook/on_stream_changed", gin.H{
		"app":    "rtp",
		"stream": "stream-pub-test",
		"schema": "rtsp",
		"regist": true,
	})
	if rr.Code != 200 {
		t.Fatalf("hook 应 200,实际 %d", rr.Code)
	}
	select {
	case <-ch:
	case <-time.After(200 * time.Millisecond):
		t.Error("regist=true 应触发 notifier.Publish")
	}
}

func TestHookLifecycleRecorderReceivesStreamAndFlowFacts(t *testing.T) {
	recorder := &mockHookLifecycleRecorder{}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetLifecycleRecorder(recorder)
	e := newHookEngine(t, h)

	postJSON(t, e, "/index/hook/on_stream_changed", gin.H{
		"app": "rtp", "stream": "stream-life", "regist": true,
	})
	postJSON(t, e, "/index/hook/on_flow_report", gin.H{
		"app": "rtp", "stream": "stream-life", "totalBytes": 1024,
	})

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.events) != 2 {
		t.Fatalf("lifecycle event count=%d, want 2", len(recorder.events))
	}
	if recorder.events[0].EventName != play.EventHookStreamRegistered || recorder.events[1].EventName != play.EventHookFlowReported {
		t.Fatalf("unexpected lifecycle events: %+v", recorder.events)
	}
	if recorder.events[0].EventID != "" || recorder.events[1].EventID != "" {
		t.Fatal("hook event id must be assigned only after a lifecycle is matched")
	}
}

// TestHookOnStreamChangedRegistFalseNoPublish T7 兼测: regist=false 不发 Publish
func TestHookOnStreamChangedRegistFalseNoPublish(t *testing.T) {
	n := stream.NewNotifier()
	h := handler.NewHookController(n)
	e := newHookEngine(t, h)

	ch := n.Subscribe("stream-unreg")
	defer n.Unsubscribe("stream-unreg", ch)

	rr := postJSON(t, e, "/index/hook/on_stream_changed", gin.H{
		"app": "rtp", "stream": "stream-unreg", "regist": false,
	})
	if rr.Code != 200 {
		t.Fatal("hook 应 200")
	}
	select {
	case <-ch:
		t.Error("regist=false 不应触发 Publish")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestHookOnStreamChangedDispatchesObserverAsynchronously(t *testing.T) {
	observer := &mockStreamObserver{received: make(chan struct{}), release: make(chan struct{})}
	h := handler.NewHookController(stream.NewNotifier())
	h.SetStreamObserver(observer)
	e := newHookEngine(t, h)

	start := time.Now()
	rr := postJSON(t, e, "/index/hook/on_stream_changed", gin.H{
		"app": "rtp", "stream": "stream-recording", "regist": true,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("hook 应 200,实际 %d", rr.Code)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("hook 不应同步等待录像对账")
	}
	select {
	case <-observer.received:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("应异步投递 stream observer")
	}
	close(observer.release)
}

func waitInt32(c *atomic.Int32, target int32, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if c.Load() >= target {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return c.Load() >= target
}

// mockPushIngestKeepAlive 只回答「这路 app/stream 是不是登记过的推流接入」。
type mockPushIngestKeepAlive struct {
	keep   bool
	err    error
	nodeID int64
	app    string
	stream string
}

func (m *mockPushIngestKeepAlive) ShouldKeepOnNoneReader(_ context.Context, nodeID int64, app, stream string) (bool, error) {
	m.nodeID, m.app, m.stream = nodeID, app, stream
	return m.keep, m.err
}

// 推流接入的观众在平台外部，ZLM 看到的 reader 恒为 0。
// ⛔ 这里必须 close=false：否则对方推上来二十秒后就被 ZLM 踢掉，
//
//	现象是「推着推着就没了」，而列表里看不出任何异常。
func TestHookOnStreamNoneReaderKeepsRegisteredPushIngest(t *testing.T) {
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(&mockStopper{})
	// 通道级策略会判「关」，保流判定必须抢在它前面
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: true})
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	keepAlive := &mockPushIngestKeepAlive{keep: true}
	h.SetPushIngestKeepAlive(keepAlive)
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app": "live", "stream": "cam-1", "mediaServerId": "node-a",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("hook 应返 200,实际 %d", rr.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 hook 响应失败: %v", err)
	}
	if close, ok := body["close"].(bool); !ok || close {
		t.Fatalf("登记过的推流接入必须保流(close=false),实际 %v", body["close"])
	}
	// 判定必须按节点 + app/stream 精确问，否则同一路流在别的节点上的配置会被套用
	if keepAlive.nodeID != 22 || keepAlive.app != "live" || keepAlive.stream != "cam-1" {
		t.Fatalf("保流判定参数不对: node=%d app=%s stream=%s", keepAlive.nodeID, keepAlive.app, keepAlive.stream)
	}
}

// 未登记的流不归推流接入管，必须落回原有策略（默认关），否则等于给所有推流开后门。
func TestHookOnStreamNoneReaderIgnoresUnregisteredPush(t *testing.T) {
	h := handler.NewHookController(stream.NewNotifier())
	h.SetPlayStopper(&mockStopper{})
	h.SetNoneReaderPolicy(&mockNoneReaderPolicy{close: true})
	h.SetMultiNode(mockNodeResolver{uuid: "node-a", nodeID: 22}, nil)
	h.SetPushIngestKeepAlive(&mockPushIngestKeepAlive{keep: false})
	e := newHookEngine(t, h)

	rr := postJSON(t, e, "/index/hook/on_stream_none_reader", gin.H{
		"app": "live", "stream": "unknown", "mediaServerId": "node-a",
	})
	var body map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 hook 响应失败: %v", err)
	}
	if close, ok := body["close"].(bool); !ok || !close {
		t.Fatalf("未登记的推流应沿用原策略(close=true),实际 %v", body["close"])
	}
}
