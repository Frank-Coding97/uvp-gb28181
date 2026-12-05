package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/streammonitor"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/response"
)

type fakeStreamMonitor struct {
	calls     int
	streamIDs []string
	apps      []string
}

func (f *fakeStreamMonitor) Get(ctx context.Context, streamID string) (*streammonitor.Snapshot, error) {
	return f.GetApp(ctx, streammonitor.DefaultAppName, streamID)
}

func (f *fakeStreamMonitor) GetApp(_ context.Context, appName, streamID string) (*streammonitor.Snapshot, error) {
	f.calls++
	f.streamIDs = append(f.streamIDs, streamID)
	f.apps = append(f.apps, appName)
	return &streammonitor.Snapshot{StreamID: "dept10-stream", Status: streammonitor.StatusOnline}, nil
}

func TestStreamMonitorControllerHidesOtherDepartmentStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{DeviceID: "device", ChannelID: "channel", StreamID: "dept20-stream", OwnerDeptID: 20}).Error)
	service := &fakeStreamMonitor{}
	controller := gbcontrollers.NewStreamMonitorController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()

	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.GET("/play/:streamId/monitor", controller.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/play/dept20-stream/monitor", nil))

	require.Equal(t, 0, service.calls)
	require.Equal(t, "流不存在", unmarshal(t, recorder)["message"])
}

func TestStreamMonitorControllerReturns503WhenUnconfigured(t *testing.T) {
	controller := gbcontrollers.NewStreamMonitorController(nil)
	router := gin.New()
	router.GET("/play/:streamId/monitor", controller.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/play/stream/monitor", nil))
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
}

func TestStreamMonitorControllerResolvesLegacySSRCToCanonicalStreamID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbChannel{
		DeviceID:    "device",
		ChannelID:   "channel",
		StreamID:    "device_channel",
		CurrentSSRC: "0100000001",
		OwnerDeptID: 10,
	}).Error)
	service := &fakeStreamMonitor{}
	controller := gbcontrollers.NewStreamMonitorController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()

	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.GET("/play/:streamId/monitor", controller.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/play/0100000001/monitor", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, []string{"device_channel"}, service.streamIDs)
}

// 拉流代理的流不在 gb_channel 里，但播放控制台在代理模式下同样要读概况。
func TestStreamMonitorControllerAcceptsPullProxyStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newScopedDeviceDB(t)
	seedDeptScopedUser(t, db, 100, 10)
	require.NoError(t, db.Create(&gbmodels.GbZLMPullProxy{NodeID: 1, App: "pull", Stream: "pull_abc", SourceURL: "rtsp://x"}).Error)
	service := &fakeStreamMonitor{}
	controller := gbcontrollers.NewStreamMonitorController(service)
	controller.SetDB(func() *gorm.DB { return db })
	app.Response = response.NewResponseHandler()

	router := gin.New()
	router.Use(gin.Recovery(), withClaims(100))
	router.GET("/play/:streamId/monitor", controller.Get)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/play/pull_abc/monitor", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, []string{"pull_abc"}, service.streamIDs)
	require.Equal(t, []string{"pull"}, service.apps)
}
