-- 接入管理（拉流代理 / 推流接入）：sqlserver 方言的存量升级脚本
-- Migration: 2026-12-05-ingress-management-sqlserver
--
-- 为什么非 MySQL 方言合成一份：MySQL 那 10 个文件靠 information_schema 判存在性
-- 做到幂等，SQLite 没有 ADD COLUMN IF NOT EXISTS；而且文件名排序会把
-- ingress-owner-dept（i 开头）排到 pull-proxy（p 开头）之前 —— 在还没有表的库上
-- 先 ALTER 必然失败。按方言合成一份、内部自己定顺序，两个坑都不存在。
--
-- ⚠️ 只作用于**存量库升级**。全新环境由全量脚本建库（sqlserver_converted.sql 已含同样内容），
--    此时 runner 按基线指纹直接把这些迁移标记为已应用，不会执行本文件。
-- ⚠️ 建表语句里的 owner_dept_id 与两个媒体开关直接写成最终形态，
--    不再单独发 ALTER：存量库里这两张表本来就不存在，多一步只会多一个失败点。
--
-- 语义与 MySQL 版一致：
--   · 拉流代理：无人观看 keep 常驻 / ondemand 关流后按需重拉；
--   · 推流接入：登记 app/stream 与固定密钥，on_publish 按密钥放行，
--     未登记过的历史推流保持放行（升级不打断在推的第三方）；
--   · 归属部门：列表按数据权限过滤，写操作先校验归属，
--     存量行按创建人部门回填，查不到人落到根部门「总部」。


-- 1) 两张配置表 ------------------------------------------------------------

CREATE TABLE [gb_zlm_pull_proxy] (
    [id] BIGINT IDENTITY(1,1) NOT NULL PRIMARY KEY,
    [node_id] BIGINT NOT NULL,
    [app] NVARCHAR(64) NOT NULL DEFAULT N'pull',
    [name] NVARCHAR(128) NOT NULL DEFAULT N'',
    [stream] NVARCHAR(128) NOT NULL,
    [source_url] NVARCHAR(1024) NOT NULL,
    [timeout_sec] INT NOT NULL DEFAULT 10,
    [rtp_type] TINYINT NOT NULL DEFAULT 0,
    [none_reader] NVARCHAR(16) NOT NULL DEFAULT N'keep',
    [retry_count] INT NOT NULL DEFAULT -1,
    [enable_audio] TINYINT NOT NULL DEFAULT 0,
    [enable_mp4] TINYINT NOT NULL DEFAULT 0,
    [enabled] TINYINT NOT NULL DEFAULT 1,
    [owner_dept_id] BIGINT NOT NULL DEFAULT 0,
    [created_by] BIGINT NOT NULL DEFAULT 0,
    [created_at] DATETIME2(3) NOT NULL,
    [updated_at] DATETIME2(3) NOT NULL,
    CONSTRAINT [uk_gb_zlm_pull_proxy_identity] UNIQUE ([node_id], [app], [stream])
  );
CREATE INDEX [idx_gb_zlm_pull_proxy_enabled] ON [gb_zlm_pull_proxy] ([node_id], [enabled]);
CREATE INDEX [idx_gb_zlm_pull_proxy_dept] ON [gb_zlm_pull_proxy] ([owner_dept_id]);

CREATE TABLE [gb_zlm_push_ingest] (
    [id] BIGINT IDENTITY(1,1) NOT NULL PRIMARY KEY,
    [node_id] BIGINT NOT NULL,
    [app] NVARCHAR(64) NOT NULL DEFAULT N'live',
    [stream] NVARCHAR(128) NOT NULL,
    [name] NVARCHAR(128) NOT NULL DEFAULT N'',
    [secret] NVARCHAR(64) NOT NULL,
    [enabled] TINYINT NOT NULL DEFAULT 1,
    [enable_audio] TINYINT NOT NULL DEFAULT 1,
    [record_enabled] TINYINT NOT NULL DEFAULT 0,
    [owner_dept_id] BIGINT NOT NULL DEFAULT 0,
    [created_by] BIGINT NOT NULL DEFAULT 0,
    [created_at] DATETIME2(3) NOT NULL,
    [updated_at] DATETIME2(3) NOT NULL,
    CONSTRAINT [uk_gb_zlm_push_ingest_identity] UNIQUE ([node_id], [app], [stream])
  );
