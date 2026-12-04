package ptz

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

// 这条守卫锁的是「派发回写不能污染终态行」。
//
// 现场（2026-12-04 线上）：两条 PTZ 操作已经是 accepted + completed_at 齐备，
// 却残留了 next_attempt_at。设备清理证据 playauth.ptzSendersSettled 把它判成
// 「还要重发」，于是那台设备的 cleanup_completed_epoch 自 11-25 起一直推不上去：
// 该设备所有媒体操作 fail-closed，回放恢复 worker 每秒写一条 ERROR。
//
// 成因是发送侧回来写「下一次什么时候再发」时没带状态守卫 —— 设备应答先一步把行
// 推到终态并清了 next_attempt_at，随后被这次回写又填了回去。claimDue 只领
// queued/sent，所以这个值永远不会被消费，只会永久阻塞清理水位。
func TestPersistDispatchScheduleSkipsTerminalOperation(t *testing.T) {
	f := newSchedulerFixture(t, 1)
	now := time.Now().Truncate(time.Second)
	op := gbmodels.GbPTZOperation{
		OperationID: "dispatch-schedule", IdempotencyKey: "dispatch-schedule",
		DeviceID: 1, DeviceCode: "D", ChannelID: 1, ChannelCode: "C",
		CmdType: "DeviceControl", Action: "left", SN: 1,
		Status: gbmodels.PTZOperationQueued, Attempt: 1, MaxAttempts: 3,
		ResponseRequired: true, CreatedAt: now,
	}
	require.NoError(t, f.db.Create(&op).Error)
	timing := &schedulerSendTiming{
		startedAt:         now,
		deadline:          now.Add(5 * time.Second),
		transportDeadline: now.Add(5 * time.Second),
		nextAttempt:       ptrTime(now.Add(3 * time.Second)),
	}

	// queued：仍可能被 claimDue 领走，调度计划必须落库。
	require.NoError(t, persistDispatchSchedule(f.db, op.ID, op.Attempt, timing))
	loaded := loadDispatchSchedule(t, f, op.ID)
	require.NotNil(t, loaded.NextAttemptAt)
	require.NotNil(t, loaded.DispatchStartedAt)

	// accepted：设备应答已经把这行推到终态并清了 next_attempt_at，
	// 发送侧的迟到回写不能再把它填回去。
	completed := now.Add(time.Second)
	require.NoError(t, f.db.Model(&gbmodels.GbPTZOperation{}).Where("id = ?", op.ID).
		Updates(map[string]any{
			"status": gbmodels.PTZOperationAccepted, "completed_at": completed,
			"next_attempt_at": nil, "dispatch_started_at": nil, "transport_deadline_at": nil,
		}).Error)
	require.NoError(t, persistDispatchSchedule(f.db, op.ID, op.Attempt, timing))
	loaded = loadDispatchSchedule(t, f, op.ID)
	require.Nil(t, loaded.NextAttemptAt, "终态行不能留下永远不会被消费的 next_attempt_at")
	require.Nil(t, loaded.TransportDeadlineAt, "终态行不该再被排进发送队列")
	require.Nil(t, loaded.DispatchStartedAt)

	// unknown（传输结果不确定、由恢复路径重排）：仍属于「可以再发」，要写。
	require.NoError(t, f.db.Model(&gbmodels.GbPTZOperation{}).Where("id = ?", op.ID).
		Update("status", gbmodels.PTZOperationUnknown).Error)
	require.NoError(t, persistDispatchSchedule(f.db, op.ID, op.Attempt, timing))
	loaded = loadDispatchSchedule(t, f, op.ID)
	require.NotNil(t, loaded.NextAttemptAt)
}

// 旧 attempt 的迟到回写不能把新一轮的调度计划改掉。
func TestPersistDispatchScheduleIgnoresStaleAttempt(t *testing.T) {
	f := newSchedulerFixture(t, 1)
	now := time.Now().Truncate(time.Second)
	op := gbmodels.GbPTZOperation{
		OperationID: "dispatch-schedule-stale", IdempotencyKey: "dispatch-schedule-stale",
		DeviceID: 1, DeviceCode: "D", ChannelID: 1, ChannelCode: "C",
		CmdType: "DeviceControl", Action: "left", SN: 1,
		Status: gbmodels.PTZOperationQueued, Attempt: 2, MaxAttempts: 3,
		ResponseRequired: true, CreatedAt: now,
	}
	require.NoError(t, f.db.Create(&op).Error)
	timing := &schedulerSendTiming{startedAt: now, deadline: now.Add(time.Second),
		transportDeadline: now.Add(time.Second), nextAttempt: ptrTime(now.Add(time.Second))}
	require.NoError(t, persistDispatchSchedule(f.db, op.ID, 1, timing))
	require.Nil(t, loadDispatchSchedule(t, f, op.ID).NextAttemptAt)
}

func loadDispatchSchedule(t *testing.T, f *schedulerFixture, id uint) gbmodels.GbPTZOperation {
	t.Helper()
	var got gbmodels.GbPTZOperation
	require.NoError(t, f.db.First(&got, id).Error)
	return got
}

func ptrTime(value time.Time) *time.Time { return &value }
