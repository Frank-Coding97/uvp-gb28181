package catalogprogress

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestQueryAcceptsOnlyLatestPendingRequest(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	tracked, accepted := tracker.AcceptQuery("device", 1)
	require.False(t, tracked)
	require.True(t, accepted, "legacy unsolicited responses remain compatible")

	tracker.BeginQuery("device", 1, "")
	tracker.BeginQuery("device", 2, "")
	tracked, accepted = tracker.AcceptQuery("device", 1)
	require.True(t, tracked)
	require.False(t, accepted)
	_, accepted = tracker.AcceptQuery("device", 2)
	require.True(t, accepted)

	tracker.CompleteQuery("device", 2)
	_, accepted = tracker.AcceptQuery("device", 2)
	require.False(t, accepted, "completed snapshots cannot be replayed")
	_, accepted = tracker.AcceptQuery("device", 999)
	require.False(t, accepted, "unknown old SN cannot fall back to legacy ingest")
	require.Len(t, tracker.queries, 1, "only the latest tombstone is retained per device")
}

func TestQueryFailureAndTimeoutRejectLateResponses(t *testing.T) {
	for _, failure := range []string{"send failure", "timeout"} {
		t.Run(failure, func(t *testing.T) {
			tracker := NewTracker(time.Minute, time.Minute)
			operation := tracker.Start("device")
			tracker.BeginQuery("device", 7, operation.Snapshot.OperationID)
			switch failure {
			case "send failure":
				tracker.FailQuery("device", 7, errors.New("send failed"))
			case "timeout":
				tracker.queries["device"].expiresAt = time.Now().Add(-time.Second)
			}
			tracked, accepted := tracker.AcceptQuery("device", 7)
			require.True(t, tracked)
			require.False(t, accepted)
			progress, _ := tracker.Get(operation.Snapshot.OperationID)
			require.True(t, isTerminal(progress.Status))
		})
	}
}

func TestQuerySupersedesPreviousProgressAndIgnoresLateFailure(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	first := tracker.Start("device")
	tracker.BeginQuery("device", 1, first.Snapshot.OperationID)
	tracker.BeginQuery("device", 2, "")
	progress, _ := tracker.Get(first.Snapshot.OperationID)
	require.Equal(t, StatusFailed, progress.Status)
	tracker.FailQuery("device", 1, errors.New("late failure"))
	_, accepted := tracker.AcceptQuery("device", 2)
	require.True(t, accepted)
	tracker.CompleteQuery("device", 2)
	tracker.FailQuery("device", 2, errors.New("late failure after response"))
	require.False(t, tracker.queries["device"].pending)
}

func TestDeviceLockSerializesQueryRegistration(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	unlock := tracker.LockDevice("device")
	started := make(chan struct{})
	registered := make(chan struct{})
	go func() {
		close(started)
		release := tracker.LockDevice("device")
		defer release()
		tracker.BeginQuery("device", 8, "")
		close(registered)
	}()
	<-started
	select {
	case <-registered:
		t.Fatal("new query must not register during snapshot commit")
	default:
	}
	unlock()
	select {
	case <-registered:
	case <-time.After(time.Second):
		t.Fatal("device lock was not released")
	}
}

func TestQueryNotificationsPreserveLatestMembershipAndClearOnTerminal(t *testing.T) {
	tracker := NewTracker(time.Minute, time.Minute)
	tracker.BeginQuery("device", 7, "")
	tracker.RecordNotification("device", "added", true)
	tracker.RecordNotification("device", "removed", true)
	tracker.RecordNotification("device", "removed", false)
	tracker.RecordStatusNotification("device", "new-channel", ChannelStatusNotification{Event: "VLOST"})
	require.Equal(t, map[string]bool{"added": true, "removed": false}, tracker.Notifications("device", 7))
	require.Empty(t, tracker.Notifications("device", 8))
	require.Equal(t, map[string]ChannelStatusNotification{"new-channel": {Event: "VLOST"}}, tracker.StatusNotifications("device", 7))
	_, accepted := tracker.AcceptQuery("device", 7)
	require.True(t, accepted, "notifications must not invalidate the complete snapshot")
	tracker.CompleteQuery("device", 7)
	require.Empty(t, tracker.queries["device"].notifications)
	require.Empty(t, tracker.queries["device"].statuses)
	tracker.RecordNotification("device", "later", true)
	require.Empty(t, tracker.queries["device"].notifications)
	tracker.BeginQuery("device", 8, "")
	require.Empty(t, tracker.Notifications("device", 8))
}

func TestQueryPersistingStopsReceptionTimeout(t *testing.T) {
	for _, manual := range []bool{false, true} {
		tracker := NewTracker(time.Minute, time.Minute)
		operationID := ""
		if manual {
			operationID = tracker.Start("device").Snapshot.OperationID
		}
		tracker.BeginQuery("device", 7, operationID)
		tracker.Observe("device", 7, 1, 1, true)
		require.True(t, tracker.queries["device"].expiresAt.IsZero())
		if manual {
			tracker.timeoutOperation(operationID)
			progress, _ := tracker.Get(operationID)
			require.Equal(t, StatusPersisting, progress.Status)
		}
		_, accepted := tracker.AcceptQuery("device", 7)
		require.True(t, accepted)
	}
}
