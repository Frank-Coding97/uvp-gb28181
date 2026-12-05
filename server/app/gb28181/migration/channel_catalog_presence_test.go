package migration

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelCatalogPresenceMigrations(t *testing.T) {
	const base = "2026-12-01-channel-catalog-presence"
	for dialect, suffix := range map[Dialect]string{DialectMySQL: "", DialectPostgres: "-postgresql", DialectSQLServer: "-sqlserver", DialectSQLite: "-sqlite", DialectDM: "-dm"} {
		name := base + suffix + ".sql"
		source := &embedSource{dialect: dialect}
		files, err := source.UpFiles()
		require.NoError(t, err)
		require.Contains(t, files, name)
		require.Equal(t, baselineColumnRequirement{table: "gb_channel", column: "catalog_present"}, baselineColumnMigrations[name])
		_, err = source.ReadSQL(DownFileName(name))
		require.NoError(t, err)
		if dialect == DialectSQLServer {
			down, readErr := source.ReadSQL(DownFileName(name))
			require.NoError(t, readErr)
			require.Contains(t, down, "sys.default_constraints")
			require.Contains(t, down, "QUOTENAME")
			require.Len(t, splitStatements(down), 1)
		}
	}
	_, file, _, _ := runtime.Caller(0)
	for _, name := range []string{"uvp-gb28181.sql", "postgresql_converted.sql", "sqlserver_converted.sql", "dameng_converted.sql", "sqlitebaseline/baseline.sql"} {
		body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../../../resource/database", name))
		require.NoError(t, err)
		require.Contains(t, strings.ToLower(string(body)), "catalog_present", name)
	}
}

func TestChannelCatalogPresenceFreshSQLiteBaseline(t *testing.T) {
	body, err := os.ReadFile("../../../resource/database/sqlitebaseline/baseline.sql")
	require.NoError(t, err)
	start := strings.Index(string(body), `CREATE TABLE IF NOT EXISTS "gb_channel" (`)
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(string(body)[start:], "\n);")
	require.Greater(t, end, 0)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(body)[start:start+end+3]).Error)
	require.NoError(t, db.Exec(`INSERT INTO gb_channel(channel_id,device_id) VALUES('channel','device')`).Error)
	var present bool
	require.NoError(t, db.Table("gb_channel").Select("catalog_present").Scan(&present).Error)
	require.True(t, present)
	probe := schemaProbe{hasTable: func(table string) (bool, error) { return db.Migrator().HasTable(table), nil }, hasColumn: func(table, column string) (bool, error) { return db.Migrator().HasColumn(table, column), nil }}
	needed, err := needsBaselineColumnUpgrade("2026-12-01-channel-catalog-presence-sqlite.sql", probe)
	require.NoError(t, err)
	require.False(t, needed)
}

func TestChannelCatalogPresenceMigratesLegacyAndSkipsExistingSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE gb_channel (id INTEGER PRIMARY KEY, name TEXT)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO gb_channel VALUES (1, '历史通道')`).Error)
	name := "2026-12-01-channel-catalog-presence-sqlite.sql"
	sql, err := (&embedSource{dialect: DialectSQLite}).ReadSQL(name)
	require.NoError(t, err)
	store, lock, source, _ := newFakes()
	source.files[name] = sql
	probe := schemaProbe{hasTable: func(string) (bool, error) { return true, nil }, hasColumn: func(table, column string) (bool, error) { return db.Migrator().HasColumn(table, column), nil }}
	for range 2 {
		store.applied = make(map[string]bool)
		require.NoError(t, run(store, lock, source, &dbExecutor{db: db}, probe))
	}
	var row struct {
		Name           string
		CatalogPresent bool
	}
	require.NoError(t, db.Table("gb_channel").Take(&row).Error)
	require.Equal(t, "历史通道", row.Name)
	require.True(t, row.CatalogPresent)
	require.NoError(t, db.Exec(`UPDATE gb_channel SET catalog_present=0 WHERE id=1`).Error)
	downgrade, err := (&embedSource{dialect: DialectSQLite}).ReadSQL(DownFileName(name))
	require.NoError(t, err)
	require.NoError(t, (&dbExecutor{db: db}).ExecSQL(downgrade))
	require.False(t, db.Migrator().HasColumn("gb_channel", "catalog_present"))
}
