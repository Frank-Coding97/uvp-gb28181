-- 接入管理：推流接入补「音频开关」与「录制开关」
-- Migration: 2026-12-05-push-ingest-media-switches
--
-- 两个开关都通过 on_publish 应答下发给 ZLM，不是播放侧行为：
--   · enable_audio=0  ⇒ ZLM 在 MediaSink::addTrack 直接丢弃音频轨（纯视频流）
--   · enable_mp4=1    ⇒ ZLM 自己起录 MP4，并按 protocol.mp4_max_second 切片
--
-- 同时给云端录像文件表补「归属维度」：
--   推流接入不是国标通道，channel_id 只能为 0，而列表查询历史上把 channel_id=0
--   当作录像缓存分片直接排除。加 owner_type/owner_id 才能让推流录像进云端录像列表，
--   同时保住缓存分片的既有过滤（它们的 owner_type 恒为 channel）。
--
-- ⚠️ 只用于补进**已有的开发库**；全新环境由全量脚本建库（schema.ir.json 已同步）。
-- 幂等：MySQL 8 不支持 ADD COLUMN IF NOT EXISTS，用 information_schema 判断后动态执行。
-- ⛔ 存量行必须拿到安全默认值：enable_audio=1（保持原有声音）、record_enabled=0（不突然开始占磁盘）。

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_push_ingest` ADD COLUMN `enable_audio` tinyint(1) NOT NULL DEFAULT 1 AFTER `enabled`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_push_ingest' AND COLUMN_NAME = 'enable_audio'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_zlm_push_ingest` ADD COLUMN `record_enabled` tinyint(1) NOT NULL DEFAULT 0 AFTER `enable_audio`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_zlm_push_ingest' AND COLUMN_NAME = 'record_enabled'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_recording_file` ADD COLUMN `owner_type` varchar(16) COLLATE utf8mb4_general_ci NOT NULL DEFAULT ''channel'' AFTER `owner_dept_id`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_recording_file' AND COLUMN_NAME = 'owner_type'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @ddl := (
  SELECT IF(
    COUNT(*) = 0,
    'ALTER TABLE `gb_recording_file` ADD COLUMN `owner_id` bigint unsigned NOT NULL DEFAULT 0 AFTER `owner_type`',
    'SELECT 1'
  )
  FROM information_schema.COLUMNS
  WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'gb_recording_file' AND COLUMN_NAME = 'owner_id'
);
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- 存量行回填：通道来源的录像 owner_id 与 channel_id 同值，保证后续按归属查询一致。
UPDATE `gb_recording_file`
SET `owner_id` = `channel_id`
WHERE `owner_type` = 'channel' AND `owner_id` = 0 AND `channel_id` <> 0;
