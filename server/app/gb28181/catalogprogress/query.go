package catalogprogress

import (
	"errors"
	"time"
)

// A single latest query (including its terminal tombstone) per device prevents
// late responses from falling back to unsolicited ingestion. Old SNs do not
// accumulate as devices are queried repeatedly.
type catalogQuery struct {
	sn            int
	operationID   string
	pending       bool
	expiresAt     time.Time
	notifications map[string]bool
	statuses      map[string]ChannelStatusNotification
}

// ChannelStatusNotification can precede discovery of the channel itself.
// It updates a channel only if the complete snapshot confirms its membership.
type ChannelStatusNotification struct {
	Online bool
	Event  string
}

// LockDevice serializes query registration, snapshot commits and notifications.
// Fixed stripes bound the lock set; callers must release before acquiring again.
func (t *Tracker) LockDevice(deviceID string) func() {
	var hash uint32 = 2166136261
	for i := 0; i < len(deviceID); i++ {
		hash = (hash ^ uint32(deviceID[i])) * 16777619
	}
	lock := &t.deviceLocks[hash%uint32(len(t.deviceLocks))]
	lock.Lock()
	return lock.Unlock
}

// BeginQuery must run while holding LockDevice, before sending the MESSAGE.
func (t *Tracker) BeginQuery(deviceID string, sn int, operationID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if previous := t.queries[deviceID]; previous != nil && previous.pending && previous.operationID != operationID {
		t.endQueryLocked(previous, StatusFailed, errors.New("Catalog 查询已被新的查询替代"))
	}
	query := &catalogQuery{sn: sn, operationID: operationID, pending: true}
	if t.timeout > 0 {
		query.expiresAt = time.Now().Add(t.timeout)
	}
	t.queries[deviceID] = query
	if operation := t.operations[operationID]; operation != nil && operation.snapshot.Status == StatusWaiting {
		operation.sn = sn
		operation.snapshot.UpdatedAt = time.Now()
	}
}

// AcceptQuery distinguishes legacy unsolicited responses from current queries.
// Once this device has a query history, every other or terminal SN is rejected.
func (t *Tracker) AcceptQuery(deviceID string, sn int) (tracked, accepted bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.queries[deviceID]
	if query == nil {
		return false, true
	}
	if operation := t.operations[query.operationID]; operation != nil && isTerminal(operation.snapshot.Status) {
		query.pending = false
		query.notifications = nil
		query.statuses = nil
	}
	if query.pending && !query.expiresAt.IsZero() && !time.Now().Before(query.expiresAt) {
		t.endQueryLocked(query, StatusTimeout, errors.New("Catalog 查询超时"))
	}
	return true, query.pending && query.sn == sn
}

func (t *Tracker) CompleteQuery(deviceID string, sn int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.queries[deviceID]; query != nil && query.sn == sn && query.pending {
		t.endQueryLocked(query, StatusCompleted, nil)
	}
}

func (t *Tracker) FailQuery(deviceID string, sn int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.queries[deviceID]; query != nil && query.sn == sn && query.pending {
		t.endQueryLocked(query, StatusFailed, err)
	}
}

// RecordNotification remembers membership changes since the query began.
// Callers hold LockDevice while persisting the notification and recording it.
func (t *Tracker) RecordNotification(deviceID, code string, present bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.queries[deviceID]; query != nil && query.pending && code != "" {
		if !query.expiresAt.IsZero() && !time.Now().Before(query.expiresAt) {
			t.endQueryLocked(query, StatusTimeout, errors.New("Catalog 查询超时"))
			return
		}
		if query.notifications == nil {
			query.notifications = make(map[string]bool)
		}
		query.notifications[code] = present
	}
}

// Notifications returns a snapshot of newer membership/state notifications.
func (t *Tracker) Notifications(deviceID string, sn int) map[string]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.queries[deviceID]
	if query == nil || !query.pending || query.sn != sn {
		return nil
	}
	copy := make(map[string]bool, len(query.notifications))
	for code, present := range query.notifications {
		copy[code] = present
	}
	return copy
}

func (t *Tracker) RecordStatusNotification(deviceID, code string, status ChannelStatusNotification) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if query := t.queries[deviceID]; query != nil && query.pending && code != "" {
		if !query.expiresAt.IsZero() && !time.Now().Before(query.expiresAt) {
			t.endQueryLocked(query, StatusTimeout, errors.New("Catalog 查询超时"))
			return
		}
		if query.statuses == nil {
			query.statuses = make(map[string]ChannelStatusNotification)
		}
		query.statuses[code] = status
	}
}

func (t *Tracker) StatusNotifications(deviceID string, sn int) map[string]ChannelStatusNotification {
	t.mu.Lock()
	defer t.mu.Unlock()
	query := t.queries[deviceID]
	if query == nil || !query.pending || query.sn != sn {
		return nil
	}
	result := make(map[string]ChannelStatusNotification, len(query.statuses))
	for code, status := range query.statuses {
		result[code] = status
	}
	return result
}

func (t *Tracker) endQueryLocked(query *catalogQuery, status Status, err error) {
	query.pending = false
	query.notifications = nil
	query.statuses = nil
	operation := t.operations[query.operationID]
	if operation == nil || isTerminal(operation.snapshot.Status) {
		return
	}
	now := time.Now()
	operation.snapshot.Status = status
	operation.snapshot.ErrorMessage = errString(err)
	operation.snapshot.UpdatedAt = now
	operation.snapshot.CompletedAt = &now
	if operation.timer != nil {
		operation.timer.Stop()
	}
	if t.activeByDevice[operation.snapshot.DeviceID] == query.operationID {
		delete(t.activeByDevice, operation.snapshot.DeviceID)
	}
	t.scheduleRemovalLocked(query.operationID)
}

func (t *Tracker) closeOperationQueryLocked(operation *operation) {
	if query := t.queries[operation.snapshot.DeviceID]; query != nil && query.operationID == operation.snapshot.OperationID {
		query.pending = false
		query.notifications = nil
		query.statuses = nil
	}
}
