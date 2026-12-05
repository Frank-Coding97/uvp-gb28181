package controllers

import (
	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/utils/common"
	"uvplatform.com/uvp-gb28181/app/utils/datascope"
)

// ingressDeptScope 是本次请求对「推拉流配置」的部门可见范围。
//
// 推拉流配置没有共享白名单（设备才有 gb_device_grant），所以只有一条判据：
// 「归属部门 IN 角色数据权限推导出的可见部门集」。data_scope=1 或
// notcheckuser 时 fullAccess=true，不加任何过滤。
type ingressDeptScope struct {
	deptIDs    []uint
	fullAccess bool
}

func resolveIngressDeptScope(c *gin.Context) ingressDeptScope {
	// ⛔ 没有登录态时一律 fail-closed（空集合 + 非全量）。
	// datascope.GetOwnerDeptIDsWithDB 在 claims 为空时返回 needFilter=false，
	// 直接透传就会变成「不过滤」—— 路由万一漏挂鉴权中间件，整个平台的推拉流
	// 配置就对匿名请求可见了。宁可列表空，也不能这么退化成看全部。
	if common.GetClaims(c) == nil {
		return ingressDeptScope{}
	}
	deptIDs, needFilter := datascope.GetOwnerDeptIDsWithDB(c, nil)
	return ingressDeptScope{deptIDs: deptIDs, fullAccess: !needFilter}
}

// allows 判断一条归属部门为 ownerDeptID 的记录是否对本请求可见。
func (s ingressDeptScope) allows(ownerDeptID uint64) bool {
	if s.fullAccess {
		return true
	}
	for _, id := range s.deptIDs {
		if uint64(id) == ownerDeptID {
			return true
		}
	}
	return false
}
