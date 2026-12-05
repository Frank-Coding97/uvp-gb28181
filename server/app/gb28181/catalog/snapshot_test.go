package catalog_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestReconcileChannelsWithdrawsMissingAndRestoresOriginalIdentity(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	ctx := context.Background()
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000001"}
	items := make([]catalog.CatalogItem, 8)
	for i := range items {
		items[i] = catalog.CatalogItem{DeviceID: fmt.Sprintf("370112000013200000%02d", i+1), StatusOn: true}
	}
	require.NoError(t, p.Ingest(ctx, sender, items))
	var original gbmodels.GbChannel
	require.NoError(t, db.Where("channel_id = ?", items[1].DeviceID).Take(&original).Error)
	require.NoError(t, db.Model(&original).Updates(map[string]any{"alias": "人工别名", "stream_transport": "UDP", "audio_enabled": false}).Error)
	parent := gbmodels.GbCatalogNode{Code: "manual", NodeType: gbmodels.NodeTypeVirtualOrg, OwnerDeptID: 10, Source: gbmodels.NodeSourceManual, Path: "/"}
	require.NoError(t, db.Create(&parent).Error)
	require.NoError(t, db.Create(&gbmodels.GbChannelMount{ChannelID: original.ID, ParentNodeID: parent.ID, OwnerDeptID: 10, MountSource: gbmodels.MountSourceManual}).Error)
	other := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000002"}
	require.NoError(t, p.Ingest(ctx, other, items[:1]))

	n, err := p.ReconcileChannels(ctx, sender, []string{items[0].DeviceID})
	require.NoError(t, err)
	require.Equal(t, 7, n)
	require.EqualValues(t, 1, countChannels(t, db, sender.SourceDeviceID))
	require.EqualValues(t, 1, countChannels(t, db, other.SourceDeviceID))
	var total int64
	require.NoError(t, db.Unscoped().Model(&gbmodels.GbChannel{}).Where("device_id = ?", sender.SourceDeviceID).Count(&total).Error)
	require.EqualValues(t, 8, total, "撤销不能物理删除原通道")
	var absent gbmodels.GbChannel
	require.NoError(t, db.Unscoped().Where("id = ?", original.ID).Take(&absent).Error)
	require.Equal(t, gbmodels.ChannelStatusOffline, absent.Status)

	require.NoError(t, p.Ingest(ctx, sender, items[1:2]))
	var restored gbmodels.GbChannel
	require.NoError(t, db.Where("channel_id = ? AND device_id = ?", original.ChannelID, sender.SourceDeviceID).Take(&restored).Error)
	require.Equal(t, original.ID, restored.ID)
	require.Equal(t, "人工别名", restored.Alias)
	require.Equal(t, "UDP", restored.StreamTransport)
	require.False(t, restored.AudioEnabled)
	require.EqualValues(t, 2, countChannels(t, db, sender.SourceDeviceID))
}

func TestReconcileChannelsExplicitEmptySnapshotWithdrawsAll(t *testing.T) {
	db := newPipelineTestDB(t)
	p := catalog.New(db)
	sender := catalog.Sender{OwnerDeptID: 10, SourceDeviceID: "37011200001170000001"}
	require.NoError(t, p.Ingest(t.Context(), sender, []catalog.CatalogItem{{DeviceID: "37011200001320000001", StatusOn: true}}))
	n, err := p.ReconcileChannels(t.Context(), sender, nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.EqualValues(t, 0, countChannels(t, db, sender.SourceDeviceID))
	n, err = p.ReconcileChannels(t.Context(), sender, nil)
	require.NoError(t, err)
	require.Zero(t, n, "重复快照幂等")
}

func TestReconcileChannelsRetiresShareWithoutRevivingOnReappearance(t *testing.T) {
	f := newCatalogShareFixture(t)
	n, err := f.pipeline.ReconcileChannels(t.Context(), f.sender, []string{f.channels[1].ChannelID})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	var retired gbmodels.GbChannelVideoShare
	require.NoError(t, f.db.Where("channel_pk = ?", f.channels[0].ID).Take(&retired).Error)
	require.False(t, retired.Enabled)
	require.NotNil(t, retired.RevokedAt)
	require.NoError(t, f.pipeline.Ingest(t.Context(), f.sender, []catalog.CatalogItem{{DeviceID: f.channels[0].ChannelID, StatusOn: true}}))
	var restored gbmodels.GbChannel
	require.NoError(t, f.db.Where("id = ?", f.channels[0].ID).Take(&restored).Error)
	_, err = f.shares.Resolve(t.Context(), f.links[0].PublicID, f.links[0].Signature)
	require.Error(t, err, "原分享链接不随通道恢复而复活")
	f.assertUnaffected(t)
}

func TestReconcileChannelsRollsBackShareRevocationWhenWithdrawalFails(t *testing.T) {
	f := newCatalogShareFixture(t)
	require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:fail_withdrawal", func(tx *gorm.DB) {
		if tx.Statement.Table == "gb_channel" {
			tx.AddError(errors.New("injected withdrawal failure"))
		}
	}))
	_, err := f.pipeline.ReconcileChannels(t.Context(), f.sender, []string{f.channels[1].ChannelID})
	require.ErrorContains(t, err, "injected withdrawal failure")
	require.EqualValues(t, 2, countChannels(t, f.db, f.sender.SourceDeviceID))
	_, err = f.shares.Resolve(t.Context(), f.links[0].PublicID, f.links[0].Signature)
	require.NoError(t, err, "the channel and its share must withdraw in the same transaction")
}
