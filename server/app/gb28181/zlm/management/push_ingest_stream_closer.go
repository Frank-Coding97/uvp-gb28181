package management

import (
	"context"
	"errors"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
)

// NodePushIngestCloser 通过节点执行器调用 ZLM 的 close_streams。
//
// 复用 NodeExecutor 而不是自己 NewClientForNode：节点的启用状态、访问密钥、
// 超时都由执行器统一管，绕过它等于在别处复制一份节点解析逻辑。
type NodePushIngestCloser struct {
	executor *NodeExecutor
}

func NewNodePushIngestCloser(executor *NodeExecutor) *NodePushIngestCloser {
	if executor == nil {
		return nil
	}
	return &NodePushIngestCloser{executor: executor}
}

// CloseAppStream 按 app + stream 强制关流。
//
// ⛔ 不传 schema：同一路推流在 ZLM 里会同时存在 rtmp / flv / hls 多条记录，
// 只按 rtmp 关会留下转封装出来的那几条，从播放侧看流还在，等于没断干净。
// ⛔ force=1：推流方还连着的时候不带 force 是关不掉的。
func (c *NodePushIngestCloser) CloseAppStream(ctx context.Context, nodeID int64, app, stream string) (int, error) {
	if c == nil || c.executor == nil {
		return 0, errors.New("push ingest stream closer is not configured")
	}
	closed := 0
	err := c.executor.ExecuteWrite(ctx, nodeID, func(ctx context.Context, client *zlm.Client) error {
		count, err := client.CloseStreams(ctx, map[string]string{
			"vhost":  "__defaultVhost__",
			"app":    app,
			"stream": stream,
			"force":  "1",
		})
		if err != nil {
			return err
		}
		closed = count
		return nil
	})
	if err != nil {
		return 0, err
	}
	return closed, nil
}
