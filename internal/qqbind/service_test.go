package qqbind

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func encryptForTest(t *testing.T, key []byte, plaintext string) string {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := []byte("0123456789ab")
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed)
}

func newTestService(srv *httptest.Server) *Service {
	s := NewService()
	s.baseURL = srv.URL
	s.connectOrigin = srv.URL
	s.httpClient = srv.Client()
	s.allowPrivate = true
	s.terminalGrace = 5 * time.Second
	return s
}

func TestStartPollCreateAndIdempotentGrace(t *testing.T) {
	var capturedKey []byte
	var pollCalls atomic.Int32
	secret := strings.Repeat("S", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lite/create_bind_task":
			var body struct {
				Key string `json:"key"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			key, err := base64.StdEncoding.DecodeString(body.Key)
			if err != nil || len(key) != 32 {
				t.Errorf("expected 32-byte key, got len=%d err=%v", len(key), err)
			}
			capturedKey = key
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data":    map[string]any{"task_id": "qq-task-123"},
			})
		case "/lite/poll_bind_result":
			call := pollCalls.Add(1)
			if call == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"retcode": 0,
					"data":    map[string]any{"status": bindStatusPending},
				})
				return
			}
			time.Sleep(30 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data": map[string]any{
					"status":             bindStatusCompleted,
					"bot_appid":          "102030405",
					"bot_encrypt_secret": encryptForTest(t, capturedKey, secret),
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := newTestService(srv)
	task, err := svc.Start(context.Background())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if !strings.Contains(task.QRCodeURL, "task_id=qq-task-123") {
		t.Fatalf("unexpected qrcode url: %s", task.QRCodeURL)
	}
	qrPNG, err := svc.QRCodePNG(task.ID)
	if err != nil {
		t.Fatalf("QRCodePNG failed: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(qrPNG)); err != nil {
		t.Fatalf("invalid PNG QR output: %v", err)
	}

	var saveCalls atomic.Int32
	saver := func(appID, got string) (string, error) {
		saveCalls.Add(1)
		if appID != "102030405" || got != secret {
			t.Errorf("unexpected credentials: appID=%q secret=%q", appID, got)
		}
		return "file:qq-official-102030405.secret", nil
	}

	pending, err := svc.Poll(context.Background(), task.ID, saver)
	if err != nil || pending.Status != "pending" {
		t.Fatalf("expected pending, got %+v err=%v", pending, err)
	}

	// Concurrent polls on completion must save exactly once and return identical terminal result.
	var wg sync.WaitGroup
	results := make([]PollResult, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = svc.Poll(context.Background(), task.ID, saver)
		}(i)
	}
	wg.Wait()

	if saveCalls.Load() != 1 {
		t.Fatalf("expected saveSecret called once, got %d", saveCalls.Load())
	}
	for i, res := range results {
		if errs[i] != nil || res.Status != "created" || res.AppID != "102030405" || res.SecretReference != "file:qq-official-102030405.secret" {
			t.Fatalf("poll[%d] unexpected: %+v err=%v", i, res, errs[i])
		}
	}

	// Bind key must be wiped after terminal transition, and QR endpoint must reject completed task.
	svc.mu.Lock()
	sess := svc.sessions[task.ID]
	svc.mu.Unlock()
	if len(sess.bindKey) != 0 || sess.qqTaskID != "" {
		t.Fatalf("expected sensitive fields cleared after completion")
	}
	if _, err := svc.QRCodePNG(task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for completed task QR, got %v", err)
	}

	// Delete wipes grace entry immediately.
	svc.Delete(task.ID)
	if _, err := svc.Poll(context.Background(), task.ID, saver); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestDecryptAndValidationFailures(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	if _, err := decryptSecret("not-base64!", key); err == nil {
		t.Fatal("expected error for invalid base64")
	}
	shortPayload := base64.StdEncoding.EncodeToString(make([]byte, 28))
	if _, err := decryptSecret(shortPayload, key); err == nil {
		t.Fatal("expected error for short GCM payload")
	}
	if _, err := decryptSecret(encryptForTest(t, key, "valid-payload"), key[:16]); err == nil {
		t.Fatal("expected error for wrong key length")
	}

	var capturedKey []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lite/create_bind_task" {
			var body struct {
				Key string `json:"key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			capturedKey, _ = base64.StdEncoding.DecodeString(body.Key)
			_ = json.NewEncoder(w).Encode(map[string]any{"retcode": 0, "data": map[string]any{"task_id": "t1"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"retcode": 0,
			"data": map[string]any{
				"status":             bindStatusCompleted,
				"bot_appid":          "123456",
				"bot_encrypt_secret": encryptForTest(t, capturedKey, "too-short-secret"),
			},
		})
	}))
	defer srv.Close()

	svc := newTestService(srv)
	task, err := svc.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Poll(context.Background(), task.ID, func(_, _ string) (string, error) {
		t.Fatal("saveSecret must not be called for short secret")
		return "", nil
	})
	if err != nil || res.Status != "error" || res.Code != "INVALID_SECRET" {
		t.Fatalf("expected INVALID_SECRET, got %+v err=%v", res, err)
	}
}

