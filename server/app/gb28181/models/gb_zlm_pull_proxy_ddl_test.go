package models_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm/schema"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
)

const pullProxyTable = "gb_zlm_pull_proxy"

// pullProxyColumns 是 gb_zlm_pull_proxy 的全部列。
//
// ⛔ 每个字段都必须显式出现：GORM 读缺列时**静默回落零值**，
// 表现是「超时恒 0」「无人观看策略恒空」这类假数据，不会报错。
var pullProxyColumns = []string{
	"id",
	"node_id",
	"app",
	"name",
	"stream",
	"source_url",
	"timeout_sec",
	"rtp_type",
	"none_reader",
	"retry_count",
	"enable_audio",
	"enable_mp4",
	"enabled",
	"owner_dept_id",
	"created_by",
	"created_at",
	"updated_at",
}

var pullProxyIndexes = []string{
	"uk_gb_zlm_pull_proxy_identity",
	"idx_gb_zlm_pull_proxy_enabled",
	"idx_gb_zlm_pull_proxy_dept",
}

// TestPullProxyTableExistsInEverySnapshot 钉住四方言快照都装下了这张新表。
func TestPullProxyTableExistsInEverySnapshot(t *testing.T) {
	root := dualVersionDDLRoot(t)
	snapshots := []struct {
		dialect string
		file    string
		quote   string
	}{
		{"mysql", "uvp-gb28181.sql", "`"},
		{"postgresql", "postgresql_converted.sql", `"`},
		{"sqlserver", "sqlserver_converted.sql", "["},
	}
	for _, snapshot := range snapshots {
		t.Run(snapshot.dialect, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join(root, "resource", "database", snapshot.file))
			require.NoError(t, err)

			whole := strings.ToLower(string(body))
			block := strings.ToLower(recordCacheTableBlock(t, string(body), pullProxyTable))
			closeQuote := snapshot.quote
			if closeQuote == "[" {
				closeQuote = "]"
			}
			for _, column := range pullProxyColumns {
				require.Containsf(t, block, snapshot.quote+column+closeQuote,
					"%s 的建表段缺少列 %s", snapshot.file, column)
			}
			// 索引：MySQL 写在建表段内，PG / SQL Server 是段外的 CREATE INDEX，
			// 所以索引断言打在整份文件上（索引名全库唯一，不会蹭绿）。
			for _, index := range pullProxyIndexes {
				require.Containsf(t, whole, index, "%s 缺少索引 %s", snapshot.file, index)
			}
		})
	}
}

// TestPullProxyColumnsMatchTheModel 模型字段与快照列集合必须逐字一致。
func TestPullProxyColumnsMatchTheModel(t *testing.T) {
	parsed, err := schema.Parse(&gbmodels.GbZLMPullProxy{}, &sync.Map{}, schema.NamingStrategy{})
	require.NoError(t, err)
	require.ElementsMatch(t, pullProxyColumns, parsed.DBNames)

	root := dualVersionDDLRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "resource", "database", "uvp-gb28181.sql"))
	require.NoError(t, err)
	block := strings.ToLower(recordCacheTableBlock(t, string(body), pullProxyTable))
	for _, column := range parsed.DBNames {
		require.Containsf(t, block, "`"+column+"`", "快照建表段缺少模型字段 %s", column)
	}
}

// TestPullProxyDeclaresGeneralCollationOnMySQL 钉住 MySQL 建表显式写 COLLATE。
//
// 只写 DEFAULT CHARSET=utf8mb4 时 MySQL 8.0 会取 utf8mb4_0900_ai_ci，
// 与库内既有表的 utf8mb4_general_ci 不一致 ⇒ 列对列 JOIN 报 1267。
func TestPullProxyDeclaresGeneralCollationOnMySQL(t *testing.T) {
	root := dualVersionDDLRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "resource", "database", "uvp-gb28181.sql"))
	require.NoError(t, err)
	block := strings.ToLower(recordCacheTableBlock(t, string(body), pullProxyTable))
	require.Contains(t, block, "charset=utf8mb4 collate=utf8mb4_general_ci")
}
