package management_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
)

// fakeDeptNames 模拟平台库的部门表：只回存在的 id，且记录被问过哪些 id。
type fakeDeptNames struct {
	names map[uint64]string
	err   error
	asked [][]uint64
}

func (f *fakeDeptNames) DeptNames(_ context.Context, ids []uint64) (map[uint64]string, error) {
	f.asked = append(f.asked, ids)
	if f.err != nil {
		return nil, f.err
	}
	found := make(map[uint64]string, len(ids))
	for _, id := range ids {
		if name, ok := f.names[id]; ok {
			found[id] = name
		}
	}
	return found, nil
}

// 列表要显示「这条是谁的」：部门名必须解析出来，而不是只给一个 id。
func TestPullProxyListResolvesOwnerDeptName(t *testing.T) {
	depts := &fakeDeptNames{names: map[uint64]string{7: "安保部"}}
	manager, _, db := newPullProxyManager(t, depts)
	ctx := context.Background()

	_, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.NoError(t, err)
	// 直接写库造一条归属部门为 0 的存量行：Create 会拒绝 0，
	// 但历史数据里确实可能存在（部门被删后回填失败）。
	require.NoError(t, db.Create(&gbmodels.GbZLMPullProxy{
		NodeID: 3, App: management.PullProxyApp, Stream: "legacy", SourceURL: "rtsp://192.168.1.11:554/live",
		OwnerDeptID: 0,
	}).Error)

	views, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 2)

	byStream := make(map[string]management.PullProxyView, len(views))
	for _, view := range views {
		byStream[view.Stream] = view
	}
	var named, legacy management.PullProxyView
	for stream, view := range byStream {
		if stream == "legacy" {
			legacy = view
			continue
		}
		named = view
	}
	require.Equal(t, "安保部", named.OwnerDeptName)
	require.Equal(t, "未分配", legacy.OwnerDeptName, "归属部门为 0 时不能显示成空白或部门 #0")
}

// 部门被删或改名查不到时要有兜底文案：界面不能出现空白单元格。
func TestDeptNameFallsBackWhenDepartmentIsMissing(t *testing.T) {
	depts := &fakeDeptNames{names: map[uint64]string{7: "安保部", 8: "   "}}
	manager, _, db := newPullProxyManager(t, depts)
	ctx := context.Background()
	require.NoError(t, db.Create(&gbmodels.GbZLMPullProxy{
		NodeID: 3, App: management.PullProxyApp, Stream: "gone", SourceURL: "rtsp://192.168.1.12:554/live",
		OwnerDeptID: 99,
	}).Error)

	views, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, "部门 #99", views[0].OwnerDeptName)
}

// 部门名查询失败不能把整页列表拖挂：配置本身还能管理。
func TestDeptNameLookupFailureDoesNotBreakList(t *testing.T) {
	depts := &fakeDeptNames{err: errors.New("db down")}
	manager, _, _ := newPullProxyManager(t, depts)
	ctx := context.Background()

	_, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.NoError(t, err)

	views, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, "部门 #7", views[0].OwnerDeptName)
}

// 一页里多行同部门只查一次，且 0 不进查询条件（查不到还白跑一趟 SQL）。
func TestDeptNameLookupDeduplicatesAndSkipsZero(t *testing.T) {
	depts := &fakeDeptNames{names: map[uint64]string{7: "安保部", 8: "运维部"}}
	manager, _, db := newPullProxyManager(t, depts)
	ctx := context.Background()
	for _, row := range []gbmodels.GbZLMPullProxy{
		{NodeID: 3, App: management.PullProxyApp, Stream: "a", SourceURL: "rtsp://10.0.0.1/a", OwnerDeptID: 7},
		{NodeID: 3, App: management.PullProxyApp, Stream: "b", SourceURL: "rtsp://10.0.0.2/b", OwnerDeptID: 7},
		{NodeID: 3, App: management.PullProxyApp, Stream: "c", SourceURL: "rtsp://10.0.0.3/c", OwnerDeptID: 8},
		{NodeID: 3, App: management.PullProxyApp, Stream: "d", SourceURL: "rtsp://10.0.0.4/d", OwnerDeptID: 0},
	} {
		require.NoError(t, db.Create(&row).Error)
	}

	_, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, depts.asked, 1, "整页只能查一次部门表")
	require.ElementsMatch(t, []uint64{7, 8}, depts.asked[0])
}
