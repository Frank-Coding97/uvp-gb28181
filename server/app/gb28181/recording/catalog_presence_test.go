package recording

import (
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestWithdrawnChannelKeepsHistoricalFileAttribution(t *testing.T) {
	db := newSnapshotTestDB(t)
	device := models.GbDevice{DeviceID: "device", Name: "录像设备", OwnerDeptID: 10}
	require.NoError(t, db.Create(&device).Error)
	channel := models.GbChannel{DeviceID: device.DeviceID, ChannelID: "channel", Alias: "原通道别名", OwnerDeptID: 10}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Model(&channel).Update("catalog_present", false).Error)
	for _, primaryKey := range []uint{channel.ID, 999} {
		file := models.GbRecordingFile{ChannelID: primaryKey, ChannelCode: channel.ChannelID, DeviceID: device.DeviceID}
		require.NoError(t, loadRecordingSnapshots(db, &file))
		require.Equal(t, channel.ID, file.ChannelID)
		require.Equal(t, channel.Alias, file.ChannelName)
		require.Equal(t, device.Name, file.DeviceName)
		require.Equal(t, channel.OwnerDeptID, file.OwnerDeptID)
	}
}
