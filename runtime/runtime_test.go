package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
)

func apiRequest(t *testing.T, method, url, token string, body any, headers ...[2]string) (*http.Response, []byte) {
	t.Helper()
	var reader bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = *bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, &reader)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

func TestRuntimeAdminTokenPolicyAndPublicListenerGuard(t *testing.T) {
	dir := t.TempDir()
	store, cfg, err := config.Open(dir)
	if err != nil {
		t.Fatalf("config.Open failed: %v", err)
	}
	doc, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	ephemeral := strings.Replace(doc.Text, cfg.HTTP.Listen, "127.0.0.1:0", 1)
	if _, err := store.Save(ephemeral, doc.Revision); err != nil {
		t.Fatalf("set ephemeral port failed: %v", err)
	}

	webuiEnabled := false
	rt, err := New(Options{ConfigDir: dir, Version: "test-1.0", WebUI: &webuiEnabled})
	if err != nil {
		t.Fatalf("runtime.New failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- rt.Run(ctx) }()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	if err := rt.WaitReady(waitCtx); err != nil {
		t.Fatalf("WaitReady failed: %v", err)
	}
	status := rt.Status()
	if !status.DefaultAdminToken || status.PublicListener {
		t.Fatalf("expected default_admin_token=true and public_listener=false, got %+v", status)
	}

	// Authenticate using initial default token admin123.
	resp, _ := apiRequest(t, http.MethodGet, status.URL+"/api/v1/status", config.DefaultAdminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with admin123, got %d", resp.StatusCode)
	}

	// Attempting to save a public listener while still using admin123 must fail.
	resp, docBody := apiRequest(t, http.MethodGet, status.URL+"/api/v1/config", config.DefaultAdminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /config failed: %d", resp.StatusCode)
	}
	var currentDoc struct {
		Text     string `json:"text"`
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(docBody, &currentDoc); err != nil {
		t.Fatal(err)
	}
	publicText := strings.Replace(currentDoc.Text, "127.0.0.1:0", "0.0.0.0:17880", 1)
	publicText = strings.Replace(publicText, "allowed_hosts: []", "allowed_hosts:\n    - example.com", 1)
	publicText = strings.Replace(publicText, "allow_insecure_remote: false", "allow_insecure_remote: true", 1)
	ifMatch := [2]string{"If-Match", `"` + currentDoc.Revision + `"`}
	resp, errBody := apiRequest(t, http.MethodPut, status.URL+"/api/v1/config", config.DefaultAdminToken, map[string]string{
		"text": publicText,
	}, ifMatch)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(errBody), "INSECURE_DEFAULT_TOKEN") {
		t.Fatalf("expected INSECURE_DEFAULT_TOKEN block for public listener, got HTTP %d body=%s", resp.StatusCode, string(errBody))
	}

	// Cannot update admin token to admin123 again.
	resp, _ = apiRequest(t, http.MethodPut, status.URL+"/api/v1/admin-token", config.DefaultAdminToken, map[string]any{
		"new_token": config.DefaultAdminToken,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when setting default admin123, got %d", resp.StatusCode)
	}

	// Rotate admin token online; new token activates immediately and old one is revoked.
	const rotated = "strong-new-admin-token-42"
	resp, _ = apiRequest(t, http.MethodPut, status.URL+"/api/v1/admin-token", config.DefaultAdminToken, map[string]any{
		"new_token": rotated,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on token rotation, got %d", resp.StatusCode)
	}

	resp, _ = apiRequest(t, http.MethodGet, status.URL+"/api/v1/status", config.DefaultAdminToken, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old token admin123 to be rejected with 401, got %d", resp.StatusCode)
	}

	resp, statusBody := apiRequest(t, http.MethodGet, status.URL+"/api/v1/status", rotated, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected new token to succeed, got %d", resp.StatusCode)
	}
	var refreshed Status
	if err := json.Unmarshal(statusBody, &refreshed); err != nil {
		t.Fatal(err)
	}
	if refreshed.DefaultAdminToken {
		t.Fatal("expected default_admin_token to be false after rotation")
	}

	// Verify secrets/admin.token on disk holds rotated credential.
	secretBytes, err := os.ReadFile(filepath.Join(dir, "secrets", "admin.token"))
	if err != nil || strings.TrimSpace(string(secretBytes)) != rotated {
		t.Fatalf("expected secrets/admin.token updated on disk, got %q (err=%v)", string(secretBytes), err)
	}

	// Saving public listener config now succeeds once token has been changed.
	resp, saveBody := apiRequest(t, http.MethodPut, status.URL+"/api/v1/config", rotated, map[string]string{
		"text": publicText,
	}, ifMatch)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected public listener save to succeed after token rotation, got %d (%s)", resp.StatusCode, string(saveBody))
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runtime exited with error: %v", err)
	}
}

func TestRuntimePortOverride(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	dir := t.TempDir()
	webuiEnabled := false
	rt, err := New(Options{ConfigDir: dir, Version: "test-1.0", WebUI: &webuiEnabled, Port: port})
	if err != nil {
		t.Fatalf("runtime.New with Port failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- rt.Run(ctx) }()

	waitCtx, waitCancel := context.WithTimeout(ctx, 10*time.Second)
	defer waitCancel()
	if err := rt.WaitReady(waitCtx); err != nil {
		t.Fatalf("WaitReady failed: %v", err)
	}

	expectedURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	if got := rt.Status().URL; got != expectedURL {
		t.Fatalf("expected status URL %q, got %q", expectedURL, got)
	}
	rawCfg, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil || !strings.Contains(string(rawCfg), "127.0.0.1:17880") {
		t.Fatalf("expected config.yaml on disk to remain unchanged with default listen, got err=%v", err)
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("Runtime exited with error: %v", err)
	}
}
