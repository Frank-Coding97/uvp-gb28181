package controllers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"uvplatform.com/uvp-gb28181/app/utils/response"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/controllers"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/streamprobe"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

type StreamProbeTaskService interface {
	Create(context.Context, string, int) (*streamprobe.Task, error)
	CreateApp(context.Context, string, string, int) (*streamprobe.Task, error)
	Get(context.Context, string) (*streamprobe.Task, error)
}

type streamProbeRequest struct {
	DurationMS *int `json:"durationMs"`
	// App 是 ZLM 应用名：国标点播省略（默认 rtp），拉流代理传 pull。
	App string `json:"app"`
}

// pullProxyApp 是拉流代理在 ZLM 上的应用名（与 zlm.PullProxyApp 一致）。
// 探针与流概况两个接口都要靠它区分「点播流」和「代理流」。
const pullProxyApp = "pull"

type StreamProbeController struct {
	controllers.Common
	service StreamProbeTaskService
	dbFunc  func() *gorm.DB
}

func NewStreamProbeController(service StreamProbeTaskService) *StreamProbeController {
	return &StreamProbeController{service: service, dbFunc: func() *gorm.DB { return app.DB() }}
}

func (c *StreamProbeController) SetDB(dbFunc func() *gorm.DB) { c.dbFunc = dbFunc }

func (c *StreamProbeController) Run(ctx *gin.Context) {
	if c.service == nil {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "视频探针服务未装配"})
		return
	}
	streamID := ctx.Param("streamId")
	durationMS := streamprobe.DefaultDurationMS
	var request streamProbeRequest
	if err := ctx.ShouldBindJSON(&request); err != nil && !errors.Is(err, io.EOF) {
		c.Fail(ctx, "视频探针参数不合法", err, http.StatusBadRequest)
		return
	}
	if request.DurationMS != nil {
		durationMS = *request.DurationMS
	}
	if !streamprobe.IsSupportedDuration(durationMS) {
		c.Fail(ctx, "durationMs 仅支持 3000、10000 或 60000", nil, http.StatusBadRequest)
		return
	}
	app := strings.TrimSpace(request.App)
	if app == "" {
		app = streamprobe.DefaultApp
	}
	if ok, err := c.streamVisible(ctx, app, streamID); err != nil {
		c.FailAndAbort(ctx, "查询流失败", err)
		return
	} else if !ok {
		c.FailAndAbort(ctx, "流不存在", nil)
		return
	}
	task, err := c.service.CreateApp(ctx.Request.Context(), app, streamID, durationMS)
	if err != nil {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "视频探针队列不可用"})
		return
	}
	response.SetBusinessResult(ctx, 0, true)
	ctx.JSON(http.StatusAccepted, gin.H{"code": 0, "message": "", "data": task})
}

func (c *StreamProbeController) Get(ctx *gin.Context) {
	if c.service == nil {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "视频探针队列未装配"})
		return
	}
	task, err := c.service.Get(ctx.Request.Context(), ctx.Param("operationId"))
	if errors.Is(err, streamprobe.ErrTaskNotFound) {
		response.SetBusinessResult(ctx, 404, false)
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "探针任务不存在"})
		return
	}
	if err != nil {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "视频探针队列不可用"})
		return
	}
	// 复查归属：任务在队列里跑完之前，流可能已经被删除或转走。
	if ok, err := c.streamVisible(ctx, task.App, task.StreamID); err != nil {
		c.FailAndAbort(ctx, "查询流失败", err)
		return
	} else if !ok {
		response.SetBusinessResult(ctx, 404, false)
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "探针任务不存在"})
		return
	}
	response.SetBusinessResult(ctx, 0, true)
	ctx.JSON(http.StatusOK, gin.H{"code": 0, "message": "", "data": task})
}

// streamVisible 判断流是否属于调用方可见的资源。
//
// 两类流的归属表不同：
//   - 国标点播流（rtp）落在 `gb_channel`，沿用设备数据范围（部门归属）过滤；
//   - 拉流代理（pull）落在 `gb_zlm_pull_proxy`，该表没有部门列，按「配置存在即可」
//     判定 —— 列表与增删改本身已由拉流代理的菜单权限把住。
//
// ⛔ 不能只按 stream 查：两张表都可能存在同 ID 的流，放行错表等于越权探测别人的流。
func (c *StreamProbeController) streamVisible(ctx *gin.Context, app, streamID string) (bool, error) {
	switch app {
	case streamprobe.DefaultApp:
		var channel gbmodels.GbChannel
		result := c.dbFunc().WithContext(ctx.Request.Context()).Scopes(ownerDeptScope(ctx)).Select("id").Where("stream_id = ?", streamID).Limit(1).Find(&channel)
		if result.Error != nil {
			return false, result.Error
		}
		return result.RowsAffected > 0, nil
	case pullProxyApp:
		var proxy gbmodels.GbZLMPullProxy
		result := c.dbFunc().WithContext(ctx.Request.Context()).Select("id").Where("app = ? AND stream = ?", pullProxyApp, streamID).Limit(1).Find(&proxy)
		if result.Error != nil {
			return false, result.Error
		}
		return result.RowsAffected > 0, nil
	default:
		return false, nil
	}
}
