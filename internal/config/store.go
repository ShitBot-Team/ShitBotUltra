package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"gopkg.in/yaml.v3"
)

type Store struct {
	mu      sync.Mutex
	dir     string
	created bool
}

// Created reports whether config.yaml was freshly generated with defaults on Open.
func (s *Store) Created() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.created
}
type Document struct {
	Text     string `json:"text"`
	Revision string `json:"revision"`
}

func Open(dir string) (*Store, Config, error) {
	s := &Store{dir: dir}
	for _, part := range []string{"secrets", "data", "backups", "imports", "cache"} {
		if err := securefs.PrivateDir(filepath.Join(dir, part)); err != nil {
			return nil, Config{}, err
		}
	}
	path := filepath.Join(dir, "config.yaml")
	data, err := securefs.ReadFile(path, MaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		c := Defaults()
		secretPath := filepath.Join(dir, "secrets", "admin.token")
		if _, secretErr := os.Stat(secretPath); errors.Is(secretErr, os.ErrNotExist) {
			if err = securefs.AtomicWrite(secretPath, []byte(DefaultAdminToken+"\n")); err != nil {
				return nil, c, err
			}
		} else if secretErr != nil {
			return nil, c, secretErr
		}
		data, err = yaml.Marshal(c)
		if err == nil {
			err = securefs.AtomicWrite(path, data)
		}
		if err == nil {
			s.created = true
		}
	}
	if err != nil {
		return nil, Config{}, err
	}
	c, err := Decode(data)
	return s, c, err
}

func Revision(data []byte) string { hash := sha256.Sum256(data); return hex.EncodeToString(hash[:]) }

func (s *Store) Read() (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := securefs.ReadFile(filepath.Join(s.dir, "config.yaml"), MaxBytes)
	return Document{Text: string(data), Revision: Revision(data)}, err
}

// Save only persists a validated configuration. The active snapshot is immutable;
// callers must report restart_required, never claim connections have hot-reloaded.
func (s *Store) Save(text, revision string) (Document, error) {
	if _, err := Decode([]byte(text)); err != nil {
		return Document{}, fault.New("INVALID_CONFIG", err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, "config.yaml")
	old, err := securefs.ReadFile(path, MaxBytes)
	if err != nil {
		return Document{}, err
	}
	if revision == "" || Revision(old) != revision {
		return Document{}, fault.New("REVISION_CONFLICT", "配置已被其他编辑者修改，请重新读取")
	}
	backup := filepath.Join(s.dir, "backups", "config-"+time.Now().UTC().Format("20060102T150405")+"-"+securefs.ID()+".yaml")
	if err := securefs.AtomicWrite(backup, old); err != nil {
		return Document{}, err
	}
	if err := securefs.AtomicWrite(path, []byte(text)); err != nil {
		return Document{}, err
	}
	return Document{Text: text, Revision: Revision([]byte(text))}, nil
}

const DefaultAdminToken = "admin123"

func readSecretValue(dir, ref string) (string, error) {
	if !validRef(ref) {
		return "", errors.New("invalid secret reference")
	}
	var value string
	if strings.HasPrefix(ref, "env:") {
		value = os.Getenv(strings.TrimPrefix(ref, "env:"))
	} else {
		path := filepath.Join(dir, "secrets", strings.TrimPrefix(ref, "file:"))
		info, err := os.Lstat(path)
		if err != nil {
			return "", fmt.Errorf("secret %s unavailable", ref)
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("secret must be a regular file, not a link")
		}
		// Secret files may include one trailing line ending in addition to the
		// maximum 4096-byte credential accepted by the management API.
		data, err := securefs.ReadFile(path, 4098)
		if err != nil {
			return "", fmt.Errorf("secret %s unavailable", ref)
		}
		value = string(data)
	}
	return strings.TrimSpace(value), nil
}

func Secret(dir, ref string) (string, error) {
	value, err := readSecretValue(dir, ref)
	if err != nil {
		return "", err
	}
	if len(value) < 32 || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("secret %s must contain 32 to 4096 characters", ref)
	}
	return value, nil
}

func DatabaseSecret(dir, ref string) (string, error) {
	value, err := readSecretValue(dir, ref)
	if err != nil {
		return "", err
	}
	if len(value) == 0 || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("database secret %s must contain 1 to 4096 characters", ref)
	}
	return value, nil
}

// SMTPSecret reads an SMTP password or authorization code reference (1 to 4096 chars).
func SMTPSecret(dir, ref string) (string, error) {
	value, err := readSecretValue(dir, ref)
	if err != nil {
		return "", err
	}
	if len(value) == 0 || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("smtp secret %s must contain 1 to 4096 characters", ref)
	}
	return value, nil
}

func ValidateAdminTokenValue(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", fault.New("INVALID_INPUT", "管理 Token 不能包含换行或空字符")
	}
	if len(trimmed) < 8 || len(trimmed) > 4096 {
		return "", fault.New("INVALID_INPUT", "管理 Token 长度须为 8 至 4096 字符")
	}
	return trimmed, nil
}

func AdminSecret(dir, ref string) (string, error) {
	value, err := readSecretValue(dir, ref)
	if err != nil {
		return "", err
	}
	if _, err := ValidateAdminTokenValue(value); err != nil {
		return "", fmt.Errorf("admin secret %s must contain 8 to 4096 characters", ref)
	}
	return value, nil
}

func WriteAdminSecret(dir, ref, newToken string) error {
	if !strings.HasPrefix(ref, "file:") || !validRef(ref) {
		return fault.New("INVALID_CONFIG", "当前 http.admin_token 使用环境变量引用，无法在线写回文件")
	}
	validated, err := ValidateAdminTokenValue(newToken)
	if err != nil {
		return err
	}
	if validated == DefaultAdminToken {
		return fault.New("INVALID_INPUT", "新管理 Token 不能继续使用默认值 admin123")
	}
	path := filepath.Join(dir, "secrets", strings.TrimPrefix(ref, "file:"))
	return securefs.AtomicWrite(path, []byte(validated+"\n"))
}
