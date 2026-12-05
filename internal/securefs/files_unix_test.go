//go:build !windows

package securefs

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestToleratedDirSyncErr(t *testing.T) {
	tolerated := []error{
		syscall.EINVAL,
		syscall.ENOTSUP,
		syscall.EOPNOTSUPP,
		syscall.EISDIR,
		syscall.ENOTTY,
		syscall.EPERM,
		syscall.EROFS,
		&os.PathError{Op: "sync", Path: "/mnt/data", Err: syscall.EINVAL},
	}
	for _, err := range tolerated {
		if !toleratedDirSyncErr(err) {
			t.Fatalf("expected %v to be tolerated", err)
		}
	}

	fatal := []error{
		syscall.EIO,
		syscall.ENOSPC,
		errors.New("unexpected sync failure"),
	}
	for _, err := range fatal {
		if toleratedDirSyncErr(err) {
			t.Fatalf("expected %v not to be tolerated", err)
		}
	}
}

func TestIsExecutableFile(t *testing.T) {
	dir := t.TempDir()
	if IsExecutableFile(dir) {
		t.Fatal("expected directory not to be treated as executable file")
	}
	nonExec := dir + "/non-exec"
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsExecutableFile(nonExec) {
		t.Fatal("expected mode 0600 file not to be executable")
	}
	execFile := dir + "/exec"
	if err := os.WriteFile(execFile, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !IsExecutableFile(execFile) {
		t.Fatal("expected mode 0700 file to be executable")
	}
}
