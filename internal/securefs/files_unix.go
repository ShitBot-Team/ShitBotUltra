//go:build !windows

package securefs

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func restrict(path string, dir bool) error {
	if dir {
		return os.Chmod(path, 0700)
	}
	return os.Chmod(path, 0600)
}

func isExecutableMode(mode os.FileMode) bool {
	return mode.IsRegular() && mode.Perm()&0o111 != 0
}

func replace(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !toleratedDirSyncErr(err) {
		return err
	}
	return nil
}

func toleratedDirSyncErr(err error) bool {
	return errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.EISDIR) ||
		errors.Is(err, syscall.ENOTTY) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EROFS)
}
