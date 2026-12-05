package repo_test

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
)

func newIngressDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbZLMPullProxy{}, &gbmodels.GbZLMPushIngest{}))
	return db
}

// TestPullProxyListHonoursOwnerDept 钉住数据权限的两个方向：
// ① 给了可见部门就只返回这些部门的行；② 没给部门且不是全量时返回空，
// ⛔ 绝不能退化成「不过滤」—— 那等于把别的部门的拉流地址（含源站口令）暴露出去。
func TestPullProxyListHonoursOwnerDept(t *testing.T) {
	db := newIngressDB(t)
	pullRepo := repo.NewPullProxyRepo(db)
	ctx := context.Background()
	now := time.Now().UTC()

	for i, dept := range []uint64{11, 22, 33} {
		row := &gbmodels.GbZLMPullProxy{
			NodeID: 7, App: "pull", Stream: "s" + string(rune('a'+i)),
			SourceURL: "rtsp://camera/" + string(rune('a'+i)),
			Enabled:   true, OwnerDeptID: dept, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, pullRepo.Create(ctx, row))
	}

	rows, err := pullRepo.List(ctx, repo.PullProxyFilter{AllowedDeptIDs: []uint{11, 22}})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		require.NotEqual(t, uint64(33), row.OwnerDeptID)
	}

	all, err := pullRepo.List(ctx, repo.PullProxyFilter{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, all, 3)

	// 空集合 + 非全量 = fail-closed
	none, err := pullRepo.List(ctx, repo.PullProxyFilter{})
	require.NoError(t, err)
	require.Empty(t, none, "没有可见部门时必须返回空，不能退化成不过滤")
}

// TestPushIngestListHonoursOwnerDept 同上，推流接入侧。
func TestPushIngestListHonoursOwnerDept(t *testing.T) {
	db := newIngressDB(t)
	pushRepo := repo.NewPushIngestRepo(db)
	ctx := context.Background()
	now := time.Now().UTC()

	for i, dept := range []uint64{11, 22, 33} {
		row := &gbmodels.GbZLMPushIngest{
			NodeID: 7, App: "live", Stream: "p" + string(rune('a'+i)),
			Secret: "secret", Enabled: true, OwnerDeptID: dept,
			CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, pushRepo.Create(ctx, row))
	}

	rows, err := pushRepo.List(ctx, repo.PushIngestFilter{AllowedDeptIDs: []uint{33}})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, uint64(33), rows[0].OwnerDeptID)

	all, err := pushRepo.List(ctx, repo.PushIngestFilter{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, all, 3)

	none, err := pushRepo.List(ctx, repo.PushIngestFilter{})
	require.NoError(t, err)
	require.Empty(t, none, "没有可见部门时必须返回空，不能退化成不过滤")
}
