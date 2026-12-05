package controllers

import (
	"context"
	"errors"
	"net/http"
	"uvplatform.com/uvp-gb28181/app/utils/response"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/controllers"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/streammonitor"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

type StreamMonitorService interface {
	Get(context.Context, string) (*streammonitor.Snapshot, error)
	// GetApp 读指定应用下的流：拉流代理在 pull 应用下，点播在 rtp 下。
	GetApp(context.Context, string, string) (*streammonitor.Snapshot, error)
}

type StreamMonitorController struct {
	controllers.Common
	service StreamMonitorService
	dbFunc  func() *gorm.DB
}

func NewStreamMonitorController(service StreamMonitorService) *StreamMonitorController {
	return &StreamMonitorController{service: service, dbFunc: func() *gorm.DB { return app.DB() }}
}

func (c *StreamMonitorController) SetDB(dbFunc func() *gorm.DB) { c.dbFunc = dbFunc }

func (c *StreamMonitorController) Get(ctx *gin.Context) {
	if c.service == nil {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "流概况服务未装配"})
		return
	}
	streamID := ctx.Param("streamId")
	if streamID == "" {
		c.FailAndAbort(ctx, "streamId 不能为空", nil)
		return
	}
	var channel gbmodels.GbChannel
	result := c.dbFunc().WithContext(ctx.Request.Context()).
		Scopes(ownerDeptScope(ctx)).
		Select("id, stream_id, current_ssrc").
		Where("stream_id = ?", streamID).
		Limit(1).
		Find(&channel)
	if result.Error != nil {
		c.FailAndAbort(ctx, "查询流失败", result.Error)
		return
	}
	if result.RowsAffected == 0 {
		// Older playback responses exposed the SSRC as streamId. Resolve that
		// legacy identifier to the channel's canonical stream ID before asking
		// the media service for its snapshot.
		channel = gbmodels.GbChannel{}
		result = c.dbFunc().WithContext(ctx.Request.Context()).
			Scopes(ownerDeptScope(ctx)).
			Select("id, stream_id, current_ssrc").
			Where("current_ssrc = ?", streamID).
			Limit(1).
			Find(&channel)
		if result.Error != nil {
			c.FailAndAbort(ctx, "查询流失败", result.Error)
			return
		}
		if result.RowsAffected == 0 {
			// 拉流代理的流不在 gb_channel 里（它由接入管理创建，app=pull）。
			// 播放控制台在代理模式下同样要读概况，所以这里补一次代理表查询；
			// 两张表都没有才是真的「流不存在」。
			var proxy gbmodels.GbZLMPullProxy
			proxyResult := c.dbFunc().WithContext(ctx.Request.Context()).
				Select("id").
				Where("app = ? AND stream = ?", pullProxyApp, streamID).
				Limit(1).
				Find(&proxy)
			if proxyResult.Error != nil {
				c.FailAndAbort(ctx, "查询流失败", proxyResult.Error)
				return
			}
			if proxyResult.RowsAffected == 0 {
				c.FailAndAbort(ctx, "流不存在", nil)
				return
			}
			// 代理没有通道记录，canonicalStreamID 就是 stream 本身；应用名固定 pull。
			c.respondMonitor(ctx, pullProxyApp, streamID)
			return
		}
	}

	canonicalStreamID := channel.StreamID
	if canonicalStreamID == "" {
		canonicalStreamID = streamID
	}
	c.respondMonitor(ctx, streammonitor.DefaultAppName, canonicalStreamID)
}

// respondMonitor 取流概况并回包。通道流与拉流代理共用这一段：
// 两者的差别只在「哪个表证明这条流存在」，问媒体节点的方式完全一样。
func (c *StreamMonitorController) respondMonitor(ctx *gin.Context, appName, canonicalStreamID string) {
	snapshot, err := c.service.GetApp(ctx.Request.Context(), appName, canonicalStreamID)
	if errors.Is(err, streammonitor.ErrStreamOffline) {
		response.SetBusinessResult(ctx, 1, false)
		ctx.JSON(http.StatusNotFound, gin.H{"code": 1, "message": "流已离线"})
		return
	}
	if errors.Is(err, streammonitor.ErrNodeUnavailable) {
		response.SetBusinessResult(ctx, 503, false)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "媒体节点不可达"})
		return
	}
	if err != nil {
		c.FailAndAbort(ctx, "获取流概况失败", err)
		return
	}
	c.Success(ctx, snapshot)
}
