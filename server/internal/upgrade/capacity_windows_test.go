//go:build windows

package upgrade

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsCapacityProbeSupportsMissingReleaseDirectory(t *testing.T) {
	root := t.TempDir()
	existing, err := probeFilesystemCapacity(root)
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(root, "releases", "candidate")
	capacity, err := probeFilesystemCapacity(missing)
	if err != nil {
		t.Fatalf("probe missing release directory: %v", err)
	}
	if capacity.Device != existing.Device || capacity.Available == 0 || capacity.BlockSize == 0 {
		t.Fatalf("unexpected capacity: %+v, existing: %+v", capacity, existing)
	}
	if _, err := os.Stat(filepath.Join(root, "releases")); !os.IsNotExist(err) {
		t.Fatalf("capacity probe created the release directory: %v", err)
	}
}