func TestCapacityReturnsBusyWithoutEvictingActive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"retcode": 0, "data": map[string]any{"task_id": "task-ok"}})
	}))
	defer srv.Close()

	svc := newTestService(srv)
	first, err := svc.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < maxSessions; i++ {
		if _, err := svc.Start(context.Background()); err != nil {
			t.Fatalf("session %d failed: %v", i, err)
		}
	}
	if _, err := svc.Start(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy at capacity, got %v", err)
	}
	if _, err := svc.QRCodePNG(first.ID); err != nil {
		t.Fatalf("active first session must not be evicted: %v", err)
	}
}

func TestSaveSecretExclusiveHandlesCollisionsAndNames(t *testing.T) {
	dir := t.TempDir()
	secret := strings.Repeat("a", 32)
	ref1, err := SaveSecretExclusive(dir, "102030", secret)
	if err != nil || ref1 != "file:qq-official-102030.secret" {
		t.Fatalf("unexpected ref1=%q err=%v", ref1, err)
	}
	ref2, err := SaveSecretExclusive(dir, "102030", secret)
	if err != nil || ref2 == ref1 || !strings.HasPrefix(ref2, "file:qq-official-102030-") {
		t.Fatalf("unexpected collision ref2=%q err=%v", ref2, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "secrets", strings.TrimPrefix(ref1, "file:")))
	if err != nil || strings.TrimSpace(string(raw)) != secret {
		t.Fatalf("saved secret mismatch: %q err=%v", string(raw), err)
	}
	if _, err := SaveSecretExclusive(dir, "../bad", secret); err == nil {
		t.Fatal("expected invalid app id rejection")
	}
}

func TestDeleteBlocksInFlightPollAndMissingDataReturnsUpstream(t *testing.T) {
	pollCount := atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lite/create_bind_task" {
			_ = json.NewEncoder(w).Encode(map[string]any{"retcode": 0, "data": map[string]any{"task_id": "t-race"}})
			return
		}
		pollCount.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"retcode": 0})
	}))
	defer srv.Close()

	svc := newTestService(srv)
	task, err := svc.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Poll(context.Background(), task.ID, nil); !errors.Is(err, ErrUpstream) {
		t.Fatalf("expected ErrUpstream for missing data object, got %v", err)
	}

	// Simulate Delete racing after Poll acquired sess pointer but before sess.mu.Lock.
	before := pollCount.Load()
	svc.mu.Lock()
	sess := svc.sessions[task.ID]
	svc.mu.Unlock()
	sess.mu.Lock()
	done := make(chan error, 1)
	go func() {
		_, pollErr := svc.Poll(context.Background(), task.ID, nil)
		done <- pollErr
	}()
	time.Sleep(20 * time.Millisecond)
	sess.deleted = true
	sess.clearSecrets()
	sess.mu.Unlock()
	if err := <-done; !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for deleted session, got %v", err)
	}
	if pollCount.Load() != before {
		t.Fatalf("deleted session must not call upstream poll")
	}
}
