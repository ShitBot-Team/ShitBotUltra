package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

func newTestAdminHandler(t *testing.T) (*bootstrap.Engine, *Handler, string) {
	t.Helper()
	dir := t.TempDir()
	cs, cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "data", "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := bootstrap.New(context.Background(), dir, cfg, cs, db, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.Close)

	handler := New(engine, func() any {
		return map[string]any{"ok": true}
	}, "127.0.0.1:8080")
	return engine, handler, dir
}

func doAdminJSON(t *testing.T, h http.Handler, method, path, token, ifMatch string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-SBU-Client", "sbu-test")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRenderingBrowserAdminEndpoints(t *testing.T) {
	engine, h, dir := newTestAdminHandler(t)
	token := engine.CurrentAdminToken()

	// Missing X-SBU-Client rejected with 400 even on loopback with valid token.
	noSBUReq := httptest.NewRequest(http.MethodGet, "/api/v1/rendering/browser", nil)
	noSBUReq.Host = "127.0.0.1:8080"
	noSBUReq.RemoteAddr = "127.0.0.1:54321"
	noSBUReq.Header.Set("Authorization", "Bearer "+token)
	noSBURec := httptest.NewRecorder()
	h.ServeHTTP(noSBURec, noSBUReq)
	if noSBURec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without X-SBU-Client, got %d: %s", noSBURec.Code, noSBURec.Body.String())
	}

	// Wrong token rejected with 401; remote without token rejected with 403/401.
	if rec := doAdminJSON(t, h, http.MethodGet, "/api/v1/rendering/browser", "wrong-token", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", rec.Code)
	}
	remoteReq := httptest.NewRequest(http.MethodGet, "/api/v1/rendering/browser", nil)
	remoteReq.Host = "127.0.0.1:8080"
	remoteReq.RemoteAddr = "192.0.2.1:1234"
	remoteReq.Header.Set("X-SBU-Client", "sbu-test")
	remoteRec := httptest.NewRecorder()
	h.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusForbidden && remoteRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 403/401 on remote without token, got %d", remoteRec.Code)
	}

	// GET /api/v1/rendering includes additive browser fields.
	rec := doAdminJSON(t, h, http.MethodGet, "/api/v1/rendering", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/rendering = %d: %s", rec.Code, rec.Body.String())
	}
	var renderingPayload struct {
		Enabled        bool     `json:"enabled"`
		APIVersion     int      `json:"api_version"`
		Providers      []string `json:"providers"`
		BrowserPath    string   `json:"browser_path"`
		BrowserVersion string   `json:"browser_version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &renderingPayload); err != nil {
		t.Fatal(err)
	}
	if renderingPayload.Enabled || renderingPayload.APIVersion != 1 || len(renderingPayload.Providers) == 0 {
		t.Fatalf("unexpected rendering status: %+v", renderingPayload)
	}

	// GET /api/v1/rendering/browser returns platform and default sources.
	rec = doAdminJSON(t, h, http.MethodGet, "/api/v1/rendering/browser", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/rendering/browser = %d: %s", rec.Code, rec.Body.String())
	}
	var state struct {
		Platform string `json:"platform"`
		Sources  []struct {
			ID string `json:"id"`
		} `json:"sources"`
		Task struct {
			Phase string `json:"phase"`
		} `json:"task"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Platform == "" || len(state.Sources) < 3 || state.Task.Phase != "idle" {
		t.Fatalf("unexpected browser state: %+v", state)
	}

	// Missing browser path probe returns 400 INVALID_INPUT.
	rec = doAdminJSON(t, h, http.MethodPost, "/api/v1/rendering/browser/probe", token, "", map[string]string{
		"browser_path": "does-not-exist.exe",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing probe target, got %d: %s", rec.Code, rec.Body.String())
	}

	// Apply requires If-Match ETag and rejects stale revisions.
	fakeBrowser := filepath.Join(dir, "custom-browser.exe")
	if err := os.WriteFile(fakeBrowser, []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec = doAdminJSON(t, h, http.MethodPost, "/api/v1/rendering/browser/apply", token, "", map[string]string{
		"browser_path":    "custom-browser.exe",
		"browser_version": "HeadlessChrome/142.0.7444.59",
	})
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 without If-Match, got %d", rec.Code)
	}

	secRec := doAdminJSON(t, h, http.MethodGet, "/api/v1/config/sections", token, "", nil)
	if secRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/config/sections = %d", secRec.Code)
	}
	etag := secRec.Header().Get("ETag")

	rec = doAdminJSON(t, h, http.MethodPost, "/api/v1/rendering/browser/apply", token, `"stale-revision"`, map[string]string{
		"browser_path":    "custom-browser.exe",
		"browser_version": "HeadlessChrome/142.0.7444.59",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale ETag, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doAdminJSON(t, h, http.MethodPost, "/api/v1/rendering/browser/apply", token, etag, map[string]string{
		"browser_path":    "custom-browser.exe",
		"browser_version": "HeadlessChrome/142.0.7444.59",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on apply, got %d: %s", rec.Code, rec.Body.String())
	}
	var applyResp struct {
		Applied        bool   `json:"applied"`
		LiveEnabled    bool   `json:"live_enabled"`
		BrowserPath    string `json:"browser_path"`
		BrowserVersion string `json:"browser_version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &applyResp); err != nil {
		t.Fatal(err)
	}
	if !applyResp.Applied || !applyResp.LiveEnabled || applyResp.BrowserPath != "custom-browser.exe" {
		t.Fatalf("unexpected apply response: %+v", applyResp)
	}

	// Cancel / Uninstall remain safe when idle / non-managed.
	rec = doAdminJSON(t, h, http.MethodPost, "/api/v1/rendering/browser/cancel", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST cancel = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, h, http.MethodDelete, "/api/v1/rendering/browser", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE browser = %d: %s", rec.Code, rec.Body.String())
	}
}
