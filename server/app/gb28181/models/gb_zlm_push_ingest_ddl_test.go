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

const pushIngestTable = "gb_zlm_push_ingest"

// pushIngestColumns 是 gb_zlm_push_ingest 的全部列。
//
// ⛔ 每个字段都必须显式出现：GORM 读缺列时**静默回落零值**，
// 表现是「密钥恒空」「音频开关恒关」这类假数据，不会报错。
var pushIngestColumns = []string{
	"id",
	"node_id",
	"app",
	"stream",
	"name",
	"secret",
	"enabled",
	"enable_audio",
	"record_enabled",
	"owner_dept_id",
	"created_by",
	"created_at",
	"updated_at",
}

var pushIngestIndexes = []string{
	"uk_gb_zlm_push_ingest_identity",
	"idx_gb_zlm_push_ingest_enabled",
	"idx_gb_zlm_push_ingest_dept",
}

// TestPushIngestTableExistsInEverySnapshot 钉住三方言快照都装下了这张表。
func TestPushIngestTableExistsInEverySnapshot(t *testing.T) {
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
			block := strings.ToLower(recordCacheTableBlock(t, string(body), pushIngestTable))
			closeQuote := snapshot.quote
			if closeQuote == "[" {
				closeQuote = "]"
			}
			for _, column := range pushIngestColumns {
				require.Containsf(t, block, snapshot.quote+column+closeQuote,
					"%s 的建表段缺少列 %s", snapshot.file, column)
			}
			// 索引：MySQL 写在建表段内，PG / SQL Server 是段外的 CREATE INDEX，
			// 所以索引断言打在整份文件上（索引名全库唯一，不会蹭绿）。
			for _, index := range pushIngestIndexes {
				require.Containsf(t, whole, index, "%s 缺少索引 %s", snapshot.file, index)
			}
		})
	}
}

// TestPushIngestColumnsMatchTheModel 模型字段与快照列集合必须逐字一致。
func TestPushIngestColumnsMatchTheModel(t *testing.T) {
	parsed, err := schema.Parse(&gbmodels.GbZLMPushIngest{}, &sync.Map{}, schema.NamingStrategy{})
	require.NoError(t, err)
	require.ElementsMatch(t, pushIngestColumns, parsed.DBNames)

	root := dualVersionDDLRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "resource", "database", "uvp-gb28181.sql"))
	require.NoError(t, err)
	block := strings.ToLower(recordCacheTableBlock(t, string(body), pushIngestTable))
	for _, column := range parsed.DBNames {
		require.Containsf(t, block, "`"+column+"`", "快照建表段缺少模型字段 %s", column)
	}
}
