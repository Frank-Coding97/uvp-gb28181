package controllers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/utils/common"
	"uvplatform.com/uvp-gb28181/app/utils/datascope"
)

// PushIngestConfigs 返回跨节点的推流接入列表。
//
// 列表里直接带密钥与完整地址：这个页面的用途就是「把地址复制给推流方」，
// 脱敏等于不可用。密钥由平台生成、本来就发给外部，不属于需要隐藏的凭据。
func (controller *ZLMManagementController) PushIngestConfigs(c *gin.Context) {
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	query, page, err := parsePushIngestListQuery(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	// 数据权限在 SQL 层下推，别取全量再内存过滤。
	scope := resolveIngressDeptScope(c)
	query.AllowedDeptIDs, query.FullAccess = scope.deptIDs, scope.fullAccess
	views, err := controller.bundle.PushIngests.List(requestContext(c), query)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, management.Paginate(views, page))
}

func (controller *ZLMManagementController) CreatePushIngestConfig(c *gin.Context) {
	markManagementAudit(c, "push_ingest.create", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	var request management.PushIngestCreateInput
	if err := bindManagementJSON(c, &request); err != nil {
		writeManagementError(c, err)
		return
	}
	// 归属部门只认登录态，客户端传什么都不看（字段本身是 json:"-"）。
	deptID, ok := datascope.CurrentUserDeptID(c)
	if !ok {
		writeManagementError(c, management.NewValidationError(map[string]string{"ownerDeptId": "当前账号未分配部门，无法创建推流接入"}))
		return
	}
	request.OwnerDeptID = uint64(deptID)
	result, err := controller.bundle.PushIngests.Create(requestContext(c), uint64(common.GetCurrentUserID(c)), request)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

func (controller *ZLMManagementController) UpdatePushIngestConfig(c *gin.Context) {
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	id, err := parsePushIngestID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePushIngestInScope(c, id) {
		return
	}
	var request management.PushIngestPatch
	if err := bindManagementJSON(c, &request); err != nil {
		writeManagementError(c, err)
		return
	}
	result, err := controller.bundle.PushIngests.Update(requestContext(c), id, request)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

// ResetPushIngestSecret 换一个推流密钥，旧地址立即失效。
func (controller *ZLMManagementController) ResetPushIngestSecret(c *gin.Context) {
	markManagementAudit(c, "push_ingest.reset_secret", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	id, err := parsePushIngestID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePushIngestInScope(c, id) {
		return
	}
	result, err := controller.bundle.PushIngests.ResetSecret(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

// StopPushIngestStream 断开正在推的那一路。
//
// ⛔ 只断开连接、不碰配置：对方若配了自动重连会立刻推回来，
// 要真正挡住得停用配置或换密钥。这点和拉流代理的「停止」语义不同。
func (controller *ZLMManagementController) StopPushIngestStream(c *gin.Context) {
	markManagementAudit(c, "push_ingest.stop", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	id, err := parsePushIngestID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePushIngestInScope(c, id) {
		return
	}
	result, err := controller.bundle.PushIngests.StopStream(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, result)
}

func (controller *ZLMManagementController) DeletePushIngestConfig(c *gin.Context) {
	markManagementAudit(c, "push_ingest.delete", 0, nil, "", "", "requested")
	if controller == nil || controller.bundle == nil || controller.bundle.PushIngests == nil {
		controller.serviceUnavailable(c, 0, "push ingest")
		return
	}
	id, err := parsePushIngestID(c)
	if err != nil {
		writeManagementError(c, err)
		return
	}
	if !controller.requirePushIngestInScope(c, id) {
		return
	}
	if err := controller.bundle.PushIngests.Delete(requestContext(c), id); err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, gin.H{"id": id})
}

// requirePushIngestInScope 在写操作前确认这条配置在调用方的部门范围内。
//
// ⛔ 越权与不存在返回同一个错误，不让人靠换 id 探出别的部门有哪些推流配置。
// ⛔ 必须在调 manager 之前做：ResetSecret 会让对方立刻推不上来，
// StopStream 会直接踢掉正在推的流，越权放进去就是跨部门动别人的直播。
func (controller *ZLMManagementController) requirePushIngestInScope(c *gin.Context, id uint64) bool {
	scope := resolveIngressDeptScope(c)
	if scope.fullAccess {
		return true
	}
	ownerDeptID, err := controller.bundle.PushIngests.OwnerDeptOf(requestContext(c), id)
	if err != nil {
		writeManagementError(c, err)
		return false
	}
	if scope.allows(ownerDeptID) {
		return true
	}
	writeManagementError(c, management.NewValidationError(map[string]string{"id": "推流接入配置不存在"}))
	return false
}

func parsePushIngestID(c *gin.Context) (uint64, error) {
	raw := strings.TrimSpace(c.Param("id"))
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return 0, management.NewValidationError(map[string]string{"id": "must be a positive integer"})
	}
	return value, nil
}

func parsePushIngestListQuery(c *gin.Context) (management.PushIngestListQuery, management.PageRequest, error) {
	var query management.PushIngestListQuery
	page := management.PageRequest{}
	allowed := map[string]struct{}{"keyword": {}, "nodeId": {}, "page": {}, "pageSize": {}}
	for key := range c.Request.URL.Query() {
		if _, ok := allowed[key]; !ok {
			return query, page, management.NewValidationError(map[string]string{key: "is not supported"})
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
		return query, page, err
	}
	query.Keyword = raw
	raw, err = read("nodeId")
	if err != nil {
		return query, page, err
	}
	if raw != "" {
		nodeID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || nodeID <= 0 {
			return query, page, management.NewValidationError(map[string]string{"nodeId": "must be a positive integer"})
		}
		query.NodeID = nodeID
	}
	page.Page, _ = strconv.Atoi(strings.TrimSpace(c.Query("page")))
	page.PageSize, _ = strconv.Atoi(strings.TrimSpace(c.Query("pageSize")))
	return query, page.Normalize(), nil
}
