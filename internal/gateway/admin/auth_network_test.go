package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
)

func TestLoopbackNoTokenSBUValidationAndRemoteTokenGuard(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		cfg.HTTP.AllowedHosts = []string{"panel.example.com"}
	})
	evCh := subscribeEvents(t, env.engine.Events)
	_ = evCh

	// 1. Loopback request with X-SBU-Client: sbu-webui and NO token -> 200 OK.
	for _, tc := range []struct {
		name       string
		remoteAddr string
		host       string
		headerName string
		headerVal  string
	}{
		{"ipv4_xsbu", "127.0.0.1:51234", "127.0.0.1:8080", "X-SBU-Client", "sbu-webui"},
		{"ipv4_localhost_host", "127.0.0.1:51234", "localhost:8080", "X-SBU-Client", "sbu"},
		{"ipv6_loopback_fallback_sbu", "[::1]:51234", "127.0.0.1:8080", "sbu", "sbu-desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			req.Header.Set(tc.headerName, tc.headerVal)
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 OK for loopback no-token request, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	// 2. Loopback request WITHOUT X-SBU-Client or with invalid sbu -> 400 INVALID_REQUEST
	//    even on loopback or with valid Authorization header, and ?sbu= is NOT accepted on non-ws HTTP paths.
	for _, tc := range []struct {
		name   string
		target string
		sbu    string
		auth   string
	}{
		{"missing_sbu_no_auth", "/api/v1/status", "", ""},
		{"missing_sbu_with_valid_auth", "/api/v1/status", "", "Bearer " + config.DefaultAdminToken},
		{"invalid_sbu_format", "/api/v1/status", "webui", "Bearer " + config.DefaultAdminToken},
		{"invalid_sbu_underscore", "/api/v1/status", "sbu_webui", ""},
		{"invalid_sbu_trailing_hyphen", "/api/v1/status", "sbu-", ""},
		{"query_sbu_disallowed_on_http", "/api/v1/status?sbu=sbu-webui", "", ""},
	} {
		t.Run("bad_sbu_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.RemoteAddr = "127.0.0.1:51234"
			req.Host = "127.0.0.1:8080"
			if tc.sbu != "" {
				req.Header.Set("X-SBU-Client", tc.sbu)
			}
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_REQUEST" {
				t.Fatalf("expected 400 INVALID_REQUEST, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	// 3. checkOrigin still runs BEFORE validateSBURequest (bad Host without sbu -> 403 FORBIDDEN).
	badHostReq := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	badHostReq.RemoteAddr = "127.0.0.1:51234"
	badHostReq.Host = "evil.example.com"
	badHostRec := httptest.NewRecorder()
	env.handler.ServeHTTP(badHostRec, badHostReq)
	if badHostRec.Code != http.StatusForbidden || decodeAPIErrorCode(t, badHostRec.Body.Bytes()) != "FORBIDDEN" {
		t.Fatalf("expected 403 FORBIDDEN before sbu check, got %d: %s", badHostRec.Code, badHostRec.Body.String())
	}

	// 4. Remote request (192.0.2.1 or non-loopback Host) without token or with default admin123 is rejected (401/403).
	for _, tc := range []struct {
		name       string
		remoteAddr string
		host       string
		auth       string
		wantCode   int
	}{
		{"remote_ip_no_token_default", "192.0.2.1:1234", "127.0.0.1:8080", "", http.StatusForbidden},
		{"remote_ip_default_token", "192.0.2.1:1234", "127.0.0.1:8080", "Bearer " + config.DefaultAdminToken, http.StatusForbidden},
		{"non_loopback_host_no_token", "127.0.0.1:51234", "panel.example.com", "", http.StatusForbidden},
		{"non_loopback_host_default_token", "127.0.0.1:51234", "panel.example.com", "Bearer " + config.DefaultAdminToken, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			req.Header.Set("X-SBU-Client", "sbu-webui")
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("got HTTP %d (%s), want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			if decodeAPIErrorCode(t, rec.Body.Bytes()) != "INSECURE_DEFAULT_TOKEN" {
				t.Fatalf("expected INSECURE_DEFAULT_TOKEN, got %s", rec.Body.String())
			}
		})
	}

	// 5. After rotating to custom token, remote request requires Bearer token (401 without, 200 with).
	const customTok = "custom-remote-admin-token-2026"
	rotRec := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", "", "", map[string]any{"new_token": customTok})
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate token failed: %d: %s", rotRec.Code, rotRec.Body.String())
	}
	for _, tc := range []struct {
		name string
		host string
		auth string
		want int
	}{
		{"remote_ip_no_token_custom", "127.0.0.1:8080", "", http.StatusUnauthorized},
		{"remote_host_no_token_custom", "panel.example.com", "", http.StatusUnauthorized},
		{"remote_host_valid_token", "panel.example.com", "Bearer " + customTok, http.StatusOK},
		{"remote_ip_valid_token", "127.0.0.1:8080", "Bearer " + customTok, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.RemoteAddr = "192.0.2.1:1234"
			req.Host = tc.host
			req.Header.Set("X-SBU-Client", "sbu-webui")
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got HTTP %d (%s), want %d", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	// 6. Handler constructed for 0.0.0.0:17880 still allows local 127.0.0.1:17880 and localhost:17880.
	publicHandler := New(env.engine, func() any { return map[string]any{"ok": true} }, "0.0.0.0:17880")
	for _, host := range []string{"127.0.0.1:17880", "localhost:17880"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
		req.RemoteAddr = "127.0.0.1:51234"
		req.Host = host
		req.Header.Set("X-SBU-Client", "sbu-webui")
		rec := httptest.NewRecorder()
		publicHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("0.0.0.0:17880 handler rejected local Host %q: %d %s", host, rec.Code, rec.Body.String())
		}
	}
}

func TestNetworkAccessEndpointAndAtomicTokenUpdate(t *testing.T) {
	nodeSecret := strings.Repeat("n", 32)
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", nodeSecret)
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref, IdentityMode: "offline", SessionAuthority: true,
		}}
	})
	evCh := subscribeEvents(t, env.engine.Events)

	// 1. Initial GET /api/v1/http/network-access (loopback no-token entry!).
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/http/network-access", "", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /http/network-access = %d: %s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on GET /http/network-access")
	}
	var state networkAccessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Mode != "loopback" || state.Listen != "127.0.0.1:17880" || state.HasCustomAdminToken || state.RestartRequired || state.TLSConfigured || state.AllowInsecureRemote || len(state.AllowedHosts) != 0 {
		t.Fatalf("unexpected initial network-access state: %+v", state)
	}

	// 2. Switching to lan or public without custom token fails with 400 INSECURE_DEFAULT_TOKEN.
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"lan_no_token", map[string]any{"mode": "lan", "allowed_hosts": []string{"192.168.1.10:17880"}}},
		{"public_no_token", map[string]any{"mode": "public", "allowed_hosts": []string{"panel.example.com:17880"}, "allow_insecure_remote": true}},
		{"lan_default_admin123", map[string]any{"mode": "lan", "allowed_hosts": []string{"192.168.1.10:17880"}, "new_token": config.DefaultAdminToken}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", "", "", tc.body)
			if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INSECURE_DEFAULT_TOKEN" {
				t.Fatalf("expected 400 INSECURE_DEFAULT_TOKEN, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	// 3. Failed validation (stale If-Match or secret collision) must NOT modify secrets/admin.token or config.yaml.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", "", `"stale-revision"`, map[string]any{
		"mode":          "lan",
		"allowed_hosts": []string{"192.168.1.10:17880"},
		"new_token":     "should-not-be-written-token",
	})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "REVISION_CONFLICT" {
		t.Fatalf("expected 409 REVISION_CONFLICT, got %d: %s", rec.Code, rec.Body.String())
	}
	if env.engine.CurrentAdminToken() != config.DefaultAdminToken {
		t.Fatal("admin token changed despite REVISION_CONFLICT")
	}

	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", "", "", map[string]any{
		"mode":          "lan",
		"allowed_hosts": []string{"192.168.1.10:17880"},
		"new_token":     nodeSecret,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on secret conflict, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Switching to LAN WITH new_token atomically writes secrets/admin.token, updates config.yaml, and emits events.
	const lanToken = "strong-lan-admin-token-2026"
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", "", etag, map[string]any{
		"mode":          "lan",
		"allowed_hosts": []string{"192.168.1.10:17880"},
		"new_token":     lanToken,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /http/network-access (lan) = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Mode != "lan" || state.Listen != "0.0.0.0:17880" || !state.AllowInsecureRemote || !state.HasCustomAdminToken || !state.RestartRequired || len(state.AllowedHosts) != 1 || state.AllowedHosts[0] != "192.168.1.10:17880" {
		t.Fatalf("unexpected LAN network-access response: %+v", state)
	}
	waitForEvent(t, evCh, "admin_token.changed")
	waitForEvent(t, evCh, "config.saved")

	if env.engine.CurrentAdminToken() != lanToken || !env.engine.HasCustomAdminToken() {
		t.Fatalf("engine admin token not updated: %q", env.engine.CurrentAdminToken())
	}
	secretDisk, err := os.ReadFile(filepath.Join(env.dir, "secrets", "admin.token"))
	if err != nil || strings.TrimSpace(string(secretDisk)) != lanToken {
		t.Fatalf("secrets/admin.token mismatch: got %q err=%v", string(secretDisk), err)
	}
	doc, err := env.engine.ConfigStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	cfgOnDisk, err := config.Decode([]byte(doc.Text))
	if err != nil {
		t.Fatalf("saved config.yaml invalid: %v\n%s", err, doc.Text)
	}
	if cfgOnDisk.HTTP.Listen != "0.0.0.0:17880" || !cfgOnDisk.HTTP.AllowInsecureRemote || len(cfgOnDisk.HTTP.AllowedHosts) != 1 || cfgOnDisk.HTTP.AllowedHosts[0] != "192.168.1.10:17880" {
		t.Fatalf("unexpected http config on disk: %+v", cfgOnDisk.HTTP)
	}

	// 5. Public mode requires allowed_hosts and explicit allow_insecure_remote (when no TLS); succeeds when provided without needing new_token again.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", lanToken, "", map[string]any{
		"mode":                  "public",
		"allowed_hosts":         []string{"panel.example.com:17880"},
		"allow_insecure_remote": false,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when public without TLS and allow_insecure_remote=false, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", lanToken, "", map[string]any{
		"mode":                  "public",
		"allowed_hosts":         []string{"panel.example.com:17880"},
		"allow_insecure_remote": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /http/network-access (public) = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Mode != "public" || state.Listen != "0.0.0.0:17880" || !state.HasCustomAdminToken || !state.RestartRequired {
		t.Fatalf("unexpected public state: %+v", state)
	}

	// 6. Switching back to loopback resets listen to 127.0.0.1:17880 and allow_insecure_remote to false.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/http/network-access", lanToken, "", map[string]any{
		"mode": "loopback",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /http/network-access (loopback) = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Mode != "loopback" || state.Listen != "127.0.0.1:17880" || state.AllowInsecureRemote {
		t.Fatalf("unexpected loopback state: %+v", state)
	}
}
