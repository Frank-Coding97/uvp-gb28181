-- 接入管理：拉流代理配置
-- Migration: 2026-12-05-pull-proxy
--
-- ⚠️ 本文件只用于把新表补进**已有的开发库**；全新环境由全量脚本建库
--    （uvp-gb28181.sql / postgresql_converted.sql / sqlserver_converted.sql /
--      dameng_converted.sql 已包含同样内容）。
--    与 2026-10-03-record-cache.sql 同一形态：仅 MySQL 方言、可重复执行。
--
-- ⛔ 建表必须显式写 COLLATE=utf8mb4_general_ci，否则与既有表 JOIN 会报 1267。
--
-- 语义说明：
--   none_reader = 'keep'     → 无人观看时平台回 close=false，常驻保流；
--   none_reader = 'ondemand' → 无人观看时平台回 close=true，播放器再次请求时
--                              由 on_stream_not_found 按本表配置重建（按需拉流）。
--   enabled = 0              → 平台侧停用，ZLM 上不留代理对象；重新启用即重建。

CREATE TABLE IF NOT EXISTS `gb_zlm_pull_proxy` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `node_id` bigint NOT NULL,
  `app` varchar(64) NOT NULL DEFAULT 'pull',
  `name` varchar(128) NOT NULL DEFAULT '' COMMENT '代理名称（给人看，选填）',
  `stream` varchar(128) NOT NULL,
  `source_url` varchar(1024) NOT NULL,
  `timeout_sec` int NOT NULL DEFAULT 10,
  `rtp_type` tinyint unsigned NOT NULL DEFAULT 0,
  `none_reader` varchar(16) NOT NULL DEFAULT 'keep',
  `retry_count` int NOT NULL DEFAULT -1,
  `enable_audio` tinyint(1) NOT NULL DEFAULT 0,
  `enable_mp4` tinyint(1) NOT NULL DEFAULT 0,
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `owner_dept_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '归属部门，数据权限按此过滤',
  `created_by` bigint unsigned NOT NULL DEFAULT 0,
  `created_at` datetime(3) NOT NULL,
  `updated_at` datetime(3) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_gb_zlm_pull_proxy_identity` (`node_id`,`app`,`stream`),
  KEY `idx_gb_zlm_pull_proxy_enabled` (`node_id`,`enabled`),
  KEY `idx_gb_zlm_pull_proxy_dept` (`owner_dept_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='ZLM拉流代理配置';
