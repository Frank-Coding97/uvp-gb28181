-- 接入管理：拉流代理「停止 / 启动」接口的权限登记
-- Migration: 2026-12-05-pull-proxy-stop-permissions
--
-- 停止只清运行态（删 ZLM 侧代理对象、断开所有观看者），配置与启用状态保留；
-- 启动供停止之后点播放时重新拉起。两者都归到「管理代理」菜单（140418）。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（seeds 已含同样内容）。
-- 幂等：sys_api 按 path+method 查重，sys_menu_api 用 INSERT IGNORE（主键 menu_id+api_id），
--       sys_casbin_rule 按 role+path+method 查重。
-- ⛔ 不写死 id：开发库的 sys_api 自增段已领先于 IR 种子。

INSERT INTO `sys_api` (`title`, `path`, `method`, `api_group`, `created_at`, `updated_at`, `deleted_at`, `created_by`)
SELECT v.title, v.path, v.method, v.api_group, NOW(3), NOW(3), NULL, 1
FROM (
  SELECT '停止拉流代理' AS title, '/api/gb28181/zlm/pull-proxies/:id/stop' AS path, 'POST' AS method, '流媒体管理' AS api_group
  UNION ALL SELECT '启动拉流代理', '/api/gb28181/zlm/pull-proxies/:id/start', 'POST', '流媒体管理'
) AS v
WHERE NOT EXISTS (SELECT 1 FROM `sys_api` a WHERE a.path = v.path AND a.method = v.method);

-- 140418 = 管理代理（写操作）
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies/:id/stop' AND method = 'POST';
INSERT IGNORE INTO `sys_menu_api` (`menu_id`, `api_id`)
SELECT 140418, id FROM `sys_api` WHERE path = '/api/gb28181/zlm/pull-proxies/:id/start' AND method = 'POST';

INSERT INTO `sys_casbin_rule` (`ptype`, `v0`, `v1`, `v2`, `v3`, `v4`, `v5`)
SELECT 'p', 'role_1', v.path, v.method, '*', '', ''
FROM (
  SELECT '/api/gb28181/zlm/pull-proxies/:id/stop' AS path, 'POST' AS method
  UNION ALL SELECT '/api/gb28181/zlm/pull-proxies/:id/start', 'POST'
) AS v
WHERE NOT EXISTS (
  SELECT 1 FROM `sys_casbin_rule` c WHERE c.v0 = 'role_1' AND c.v1 = v.path AND c.v2 = v.method
);