CREATE INDEX [idx_gb_zlm_push_ingest_enabled] ON [gb_zlm_push_ingest] ([node_id], [enabled]);
CREATE INDEX [idx_gb_zlm_push_ingest_dept] ON [gb_zlm_push_ingest] ([owner_dept_id]);

ALTER TABLE [gb_recording_file] ADD [owner_type] NVARCHAR(16) NOT NULL CONSTRAINT [df_gb_recording_file_owner_type] DEFAULT N'channel';
ALTER TABLE [gb_recording_file] ADD [owner_id] BIGINT NOT NULL CONSTRAINT [df_gb_recording_file_owner_id] DEFAULT 0;

-- 2) 云端录像文件补归属维度（推流录像 channel_id 恒为 0，靠 owner_type/owner_id 区分）

UPDATE [gb_recording_file] SET [owner_id] = [channel_id]
WHERE [owner_type] = 'channel' AND [owner_id] = 0 AND [channel_id] <> 0;

-- 存量接入配置回填归属部门：按创建人的当前部门，查不到人落到根部门「总部」。
-- ⛔ 不回填就是「升级后配置凭空消失」：owner_dept_id=0 的行在数据权限下谁都看不见。
UPDATE [gb_zlm_pull_proxy] SET [owner_dept_id] = (
  SELECT u.[dept_id] FROM [sys_users] u WHERE u.[id] = [gb_zlm_pull_proxy].[created_by]
)
WHERE [owner_dept_id] = 0
  AND EXISTS (
    SELECT 1 FROM [sys_users] u
    WHERE u.[id] = [gb_zlm_pull_proxy].[created_by] AND u.[dept_id] > 0
  );

UPDATE [gb_zlm_push_ingest] SET [owner_dept_id] = (
  SELECT u.[dept_id] FROM [sys_users] u WHERE u.[id] = [gb_zlm_push_ingest].[created_by]
)
WHERE [owner_dept_id] = 0
  AND EXISTS (
    SELECT 1 FROM [sys_users] u
    WHERE u.[id] = [gb_zlm_push_ingest].[created_by] AND u.[dept_id] > 0
  );

UPDATE [gb_zlm_pull_proxy] SET [owner_dept_id] = 1 WHERE [owner_dept_id] = 0;
UPDATE [gb_zlm_push_ingest] SET [owner_dept_id] = 1 WHERE [owner_dept_id] = 0;

-- 3) 接口权限登记 ----------------------------------------------------------

INSERT INTO [sys_api] ([title],[path],[method],[api_group],[created_at],[updated_at],[deleted_at],[created_by])
SELECT v.title, v.path, v.method, N'流媒体管理', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, NULL, 1
FROM (
  SELECT N'查看拉流代理配置列表' AS title, N'/api/gb28181/zlm/pull-proxies' AS path, N'GET' AS method
  UNION ALL SELECT N'新增拉流代理配置' AS title, N'/api/gb28181/zlm/pull-proxies' AS path, N'POST' AS method
  UNION ALL SELECT N'编辑拉流代理配置' AS title, N'/api/gb28181/zlm/pull-proxies/:id' AS path, N'PUT' AS method
  UNION ALL SELECT N'启停拉流代理' AS title, N'/api/gb28181/zlm/pull-proxies/:id/enabled' AS path, N'POST' AS method
  UNION ALL SELECT N'删除拉流代理配置' AS title, N'/api/gb28181/zlm/pull-proxies/:id' AS path, N'DELETE' AS method
  UNION ALL SELECT N'停止拉流代理' AS title, N'/api/gb28181/zlm/pull-proxies/:id/stop' AS path, N'POST' AS method
  UNION ALL SELECT N'启动拉流代理' AS title, N'/api/gb28181/zlm/pull-proxies/:id/start' AS path, N'POST' AS method
  UNION ALL SELECT N'查看推流接入列表' AS title, N'/api/gb28181/zlm/push-ingests' AS path, N'GET' AS method
  UNION ALL SELECT N'新增推流接入' AS title, N'/api/gb28181/zlm/push-ingests' AS path, N'POST' AS method
  UNION ALL SELECT N'编辑推流接入' AS title, N'/api/gb28181/zlm/push-ingests/:id' AS path, N'PUT' AS method
  UNION ALL SELECT N'重置推流接入密钥' AS title, N'/api/gb28181/zlm/push-ingests/:id/reset' AS path, N'POST' AS method
  UNION ALL SELECT N'删除推流接入' AS title, N'/api/gb28181/zlm/push-ingests/:id' AS path, N'DELETE' AS method
  UNION ALL SELECT N'断开推流接入' AS title, N'/api/gb28181/zlm/push-ingests/:id/stop' AS path, N'POST' AS method
) v
WHERE NOT EXISTS (
  SELECT 1 FROM [sys_api] a WHERE a.[path] = v.path AND a.[method] = v.method
);



INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140428, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies' AND a.[method] = N'GET'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140428 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies/:id' AND a.[method] = N'PUT'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies/:id/enabled' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies/:id' AND a.[method] = N'DELETE'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies/:id/stop' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/pull-proxies/:id/start' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests' AND a.[method] = N'GET'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests/:id' AND a.[method] = N'PUT'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests/:id/reset' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests/:id' AND a.[method] = N'DELETE'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );

INSERT INTO [sys_menu_api] ([menu_id],[api_id])
SELECT 140418, a.[id] FROM [sys_api] a
WHERE a.[path] = N'/api/gb28181/zlm/push-ingests/:id/stop' AND a.[method] = N'POST'
  AND NOT EXISTS (
    SELECT 1 FROM [sys_menu_api] ma
    WHERE ma.[menu_id] = 140418 AND ma.[api_id] = a.[id]
  );



INSERT INTO [sys_casbin_rule] ([ptype],[v0],[v1],[v2],[v3],[v4],[v5])
SELECT 'p', 'role_1', v.path, v.method, '*', '', ''
FROM (
  SELECT N'/api/gb28181/zlm/pull-proxies' AS path, N'GET' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies/:id' AS path, N'PUT' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies/:id/enabled' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies/:id' AS path, N'DELETE' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies/:id/stop' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/pull-proxies/:id/start' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests' AS path, N'GET' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests/:id' AS path, N'PUT' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests/:id/reset' AS path, N'POST' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests/:id' AS path, N'DELETE' AS method
  UNION ALL SELECT N'/api/gb28181/zlm/push-ingests/:id/stop' AS path, N'POST' AS method
) v
WHERE EXISTS (
    SELECT 1 FROM [sys_api] a WHERE a.[path] = v.path AND a.[method] = v.method
  )
  AND NOT EXISTS (
    SELECT 1 FROM [sys_casbin_rule] r
    WHERE r.[ptype] = 'p' AND r.[v0] = 'role_1'
      AND r.[v1] = v.path AND r.[v2] = v.method
  );

-- 4)「推流代理」改名「流转发」后，权限里的接口标题跟着改 ----------------------

UPDATE [sys_api] SET [title] = N'查看流转发列表',
       [updated_at] = CURRENT_TIMESTAMP
WHERE [path] = N'/api/gb28181/zlm/nodes/:id/proxies/push' AND [method] = N'GET';

UPDATE [sys_api] SET [title] = N'新增流转发',
       [updated_at] = CURRENT_TIMESTAMP
WHERE [path] = N'/api/gb28181/zlm/nodes/:id/proxies/push' AND [method] = N'POST';

UPDATE [sys_api] SET [title] = N'查看流转发详情',
       [updated_at] = CURRENT_TIMESTAMP
WHERE [path] = N'/api/gb28181/zlm/nodes/:id/proxies/push/:key' AND [method] = N'GET';

UPDATE [sys_api] SET [title] = N'删除流转发',
       [updated_at] = CURRENT_TIMESTAMP
WHERE [path] = N'/api/gb28181/zlm/nodes/:id/proxies/push/:key' AND [method] = N'DELETE';

UPDATE [sys_api] SET [title] = N'流转发预检',
       [updated_at] = CURRENT_TIMESTAMP
WHERE [path] = N'/api/gb28181/zlm/nodes/:id/proxies/push/:key/preflight' AND [method] = N'POST';
