package contracts

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// ingressOperations 只取接入管理这一组，避免与设备域的操作混在一起断言。
func ingressOperations(t *testing.T) []Operation {
	t.Helper()
	result := make([]Operation, 0, 15)
	for _, operation := range Operations() {
		if operation.GroupCode == IngressGroupCode {
			result = append(result, operation)
		}
	}
	require.Len(t, result, 15, "接入管理对外发布 8 个拉流 + 7 个推流操作")
	return result
}

func TestIngressOperationsDeclareUniqueScopeRouteAndAdapter(t *testing.T) {
	operations := ingressOperations(t)
	scopes := make(map[string]bool, len(operations))
	codes := make(map[string]bool, len(operations))
	paths := make(map[string]bool, len(operations))
	adapters := make(map[string]bool, len(operations))
	for _, operation := range operations {
		require.Equal(t, IngressGroupName, operation.GroupName)
		// ⛔ 对外分组是「接入管理」，内部权限元数据在种子表里归「流媒体管理」，
		// 两者不是一回事，混用会让 sys_api 对账失败。
		require.Equal(t, "流媒体管理", operation.SysAPIGroup)
		require.Equal(t, "ingress", operation.ResourceType)
		require.Equal(t, "v1", operation.AdapterVersion)
		require.NotEmpty(t, operation.ProtocolVersions)
		require.NotEmpty(t, operation.StandardRefs)
		require.NotContains(t, operation.ExternalPath, "{", "对外路径不许带路径参数")
		require.Equal(t, operation.GinPath, operation.ExternalPath)
		require.True(t, strings.HasPrefix(operation.ExternalPath, "/openapi/v1/ingress/"))
		require.Equal(t, ingressPathForTest(operation.Code), operation.ExternalPath)

		require.False(t, scopes[operation.Scope], "scope 重复：%s", operation.Scope)
		require.False(t, codes[operation.Code], "code 重复：%s", operation.Code)
		require.False(t, paths[operation.ExternalPath], "路径重复：%s", operation.ExternalPath)
		require.False(t, adapters[operation.AdapterKey], "适配器重复：%s", operation.AdapterKey)
		scopes[operation.Scope] = true
		codes[operation.Code] = true
		paths[operation.ExternalPath] = true
		adapters[operation.AdapterKey] = true

		require.Contains(t, []string{"GET", "POST"}, operation.Method)
		if operation.Method == "POST" {
			// POST 的业务参数全部进 JSON，query 一个都不许留。
			require.Empty(t, operation.BusinessQueryAllowlist, operation.Scope)
		}
	}
}

func ingressPathForTest(code string) string {
	trimmed := strings.TrimPrefix(code, "ingress.")
	return "/openapi/v1/ingress/" + strings.ReplaceAll(trimmed, ".", "/")
}

func TestIngressOperationsCoverEveryDeclaredAction(t *testing.T) {
	operations := ingressOperations(t)
	declared := map[string]bool{}
	for _, operation := range operations {
		declared[operation.Scope] = true
	}
	for _, scope := range []string{
		IngressPullListScope, IngressPullInfoScope, IngressPullCreateScope, IngressPullUpdateScope,
		IngressPullEnableScope, IngressPullStartScope, IngressPullStopScope, IngressPullDeleteScope,
		IngressPushListScope, IngressPushInfoScope, IngressPushCreateScope, IngressPushUpdateScope,
		IngressPushSecretScope, IngressPushStopScope, IngressPushDeleteScope,
	} {
		require.True(t, declared[scope], "缺少操作 %s", scope)
	}
}

func TestIngressReadOperationsCarryThePrimaryKeyAsQueryTarget(t *testing.T) {
	for _, operation := range ingressOperations(t) {
		switch operation.Method {
		case "GET":
			require.Equal(t, "{}", operation.RequestSchema, operation.Scope+" 读操作没有请求体")
			switch operation.Scope {
			case IngressPullInfoScope, IngressPushInfoScope:
				// 单条详情没有独立内部接口，内部路径仍指向列表 GET。
				require.Equal(t, []string{"id"}, operation.TargetParameters)
				require.Equal(t, []string{"id"}, operation.QueryAllowlist)
				require.True(t, strings.HasSuffix(operation.InternalPath, "/pull-proxies") ||
					strings.HasSuffix(operation.InternalPath, "/push-ingests"), operation.InternalPath)
				require.Equal(t, "GET", operation.SysAPIMethod)
			default:
				require.Empty(t, operation.TargetParameters)
			}
		case "POST":
			require.Empty(t, operation.QueryAllowlist)
		}
	}
}

