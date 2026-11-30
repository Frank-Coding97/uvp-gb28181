package upgrade

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegisteredDatabaseRejectsChangedExternalTarget(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config", "config.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("gormv2:\n  usedbtype: mysql\n  mysql:\n    isinitglobalgormmysql: 1\n    write:\n      host: db-new\n      port: 3306\n      database: uvp\n      user: uvp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Registration{Deployment: "standalone", Standalone: RegisteredLayout{Root: root}, DatabaseBackup: &ExternalBackupRegistration{Dialect: "mysql", Host: "db-old", Port: 3306, Database: "uvp", User: "uvp", PasswordEnv: "UVP_UPGRADE_DB_PASSWORD", MaxBackupBytes: 1024}}
	if err := validateRegisteredDatabase(r, "mysql"); err == nil {
		t.Fatal("stale backup target accepted")
	}
	r.DatabaseBackup.Host = "db-new"
	if err := validateRegisteredDatabase(r, "mysql"); err != nil {
		t.Fatal(err)
	}
	r.DatabaseBackup = nil
	if err := validateRegisteredDatabase(r, "mysql"); err == nil {
		t.Fatal("unregistered external backup accepted")
	}
}
