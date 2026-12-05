-- 接入管理：推流接入「断开」接口的权限登记
-- Migration: 2026-12-05-push-ingest-stop-permission
--
-- 「断开」是 close_streams 强制关流，和拉流代理的 stop 同级，
-- 挂到「管理代理」菜单（140418）。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（seeds 已含同样内容）。
-- 幂等：sys_api 按 path+method 查重，sys_menu_api 用 INSERT IGNORE，
--       sys_casbin_rule 按 role+path+method 查重。
-- ⛔ 不写死 id：开发库的 sys_api 自增段已领先于 IR 种子。

INSERT INTO `sys_api` (`title`, `path`, `method`, `api_group`, `created_at`, `updated_at`, `deleted_at`, `created_by`)
SELECT '断开推流接入', '/api/gb28181/zlm/push-ingests/:id/stop', 'POST', '流媒体管理', NOW(3), NOW(3), NULL, 1
WHERE NOT EXISTS (
  SELECT 1 FROM `sys_api` a
  WHERE a.path = '/api/gb28181/zlm/push-ingests/:id/stop' AND a.method = 'POST'
);

-- 140418 = 管理代理（写操作）
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api`
WHERE path = '/api/gb28181/zlm/push-ingests/:id/stop' AND method = 'POST';

INSERT INTO `sys_casbin_rule` (`ptype`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'role_1', '/api/gb28181/zlm/push-ingests/:id/stop', 'POST', '*', '', ''
WHERE NOT EXISTS (
  SELECT 1 FROM `sys_casbin_rule` r
  WHERE r.ptype = 'p' AND r.v0 = 'role_1'
    AND r.v1 = '/api/gb28181/zlm/push-ingests/:id/stop' AND r.v2 = 'POST'
);
