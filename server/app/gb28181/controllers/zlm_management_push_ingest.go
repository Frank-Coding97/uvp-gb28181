package controllers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/utils/common"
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
	if err := controller.bundle.PushIngests.Delete(requestContext(c), id); err != nil {
		writeManagementError(c, err)
		return
	}
	writeManagementSuccess(c, gin.H{"id": id})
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
