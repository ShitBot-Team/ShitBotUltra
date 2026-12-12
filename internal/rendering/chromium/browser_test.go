package chromium

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
	"github.com/coder/websocket"
)

func TestProbeRejectsMissingOrInvalidExecutables(t *testing.T) {
	ctx := context.Background()
	if _, err := Probe(ctx, filepath.Join(t.TempDir(), "missing.exe")); err == nil {
		t.Fatal("expected error for missing executable")
	}
	dir := t.TempDir()
	if _, err := Probe(ctx, dir); err == nil {
		t.Fatal("expected error when path is a directory")
	}
	dummy := filepath.Join(dir, "not-a-browser.txt")
	if err := os.WriteFile(dummy, []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Probe(ctx, dummy); err == nil {
		t.Fatal("expected error when executable is not a valid Chromium binary")
	}
	if runtime.GOOS != "windows" {
		nonExec := filepath.Join(dir, "non-exec-browser")
		if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Probe(ctx, nonExec); err == nil {
			t.Fatal("expected error when browser executable lacks execute permission")
		}
	}
}

func TestBrowserArgsSandboxSafe(t *testing.T) {
	args := browserArgs("/tmp/cdp-profile")
	if slices.Contains(args, "--no-sandbox") || slices.Contains(args, "--allow-file-access-from-files") {
		t.Fatalf("unexpected insecure browser flags in %v", args)
	}
	if !slices.Contains(args, "--headless") || !slices.Contains(args, "--disable-extensions") {
		t.Fatalf("expected headless and disable-extensions flags in %v", args)
	}
	cmd := exec.Command("echo")
	applyPlatformProcessOptions(cmd)
}

func TestReadDevToolsURL(t *testing.T) {
	wsURL, err := readDevToolsURL(strings.NewReader("booting...\nDevTools listening on ws://127.0.0.1:9222/devtools/browser/abc\n"))
	if err != nil {
		t.Fatal(err)
	}
	if wsURL != "ws://127.0.0.1:9222/devtools/browser/abc" {
		t.Fatalf("unexpected wsURL: %q", wsURL)
	}
}

func TestProbeAndCaptureEndpointMockCDP(t *testing.T) {
	var mu sync.Mutex
	var recorded []string
	var continueIDs []string
	var failIDs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		var evalCount int
		navigated := false
		sentLoad := false
		maybeSendLoad := func(sessionID string) {
			mu.Lock()
			ready := navigated && len(continueIDs) > 0 && len(failIDs) > 0 && !sentLoad
			if ready {
				sentLoad = true
			}
			mu.Unlock()
			if ready {
				b, _ := json.Marshal(map[string]any{
					"sessionId": sessionID,
					"method":    "Page.loadEventFired",
					"params":    map[string]any{"timestamp": 1.0},
				})
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
		}
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var req struct {
				ID        int64           `json:"id"`
				SessionID string          `json:"sessionId"`
				Method    string          `json:"method"`
				Params    json.RawMessage `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil {
				return
			}
			mu.Lock()
			recorded = append(recorded, req.Method)
			mu.Unlock()

			send := func(payload any) {
				b, _ := json.Marshal(payload)
				_ = conn.Write(ctx, websocket.MessageText, b)
			}

			switch req.Method {
			case "Browser.getVersion":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"product":   "HeadlessChrome/142.0.7444.59",
						"revision":  "1522585",
						"userAgent": "Mozilla/5.0",
						"jsVersion": "14.2",
					},
				})
			case "Target.createTarget":
				send(map[string]any{"id": req.ID, "result": map[string]any{"targetId": "target-1"}})
			case "Target.attachToTarget":
				send(map[string]any{"id": req.ID, "result": map[string]any{"sessionId": "session-1"}})
			case "Fetch.continueRequest":
				var p struct {
					RequestID string `json:"requestId"`
				}
				_ = json.Unmarshal(req.Params, &p)
				mu.Lock()
				continueIDs = append(continueIDs, p.RequestID)
				mu.Unlock()
				send(map[string]any{"id": req.ID, "result": map[string]any{}})
				maybeSendLoad(req.SessionID)
			case "Fetch.failRequest":
				var p struct {
					RequestID string `json:"requestId"`
				}
				_ = json.Unmarshal(req.Params, &p)
				mu.Lock()
				failIDs = append(failIDs, p.RequestID)
				mu.Unlock()
				send(map[string]any{"id": req.ID, "result": map[string]any{}})
				maybeSendLoad(req.SessionID)
			case "Page.navigate":
				mu.Lock()
				navigated = true
				mu.Unlock()
				send(map[string]any{"id": req.ID, "result": map[string]any{"frameId": "f1"}})
				// Trigger one allowed request and one external blocked request before load completes.
				send(map[string]any{
					"sessionId": req.SessionID,
					"method":    "Fetch.requestPaused",
					"params": map[string]any{
						"requestId": "req-local",
						"request":   map[string]any{"url": "http://127.0.0.1:9999/tok/index.html"},
					},
				})
				send(map[string]any{
					"sessionId": req.SessionID,
					"method":    "Fetch.requestPaused",
					"params": map[string]any{
						"requestId": "req-ext",
						"request":   map[string]any{"url": "https://evil.example/leak.png"},
					},
				})
			case "Runtime.evaluate":
				evalCount++
				var val any = true
				if evalCount == 1 {
					val = nil
				}
				send(map[string]any{"id": req.ID, "result": map[string]any{"result": map[string]any{"type": "boolean", "value": val}}})
			case "Page.captureScreenshot":
				png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nmock"))
				send(map[string]any{"id": req.ID, "result": map[string]any{"data": png}})
			default:
				send(map[string]any{"id": req.ID, "result": map[string]any{}})
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	probe, err := probeEndpoint(ctx, wsURL)
	if err != nil {
		t.Fatal(err)
	}
	if probe.Product != "HeadlessChrome/142.0.7444.59" || probe.UserAgent != "Mozilla/5.0" || probe.JSVersion != "14.2" {
		t.Fatalf("unexpected probe result: %+v", probe)
	}

	mismatch := Browser{Version: "HeadlessChrome/99.0.0.0"}
	if _, err := mismatch.captureEndpoint(ctx, wsURL, "http://127.0.0.1:9999/tok/", "http://127.0.0.1:9999/tok/index.html", render.Manifest{ID: "t", Version: "1"}, render.Request{Width: 800, Height: 600, Scale: 1}); err == nil {
		t.Fatal("expected browser_version mismatch error")
	}

	b := Browser{Version: "HeadlessChrome/142.0.7444.59"}
	out, err := b.captureEndpoint(ctx, wsURL, "http://127.0.0.1:9999/tok/", "http://127.0.0.1:9999/tok/index.html", render.Manifest{ID: "t", Version: "1", Entry: "index.html"}, render.Request{Width: 800, Height: 600, Scale: 1, Format: "png"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "\x89PNG\r\n\x1a\nmock" {
		t.Fatalf("unexpected screenshot bytes: %q", string(out))
	}

	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(continueIDs, "req-local") || !slices.Contains(failIDs, "req-ext") {
		t.Fatalf("expected local request allowed and external blocked: continue=%v fail=%v", continueIDs, failIDs)
	}
	if !slices.Contains(recorded, "Page.captureScreenshot") {
		t.Fatalf("expected screenshot command, recorded=%v", recorded)
	}
}
