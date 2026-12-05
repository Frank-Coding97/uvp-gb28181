package controllers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/utils/common"
	"uvplatform.com/uvp-gb28181/app/utils/datascope"
)

// PullProxyConfigs 返回跨节点的拉流代理汇总列表。
//
// 配置来自平台库，运行态逐个节点问 ZLM；节点不可达只影响该节点那几行的
// 在线标记，不会让整页失败。
func (controller *ZLMManagementController) PullProxyConfigs(c *gin.Context) {
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	query, page, statusFilter, err := parsePullProxyListQuery(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	// 数据权限在 SQL 层下推：运行态筛选要取全量再内存过滤，部门不能也这样，
	// 否则每次列表都把别的部门的配置读进内存。
	scope := resolveIngressDeptScope(c)
	query.AllowedDeptIDs, query.FullAccess = scope.deptIDs, scope.fullAccess
	views, err := controller.bundle.PullProxies.List(requestContext(c), query)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if statusFilter == "online" || statusFilter == "offline" {
		filtered := make([]management.PullProxyView, 0, len(views))
		for _, view := range views {
			if (statusFilter == "online") == view.Online {
				filtered = append(filtered, view)
			}
		}
		views = filtered
	}
	writeManagementSuccess(c, management.Paginate(views, page))
}

func (controller *ZLMManagementController) CreatePullProxyConfig(c *gin.Context) {
	markManagementAudit(c, "pull_proxy.create", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	var request management.PullProxyCreateInput
	if err := bindManagementJSON(c, &request); err != nil {
		writeManagementError(c, err)
		return
	}
	// 归属部门只认登录态，客户端传什么都不看（字段本身是 json:"-"）。
	deptID, ok := datascope.CurrentUserDeptID(c)
	if !ok {
		writeManagementError(c, management.NewValidationError(map[string]string{"ownerDeptId": "当前账号未分配部门，无法创建拉流代理"}))
		return
	}
	request.OwnerDeptID = uint64(deptID)
	result, err := controller.bundle.PullProxies.Create(requestContext(c), uint64(common.GetCurrentUserID(c)), request)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

func (controller *ZLMManagementController) UpdatePullProxyConfig(c *gin.Context) {
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	id, err := parsePullProxyID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePullProxyInScope(c, id) {
		return
	}
	var request management.PullProxyPatch
	if err := bindManagementJSON(c, &request); err != nil {
		writeManagementError(c, err)
		return
	}
	result, err := controller.bundle.PullProxies.Update(requestContext(c), id, request)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

func (controller *ZLMManagementController) SetPullProxyEnabled(c *gin.Context) {
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	id, err := parsePullProxyID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePullProxyInScope(c, id) {
		return
	}
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if err := bindManagementJSON(c, &request); err != nil {
		writeManagementError(c, err)
		return
	}
	if request.Enabled == nil {
		writeManagementError(c, management.NewValidationError(map[string]string{"enabled": "is required"}))
		return
	}
	result, err := controller.bundle.PullProxies.SetEnabled(requestContext(c), id, *request.Enabled)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

// StopPullProxyStream 断开这路代理流的所有观看者（配置保留，点播放可重新拉起）。
func (controller *ZLMManagementController) StopPullProxyStream(c *gin.Context) {
	markManagementAudit(c, "pull_proxy.stop", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	id, err := parsePullProxyID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePullProxyInScope(c, id) {
		return
	}
	result, err := controller.bundle.PullProxies.StopStream(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

// StartPullProxyStream 把已停止的代理重新拉起来（停止之后点播放走这里）。
func (controller *ZLMManagementController) StartPullProxyStream(c *gin.Context) {
	markManagementAudit(c, "pull_proxy.start", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	id, err := parsePullProxyID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePullProxyInScope(c, id) {
		return
	}
	result, err := controller.bundle.PullProxies.StartStream(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

func (controller *ZLMManagementController) DeletePullProxyConfig(c *gin.Context) {
	markManagementAudit(c, "pull_proxy.delete", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PullProxies == nil {
		controller.serviceUnavailable(c, 0, "pull proxy")
		return
	}
	id, err := parsePullProxyID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePullProxyInScope(c, id) {
		return
	}
	if err := controller.bundle.PullProxies.Delete(requestContext(c), id); err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, gin.H{"id": id})
}

// requirePullProxyInScope 在写操作前确认这条配置在调用方的部门范围内。
//
// ⛔ 越权与不存在返回同一个错误：不能让人靠「换 id 试」探出别的部门有哪几条配置。
// ⛔ 必须在调 manager 之前做：manager 的 Update/SetEnabled/Start/Stop 都会真的
// 动 ZLM（重建代理、踢掉观看者），越权放进去就是跨部门操作媒体流。
func (controller *ZLMManagementController) requirePullProxyInScope(c *gin.Context, id uint64) bool {
	scope := resolveIngressDeptScope(c)
	if scope.fullAccess {
		return true
	}
	ownerDeptID, err := controller.bundle.PullProxies.OwnerDeptOf(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return false
	}
	if scope.allows(ownerDeptID) {
		return true
	}
	writeManagementError(c, management.NewValidationError(map[string]string{"id": "拉流代理配置不存在"}))
	return false
}

func parsePullProxyID(c *gin.Context) (uint64, error) {
	raw := strings.TrimSpace(c.Param("id"))
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return 0, management.NewValidationError(map[string]string{"id": "must be a positive integer"})
	}
	return value, nil
}

// parsePullProxyListQuery 解析跨节点列表的筛选条件。
//
// status 是运行态筛选（online/offline/disabled），无法下推到 SQL：
// 运行态实时来自 ZLM，只能先取全量再在内存里过滤。
func parsePullProxyListQuery(c *gin.Context) (management.PullProxyListQuery, management.PageRequest, string, error) {
	var query management.PullProxyListQuery
	page := management.PageRequest{}
	statusFilter := ""
	allowed := map[string]struct{}{
		"keyword": {}, "nodeId": {}, "status": {}, "page": {}, "pageSize": {},
	}
	for key := range c.Request.URL.Query() {
		if _, ok := allowed[key]; !ok {
			return query, page, statusFilter, management.NewValidationError(map[string]string{key: "is not supported"})
		}
	}
	read := func(key string) (string, error) {
		values, present := c.Request.URL.Query()[key]
		if !present {
			return "", nil
		}
		if len(values) != 1 {
			return "", management.NewValidationError(map[string]string{key: "must be specified once"})
		}
		return strings.TrimSpace(values[0]), nil
	}
	raw, err := read("keyword")
	if err != nil {
		return query, page, statusFilter, err
	}
	query.Keyword = raw
	raw, err = read("nodeId")
	if err != nil {
		return query, page, statusFilter, err
	}
	if raw != "" {
		nodeID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || nodeID <= 0 {
			return query, page, statusFilter, management.NewValidationError(map[string]string{"nodeId": "must be a positive integer"})
		}
		query.NodeID = nodeID
	}
	raw, err = read("status")
	if err != nil {
		return query, page, statusFilter, err
	}
	statusFilter = raw
	switch raw {
	case "", "all":
	case "disabled":
		disabled := false
		query.Enabled = &disabled
	case "online", "offline":
		enabled := true
		query.Enabled = &enabled
	default:
		return query, page, statusFilter, management.NewValidationError(map[string]string{"status": "must be all, online, offline or disabled"})
	}
	for key, destination := range map[string]*int{"page": &page.Page, "pageSize": &page.PageSize} {
		raw, readErr := read(key)
		if readErr != nil {
			return query, page, statusFilter, readErr
		}
		if raw == "" {
			continue
		}
		value, parseErr := strconv.Atoi(raw)
		if parseErr != nil || value < 1 {
			return query, page, statusFilter, management.NewValidationError(map[string]string{key: "must be a positive integer"})
		}
		*destination = value
	}
	return query, page.Normalize(), statusFilter, nil
}
