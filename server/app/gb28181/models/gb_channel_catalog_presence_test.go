package models_test

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

func TestChannelCatalogPresenceHidesWithdrawnRowsAndPreservesIdentity(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbChannel{}))
	first := gbmodels.GbChannel{DeviceID: "device", ChannelID: "first", Alias: "用户别名"}
	second := gbmodels.GbChannel{DeviceID: "device", ChannelID: "second"}
	require.NoError(t, db.Create(&first).Error)
	require.NoError(t, db.Create(&second).Error)
	require.True(t, bool(first.CatalogPresent), "新通道默认属于当前目录")
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("id = ?", first.ID).Update("catalog_present", false).Error)
	var rows []gbmodels.GbChannel
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, second.ID, rows[0].ID)
	var count int64
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	var aggregate []struct{ Total int }
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Table("gb_channel AS c").Select("COUNT(*) AS total").Scan(&aggregate).Error)
	require.Equal(t, 1, aggregate[0].Total)
	// OR 条件也不能绕过目录有效性。
	require.NoError(t, db.Where("id = ?", first.ID).Or("id = ?", second.ID).Find(&rows).Error)
	require.Len(t, rows, 1)
	// 目录恢复及历史关联能显式读取原行，不能重建 ID。
	var historical gbmodels.GbChannel
	require.NoError(t, db.Unscoped().First(&historical, first.ID).Error)
	require.Equal(t, first.Alias, historical.Alias)
	require.False(t, bool(historical.CatalogPresent))
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Where("id = ?", first.ID).Update("catalog_present", true).Error)
	require.NoError(t, db.First(&historical, first.ID).Error)
	require.Equal(t, first.Alias, historical.Alias)
	require.NoError(t, db.Model(&gbmodels.GbChannel{}).Table("gb_channel AS c").Select("COUNT(*) AS total").Scan(&aggregate).Error)
	require.Equal(t, 2, aggregate[0].Total)
}
