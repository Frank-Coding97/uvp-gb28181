-- 接入管理：推流接入接口的权限登记
-- Migration: 2026-12-05-push-ingest-permissions
--
-- 推流接入不创建 ZLM 对象，只登记密钥并下发固定推流地址；
-- 五个接口统一挂到「管理代理」菜单（140418），与拉流代理的写操作同级。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（seeds 已含同样内容）。
-- 幂等：sys_api 按 path+method 查重，sys_menu_api 用 INSERT IGNORE（主键 menu_id+api_id），
--       sys_casbin_rule 按 role+path+method 查重。
-- ⛔ 不写死 id：开发库的 sys_api 自增段已领先于 IR 种子。

INSERT INTO `sys_api` (`title`, `path`, `method`, `api_group`, `created_at`, `updated_at`, `deleted_at`, `created_by`)
SELECT v.title, v.path, v.method, v.api_group, NOW(3), NOW(3), NULL, 1
FROM (
  SELECT '查看推流接入列表' AS title, '/api/gb28181/zlm/push-ingests' AS path, 'GET' AS method, '流媒体管理' AS api_group
  UNION ALL SELECT '新增推流接入', '/api/gb28181/zlm/push-ingests', 'POST', '流媒体管理'
  UNION ALL SELECT '编辑推流接入', '/api/gb28181/zlm/push-ingests/:id', 'PUT', '流媒体管理'
  UNION ALL SELECT '重置推流接入密钥', '/api/gb28181/zlm/push-ingests/:id/reset', 'POST', '流媒体管理'
  UNION ALL SELECT '删除推流接入', '/api/gb28181/zlm/push-ingests/:id', 'DELETE', '流媒体管理'
) AS v
WHERE NOT EXISTS (SELECT 1 FROM `sys_api` a WHERE a.path = v.path AND a.method = v.method);

-- 140418 = 管理代理（写操作）
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/push-ingests' AND method = 'GET';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/push-ingests' AND method = 'POST';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/push-ingests/:id' AND method = 'PUT';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/push-ingests/:id/reset' AND method = 'POST';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/push-ingests/:id' AND method = 'DELETE';

INSERT INTO `sys_casbin_rule` (`ptype`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'role_1', v.path, v.method, '*', '', ''
FROM (
  SELECT '/api/gb28181/zlm/push-ingests' AS path, 'GET' AS method
  UNION ALL SELECT '/api/gb28181/zlm/push-ingests', 'POST'
  UNION ALL SELECT '/api/gb28181/zlm/push-ingests/:id', 'PUT'
  UNION ALL SELECT '/api/gb28181/zlm/push-ingests/:id/reset', 'POST'
  UNION ALL SELECT '/api/gb28181/zlm/push-ingests/:id', 'DELETE'
) AS v
WHERE NOT EXISTS (
  SELECT 1 FROM `sys_casbin_rule` r
  WHERE r.ptype = 'p' AND r.v0 = 'role_1' AND r.v1 = v.path AND r.v2 = v.method
);
