-- 接入管理：拉流代理配置接口的权限登记
-- Migration: 2026-12-05-pull-proxy-permissions
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（seeds 已含同样内容）。
-- 幂等：sys_api 按 path+method 查重，sys_menu_api 用 INSERT IGNORE（主键 menu_id+api_id），
--       sys_casbin_rule 按 role+path+method 查重。
-- ⛔ 不写死 id：开发库的 sys_api 自增段已领先于 IR 种子（688-691 被 channel-shares 占用）。

INSERT INTO `sys_api` (`title`, `path`, `method`, `api_group`, `created_at`, `updated_at`, `deleted_at`, `created_by`)
SELECT v.title, v.path, v.method, v.api_group, NOW(3), NOW(3), NULL, 1
FROM (
  SELECT '查看拉流代理配置列表' AS title, '/api/gb28181/zlm/pull-proxies' AS path, 'GET' AS method, '流媒体管理' AS api_group
  UNION ALL SELECT '新增拉流代理配置', '/api/gb28181/zlm/pull-proxies', 'POST', '流媒体管理'
  UNION ALL SELECT '编辑拉流代理配置', '/api/gb28181/zlm/pull-proxies/:id', 'PUT', '流媒体管理'
  UNION ALL SELECT '启停拉流代理', '/api/gb28181/zlm/pull-proxies/:id/enabled', 'POST', '流媒体管理'
  UNION ALL SELECT '删除拉流代理配置', '/api/gb28181/zlm/pull-proxies/:id', 'DELETE', '流媒体管理'
) AS v
WHERE NOT EXISTS (SELECT 1 FROM `sys_api` a WHERE a.path = v.path AND a.method = v.method);

-- 140428 = 接入管理（查看）；140418 = 管理代理（写操作）
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140428, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies' AND method = 'GET';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies' AND method = 'POST';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies/:id' AND method = 'PUT';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies/:id/enabled' AND method = 'POST';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies/:id' AND method = 'DELETE';

INSERT INTO `sys_casbin_rule` (`ptype`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'role_1', v.path, v.method, '*', '', ''
FROM (
  SELECT '/api/gb28181/zlm/pull-proxies' AS path, 'GET' AS method
  UNION ALL SELECT '/api/gb28181/zlm/pull-proxies', 'POST'
  UNION ALL SELECT '/api/gb28181/zlm/pull-proxies/:id', 'PUT'
  UNION ALL SELECT '/api/gb28181/zlm/pull-proxies/:id/enabled', 'POST'
  UNION ALL SELECT '/api/gb28181/zlm/pull-proxies/:id', 'DELETE'
) AS v
WHERE NOT EXISTS (
  SELECT 1 FROM `sys_casbin_rule` c WHERE c.v0 = 'role_1' AND c.v1 = v.path AND c.v2 = v.method
);
