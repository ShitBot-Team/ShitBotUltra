// Package qqbind implements Tencent QQ Official one-click QR binding via
// q.qq.com/lite/* without exposing the AES-256 bind key or decrypted AppSecret
// to browser or desktop clients.
package qqbind

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/packagefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

const (
	defaultBaseURL        = "https://q.qq.com"
	defaultPollInterval   = 2
	defaultSessionTTL     = 10 * time.Minute
	defaultTerminalGrace  = 60 * time.Second
	defaultRequestTimeout = 8 * time.Second
	maxSessions           = 64
	maxResponseBytes      = 64 << 10
	maxTaskIDLen          = 128

	bindStatusNone      = 0
	bindStatusPending   = 1
	bindStatusCompleted = 2
	bindStatusExpired   = 3
)

var (
	ErrNotFound = errors.New("qq bind task not found")
	ErrBusy     = errors.New("too many active qq bind tasks")
	ErrUpstream = errors.New("qq open platform binding request failed")

	appIDPattern      = regexp.MustCompile(`^[1-9][0-9]{0,31}$`)
	secretNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

// Task describes a newly started QR binding session returned to Admin clients.
type Task struct {
	ID              string    `json:"id"`
	QRCodeURL       string    `json:"qrcode_url"`
	IntervalSeconds int       `json:"interval_seconds"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// PollResult represents a single poll outcome for a binding session.
type PollResult struct {
	Status          string `json:"status"`
	AppID           string `json:"app_id,omitempty"`
	SecretReference string `json:"secret_reference,omitempty"`
	Code            string `json:"code,omitempty"`
	Message         string `json:"message,omitempty"`
}

// SecretConflictError reports that the decrypted AppSecret collides with an
// existing active credential (admin token, node token, or enabled bot secret).
type SecretConflictError struct {
	Code    string
	Message string
}

func (e *SecretConflictError) Error() string {
	return e.Message
}

// SecretSaver persists a verified AppSecret and returns its config reference.
type SecretSaver func(appID, secret string) (string, error)

type session struct {
	mu            sync.Mutex
	id            string
	qqTaskID      string
	bindKey       []byte
	qrURL         string
	expiresAt     time.Time
	deleted       bool
	terminal      *PollResult
	terminalUntil time.Time
}

func (s *session) clearSecrets() {
	for i := range s.bindKey {
		s.bindKey[i] = 0
	}
	s.bindKey = nil
	s.qqTaskID = ""
	s.qrURL = ""
}

// Service manages in-memory QQ Official QR binding tasks.
type Service struct {
	baseURL       string
	connectOrigin string
	httpClient    *http.Client
	now           func() time.Time
	sessionTTL    time.Duration
	terminalGrace time.Duration
	pollInterval  int
	allowPrivate  bool

	mu       sync.Mutex
	sessions map[string]*session
}

// NewService constructs a Service bound strictly to https://q.qq.com.
func NewService() *Service {
	s := &Service{
		baseURL:       defaultBaseURL,
		connectOrigin: defaultBaseURL,
		now:           time.Now,
		sessionTTL:    defaultSessionTTL,
		terminalGrace: defaultTerminalGrace,
		pollInterval:  defaultPollInterval,
		sessions:      map[string]*session{},
	}
	s.httpClient = newSafeHTTPClient(defaultRequestTimeout, false)
	return s
}

func newSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 5 * time.Second,
		MaxIdleConns:        8,
		IdleConnTimeout:     30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if allowPrivate {
				return dialer.DialContext(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, errors.New("qq bind host lookup failed")
			}
			var lastErr error
			for _, ipAddr := range ips {
				if isForbiddenIP(ipAddr.IP) {
					return nil, errors.New("refusing non-public qq bind address")
				}
			}
			for _, ipAddr := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = errors.New("qq bind dial failed")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isForbiddenIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

func validTaskID(id string) bool {
	if id == "" || len(id) > maxTaskIDLen {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool { return r <= 0x20 || r == 0x7f }) < 0
}

func (s *Service) sweepExpiredLocked(now time.Time) {
	for id, sess := range s.sessions {
		if !sess.mu.TryLock() {
			continue
		}
		expired := (sess.terminal != nil && !now.Before(sess.terminalUntil)) ||
			(sess.terminal == nil && !now.Before(sess.expiresAt))
		if expired {
			sess.clearSecrets()
			delete(s.sessions, id)
		}
		sess.mu.Unlock()
	}
}

func (s *Service) postJSON(ctx context.Context, path string, payload any) (map[string]any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrUpstream
	}
	reqCtx, cancel := context.WithTimeout(ctx, defaultRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, ErrUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, ErrUpstream
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return nil, ErrUpstream
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed == nil {
		return nil, ErrUpstream
	}
	if rc, ok := parsed["retcode"]; ok && rc != nil {
		num, ok := rc.(float64)
		if !ok || num != 0 {
			return nil, ErrUpstream
		}
	}
	return parsed, nil
}

// Start creates a new q.qq.com QR binding session and stores its AES-256 key in memory.
func (s *Service) Start(ctx context.Context) (Task, error) {
	now := s.now()
	s.mu.Lock()
	s.sweepExpiredLocked(now)
	full := len(s.sessions) >= maxSessions
	s.mu.Unlock()
	if full {
		return Task{}, ErrBusy
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Task{}, err
	}
	keyB64 := base64.StdEncoding.EncodeToString(key)

	parsed, err := s.postJSON(ctx, "/lite/create_bind_task", map[string]string{"key": keyB64})
	if err != nil {
		for i := range key {
			key[i] = 0
		}
		return Task{}, err
	}
	data, _ := parsed["data"].(map[string]any)
	qqTaskID, _ := data["task_id"].(string)
	qqTaskID = strings.TrimSpace(qqTaskID)
	if !validTaskID(qqTaskID) {
		for i := range key {
			key[i] = 0
		}
		return Task{}, ErrUpstream
	}

	qrURL := s.connectOrigin + "/qqbot/openclaw/connect.html?task_id=" + url.QueryEscape(qqTaskID) + "&_wv=2"
	id := securefs.ID()
	expiresAt := s.now().Add(s.sessionTTL)
	sess := &session{
		id:        id,
		qqTaskID:  qqTaskID,
		bindKey:   key,
		qrURL:     qrURL,
		expiresAt: expiresAt,
	}

	s.mu.Lock()
	s.sweepExpiredLocked(s.now())
	if len(s.sessions) >= maxSessions {
		s.mu.Unlock()
		sess.clearSecrets()
		return Task{}, ErrBusy
	}
	s.sessions[id] = sess
	s.mu.Unlock()

	return Task{
		ID:              id,
		QRCodeURL:       qrURL,
		IntervalSeconds: s.pollInterval,
		ExpiresAt:       expiresAt.UTC(),
	}, nil
}

// Poll checks the binding task status once. Concurrent polls on the same task
// serialize on the session mutex, and terminal results are retained briefly
// for idempotent retries after bind keys have been cleared.
func (s *Service) Poll(ctx context.Context, id string, saveSecret SecretSaver) (PollResult, error) {
	s.mu.Lock()
	sess, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return PollResult{}, ErrNotFound
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()

	if sess.deleted {
		return PollResult{}, ErrNotFound
	}
	now := s.now()
	if sess.terminal != nil {
		if !now.Before(sess.terminalUntil) {
			s.mu.Lock()
			if cur := s.sessions[id]; cur == sess {
				delete(s.sessions, id)
			}
			s.mu.Unlock()
			return PollResult{}, ErrNotFound
		}
		return *sess.terminal, nil
	}
	if !now.Before(sess.expiresAt) {
		res := PollResult{Status: "expired", Code: "EXPIRED", Message: "二维码已过期，请重新生成"}
		s.markTerminal(sess, res, now)
		return res, nil
	}

	parsed, err := s.postJSON(ctx, "/lite/poll_bind_result", map[string]string{"task_id": sess.qqTaskID})
	if err != nil {
		return PollResult{}, err
	}
	data, ok := parsed["data"].(map[string]any)
	if !ok || data == nil {
		return PollResult{}, ErrUpstream
	}
	return s.handlePollPayload(sess, data, saveSecret, s.now()), nil
}

func (s *Service) markTerminal(sess *session, res PollResult, now time.Time) {
	sess.clearSecrets()
	copyRes := res
	sess.terminal = &copyRes
	sess.terminalUntil = now.Add(s.terminalGrace)
}

func (s *Service) handlePollPayload(sess *session, data map[string]any, saveSecret SecretSaver, now time.Time) PollResult {
	rawStatus := bindStatusNone
	if num, ok := data["status"].(float64); ok {
		rawStatus = int(num)
	}
	switch rawStatus {
	case bindStatusExpired:
		res := PollResult{Status: "expired", Code: "EXPIRED", Message: "二维码已过期，请重新生成"}
		s.markTerminal(sess, res, now)
		return res
	case bindStatusCompleted:
		appID, _ := data["bot_appid"].(string)
		appID = strings.TrimSpace(appID)
		encSecret, _ := data["bot_encrypt_secret"].(string)
		encSecret = strings.TrimSpace(encSecret)
		if !appIDPattern.MatchString(appID) || encSecret == "" {
			res := PollResult{Status: "error", Code: "INVALID_PAYLOAD", Message: "扫码成功但返回的应用凭证格式无效"}
			s.markTerminal(sess, res, now)
			return res
		}
		secret, err := decryptSecret(encSecret, sess.bindKey)
		if err != nil {
			res := PollResult{Status: "error", Code: "DECRYPT_FAILED", Message: "QQ 机器人密钥解密失败，请重试"}
			s.markTerminal(sess, res, now)
			return res
		}
		secret = strings.TrimSpace(secret)
		if len(secret) < 32 || len(secret) > 4096 || strings.ContainsAny(secret, "\r\n\x00") {
			res := PollResult{Status: "error", Code: "INVALID_SECRET", Message: "QQ 机器人 AppSecret 不符合 Core 凭据要求（需 32 至 4096 字符且不含换行）"}
			s.markTerminal(sess, res, now)
			return res
		}
		if saveSecret == nil {
			res := PollResult{Status: "error", Code: "INTERNAL_ERROR", Message: "未配置凭据保存逻辑"}
			s.markTerminal(sess, res, now)
			return res
		}
		ref, err := saveSecret(appID, secret)
		if err != nil {
			var conflict *SecretConflictError
			if errors.As(err, &conflict) {
				res := PollResult{Status: "error", Code: conflict.Code, Message: conflict.Message}
				s.markTerminal(sess, res, now)
				return res
			}
			res := PollResult{Status: "error", Code: "SAVE_FAILED", Message: "保存 QQ 机器人凭据失败"}
			s.markTerminal(sess, res, now)
			return res
		}
		res := PollResult{
			Status:          "created",
			AppID:           appID,
			SecretReference: ref,
		}
		s.markTerminal(sess, res, now)
		return res
	default:
		return PollResult{Status: "pending"}
	}
}

// QRCodePNG renders the session's authorization URL as a PNG QR image.
func (s *Service) QRCodePNG(id string) ([]byte, error) {
	s.mu.Lock()
	sess, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok {
		return nil, ErrNotFound
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.deleted || sess.terminal != nil || sess.qrURL == "" || !s.now().Before(sess.expiresAt) {
		return nil, ErrNotFound
	}
	return qrcode.Encode(sess.qrURL, qrcode.Medium, 256)
}

// Delete cancels a session and zeros its sensitive material immediately.
func (s *Service) Delete(id string) {
	s.mu.Lock()
	sess, ok := s.sessions[id]
	if ok {
		delete(s.sessions, id)
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	sess.mu.Lock()
	sess.deleted = true
	sess.clearSecrets()
	sess.mu.Unlock()
}

// decryptSecret decrypts base64(nonce[12] || ciphertext || gcmTag[16]) using a 32-byte AES-256 key.
func decryptSecret(encoded string, key []byte) (string, error) {
	if len(key) != 32 {
		return "", errors.New("invalid bind key length")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	if len(raw) <= 12+16 {
		return "", errors.New("encrypted secret too short")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := raw[:12]
	ciphertextWithTag := raw[12:]
	plaintext, err := gcm.Open(nil, nonce, ciphertextWithTag, nil)
	if err != nil {
		return "", err
	}
	defer clear(plaintext)
	return string(plaintext), nil
}

// SaveSecretExclusive writes secret to <configDir>/secrets/qq-official-<appID>[-suffix].secret
// using exclusive private creation, verifying all config secret naming invariants.
func SaveSecretExclusive(configDir, appID, secret string) (string, error) {
	if !appIDPattern.MatchString(appID) {
		return "", errors.New("invalid app id")
	}
	baseName := "qq-official-" + appID + ".secret"
	if len(baseName) > 64 {
		baseName = "qq-official-" + appID[:32] + ".secret"
	}
	secretsDir := filepath.Join(configDir, "secrets")
	if err := securefs.PrivateDir(secretsDir); err != nil {
		return "", err
	}
	data := []byte(secret + "\n")
	defer clear(data)
	for attempt := 0; attempt < 5; attempt++ {
		name := baseName
		if attempt > 0 {
			var suffix [4]byte
			if _, err := rand.Read(suffix[:]); err != nil {
				return "", err
			}
			hexSuffix := hex.EncodeToString(suffix[:])
			stem := strings.TrimSuffix(baseName, ".secret")
			maxStem := 64 - len(".secret") - 1 - len(hexSuffix)
			if len(stem) > maxStem {
				stem = stem[:maxStem]
			}
			name = stem + "-" + hexSuffix + ".secret"
		}
		if !secretNamePattern.MatchString(name) || !packagefs.SafePath(name) {
			continue
		}
		ref := "file:" + name
		if !config.IsSecretRef(ref) {
			continue
		}
		err := securefs.WriteExclusive(filepath.Join(secretsDir, name), data)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return ref, nil
	}
	return "", errors.New("unable to allocate unique secret filename")
}
