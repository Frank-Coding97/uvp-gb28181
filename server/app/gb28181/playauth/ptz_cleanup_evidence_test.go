package playauth

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func seedQuiescedPTZ(t *testing.T, db *gorm.DB, store *DeviceOperationIntentStore, n int) gbmodels.GbPTZOperation {
	t.Helper()
	id := intentIdentity(n)
	id.Kind = "ptz"
	deadline := time.Now().Add(time.Minute)
	op, err := store.ReservePTZOperation(context.Background(), id, gbmodels.GbPTZOperation{
		OperationID: fmt.Sprintf("cleanup-ptz-%d", n), IdempotencyKey: fmt.Sprintf("cleanup-ptz-%d", n),
		DeviceID: uint(id.DevicePK), DeviceCode: id.DeviceCode, ChannelID: uint(id.TargetPK), ChannelCode: id.TargetCode,
		TargetScope: "channel", TargetCode: id.TargetCode, CmdType: "ConfigDownload", Action: "refresh_device_configs",
		Status: gbmodels.PTZOperationQueued, ResponseRequired: true, MaxAttempts: 3, QueueDeadlineAt: &deadline, SN: n,
	})
	require.NoError(t, err)
	attempt, err := store.ClaimPTZAttempt(context.Background(), id, op.ID, 0, time.Now())
	require.NoError(t, err)
	ended := attempt.StartedAt.Add(time.Millisecond)
	require.NoError(t, db.Model(&gbmodels.GbPTZOperationAttempt{}).Where("id=?", attempt.ID).
		Updates(map[string]any{"status": gbmodels.PTZOperationAttemptSent, "local_quiesced_at": ended}).Error)
	require.NoError(t, db.Model(&op).Updates(map[string]any{
		"status": gbmodels.PTZOperationAccepted, "completed_at": ended, "next_attempt_at": nil,
	}).Error)
	return op
}

func TestPTZCleanupRequiresCompleteBoundEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  string
		pending bool
	}{
		{name: "accepted query"},
		{name: "rejected", mutate: "UPDATE gb_ptz_operation SET status='rejected'"},
		{name: "timeout with sender returned", mutate: "UPDATE gb_ptz_operation SET status='timeout'"},
		{name: "unknown with sender returned", mutate: "UPDATE gb_ptz_operation SET status='unknown'"},
		{name: "one-way sent", mutate: "UPDATE gb_ptz_operation SET status='sent',response_required=0,completed_at=NULL"},
		{name: "still sending", mutate: "UPDATE gb_ptz_operation_attempt SET local_quiesced_at=NULL", pending: true},
		{name: "lease expiry is insufficient", mutate: "UPDATE gb_ptz_operation_attempt SET local_quiesced_at=NULL,lease_until=started_at", pending: true},
		{name: "dispatching status", mutate: "UPDATE gb_ptz_operation_attempt SET status='dispatching'", pending: true},
		{name: "queued", mutate: "UPDATE gb_ptz_operation SET status='queued'", pending: true},
		{name: "waiting for response", mutate: "UPDATE gb_ptz_operation SET status='sent',completed_at=NULL", pending: true},
		{name: "pending retry", mutate: "UPDATE gb_ptz_operation SET next_attempt_at=completed_at", pending: true},
		{name: "missing completion", mutate: "UPDATE gb_ptz_operation SET completed_at=NULL", pending: true},
		{name: "wrong device", mutate: "UPDATE gb_ptz_operation SET device_id=2", pending: true},
		{name: "wrong epoch", mutate: "UPDATE gb_ptz_operation SET device_epoch=2", pending: true},
		{name: "wrong target", mutate: "UPDATE gb_ptz_operation SET target_code='34020000001320000099'", pending: true},
		{name: "wrong SN", mutate: "UPDATE gb_ptz_operation_attempt SET sn=999", pending: true},
		{name: "missing sender identity", mutate: "UPDATE gb_ptz_operation_attempt SET owner_run_id=NULL", pending: true},
		{name: "invalid exit time", mutate: "UPDATE gb_ptz_operation_attempt SET local_quiesced_at='1970-01-01 00:00:00'", pending: true},
		{name: "missing attempt", mutate: "DELETE FROM gb_ptz_operation_attempt", pending: true},
		{name: "missing earlier attempt", mutate: "UPDATE gb_ptz_operation SET attempt=2", pending: true},
		{name: "wrong attempt number", mutate: "UPDATE gb_ptz_operation_attempt SET attempt_no=2", pending: true},
		{name: "missing business row", mutate: "DELETE FROM gb_ptz_operation", pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, store := newIntentFixture(t)
			require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
			seedQuiescedPTZ(t, f.db, store, 1)
			if tc.mutate != "" {
				require.NoError(t, f.db.Exec(tc.mutate).Error)
			}
			require.NoError(t, f.db.Exec("UPDATE gb_device SET access_epoch=2 WHERE id=1").Error)
			pending, err := store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
			require.NoError(t, err)
			require.Equal(t, tc.pending, pending)
			var parent DeviceOperationIntent
			require.NoError(t, f.db.First(&parent).Error)
			require.Equal(t, IntentDispatched, parent.State, "dispatch audit must remain intact")
		})
	}
}

