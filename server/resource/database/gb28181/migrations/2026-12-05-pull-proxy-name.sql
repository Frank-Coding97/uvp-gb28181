-- 接入管理：拉流代理补「名称」列
-- Migration: 2026-12-05-pull-proxy-name
--
-- ⚠️ 本文件只用于把新列补进**已有的开发库**；全新环境由全量脚本建库
--    （uvp-gb28181.sql / postgresql_converted.sql / sqlserver_converted.sql /
--      dameng_converted.sql 已包含同样内容）。
--    与 2026-12-05-pull-proxy.sql 同一形态：仅 MySQL 方言、可重复执行。
--
-- 为什么需要它：流 ID 是源地址的 SHA 指纹（pull_cf51554c 这种），对人不具可读性。
-- 现场一路 4G 球机、一路枪机，光看流 ID 分不出谁是谁，改配置时极易改错行。
-- 名称是纯展示字段，不参与流 ID 生成、不参与 ZLM 代理参数，改名字不会断流。
--
-- 默认空串（不是 NULL）：界面上「没填名称」与「名称为空」是同一件事，
-- 前端按 `name || stream` 回落显示，NULL 会让前端多一条判空分支。

SET @table_exists := (
  SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_pull_proxy'
);
SET @name_exists := (
  SELECT COUNT(*) FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_pull_proxy' AND COLUMN_NAME = 'name'
);
-- ⛔ MySQL 不支持 `ADD COLUMN IF NOT EXISTS`（那是 MariaDB 扩展），必须自己判存在性后动态执行。
SET @ddl := IF(@table_exists = 1 AND @name_exists = 0,
  'ALTER TABLE `gb_zlm_pull_proxy` ADD COLUMN `name` varchar(128) COLLATE utf8mb4_general_ci NOT NULL DEFAULT '''' COMMENT ''代理名称（给人看，选填）'' AFTER `app`',
  'SELECT 1');
PREPARE pull_proxy_name_stmt FROM @ddl;
EXECUTE pull_proxy_name_stmt;
DEALLOCATE PREPARE pull_proxy_name_stmt;
