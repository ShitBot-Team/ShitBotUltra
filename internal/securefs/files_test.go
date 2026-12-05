package securefs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestID(t *testing.T) {
	seen := make(map[string]struct{}, 128)
	for i := 0; i < 128; i++ {
		id := ID()
		if len(id) != 32 {
			t.Fatalf("expected 32-char hex ID, got %d chars (%q)", len(id), id)
		}
		if strings.ToLower(id) != id {
			t.Fatalf("expected lowercase hex ID, got %q", id)
		}
		if _, err := hex.DecodeString(id); err != nil {
			t.Fatalf("expected valid hex ID %q: %v", id, err)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate ID generated: %q", id)
		}
		seen[id] = struct{}{}
	}
}

func TestPrivateDir(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "a", "b", "c")

	if err := PrivateDir(nested); err != nil {
		t.Fatalf("PrivateDir(%q) failed: %v", nested, err)
	}
	info, err := os.Stat(nested)
	if err != nil {
		t.Fatalf("Stat(%q) failed: %v", nested, err)
	}
	if !info.IsDir() {
		t.Fatalf("expected %q to be a directory", nested)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 permissions, got %o", info.Mode().Perm())
	}

	// Idempotent when directory already exists.
	if err := PrivateDir(nested); err != nil {
		t.Fatalf("second PrivateDir(%q) failed: %v", nested, err)
	}

	// Verify owner can create files inside the restricted directory.
	probe := filepath.Join(nested, "probe.txt")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		t.Fatalf("writing inside PrivateDir failed: %v", err)
	}

	// Fails when path collides with an existing regular file.
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrivateDir(blocker); err == nil {
		t.Fatalf("expected PrivateDir(%q) to fail when target is a regular file", blocker)
	}
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()

	emptyPath := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(emptyPath, 0)
	if err != nil {
		t.Fatalf("ReadFile empty with max=0 failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty slice, got %d bytes", len(got))
	}

	exactData := []byte("hello\x00world")
	exactPath := filepath.Join(dir, "exact.bin")
	if err := os.WriteFile(exactPath, exactData, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err = ReadFile(exactPath, int64(len(exactData)))
	if err != nil {
		t.Fatalf("ReadFile at exact limit failed: %v", err)
	}
	if !bytes.Equal(got, exactData) {
		t.Fatalf("got %q, want %q", got, exactData)
	}

	// One byte over limit triggers size-limit error.
	_, err = ReadFile(exactPath, int64(len(exactData)-1))
	if err == nil || err.Error() != "file exceeds size limit" {
		t.Fatalf("expected 'file exceeds size limit', got %v", err)
	}

	// Non-empty file with max=0 also exceeds limit.
	oneBytePath := filepath.Join(dir, "one.bin")
	if err := os.WriteFile(oneBytePath, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = ReadFile(oneBytePath, 0)
	if err == nil || err.Error() != "file exceeds size limit" {
		t.Fatalf("expected 'file exceeds size limit' for max=0, got %v", err)
	}

	// Missing file.
	_, err = ReadFile(filepath.Join(dir, "missing.txt"), 1024)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}

	// Directory path cannot be read as a file.
	if _, err := ReadFile(dir, 1024); err == nil {
		t.Fatal("expected error when reading a directory path")
	}
}

func TestAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "config.bin")

	first := []byte("initial-longer-payload\x00\xff")
	if err := AtomicWrite(target, first); err != nil {
		t.Fatalf("initial AtomicWrite failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, first) {
		t.Fatalf("got %x, want %x", got, first)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
		}
	}

	// Overwrite with shorter payload and empty payload.
	second := []byte("short")
	if err := AtomicWrite(target, second); err != nil {
		t.Fatalf("overwrite AtomicWrite failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, second) {
		t.Fatalf("got %q, want %q", got, second)
	}

	if err := AtomicWrite(target, nil); err != nil {
		t.Fatalf("empty overwrite AtomicWrite failed: %v", err)
	}
	got, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty file, got %d bytes", len(got))
	}

	// Missing parent directory fails.
	if err := AtomicWrite(filepath.Join(dir, "missing", "file.txt"), []byte("x")); err == nil {
		t.Fatal("expected AtomicWrite to fail when parent directory does not exist")
	}

	// Target is an existing directory: replace fails and temp file is cleaned up.
	subDir := filepath.Join(dir, "existing-dir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(subDir, []byte("x")); err == nil {
		t.Fatal("expected AtomicWrite to fail when target is a directory")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".sbu-") {
			t.Fatalf("unexpected leftover temp file: %s", entry.Name())
		}
	}
}
