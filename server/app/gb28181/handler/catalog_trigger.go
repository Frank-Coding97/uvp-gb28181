package handler

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalogprogress"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
	"uvplatform.com/uvp-gb28181/app/gb28181/uac"
	"uvplatform.com/uvp-gb28181/app/global/app"

	"go.uber.org/zap"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
)

// CatalogTrigger 设备首次注册或从离线恢复后触发 Catalog 查询的能力(便于注入与测试)
// transport 需匹配设备注册时的传输协议(UDP/TCP),空值兜底 UDP
type CatalogTrigger interface {
	Trigger(ctx context.Context, deviceID, dest, transport string)
}

// uacCatalogTrigger 默认实现:用 UAC 发 MESSAGE(承载 Catalog Query XML)
type uacCatalogTrigger struct {
	uac catalogMessageSender
}

type catalogMessageSender interface {
	SendMessage(context.Context, string, string, string, []byte) error
}

// Automatic and manual triggers are separate instances and share one sequence.
var catalogQuerySN atomic.Uint64

func init() {
	catalogQuerySN.Store(uint64(time.Now().UnixNano() % 999999))
}

// NewUACCatalogTrigger 包装 UAC 为 CatalogTrigger
func NewUACCatalogTrigger(u *uac.UAC) CatalogTrigger {
	if u == nil {
		return &uacCatalogTrigger{}
	}
	return &uacCatalogTrigger{uac: u}
}

// Trigger 异步向设备发 Catalog 查询(失败仅记日志,不阻塞注册响应)
func (t *uacCatalogTrigger) Trigger(ctx context.Context, deviceID, dest, transport string) {
	if t.uac == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	scope := context.WithoutCancel(ctx)
	tracker := catalogprogress.Default
	unlock := tracker.LockDevice(deviceID)
	sn := int(catalogQuerySN.Add(1)%999999 + 1)
	tracker.BeginQuery(deviceID, sn, catalogprogress.OperationIDFromContext(scope))
	unlock()
	fail := func(err error) {
		release := tracker.LockDevice(deviceID)
		defer release()
		tracker.FailQuery(deviceID, sn, err)
	}
	if !app.BackgroundWork.Go(func() {
		logger := app.Log(scope).Named("gb28181.catalog")
		body, err := manscdp.BuildCatalogQuery(deviceID, sn)
		if err != nil {
			fail(err)
			logger.Warn("Catalog 查询 XML 构造失败", zap.String("event", "gb28181.catalog.query_build_failed"), zap.String("device_id", deviceID), logging.Error(err))
			return
		}
		if err := t.uac.SendMessage(scope, deviceID, dest, transport, body); err != nil {
			fail(err)
			logger.Warn("Catalog 查询发送失败", zap.String("event", "gb28181.catalog.query_send_failed"),
				zap.String("device_id", deviceID), zap.String("destination", dest),
				zap.String("transport", transport), logging.Error(err))
			return
		}
		logger.Info("Catalog 查询已发出", zap.String("event", "gb28181.catalog.query_sent"),
			zap.String("device_id", deviceID), zap.String("transport", transport), zap.Int("sn", sn))
	}) {
		fail(errors.New("后台任务已停止，未发送 Catalog 查询"))
	}
}
