//go:build windows

package upgrade

import (
	"os"
	"testing"
)

func TestWindowsSyncRunningExecutable(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := syncFile(path); err != nil {
		t.Fatalf("sync running helper image: %v", err)
	}
}
