package chromium

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestProbeRejectsMissingOrInvalidExecutables(t *testing.T) {
	ctx := context.Background()
	if _, err := Probe(ctx, filepath.Join(t.TempDir(), "missing.exe")); err == nil {
		t.Fatal("expected error for missing executable")
	}
	dir := t.TempDir()
	if _, err := Probe(ctx, dir); err == nil {
		t.Fatal("expected error when path is a directory")
	}
	dummy := filepath.Join(dir, "not-a-browser.txt")
	if err := os.WriteFile(dummy, []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Probe(ctx, dummy); err == nil {
		t.Fatal("expected error when executable is not a valid Chromium binary")
	}
}
