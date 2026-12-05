-- 接入管理：推流接入配置
-- Migration: 2026-12-05-push-ingest
--
-- ⚠️ 本文件只用于把新表补进**已有的开发库**；全新环境由全量脚本建库
--    （uvp-gb28181.sql / postgresql_converted.sql / sqlserver_converted.sql /
--      dameng_converted.sql 已包含同样内容）。
--    与 2026-12-05-pull-proxy.sql 同一形态：仅 MySQL 方言、可重复执行。
--
-- ⛔ 建表必须显式写 COLLATE=utf8mb4_general_ci，否则与既有表 JOIN 会报 1267。
--
-- 语义说明：
--   推流接入不是「创建一路流」——ZLM 天生就在监听 RTMP/RTSP 端口，
--   地址固定为 rtmp://<节点>:<端口>/<app>/<stream>。本表只解决两件事：
--   1) 给这路推流配一个固定密钥（地址带 ?key=，重置即换密钥）；
--   2) 让 on_publish 能判断「这路推流是不是平台允许的」。
--   没有配置行的 app/stream 仍按历史行为放行（向后兼容），
--   配置了但 enabled=0 的一律拒绝。

CREATE TABLE IF NOT EXISTS `gb_zlm_push_ingest` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `node_id` bigint NOT NULL,
  `app` varchar(64) NOT NULL DEFAULT 'live',
  `stream` varchar(128) NOT NULL,
  `name` varchar(128) NOT NULL DEFAULT '' COMMENT '备注（谁在推，给人看）',
  `secret` varchar(64) NOT NULL COMMENT '推流密钥，地址以 ?key= 携带',
  `enabled` tinyint(1) NOT NULL DEFAULT 1,
  `enable_audio` tinyint(1) NOT NULL DEFAULT 1 COMMENT '0=丢弃音频轨',
  `record_enabled` tinyint(1) NOT NULL DEFAULT 0 COMMENT '1=由媒体服务器录制 MP4',
  `owner_dept_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '归属部门，数据权限按此过滤',
  `created_by` bigint unsigned NOT NULL DEFAULT 0,
  `created_at` datetime(3) NOT NULL,
  `updated_at` datetime(3) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_gb_zlm_push_ingest_identity` (`node_id`,`app`,`stream`),
  KEY `idx_gb_zlm_push_ingest_enabled` (`node_id`,`enabled`),
  KEY `idx_gb_zlm_push_ingest_dept` (`owner_dept_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='ZLM推流接入配置';