// ⛔ 列表筛选参数不能叫 status：parseMetadata 对 status 有固定白名单
// （只认 online/offline/unknown），拉流还要表达「已停用」，只能用 state。
func TestIngressListFiltersAvoidTheStatusWhitelist(t *testing.T) {
	for _, operation := range ingressOperations(t) {
		if operation.Method != "GET" {
			continue
		}
		require.NotContains(t, operation.BusinessQueryAllowlist, "status", operation.Scope)
	}
	pull := operationByScope(t, IngressPullListScope)
	require.ElementsMatch(t, []string{"keyword", "nodeId", "state", "page", "pageSize"}, pull.BusinessQueryAllowlist)
	push := operationByScope(t, IngressPushListScope)
	require.ElementsMatch(t, []string{"keyword", "nodeId", "page", "pageSize"}, push.BusinessQueryAllowlist)
}

func TestIngressDeleteOperationsAreDestructiveAndConfirmed(t *testing.T) {
	for _, scope := range []string{IngressPullDeleteScope, IngressPushDeleteScope} {
		operation := operationByScope(t, scope)
		require.Equal(t, RiskDestructive, operation.RiskLevel)
		require.True(t, operation.RequiresConfirmation)
		require.Equal(t, "DELETE", operation.SysAPIMethod)
		schema := decodeRequestSchema(t, operation)
		properties, _ := schema["properties"].(map[string]any)
		require.Contains(t, properties, "confirmed")
		require.Contains(t, schema["required"], any("confirmed"))
	}
}

func TestIngressWriteOperationsRequireThePrimaryKeyInJSON(t *testing.T) {
	for _, operation := range ingressOperations(t) {
		if operation.Method != "POST" {
			continue
		}
		schema := decodeRequestSchema(t, operation)
		require.Equal(t, "object", schema["type"], operation.Scope)
		require.Equal(t, false, schema["additionalProperties"], operation.Scope)
		properties, _ := schema["properties"].(map[string]any)
		if strings.HasSuffix(operation.Scope, ":create") {
			// 新建还没有主键，由平台分配。
			require.Empty(t, operation.TargetParameters, operation.Scope)
			require.NotContains(t, properties, "id", operation.Scope)
			continue
		}
		require.Equal(t, []string{"id"}, operation.TargetParameters, operation.Scope)
		require.Contains(t, properties, "id", operation.Scope)
		require.Contains(t, schema["required"], any("id"), operation.Scope)
		idSchema, _ := properties["id"].(map[string]any)
		require.Equal(t, "string", idSchema["type"], "主键按字符串传，避免 JS 大整数丢精度")
		require.Equal(t, "^[1-9][0-9]{0,19}$", idSchema["pattern"])
	}
}

func TestIngressCreateOperationsAcceptAnOptionalNode(t *testing.T) {
	for _, scope := range []string{IngressPullCreateScope, IngressPushCreateScope} {
		operation := operationByScope(t, scope)
		require.Equal(t, IdempotencyOptional, operation.IdempotencyMode, operation.Scope)
		require.Equal(t, RiskControl, operation.RiskLevel)
		schema := decodeRequestSchema(t, operation)
		properties, _ := schema["properties"].(map[string]any)
		require.Contains(t, properties, "nodeId", "不传 nodeId 时由平台选节点")
		require.NotContains(t, schema["required"], any("nodeId"))
	}
}

func TestIngressMediaOperationsDoNotTakeAJSONBody(t *testing.T) {
	for _, scope := range []string{IngressPullStartScope, IngressPullStopScope, IngressPushStopScope, IngressPushSecretScope} {
		operation := operationByScope(t, scope)
		require.Contains(t, []string{RiskMedia, RiskControl}, operation.RiskLevel, scope)
		schema := decodeRequestSchema(t, operation)
		properties, _ := schema["properties"].(map[string]any)
		// 除了目标主键，没有任何可写字段。
		require.Len(t, properties, 1, scope)
		require.Contains(t, properties, "id", scope)
		require.Equal(t, []any{"id"}, schema["required"], scope)
	}
}

func operationByScope(t *testing.T, scope string) Operation {
	t.Helper()
	for _, operation := range Operations() {
		if operation.Scope == scope {
			return operation
		}
	}
	t.Fatalf("未找到操作 %s", scope)
	return Operation{}
}

func decodeRequestSchema(t *testing.T, operation Operation) map[string]any {
	t.Helper()
	var schema map[string]any
	require.NoError(t, json.Unmarshal([]byte(operation.RequestSchema), &schema), operation.Scope)
	return schema
}
