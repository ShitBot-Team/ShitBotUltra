package securefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func PrivateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return restrict(path, true)
}

func ReadFile(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(data)) > max {
		err = errors.New("file exceeds size limit")
	}
	return data, err
}

// AtomicWrite writes a flushed private temporary file beside the destination.
// Callers hold the configuration-directory lock before changing persistent data.
func AtomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".sbu-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = restrict(tmp, false); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replace(tmp, path)
}

// WriteExclusive creates path only if it does not already exist, restricts its
// permissions to the current user, writes data, and syncs it to disk.
func WriteExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	removeOnErr := true
	defer func() {
		if removeOnErr {
			_ = os.Remove(path)
		}
	}()
	if err = restrict(path, false); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	removeOnErr = false
	return nil
}

// IsExecutableFile reports whether path exists as a regular file and is executable
// under the host platform's permission model.
func IsExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && isExecutableMode(info.Mode())
}
