package assign

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/devicecleanup"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
)

type transferLiveMedia struct{}

func (transferLiveMedia) SettleDeviceBefore(context.Context, string, int64) error { return nil }

type transferStreams struct{}

func (transferStreams) ListPlayingChannels(context.Context) (gbmodels.GbChannelList, error) {
	return nil, nil
}

// Reproduce IKZELI with the real assignment, authorization and reconciliation
// stores. Only external live-media drainage is simulated; the historical PTZ
// parent, business row and all sender-exit evidence are actually persisted.
func TestAssignmentPlaybackRecoversWithHistoricalPTZ(t *testing.T) {
	ctx := context.Background()
	db := newAssignTestDB(t)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbPTZOperation{}, &gbmodels.GbPTZOperationAttempt{}))
	device := seedAssignedDeviceWithCode(t, db, "34020000002000000001")
	service := newTestAssignService(db, validatorVisibleDept1)
	security := playauth.NewDeviceSecurityStore(db)
	intents := playauth.NewDeviceOperationIntentStore(db)
	cleanup := playauth.NewDeviceCleanupStore(db)
	reconciler, err := devicecleanup.New(cleanup, intents, transferLiveMedia{}, transferStreams{})
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Millisecond)
	parentID := "11111111111111111111111111111111"
	parent := playauth.DeviceOperationIntent{
		DeviceOperationIntentIdentity: playauth.DeviceOperationIntentIdentity{
			OperationID: parentID, DevicePK: int64(device.ID), DeviceCode: device.DeviceID,
			DeviceEpoch: 1, TargetScope: "device", TargetPK: int64(device.ID), TargetCode: device.DeviceID, Kind: "ptz",
		},
		ContractVersion: 1, State: playauth.IntentDispatched, RowVersion: 2,
		CreatedAt: now, UpdatedAt: now, DispatchStartedAt: &now,
	}
	require.NoError(t, db.Create(&parent).Error)
	op := gbmodels.GbPTZOperation{
		OperationID: "historical-config", IdempotencyKey: "historical-config", DeviceID: device.ID, DeviceCode: device.DeviceID,
		DeviceEpoch: &parent.DeviceEpoch, DeviceIntentID: &parentID, TargetScope: "device", TargetCode: device.DeviceID,
		CmdType: "ConfigDownload", Action: "refresh_device_configs", Status: gbmodels.PTZOperationAccepted,
		Attempt: 1, MaxAttempts: 3, ResponseRequired: true, SN: 1, CompletedAt: &now,
	}
	require.NoError(t, db.Create(&op).Error)
	process, run := "22222222222222222222222222222222", "33333333333333333333333333333333"
	attempt := gbmodels.GbPTZOperationAttempt{
		OperationID: op.ID, AttemptNo: 1, SN: op.SN, Status: gbmodels.PTZOperationAttemptSent,
		StartedAt: now, LeaseUntil: now.Add(time.Second), OwnerProcessID: &process, OwnerRunID: &run,
	}
	require.NoError(t, db.Create(&attempt).Error)
	require.NoError(t, security.AuthorizeEpoch(ctx, device.DeviceID, 1))
	for i, target := range []uint{2, 1} {
		epoch := int64(i + 2)
		require.NoError(t, service.AssignOne(ctx, device.ID, target, []uint{1, 2}, true))
		require.ErrorIs(t, security.AuthorizeEpoch(ctx, device.DeviceID, epoch), playauth.ErrDeviceSecurityUnavailable)
		if i == 0 {
			stats, err := reconciler.Tick(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, stats.Pending, "business accepted alone cannot open the media gate")
			require.NoError(t, db.Model(&attempt).Update("local_quiesced_at", now).Error)
		}
		stats, err := reconciler.Tick(ctx)
		require.NoError(t, err)
		require.Equal(t, 1, stats.Completed)
		require.NoError(t, security.AuthorizeEpoch(ctx, device.DeviceID, epoch))
		require.ErrorIs(t, security.AuthorizeEpoch(ctx, device.DeviceID, epoch-1), playauth.ErrTokenRevoked)
	}
	require.NoError(t, db.First(&parent).Error)
	require.Equal(t, playauth.IntentDispatched, parent.State)
}
