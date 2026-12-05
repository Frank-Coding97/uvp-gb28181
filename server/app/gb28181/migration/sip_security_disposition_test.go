package migration

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSIPSecurityDispositionMigration(t *testing.T) {
	const base = "2026-11-30-sip-security-disposition"
	for dialect, suffix := range map[Dialect]string{DialectMySQL: "", DialectPostgres: "-postgresql", DialectSQLServer: "-sqlserver", DialectSQLite: "-sqlite", DialectDM: "-dm"} {
		name := base + suffix + ".sql"
		source := &embedSource{dialect: dialect}
		files, err := source.UpFiles()
		require.NoError(t, err)
		require.Contains(t, files, name)
		require.Equal(t, baselineColumnRequirement{table: "gb_sip_security_event", column: "disposition"}, baselineColumnMigrations[name])
		down, err := source.ReadSQL(DownFileName(name))
		require.NoError(t, err)
		require.Len(t, splitStatements(down), 1)
	}

	name := base + "-sqlite.sql"
	sql, err := (&embedSource{dialect: DialectSQLite}).ReadSQL(name)
	require.NoError(t, err)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, raw.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE gb_sip_security_event (id INTEGER PRIMARY KEY, count INTEGER)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO gb_sip_security_event VALUES (1, 42)`).Error)
	store, lock, source, _ := newFakes()
	source.files[name] = sql
	probe := schemaProbe{hasTable: func(string) (bool, error) { return true, nil }, hasColumn: func(table, column string) (bool, error) { return db.Migrator().HasColumn(table, column), nil }}
	for range 2 {
		store.applied = make(map[string]bool)
		require.NoError(t, run(store, lock, source, &dbExecutor{db: db}, probe))
	}
	var legacy struct {
		Count       int
		Disposition *string
	}
	require.NoError(t, db.Table("gb_sip_security_event").Take(&legacy).Error)
	require.Equal(t, 42, legacy.Count)
	require.Nil(t, legacy.Disposition)
}
