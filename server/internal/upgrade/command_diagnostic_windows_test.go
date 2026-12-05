//go:build windows

package upgrade

import (
	"context"
	"testing"
	"time"
)

func TestWindowsServiceLauncherReturnsWithDetachedChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := time.Now()
	err := (OSCommandRunner{}).Run(ctx, "cmd.exe", "/c", "start", "/b", "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 8")
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("launcher waited for detached service: %v", elapsed)
	}
}
