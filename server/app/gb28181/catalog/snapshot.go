package catalog

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/utils/authoritytx"
)

// ReconcileChannels withdraws channels missing from a verified full response.
// An empty keep list is authoritative here. Callers must verify the query and
// completeness first, and serialize ingestion and reconciliation for the device.
// Records and mounts remain available for history and later reappearance.
func (p *Pipeline) ReconcileChannels(ctx context.Context, sender Sender, keepCodes []string) (int, error) {
	sender.SourceDeviceID = strings.TrimSpace(sender.SourceDeviceID)
	if sender.SourceDeviceID == "" {
		return 0, fmt.Errorf("%w: sourceDeviceId is empty", ErrOwnerDeptRequired)
	}
	if sender.OwnerDeptID == 0 {
		sender.OwnerDeptID = p.resolveOwnerDeptID(ctx, sender)
	}
	if sender.OwnerDeptID == 0 {
		return 0, fmt.Errorf("%w: sourceDeviceId=%s", ErrOwnerDeptRequired, sender.SourceDeviceID)
	}
	ctx, release, err := p.acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	// Compare in memory so large device catalogs do not exceed a dialect's SQL
	// parameter limit. Use the same short batches as ingestion for DB lock time.
	var current []gbmodels.GbChannel
	if err := p.db.WithContext(ctx).Select("id, channel_id").
		Where("device_id = ? AND owner_dept_id = ?", sender.SourceDeviceID, sender.OwnerDeptID).
		Find(&current).Error; err != nil {
		return 0, err
	}
	keep := make(map[string]struct{}, len(keepCodes))
	for _, code := range keepCodes {
		keep[code] = struct{}{}
	}
	stale := make([]uint, 0)
	for _, ch := range current {
		if _, present := keep[ch.ChannelID]; !present {
			stale = append(stale, ch.ID)
		}
	}
	withdrawn := 0
	for start := 0; start < len(stale); start += ingestTransactionBatchSize {
		end := min(start+ingestTransactionBatchSize, len(stale))
		batch := stale[start:end]
		if err := p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := authoritytx.Acquire(ctx, tx); err != nil {
				return err
			}
			for _, id := range batch {
				if err := revokeChannelShare(tx, id, "catalog_channel_withdrawn"); err != nil {
					return err
				}
			}
			return tx.Model(&gbmodels.GbChannel{}).Where("id IN ?", batch).
				Updates(map[string]any{"catalog_present": false, "status": gbmodels.ChannelStatusOffline, "status_event": ""}).Error
		}); err != nil {
			return withdrawn, err
		}
		withdrawn += len(batch)
	}
	return withdrawn, nil
}
