// Package migrationsfs 将当前管理员初始密码状态迁移打包进服务端二进制。
package migrationsfs

import "embed"

// 其它历史 SQL 未打包；该范围只包含当前发布需要的新增迁移。
// ⛔ 新增迁移必须同步在这里登记：漏了就等于「脚本写了但升级包里没有」，
//
//	老库升级后权限仍缺，管理员进设备列表照样吃 403（2026-11-10 实测）。
//	2026-10-29-map-view-permissions*（地图权限）与
//	2026-11-10-permission-baseline-backfill*（基线权限补齐）都是补这个洞的。
//
//go:embed migrations/2026-10-08-initial-admin-password-change*.sql migrations/2026-10-08-sip-platform-hook-ip*.sql migrations/2026-10-08-sip-platform-stream-ip*.sql migrations/2026-10-08-meta-node-hook-ip*.sql migrations/2026-10-09-meta-node-receive-mode*.sql migrations/2026-10-09-job-result-summary*.sql migrations/2026-10-11-openapi-device-capture-session*.sql migrations/2026-10-11-openapi-device-event-subscription*.sql migrations/2026-10-12-catalog-node-source-device*.sql migrations/2026-10-13-channel-parent-ids*.sql migrations/2026-10-13-cascade-business-group*.sql migrations/2026-10-13-cascade-auto-push-catalog*.sql migrations/2026-10-13-cascade-recording-enabled*.sql migrations/2026-10-13-cascade-rtcp-keepalive*.sql migrations/2026-10-13-cascade-publish-group-permission*.sql migrations/2026-10-16-service-upgrade-permission*.sql migrations/2026-10-16-service-upgrade-migration-plan*.sql migrations/2026-10-18-service-upgrade-menu*.sql migrations/2026-10-18-service-upgrade-async-import-permission*.sql migrations/2026-10-18-https-management*.sql migrations/2026-10-18-main-menu-order*.sql migrations/2026-10-18-menu-icon-refresh*.sql migrations/2026-10-18-hide-plugin-menus*.sql migrations/2026-10-18-system-menu-order*.sql migrations/2026-10-21-firmware-repository-menu-backfill*.sql migrations/2026-10-23-cascade-config-enabled*.sql migrations/2026-10-23-cascade-upgrade-enabled*.sql migrations/2026-10-23-cascade-upgrade-binding*.sql migrations/2026-10-23-cascade-device-control-enabled*.sql migrations/2026-10-23-cascade-maintenance-enabled*.sql migrations/2026-10-23-cascade-snapshot-session*.sql migrations/2026-10-23-cascade-snapshot-upload*.sql migrations/2026-10-23-cascade-media-session*.sql migrations/2026-10-23-cascade-alarm-delivery*.sql migrations/2026-10-23-channel-status-event*.sql migrations/2026-10-29-upgrade-notice-permission*.sql migrations/2026-10-29-upgrade-auto-check-permission*.sql migrations/2026-10-27-talk-openapi-*.sql migrations/2026-11-02-channel-stream-*.sql migrations/2026-11-03-device-reported-charset*.sql migrations/2026-11-16-device-type*.sql migrations/2026-11-17-channel-video-share*.sql migrations/2026-10-29-map-view-permissions*.sql migrations/2026-11-10-permission-baseline-backfill*.sql migrations/2026-11-21-job-result-drop-created-at-index*.sql migrations/2026-11-21-sqlite-index-name-dedupe*.sql migrations/2026-11-21-sqlite-seed-catchup*.sql migrations/2026-11-21-recording-center-menu*.sql migrations/2026-11-21-talk-audio-codec-*.sql migrations/2026-11-22-device-record-menu-title*.sql
//go:embed migrations/2026-11-30-sip-security-disposition*.sql
//go:embed migrations/2026-12-01-permission-menu-binding-backfill*.sql
//go:embed migrations/2026-12-01-channel-catalog-presence*.sql
// 2026-12-05 接入管理：MySQL 侧是 10 个细粒度脚本（靠 information_schema 判存在性），
// 非 MySQL 方言合成一份（见各文件头部注释：SQLite 没有 ADD COLUMN IF NOT EXISTS，
// 且文件名排序会让 owner-dept 先于建表执行）。⚠️ 漏登记 = 老库升级后没有这两张表，
// 表现是接入管理页面直接 500、权限里也没有这些接口。
//go:embed migrations/2026-12-05-*.sql
var FS embed.FS
