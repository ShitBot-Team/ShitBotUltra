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
