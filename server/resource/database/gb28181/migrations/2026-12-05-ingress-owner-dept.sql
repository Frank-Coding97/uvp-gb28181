-- 接入管理：拉流代理 / 推流接入补「归属部门」
-- Migration: 2026-12-05-ingress-owner-dept
--
-- 这两张表此前没有部门维度，任何人只要有菜单权限就能看到并操作全平台的推拉流配置。
-- 补 owner_dept_id 之后：
--   · 列表按「角色数据权限推导出的可见部门集」过滤（SQL 层下推，不是内存过滤）；
--   · 所有按 id 的写操作（改配置 / 启停 / 起停流 / 重置密钥 / 删除）先校验归属，
--     越权与不存在返回同一个错误，不泄漏「这个 id 存在但归别人」。
--
-- ⛔ 只作用于管理面。推流的 on_publish 回调按 app+stream+密钥放行，与部门无关 ——
--    推流方是外部设备，没有登录态。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由三方言全量脚本建库（schema.ir.json 已同步）。
-- 幂等：MySQL 8 不支持 ADD COLUMN IF NOT EXISTS，用 information_schema 判断后动态执行。
-- ⛔ 存量行必须回填：owner_dept_id=0 的行在数据权限下谁都看不见（连创建人自己都看不到），
--    等于升级后配置凭空消失。按 created_by 的部门回填，查不到人再落到根部门「总部」。

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_pull_proxy` ADD COLUMN `owner_dept_id` bigint unsigned NOT NULL DEFAULT 0 AFTER `enabled`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_pull_proxy' AND COLUMN_NAME = 'owner_dept_id'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_push_ingest` ADD COLUMN `owner_dept_id` bigint unsigned NOT NULL DEFAULT 0 AFTER `record_enabled`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_push_ingest' AND COLUMN_NAME = 'owner_dept_id'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_pull_proxy` ADD INDEX `idx_gb_zlm_pull_proxy_dept` (`owner_dept_id`)',
    'SELECT 1'
  )
  FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_pull_proxy' AND INDEX_NAME = 'idx_gb_zlm_pull_proxy_dept'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_push_ingest` ADD INDEX `idx_gb_zlm_push_ingest_dept` (`owner_dept_id`)',
    'SELECT 1'
  )
  FROM information_schema.STATISTICS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_push_ingest' AND INDEX_NAME = 'idx_gb_zlm_push_ingest_dept'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- 存量回填 1/2：按创建人的当前部门归属。
-- ⛔ 本文件按文件名排序跑在「建表」之前（i 开头 < p 开头），表还不存在时这里的
--    UPDATE 必须整体跳过 —— 否则升级直接报「表不存在」，把启动卡死。
--    建表语句已直接带 owner_dept_id，新建出来的表没有存量行，跳过不影响结果。
SET @pull_proxy_exists := (
  SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_pull_proxy'
);
SET @push_ingest_exists := (
  SELECT COUNT(*) FROM information_schema.TABLES
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_push_ingest'
);

SET @ddl := IF(@pull_proxy_exists = 1,
  'UPDATE `gb_zlm_pull_proxy` p JOIN `sys_users` u ON u.id = p.created_by SET p.owner_dept_id = u.dept_id WHERE p.owner_dept_id = 0 AND u.dept_id > 0',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := IF(@push_ingest_exists = 1,
  'UPDATE `gb_zlm_push_ingest` i JOIN `sys_users` u ON u.id = i.created_by SET i.owner_dept_id = u.dept_id WHERE i.owner_dept_id = 0 AND u.dept_id > 0',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- 存量回填 2/2：创建人已被删除或本身没部门的，落到根部门「总部」，
-- 保证超管（data_scope=1）之外至少还有归属，不会变成谁都看不见的孤儿数据。
SET @ddl := IF(@pull_proxy_exists = 1,
  'UPDATE `gb_zlm_pull_proxy` SET `owner_dept_id` = 1 WHERE `owner_dept_id` = 0',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := IF(@push_ingest_exists = 1,
  'UPDATE `gb_zlm_push_ingest` SET `owner_dept_id` = 1 WHERE `owner_dept_id` = 0',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;
