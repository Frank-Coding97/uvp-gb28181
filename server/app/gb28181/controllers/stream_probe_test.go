package controllers_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/streamprobe"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

type fakeProbeService struct {
	calls      int
	durationMS []int
	apps       []string
	tasks      map[string]*streamprobe.Task
	err        error
}

func (f *fakeProbeService) Create(_ context.Context, streamID string, durationMS int) (*streamprobe.Task, error) {
	return f.CreateApp(context.Background(), streamprobe.DefaultApp, streamID, durationMS)
}

func (f *fakeProbeService) CreateApp(_ context.Context, app, streamID string, durationMS int) (*streamprobe.Task, error) {
	f.calls++
	f.durationMS = append(f.durationMS, durationMS)
	f.apps = append(f.apps, app)
	if f.err != nil {
		return nil, f.err
	}
	return &streamprobe.Task{OperationID: "probe-op-1", App: app, StreamID: streamID, DurationMS: durationMS, Status: streamprobe.TaskQueued}, nil
}

func (f *fakeProbeService) Get(_ context.Context, operationID string) (*streamprobe.Task, error) {
	if f.err != nil {
		return nil, f.err
	}
	if task := f.tasks[operationID]; task != nil {
		return task, nil
	}
	return nil, streamprobe.ErrTaskNotFound
}

func TestStreamProbeControllerScopesStream(t *testing.T) {
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "d", ChannelID: "c", StreamID: "hidden", OwnerDeptID: 20}).Error)
	service := &fakeProbeService{}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.POST("/stream-probes/:streamId", controller.Run)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/stream-probes/hidden", nil))
	require.Equal(t, 0, service.calls)
	require.Equal(t, "流不存在", unmarshal(t, recorder)["message"])
}

func TestStreamProbeControllerAcceptsSupportedDurationAndDefaults(t *testing.T) {
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "d", ChannelID: "c", StreamID: "visible", OwnerDeptID: 10}).Error)
	service := &fakeProbeService{}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.POST("/stream-probes/:streamId", controller.Run)

	for _, test := range []struct {
		name string
		body string
		want int
	}{
		{name: "default", body: "", want: streamprobe.DefaultDurationMS},
		{name: "three seconds", body: `{"durationMs":3000}`, want: 3000},
		{name: "ten seconds", body: `{"durationMs":10000}`, want: 10000},
		{name: "sixty seconds", body: `{"durationMs":60000}`, want: 60000},
	} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/stream-probes/visible", bytes.NewBufferString(test.body))
		if test.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusAccepted, recorder.Code, test.name)
		require.Equal(t, test.want, service.durationMS[len(service.durationMS)-1], test.name)
	}
}

func TestStreamProbeControllerGetRechecksStreamScope(t *testing.T) {
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "d", ChannelID: "c", StreamID: "hidden", OwnerDeptID: 20}).Error)
	service := &fakeProbeService{tasks: map[string]*streamprobe.Task{
		"probe-op-1": {OperationID: "probe-op-1", StreamID: "hidden", DurationMS: 3000, Status: streamprobe.TaskCompleted},
	}}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.GET("/stream-probes/operations/:operationId", controller.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/stream-probes/operations/probe-op-1", nil))
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestStreamProbeControllerRejectsUnsupportedDuration(t *testing.T) {
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "d", ChannelID: "c", StreamID: "visible", OwnerDeptID: 10}).Error)
	service := &fakeProbeService{}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.POST("/stream-probes/:streamId", controller.Run)

	for _, body := range []string{`{"durationMs":0}`, `{"durationMs":5000}`, `{"durationMs":60001}`, `{invalid`} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/stream-probes/visible", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusBadRequest, recorder.Code, body)
	}
	require.Equal(t, 0, service.calls)
}

func TestStreamProbeControllerAcceptsPullProxyStream(t *testing.T) {
	db := newScopedDeviceDB(t)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbZLMPullProxy{}))
	require.NoError(t, db.Create(&gbmodels.GbZLMPullProxy{NodeID: 1, App: "pull", Stream: "pull_abc", SourceURL: "rtsp://x"}).Error)
	service := &fakeProbeService{}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.POST("/stream-probes/:streamId", controller.Run)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/stream-probes/pull_abc", bytes.NewBufferString(`{"app":"pull","durationMs":3000}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusAccepted, recorder.Code)
	require.Equal(t, 1, service.calls)
	require.Equal(t, []string{"pull"}, service.apps)
}

func TestStreamProbeControllerRejectsPullAppForPointcastStream(t *testing.T) {
	// 点播流存在、拉流代理表里没有同 ID 的记录：换 app 不能绕过归属校验。
	db := newScopedDeviceDB(t)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbZLMPullProxy{}))
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "d", ChannelID: "c", StreamID: "visible", OwnerDeptID: 10}).Error)
	service := &fakeProbeService{}
	controller := gbcontrollers.NewStreamProbeController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()
	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.POST("/stream-probes/:streamId", controller.Run)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/stream-probes/visible", bytes.NewBufferString(`{"app":"pull"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)

	require.Equal(t, 0, service.calls)
	require.Equal(t, "流不存在", unmarshal(t, recorder)["message"])
}

func TestStreamProbeControllerReturns503WhenUnconfigured(t *testing.T) {
	controller := gbcontrollers.NewStreamProbeController(nil)
	router := gin.New()
	router.POST("/stream-probes/:streamId", controller.Run)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/stream-probes/stream", nil))
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}