func TestPTZCleanupScansPastSettledPage(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	for n := 1; n <= 51; n++ {
		seedQuiescedPTZ(t, f.db, store, n)
	}
	require.NoError(t, f.db.Exec("UPDATE gb_device SET access_epoch=2 WHERE id=1").Error)
	pending, err := store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.NoError(t, err)
	require.False(t, pending, "completed PTZ pages must not permanently gate playback")
	// Even an operation on the second page still blocks if an earlier sender
	// has not returned. A second attempt is not evidence for the first one.
	require.NoError(t, f.db.Exec("UPDATE gb_ptz_operation_attempt SET local_quiesced_at=NULL WHERE sn=51").Error)
	pending, err = store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.NoError(t, err)
	require.True(t, pending)
}

func TestPTZCleanupStorageFailureStaysClosed(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	seedQuiescedPTZ(t, f.db, store, 1)
	require.NoError(t, f.db.Exec("UPDATE gb_device SET access_epoch=2 WHERE id=1").Error)
	require.NoError(t, f.db.Exec("DROP TABLE gb_ptz_operation_attempt").Error)
	_, err := store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.Error(t, err, "missing evidence must not open the gate")
}

func TestPTZCleanupChecksEveryAttemptAndPreservesMediaBlockers(t *testing.T) {
	f, store := newIntentFixture(t)
	require.NoError(t, f.db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	op := seedQuiescedPTZ(t, f.db, store, 1)
	var second gbmodels.GbPTZOperationAttempt
	require.NoError(t, f.db.First(&second).Error)
	second.ID, second.AttemptNo = 0, 2
	require.NoError(t, f.db.Create(&second).Error)
	require.NoError(t, f.db.Model(&op).Update("attempt", 2).Error)
	require.NoError(t, f.db.Exec("UPDATE gb_device SET access_epoch=2 WHERE id=1").Error)
	pending, err := store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.NoError(t, err)
	require.False(t, pending)
	require.NoError(t, f.db.Exec("UPDATE gb_ptz_operation_attempt SET local_quiesced_at=NULL WHERE attempt_no=1").Error)
	pending, err = store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.NoError(t, err)
	require.True(t, pending, "a returned second attempt cannot cover an earlier sender")
	require.NoError(t, f.db.Exec("UPDATE gb_ptz_operation_attempt SET local_quiesced_at=? WHERE attempt_no=1", second.LocalQuiescedAt).Error)
	var parent DeviceOperationIntent
	require.NoError(t, f.db.First(&parent).Error)
	parent.OperationID, parent.Kind = fmt.Sprintf("%032x", 2), "live"
	require.NoError(t, f.db.Create(&parent).Error)
	pending, err = store.HasUnsettledBefore(context.Background(), cleanupDeviceA, 2)
	require.NoError(t, err)
	require.True(t, pending, "PTZ completion must not bypass media cleanup")
}
