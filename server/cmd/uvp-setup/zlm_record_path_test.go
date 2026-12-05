package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZLMRecordPathPreservesExistingRecordings(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	vendor := filepath.Join(root, "releases", "old", "vendor", "zlm")
	old := filepath.Join(vendor, "www", "record")
	config := filepath.Join(root, "config", "zlm.ini")
	for _, dir := range []string{old, filepath.Dir(config), filepath.Join(root, "data")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(old, "video.mp4"), []byte("recording"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[record]\nfilePath=./www/record\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := preserveZLMRecordPath(root, vendor, config); err != nil {
			t.Fatal(err)
		}
	}
	stable := filepath.Join(root, "data", "zlm-recordings")
	for _, dir := range []string{stable, old} {
		got, err := os.ReadFile(filepath.Join(dir, "video.mp4"))
		if err != nil || string(got) != "recording" {
			t.Fatalf("recording inaccessible: %s %v", dir, err)
		}
	}
	got, err := os.ReadFile(config)
	if err != nil || !strings.Contains(string(got), "filePath="+stable) {
		t.Fatalf("configuration not persistent: %s %v", got, err)
	}
}
