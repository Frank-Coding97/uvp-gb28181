package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisCheckUsesConfiguredAuthAndDatabase(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("p#ass")
	path := filepath.Join(t.TempDir(), "config.yml")
	writeConfig := func(password string) {
		t.Helper()
		body := fmt.Sprintf("server:\n  cachetype: redis\nredis:\n  host: %q\n  port: %s\n  password: %q\n  indexdb: 3\n", mr.Host(), mr.Port(), password)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("p#ass")
	if err := runRedisCheck([]string{"--yml", path}); err != nil {
		t.Fatal(err)
	}
	writeConfig("wrong")
	if err := runRedisCheck([]string{"--yml", path}); err == nil {
		t.Fatal("incorrect Redis password accepted")
	}
}
