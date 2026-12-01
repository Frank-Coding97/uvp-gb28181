package playauth

import (
	"context"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

// ptzSendersSettled proves that an old-epoch PTZ operation cannot send again.
// Business success alone, lease expiry and process disappearance are not exit
// evidence. This does not claim that a remote control succeeded or stopped;
// it leaves the original command outcome and parent dispatch audit intact.
func (s *DeviceOperationIntentStore) ptzSendersSettled(ctx context.Context, id DeviceOperationIntentIdentity) (bool, error) {
	var operations []gbmodels.GbPTZOperation
	if err := s.db.WithContext(ctx).Where("device_intent_id=?", id.OperationID).Limit(2).Find(&operations).Error; err != nil {
		return false, ErrDeviceIntentUnavailable
	}
	if len(operations) != 1 {
		return false, nil
	}
	op := operations[0]
	if op.DeviceEpoch == nil || *op.DeviceEpoch != id.DeviceEpoch || op.DeviceID != uint(id.DevicePK) ||
		op.DeviceCode != id.DeviceCode || !ptzIntentTargetMatches(op, id) || op.Attempt <= 0 ||
		op.Attempt > op.MaxAttempts || op.NextAttemptAt != nil {
		return false, nil
	}
	switch op.Status {
	case gbmodels.PTZOperationSent:
		// A one-way command intentionally stays sent. A query in that same
		// state still awaits a business response and is not terminal.
		if op.ResponseRequired {
			return false, nil
		}
	case gbmodels.PTZOperationAccepted, gbmodels.PTZOperationRejected, gbmodels.PTZOperationTimeout,
		gbmodels.PTZOperationCancelled, gbmodels.PTZOperationUnknown:
		if op.CompletedAt == nil || op.CompletedAt.IsZero() {
			return false, nil
		}
	default:
		return false, nil
	}

	var attempts []gbmodels.GbPTZOperationAttempt
	if err := s.db.WithContext(ctx).Where("operation_id=?", op.ID).Order("attempt_no ASC").Find(&attempts).Error; err != nil {
		return false, ErrDeviceIntentUnavailable
	}
	if len(attempts) != op.Attempt {
		return false, nil
	}
	for i, attempt := range attempts {
		if attempt.AttemptNo != i+1 || attempt.SN != op.SN || attempt.OwnerProcessID == nil ||
			!validIntentID(*attempt.OwnerProcessID) || attempt.OwnerRunID == nil || !validIntentID(*attempt.OwnerRunID) ||
			attempt.StartedAt.IsZero() || !attempt.LeaseUntil.After(attempt.StartedAt) ||
			attempt.LocalQuiescedAt == nil || attempt.LocalQuiescedAt.Before(attempt.StartedAt) {
			return false, nil
		}
		switch attempt.Status {
		case gbmodels.PTZOperationAttemptSent, gbmodels.PTZOperationAttemptFailed, gbmodels.PTZOperationAttemptUnknown:
		default:
			return false, nil
		}
	}
	return true, nil
}
