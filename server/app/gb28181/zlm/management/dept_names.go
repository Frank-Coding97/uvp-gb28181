package management

import (
	"context"
	"fmt"
	"strings"
)

// DeptNameSource 把「归属部门 id」翻译成部门名，只服务界面展示。
//
// ⛔ 名字绝不能反过来当权限判据：数据权限永远只认 owner_dept_id。
// 部门可以改名，历史行里存的 id 才是稳定身份；靠名字判权等于把权限
// 交给了可编辑的文本。
type DeptNameSource interface {
	// DeptNames 批量返回 id → 名称。不存在的 id 不出现在结果里，
	// 由调用方按兜底文案处理。
	DeptNames(ctx context.Context, ids []uint64) (map[uint64]string, error)
}

const (
	// deptNameUnassigned 是 owner_dept_id=0 的展示文案。
	deptNameUnassigned = "未分配"
	// deptNameFallbackFormat 是部门被删或查不到时的兜底：至少还能看出 id。
	deptNameFallbackFormat = "部门 #%d"
)

// deptNameIndex 批量解析部门名。
//
// ⛔ 查询失败不向上抛：部门名只是展示信息，查不到就让整页列表报错
// 属于本末倒置 —— 界面退化成兜底文案即可，配置本身还能正常管理。
func deptNameIndex(ctx context.Context, src DeptNameSource, ids []uint64) map[uint64]string {
	if src == nil || len(ids) == 0 {
		return map[uint64]string{}
	}
	unique := make([]uint64, 0, len(ids))
	seen := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		// 0 是「未分配」，不需要查库，兜底文案直接给。
		if id == 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return map[uint64]string{}
	}
	names, err := src.DeptNames(ctx, unique)
	if err != nil {
		return map[uint64]string{}
	}
	return names
}

// deptDisplayName 把 id 渲染成给人看的名字，永远返回非空串。
func deptDisplayName(index map[uint64]string, id uint64) string {
	if id == 0 {
		return deptNameUnassigned
	}
	if name := strings.TrimSpace(index[id]); name != "" {
		return name
	}
	return fmt.Sprintf(deptNameFallbackFormat, id)
}
