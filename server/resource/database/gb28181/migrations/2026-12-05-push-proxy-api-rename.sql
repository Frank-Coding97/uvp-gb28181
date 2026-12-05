-- 接入管理：「推流代理」改名为「流转发」后，权限里的接口标题跟着改
-- Migration: 2026-12-05-push-proxy-api-rename
--
-- 功能本身没变（仍是 ZLM 的 addStreamPusherProxy），只是名字与页面统一：
-- 页面叫「流转发」，权限配置里却还是「推流代理」，管理员配权限时会以为是两件事。
-- 按 path + method 定位，幂等；不写死 id（开发库自增段领先于种子）。
-- ⚠️ 只用于已有开发库；全新环境由全量脚本建库（seeds 已含同样内容）。

UPDATE `sys_api` SET `title` = '查看流转发列表', `updated_at` = NOW(3)
WHERE `path` = '/api/gb28181/zlm/nodes/:id/proxies/push' AND `method` = 'GET';

UPDATE `sys_api` SET `title` = '新增流转发', `updated_at` = NOW(3)
WHERE `path` = '/api/gb28181/zlm/nodes/:id/proxies/push' AND `method` = 'POST';

UPDATE `sys_api` SET `title` = '查看流转发详情', `updated_at` = NOW(3)
WHERE `path` = '/api/gb28181/zlm/nodes/:id/proxies/push/:key' AND `method` = 'GET';

UPDATE `sys_api` SET `title` = '删除流转发', `updated_at` = NOW(3)
WHERE `path` = '/api/gb28181/zlm/nodes/:id/proxies/push/:key' AND `method` = 'DELETE';

UPDATE `sys_api` SET `title` = '流转发预检', `updated_at` = NOW(3)
WHERE `path` = '/api/gb28181/zlm/nodes/:id/proxies/push/:key/preflight' AND `method` = 'POST';
