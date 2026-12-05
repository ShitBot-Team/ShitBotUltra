package chromium

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	if runtime.GOOS != "windows" {
		nonExec := filepath.Join(dir, "non-exec-browser")
		if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Probe(ctx, nonExec); err == nil {
			t.Fatal("expected error when browser executable lacks execute permission")
		}
	}
}

func TestPlatformAllocatorOptions(t *testing.T) {
	opts := platformAllocatorOptions()
	if runtime.GOOS == "windows" && len(opts) == 0 {
		t.Fatal("expected Windows hide-window allocator option")
	}
	if runtime.GOOS != "windows" && len(opts) != 0 {
		t.Fatalf("expected no ModifyCmdFunc override on %s, got %d options", runtime.GOOS, len(opts))
	}
}
