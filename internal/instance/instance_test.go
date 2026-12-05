package instance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAcquirePublishCloseLifecycle(t *testing.T) {
	dir := t.TempDir()

	lock, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	lockPath := filepath.Join(dir, "run", "core.lock")
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("expected lock file %q to exist: %v", lockPath, err)
	}

	started := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	if err := lock.Publish(Info{
		InstanceID: "inst-1",
		PID:        999999, // Must be overwritten with os.Getpid().
		URL:        "http://127.0.0.1:17880",
		StartedAt:  started,
	}); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}

	instancePath := filepath.Join(dir, "run", "instance.json")
	raw, err := os.ReadFile(instancePath)
	if err != nil {
		t.Fatalf("ReadFile(%q) failed: %v", instancePath, err)
	}
	var got Info
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal instance.json failed: %v", err)
	}
	if got.InstanceID != "inst-1" {
		t.Fatalf("InstanceID = %q, want inst-1", got.InstanceID)
	}
	if got.PID != os.Getpid() {
		t.Fatalf("PID = %d, want %d", got.PID, os.Getpid())
	}
	if got.URL != "http://127.0.0.1:17880" {
		t.Fatalf("URL = %q, want http://127.0.0.1:17880", got.URL)
	}
	if !got.StartedAt.Equal(started) {
		t.Fatalf("StartedAt = %v, want %v", got.StartedAt, started)
	}

	// Re-publish updates instance.json in place atomically.
	if err := lock.Publish(Info{
		InstanceID: "inst-1",
		URL:        "http://127.0.0.1:18880",
		StartedAt:  started,
	}); err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	raw, err = os.ReadFile(instancePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.URL != "http://127.0.0.1:18880" {
		t.Fatalf("updated URL = %q, want http://127.0.0.1:18880", got.URL)
	}

	if err := lock.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// instance.json is removed on Close, while core.lock is intentionally preserved.
	if _, err := os.Stat(instancePath); !os.IsNotExist(err) {
		t.Fatalf("expected instance.json to be removed on Close, got err=%v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("expected core.lock to remain after Close, got err=%v", err)
	}

	// Re-acquiring succeeds after Close.
	lock2, err := Acquire(dir)
	if err != nil {
		t.Fatalf("re-Acquire after Close failed: %v", err)
	}
	if err := lock2.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
}

func TestAcquireContention(t *testing.T) {
	dir := t.TempDir()

	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	defer func() {
		if first != nil {
			_ = first.Close()
		}
	}()

	second, err := Acquire(dir)
	if err == nil {
		_ = second.Close()
		t.Fatal("expected second Acquire on locked directory to fail")
	}
	wantPrefix := "configuration directory already owned by another Core: " + dir
	if !strings.Contains(err.Error(), wantPrefix) {
		t.Fatalf("unexpected error: %v, want %q", err, wantPrefix)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	first = nil

	third, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire after unlock failed: %v", err)
	}
	if err := third.Close(); err != nil {
		t.Fatalf("third Close failed: %v", err)
	}
}

func TestCloseWithoutPublishAndInvalidDir(t *testing.T) {
	dir := t.TempDir()
	lock, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("Close without Publish failed: %v", err)
	}

	filePath := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad, err := Acquire(filePath); err == nil {
		_ = bad.Close()
		t.Fatal("expected Acquire to fail when base path is a file")
	}
}
