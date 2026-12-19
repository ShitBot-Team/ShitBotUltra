package admin

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/extension"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/internal/task"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	sdkextension "github.com/ShitBot-Team/ShitBotUltra/sdk/extension"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
	"github.com/coder/websocket"
	"gopkg.in/yaml.v3"
)

type recordedBotMessage struct {
	Conversation adapter.Conversation
	Message      adapter.Message
}

type stubBotAdapter struct {
	id       string
	typ      string
	status   adapter.Status
	mu       sync.Mutex
	sent     []recordedBotMessage
	sentCh   chan recordedBotMessage
	sendErr  error
	runReady chan struct{}
}

func newStubBotAdapter(id, typ string) *stubBotAdapter {
	return &stubBotAdapter{
		id:       id,
		typ:      typ,
		status:   adapter.Status{ID: id, Type: typ, State: "connected", Capabilities: []string{"text", "image"}},
		sentCh:   make(chan recordedBotMessage, 32),
		runReady: make(chan struct{}),
	}
}

func (a *stubBotAdapter) Run(ctx context.Context, _ adapter.Sink) error {
	close(a.runReady)
	<-ctx.Done()
	return nil
}

func (a *stubBotAdapter) Send(_ context.Context, conv adapter.Conversation, msg adapter.Message) (adapter.Receipt, error) {
	a.mu.Lock()
	err := a.sendErr
	if err == nil {
		rec := recordedBotMessage{Conversation: conv, Message: msg}
		a.sent = append(a.sent, rec)
		select {
		case a.sentCh <- rec:
		default:
		}
	}
	a.mu.Unlock()
	if err != nil {
		return adapter.Receipt{}, err
	}
	return adapter.Receipt{MessageID: "rcpt-" + securefs.ID()}, nil
}

func (a *stubBotAdapter) Status() adapter.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

type adminTestEnv struct {
	engine   *bootstrap.Engine
	handler  *Handler
	dir      string
	adapters map[string]*stubBotAdapter
}

func newAdminTestEnv(t *testing.T, mutate func(dir string, cfg *config.Config)) *adminTestEnv {
	t.Helper()
	dir := t.TempDir()
	cs, cfg, err := config.Open(dir)
	if err != nil {
		t.Fatalf("config.Open: %v", err)
	}
	if mutate != nil {
		mutate(dir, &cfg)
		doc, err := cs.Read()
		if err != nil {
			t.Fatalf("cs.Read: %v", err)
		}
		raw, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatalf("yaml.Marshal: %v", err)
		}
		if _, err := cs.Save(string(raw), doc.Revision); err != nil {
			t.Fatalf("cs.Save: %v", err)
		}
	}
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "data", "core.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	// Register DB close BEFORE engine.Close so LIFO cleanup closes Engine first.
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("db.Close: %v", err)
		}
	})

	adapters := map[string]*stubBotAdapter{}
	factories := map[string]adapter.Factory{
		"fake.bot": func(ac adapter.Config) (adapter.Adapter, error) {
			a := newStubBotAdapter(ac.ID, "fake.bot")
			adapters[ac.ID] = a
			return a, nil
		},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := bootstrap.New(context.Background(), dir, cfg, cs, db, logger, factories)
	if err != nil {
		t.Fatalf("bootstrap.New: %v", err)
	}
	t.Cleanup(engine.Close)

	h := New(engine, func() any {
		return map[string]any{
			"component":           "shitbotteam.ultra.core",
			"default_admin_token": engine.IsDefaultAdminToken(),
			"webui_enabled":       engine.WebUI.Status().Enabled,
		}
	}, "127.0.0.1:8080")

	return &adminTestEnv{
		engine:   engine,
		handler:  h,
		dir:      dir,
		adapters: adapters,
	}
}

func writeTestSecret(t *testing.T, dir, name, value string) string {
	t.Helper()
	path := filepath.Join(dir, "secrets", name)
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatalf("write secret %s: %v", name, err)
	}
	return "file:" + name
}

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func doAdminRaw(t *testing.T, h http.Handler, method, path, host, origin, token, contentType, ifMatch string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = host
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-SBU-Client", "sbu-test")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeAPIErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var resp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode error payload %q: %v", string(body), err)
	}
	return resp.Error.Code
}

func subscribeEvents(t *testing.T, bus *events.Bus) <-chan events.Event {
	t.Helper()
	_, ch, cancel, ok := bus.Subscribe(0)
	if !ok {
		t.Fatal("events.Subscribe failed")
	}
	t.Cleanup(cancel)
	return ch
}

func waitForEvent(t *testing.T, ch <-chan events.Event, wantType string) events.Event {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed waiting for %q", wantType)
			}
			if ev.Type == wantType {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for SSE event %q", wantType)
		}
	}
}

func connectStubMCNode(t *testing.T, engine *bootstrap.Engine, node config.Node, token string, caps []string, onRequest func(bridge.Envelope) (any, *bridge.Error)) {
	t.Helper()
	evCh := subscribeEvents(t, engine.Events)

	srv := httptest.NewServer(engine.Hub)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithCancel(context.Background())

	header := http.Header{}
	header.Set("X-SBU-Client", "sbu-test")
	header.Set("X-SBU-Node-ID", node.ID)
	header.Set("Authorization", "Bearer "+token)
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		cancel()
		srv.Close()
		t.Fatalf("websocket.Dial: %v", err)
	}
	conn.SetReadLimit(4 << 20)

	const bootID = "boot-test-1"
	helloBytes, _ := json.Marshal(bridge.Hello{
		ProtocolVersion:  bridge.Version,
		AdapterVersion:   "1.0.0",
		NodeID:           node.ID,
		NetworkID:        node.NetworkID,
		ServerID:         node.ServerID,
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           bootID,
		Capabilities:     caps,
	})
	helloEnv, _ := json.Marshal(bridge.Envelope{
		ProtocolVersion: bridge.Version,
		SBU:             "sbu-test",
		Kind:            "control",
		Type:            "hello",
		MessageID:       securefs.ID(),
		NodeID:          node.ID,
		BootID:          bootID,
		Sequence:        0,
		OccurredAt:      time.Now().UTC(),
		Payload:         helloBytes,
	})
	if err := conn.Write(ctx, websocket.MessageText, helloEnv); err != nil {
		_ = conn.CloseNow()
		cancel()
		srv.Close()
		t.Fatalf("write hello: %v", err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		_ = conn.CloseNow()
		cancel()
		srv.Close()
		t.Fatalf("read welcome: %v", err)
	}

	var seq atomic.Uint64
	var writeMu sync.Mutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var env bridge.Envelope
			if json.Unmarshal(data, &env) != nil || env.Kind != "request" {
				continue
			}
			var payload any
			var remoteErr *bridge.Error
			if onRequest != nil {
				payload, remoteErr = onRequest(env)
			} else {
				remoteErr = &bridge.Error{Code: "UNSUPPORTED_CAPABILITY", Message: "not handled"}
			}
			rawPayload, _ := json.Marshal(payload)
			resp := bridge.Envelope{
				ProtocolVersion: bridge.Version,
				SBU:             "sbu-test",
				Kind:            "response",
				Type:            env.Type,
				MessageID:       securefs.ID(),
				RequestID:       env.RequestID,
				NodeID:          node.ID,
				BootID:          bootID,
				Sequence:        seq.Add(1),
				OccurredAt:      time.Now().UTC(),
				Payload:         rawPayload,
				Error:           remoteErr,
			}
			rawResp, _ := json.Marshal(resp)
			writeMu.Lock()
			_ = conn.Write(ctx, websocket.MessageText, rawResp)
			writeMu.Unlock()
		}
	}()

	t.Cleanup(func() {
		cancel()
		_ = conn.CloseNow()
		<-done
		srv.Close()
	})

	for {
		ev := waitForEvent(t, evCh, "node.connected")
		var data map[string]string
		if json.Unmarshal(ev.Data, &data) == nil && data["node_id"] == node.ID {
			return
		}
	}
}

func createTestShitBotSQLite(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := sql.Open("sqlite", sqlite.DSN(path))
	if err != nil {
		t.Fatalf("open legacy fixture: %v", err)
	}
	now := time.Now().UTC().Add(-time.Hour).UnixMilli()
	stmts := []string{
		`CREATE TABLE shitbot_schema (schema_key TEXT PRIMARY KEY, version INTEGER NOT NULL);`,
		`INSERT INTO shitbot_schema(schema_key, version) VALUES ('main', 7);`,
		`CREATE TABLE shitbot_bindings (id INTEGER PRIMARY KEY, player_name TEXT, player_uuid TEXT, qq_id TEXT, created_at INTEGER, updated_at INTEGER);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO shitbot_bindings(id, player_name, player_uuid, qq_id, created_at, updated_at) VALUES (1, 'LegacySteve', '', '123456789', ?, ?), (2, 'LegacyAlex', '', '', ?, ?)`, now, now, now, now); err != nil {
		_ = db.Close()
		t.Fatalf("insert bindings: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy fixture: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read legacy fixture: %v", err)
	}
	return data
}

func TestAdminHostOriginAndBearerAuth(t *testing.T) {
	env := newAdminTestEnv(t, func(_ string, cfg *config.Config) {
		cfg.HTTP.AllowedHosts = []string{"admin.example.local"}
	})
	token := env.engine.CurrentAdminToken()

	// Missing or invalid sbu header fails with 400 INVALID_REQUEST before auth/loopback check.
	for _, sbu := range []string{"", "bad-client", "sbu_invalid", "sbu-"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
		req.Host = "127.0.0.1:8080"
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("Authorization", "Bearer "+token)
		if sbu != "" {
			req.Header.Set("X-SBU-Client", sbu)
		}
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_REQUEST" {
			t.Fatalf("sbu=%q: got %d (%s), want 400 INVALID_REQUEST", sbu, rec.Code, rec.Body.String())
		}
	}

	// Non-loopback host with default admin token must be rejected with 403 INSECURE_DEFAULT_TOKEN.
	recDefaultRemote := doAdminRaw(t, env.handler, http.MethodGet, "/api/v1/status", "admin.example.local", "", token, "", "", nil)
	if recDefaultRemote.Code != http.StatusForbidden || decodeAPIErrorCode(t, recDefaultRemote.Body.Bytes()) != "INSECURE_DEFAULT_TOKEN" {
		t.Fatalf("expected 403 INSECURE_DEFAULT_TOKEN for non-loopback host with default token, got %d: %s", recDefaultRemote.Code, recDefaultRemote.Body.String())
	}

	// Rotate to a custom admin token so remote Bearer auth & non-loopback AllowedHosts can be verified.
	const customToken = "custom-admin-token-for-host-tests"
	recRot := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", token, "", map[string]any{"new_token": customToken})
	if recRot.Code != http.StatusOK {
		t.Fatalf("rotate token failed: %d: %s", recRot.Code, recRot.Body.String())
	}
	token = customToken

	// Remote Bearer auth (missing / wrong / valid) + loopback no-token entry.
	for _, tc := range []struct {
		name       string
		remoteAddr string
		auth       string
		status     int
	}{
		{"loopback_no_token", "127.0.0.1:54321", "", http.StatusOK},
		{"loopback_wrong_token", "127.0.0.1:54321", "Bearer wrong-secret-token", http.StatusUnauthorized},
		{"remote_missing", "192.0.2.1:1234", "", http.StatusUnauthorized},
		{"remote_wrong_scheme", "192.0.2.1:1234", "Basic YWRtaW46MTIz", http.StatusUnauthorized},
		{"remote_wrong_token", "192.0.2.1:1234", "Bearer wrong-secret-token", http.StatusUnauthorized},
		{"remote_valid_token", "192.0.2.1:1234", "Bearer " + token, http.StatusOK},
	} {
		t.Run("auth_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.Host = "127.0.0.1:8080"
			req.RemoteAddr = tc.remoteAddr
			req.Header.Set("X-SBU-Client", "sbu-test")
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("got status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == http.StatusUnauthorized {
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Fatalf("WWW-Authenticate = %q, want Bearer", got)
				}
			}
			if rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
				rec.Header().Get("Cache-Control") != "no-store" ||
				rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatalf("missing security headers: %v", rec.Header())
			}
		})
	}

	// Host allowlist checks (loopback + localhost + explicit AllowedHosts).
	for _, tc := range []struct {
		host string
		want int
	}{
		{"127.0.0.1:8080", http.StatusOK},
		{"localhost:8080", http.StatusOK},
		{"LOCALHOST:8080", http.StatusOK},
		{"admin.example.local", http.StatusOK},
		{"evil.example:8080", http.StatusForbidden},
		{"127.0.0.1:9999", http.StatusForbidden},
	} {
		rec := doAdminRaw(t, env.handler, http.MethodGet, "/api/v1/status", tc.host, "", token, "", "", nil)
		if rec.Code != tc.want {
			t.Fatalf("host %q: got %d, want %d (%s)", tc.host, rec.Code, tc.want, rec.Body.String())
		}
		if tc.want == http.StatusForbidden && decodeAPIErrorCode(t, rec.Body.Bytes()) != "FORBIDDEN" {
			t.Fatalf("expected FORBIDDEN code for host %q, got %s", tc.host, rec.Body.String())
		}
	}

	// Origin checks over HTTP and HTTPS.
	for _, tc := range []struct {
		name   string
		origin string
		tlsOn  bool
		want   int
	}{
		{"same_origin_http", "http://127.0.0.1:8080", false, http.StatusOK},
		{"cross_host", "http://evil.example:8080", false, http.StatusForbidden},
		{"scheme_mismatch", "https://127.0.0.1:8080", false, http.StatusForbidden},
		{"origin_with_path", "http://127.0.0.1:8080/admin", false, http.StatusForbidden},
		{"origin_with_query", "http://127.0.0.1:8080?x=1", false, http.StatusForbidden},
		{"origin_with_fragment", "http://127.0.0.1:8080#top", false, http.StatusForbidden},
		{"origin_with_userinfo", "http://user@127.0.0.1:8080", false, http.StatusForbidden},
		{"malformed_origin", "://bad-url", false, http.StatusForbidden},
		{"same_origin_https", "https://127.0.0.1:8080", true, http.StatusOK},
	} {
		t.Run("origin_"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
			req.Host = "127.0.0.1:8080"
			req.RemoteAddr = "127.0.0.1:54321"
			req.Header.Set("X-SBU-Client", "sbu-test")
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Origin", tc.origin)
			if tc.tlsOn {
				req.TLS = &tls.ConnectionState{}
			}
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("origin %q: got %d, want %d (%s)", tc.origin, rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	// JSON decode validation (content-type, unknown field, trailing JSON object).
	rec := doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/config/validate", "127.0.0.1:8080", "", token, "text/plain", "", []byte(`{"text":"x"}`))
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
		t.Fatalf("expected INVALID_INPUT on non-JSON Content-Type, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/config/validate", "127.0.0.1:8080", "", token, "application/json", "", []byte(`{"text":"x","extra":1}`))
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
		t.Fatalf("expected INVALID_INPUT on unknown field, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/config/validate", "127.0.0.1:8080", "", token, "application/json", "", []byte(`{"text":"x"}{"text":"y"}`))
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
		t.Fatalf("expected INVALID_INPUT on trailing JSON object, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAdminStatusDashboardConnectionsConversationsNetworks(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		nodeTok1 := writeTestSecret(t, dir, "survival.token", strings.Repeat("n1-", 12))
		nodeTok2 := writeTestSecret(t, dir, "creative.token", strings.Repeat("n2-", 12))
		botTok := writeTestSecret(t, dir, "bot.token", strings.Repeat("b1-", 12))
		cfg.Connections = []config.Connection{{
			ID: "qq-bot", Type: "fake.bot", Enabled: true, Endpoint: "ws://127.0.0.1:3001", Token: botTok, AccountID: "10001",
		}}
		cfg.Nodes = []config.Node{
			{ID: "survival", NetworkID: "main", ServerID: "survival", Token: nodeTok1, IdentityMode: "offline", SessionAuthority: true, Actions: []string{"chat.send", "command.execute"}},
			{ID: "creative", NetworkID: "creative-net", ServerID: "creative", Token: nodeTok2, IdentityMode: "offline", SessionAuthority: true},
		}
		cfg.Routes = []config.Route{{
			ID: "main-group", ConnectionID: "qq-bot",
			Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "9001"}, Kind: "group"},
			NodeIDs:      []string{"survival"}, ToGame: true, ToBot: true, Commands: true,
		}}
		cfg.Commands = []config.Command{{
			Name: "announce", NodeID: "survival", Template: "say {0}", Arguments: []string{"[a-z]+"}, CooldownSeconds: 5,
		}}
	})
	if err := env.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	<-env.adapters["qq-bot"].runReady
	nodeTok1, err := config.Secret(env.dir, env.engine.Config.Nodes[0].Token)
	if err != nil {
		t.Fatal(err)
	}
	connectStubMCNode(t, env.engine, env.engine.Config.Nodes[0], nodeTok1, []string{"chat.send"}, nil)

	// Seed player stats and a binding for dashboard counts.
	ctx := context.Background()
	payload, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "Steve", IdentityMode: "offline"}})
	if err := env.engine.Players.Apply(ctx, env.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "player.joined", MessageID: "msg-join-1",
		NodeID: "survival", BootID: "boot-test-1", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: payload,
	}); err != nil {
		t.Fatalf("Players.Apply: %v", err)
	}
	if err := env.engine.Bindings.Add(ctx, binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Owner:     &adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "424242"},
	}); err != nil {
		t.Fatalf("Bindings.Add: %v", err)
	}

	// Observe a conversation and confirm message text/sender are omitted.
	env.engine.ObserveConversation(adapter.Event{
		ConnectionID: "qq-bot",
		ID:           "evt-obs-1",
		Type:         "message",
		Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "7777"}, Kind: "group"},
		Sender:       adapter.Actor{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "11111"}, DisplayName: "HiddenSender"},
		Message:      adapter.Text("sensitive chat content"),
		OccurredAt:   time.Now().UTC(),
	})

	token := env.engine.CurrentAdminToken()

	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/status", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "shitbotteam.ultra.core") {
		t.Fatalf("GET /status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/connections", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /connections = %d: %s", rec.Code, rec.Body.String())
	}
	var conns struct {
		Nodes    []map[string]any `json:"nodes"`
		Adapters []adapter.Status `json:"adapters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conns); err != nil {
		t.Fatal(err)
	}
	if len(conns.Nodes) != 2 || len(conns.Adapters) != 1 || conns.Adapters[0].ID != "qq-bot" {
		t.Fatalf("unexpected connections response: %+v", conns)
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/dashboard", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dashboard = %d: %s", rec.Code, rec.Body.String())
	}
	var dash struct {
		Nodes             int `json:"nodes"`
		ConnectedNodes    int `json:"connected_nodes"`
		Adapters          int `json:"adapters"`
		EnabledAdapters   int `json:"enabled_adapters"`
		ConnectedAdapters int `json:"connected_adapters"`
		Routes            int `json:"routes"`
		Commands          int `json:"commands"`
		Counts            struct {
			Players int `json:"players"`
			Online  int `json:"online"`
			Bound   int `json:"bound"`
		} `json:"counts"`
		Networks []struct {
			ID        string `json:"id"`
			Nodes     int    `json:"nodes"`
			Connected int    `json:"connected"`
		} `json:"networks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	if dash.Nodes != 2 || dash.ConnectedNodes != 1 || dash.Adapters != 1 || dash.EnabledAdapters != 1 || dash.ConnectedAdapters != 1 || dash.Routes != 1 || dash.Commands != 1 {
		t.Fatalf("unexpected dashboard counters: %+v", dash)
	}
	if dash.Counts.Players != 1 || dash.Counts.Online != 1 || dash.Counts.Bound != 1 {
		t.Fatalf("unexpected dashboard player counts: %+v", dash.Counts)
	}
	if len(dash.Networks) != 2 || dash.Networks[0].ID != "creative-net" || dash.Networks[1].ID != "main" || dash.Networks[1].Connected != 1 {
		t.Fatalf("unexpected dashboard networks: %+v", dash.Networks)
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/conversations", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /conversations = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sensitive chat content") || strings.Contains(rec.Body.String(), "HiddenSender") {
		t.Fatalf("conversations leaked message/sender data: %s", rec.Body.String())
	}
	var convResp struct {
		Items []bootstrap.ObservedConversation `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &convResp); err != nil {
		t.Fatal(err)
	}
	if len(convResp.Items) != 1 || convResp.Items[0].ConnectionID != "qq-bot" || convResp.Items[0].Conversation.ID != "7777" {
		t.Fatalf("unexpected conversations items: %+v", convResp.Items)
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/networks", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /networks = %d: %s", rec.Code, rec.Body.String())
	}
	var nets struct {
		Items []struct {
			ID     string   `json:"id"`
			Routes []string `json:"routes"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &nets); err != nil {
		t.Fatal(err)
	}
	if len(nets.Items) != 2 || nets.Items[1].ID != "main" || len(nets.Items[1].Routes) != 1 || nets.Items[1].Routes[0] != "main-group" {
		t.Fatalf("unexpected networks response: %+v", nets.Items)
	}
}

func TestAdminConfigValidateSaveSectionsAndTokenGuard(t *testing.T) {
	nodeSecret := strings.Repeat("n", 32)
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", nodeSecret)
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref, IdentityMode: "offline", SessionAuthority: true,
		}}
	})
	evCh := subscribeEvents(t, env.engine.Events)
	token := env.engine.CurrentAdminToken()
	if token != config.DefaultAdminToken {
		t.Fatalf("expected default admin token, got %q", token)
	}

	// GET /api/v1/config returns ETag and YAML text.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /config = %d: %s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on GET /config")
	}
	var doc config.Document
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}

	// POST /api/v1/config/validate
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/config/validate", token, "", map[string]string{"text": doc.Text})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"valid":true`) {
		t.Fatalf("POST /config/validate valid = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/config/validate", token, "", map[string]string{"text": "config_version: 99\n"})
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_CONFIG" {
		t.Fatalf("POST /config/validate invalid = %d: %s", rec.Code, rec.Body.String())
	}

	// PUT /api/v1/config ETag precondition and conflict checks.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", token, "", map[string]string{"text": doc.Text})
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 without If-Match, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", token, `"stale-rev"`, map[string]string{"text": doc.Text})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "REVISION_CONFLICT" {
		t.Fatalf("expected 409 on stale If-Match, got %d: %s", rec.Code, rec.Body.String())
	}

	// Public non-loopback listener is blocked while default admin123 token is active.
	publicCfg := env.engine.Config
	publicCfg.HTTP.Listen = "0.0.0.0:17880"
	publicCfg.HTTP.AllowInsecureRemote = true
	publicCfg.HTTP.AllowedHosts = []string{"panel.example.com"}
	publicBytes, err := yaml.Marshal(publicCfg)
	if err != nil {
		t.Fatal(err)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", token, etag, map[string]string{"text": string(publicBytes)})
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INSECURE_DEFAULT_TOKEN" {
		t.Fatalf("expected INSECURE_DEFAULT_TOKEN, got %d: %s", rec.Code, rec.Body.String())
	}

	// PUT /api/v1/admin-token validation and rotation.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", token, "", map[string]any{"new_token": config.DefaultAdminToken})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 keeping admin123, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", token, "", map[string]any{"new_token": "short"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on short token, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", token, "", map[string]any{"new_token": nodeSecret})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on secret reuse, got %d", rec.Code)
	}

	const newToken = "strong-rotated-admin-token"
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", token, "", map[string]any{"new_token": newToken})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /admin-token = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/status", token, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old token 401 after rotation, got %d", rec.Code)
	}
	if rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/status", newToken, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected new token 200 after rotation, got %d", rec.Code)
	}

	// Generate random admin token.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", newToken, "", map[string]any{"generate": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /admin-token generate=true = %d: %s", rec.Code, rec.Body.String())
	}
	var genResp struct {
		Updated           bool   `json:"updated"`
		Token             string `json:"token"`
		DefaultAdminToken bool   `json:"default_admin_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genResp); err != nil {
		t.Fatal(err)
	}
	if !genResp.Updated || len(genResp.Token) < 32 || genResp.DefaultAdminToken {
		t.Fatalf("unexpected generated token response: %+v", genResp)
	}
	activeToken := genResp.Token

	// Public listener save now succeeds with rotated token.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", activeToken, etag, map[string]string{"text": string(publicBytes)})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /config after token rotation = %d: %s", rec.Code, rec.Body.String())
	}
	etag = rec.Header().Get("ETag")
	var saveResp struct {
		Document        config.Document `json:"document"`
		RestartRequired bool            `json:"restart_required"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if !saveResp.RestartRequired {
		t.Fatal("expected restart_required=true after listener change")
	}
	waitForEvent(t, evCh, "config.saved")

	// GET & PATCH /api/v1/config/sections.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config/sections", activeToken, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /config/sections = %d: %s", rec.Code, rec.Body.String())
	}
	secETag := rec.Header().Get("ETag")
	if secETag != etag {
		t.Fatalf("sections ETag %q != config ETag %q", secETag, etag)
	}

	// Missing / stale If-Match and bad sections.
	rec = doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", activeToken, "", map[string]any{
		"binding": env.engine.Config.Binding,
	})
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 on PATCH without If-Match, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", activeToken, `"bad-rev"`, map[string]any{
		"binding": env.engine.Config.Binding,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on PATCH stale If-Match, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", activeToken, secETag, map[string]any{
		"http": map[string]any{},
	})
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
		t.Fatalf("expected INVALID_INPUT on unsupported section http, got %d: %s", rec.Code, rec.Body.String())
	}

	// Restore loopback listener so subsequent runtime-only PATCH verifies restart_required=false.
	restoredCfg := env.engine.CurrentConfig()
	restoredCfg.HTTP = config.Defaults().HTTP
	restoredBytes, err := yaml.Marshal(restoredCfg)
	if err != nil {
		t.Fatal(err)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", activeToken, secETag, map[string]string{"text": string(restoredBytes)})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /config restore loopback = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if saveResp.RestartRequired {
		t.Fatal("expected restart_required=false after restoring loopback listener")
	}
	secETag = rec.Header().Get("ETag")
	waitForEvent(t, evCh, "config.saved")

	updatedBinding := env.engine.CurrentConfig().Binding
	updatedBinding.MaxPlayersPerIdentity = 7
	rec = doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", activeToken, secETag, map[string]any{
		"binding": updatedBinding,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /config/sections = %d: %s", rec.Code, rec.Body.String())
	}
	newSecETag := rec.Header().Get("ETag")
	if newSecETag == "" || newSecETag == secETag {
		t.Fatalf("expected new ETag after PATCH, got %q", newSecETag)
	}
	var secDoc struct {
		Config          config.Config `json:"config"`
		RestartRequired bool          `json:"restart_required"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &secDoc); err != nil {
		t.Fatal(err)
	}
	if secDoc.Config.Binding.MaxPlayersPerIdentity != 7 || secDoc.RestartRequired {
		t.Fatalf("unexpected sections PATCH response: %+v", secDoc)
	}
	if env.engine.CurrentConfig().Binding.MaxPlayersPerIdentity != 7 {
		t.Fatalf("expected live CurrentConfig binding limit 7, got %d", env.engine.CurrentConfig().Binding.MaxPlayersPerIdentity)
	}
	waitForEvent(t, evCh, "config.saved")
}

func TestAdminSecretsCreate(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	token := env.engine.CurrentAdminToken()

	// Invalid names and values.
	for _, bad := range []map[string]string{
		{"name": ""},
		{"name": "../escape"},
		{"name": "CON"},
		{"name": "trailing."},
		{"name": "good.name", "value": "too-short"},
		{"name": "good.name", "value": strings.Repeat("a", 32) + "\nbad"},
	} {
		rec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/secrets", token, "", bad)
		if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
			t.Fatalf("bad secret %+v: got %d (%s)", bad, rec.Code, rec.Body.String())
		}
	}

	// Auto-generated secret.
	rec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/secrets", token, "", map[string]string{"name": "node-1.token"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /secrets generate = %d: %s", rec.Code, rec.Body.String())
	}
	var created map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["reference"] != "file:node-1.token" || len(created["value"]) < 32 {
		t.Fatalf("unexpected generated secret response: %+v", created)
	}
	loaded, err := config.Secret(env.dir, created["reference"])
	if err != nil || loaded != created["value"] {
		t.Fatalf("config.Secret mismatch: got %q err=%v", loaded, err)
	}

	// Conflict on existing name.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/secrets", token, "", map[string]string{"name": "node-1.token"})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "REVISION_CONFLICT" {
		t.Fatalf("expected 409 on duplicate secret name, got %d: %s", rec.Code, rec.Body.String())
	}

	// Explicit value (trimmed).
	rawSecret := strings.Repeat("s", 36)
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/secrets", token, "", map[string]string{
		"name":  "bot-1.token",
		"value": "  " + rawSecret + "  ",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /secrets explicit = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["value"] != rawSecret || created["reference"] != "file:bot-1.token" {
		t.Fatalf("unexpected explicit secret response: %+v", created)
	}
}

func TestAdminBindingsPlayersInventoryAndNodeActions(t *testing.T) {
	nodeSecret := strings.Repeat("k", 32)
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", nodeSecret)
		cfg.Binding.MaxPlayersPerIdentity = 1
		cfg.Binding.KickOnUnbind = true
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref,
			IdentityMode: "offline", SessionAuthority: true,
			Actions: []string{"chat.send", "player.kick", "tps.read"},
		}}
	})
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)

	// Bindings validation & pagination errors.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/bindings?network_id=unknown", token, "", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown network, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/bindings?network_id=main&limit=0", token, "", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on limit=0, got %d", rec.Code)
	}

	// Identity mode conflict.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/bindings", token, "", binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "online"},
	})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "IDENTITY_CONFLICT" {
		t.Fatalf("expected IDENTITY_CONFLICT, got %d: %s", rec.Code, rec.Body.String())
	}

	// Create binding with owner.
	owner := &adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10002"}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/bindings", token, "", binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Owner:     owner,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /bindings = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "bindings.changed")

	// Duplicate player -> ALREADY_BOUND; second player for same owner -> BINDING_LIMIT.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/bindings", token, "", binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Owner:     owner,
	})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "ALREADY_BOUND" {
		t.Fatalf("expected ALREADY_BOUND, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/bindings", token, "", binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Alex", IdentityMode: "offline"},
		Owner:     owner,
	})
	if rec.Code != http.StatusConflict || decodeAPIErrorCode(t, rec.Body.Bytes()) != "BINDING_LIMIT" {
		t.Fatalf("expected BINDING_LIMIT, got %d: %s", rec.Code, rec.Body.String())
	}

	// List bindings.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/bindings?network_id=main&limit=10&offset=0", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /bindings = %d: %s", rec.Code, rec.Body.String())
	}
	var bindList struct {
		Items []binding.Record `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bindList); err != nil {
		t.Fatal(err)
	}
	if len(bindList.Items) != 1 || bindList.Items[0].Player.Name != "Steve" {
		t.Fatalf("unexpected bindings list: %+v", bindList.Items)
	}

	// Node action offline -> 503 NODE_OFFLINE, invalid action -> 400.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/nodes/survival/actions", token, "", map[string]any{
		"type": "shell.exec", "payload": map[string]string{"cmd": "id"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid action, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/nodes/survival/actions", token, "", map[string]any{
		"type": "chat.send", "payload": bridge.Broadcast{Text: "hi", OriginID: "admin"},
	})
	if rec.Code != http.StatusServiceUnavailable || decodeAPIErrorCode(t, rec.Body.Bytes()) != "NODE_OFFLINE" {
		t.Fatalf("expected NODE_OFFLINE, got %d: %s", rec.Code, rec.Body.String())
	}

	// Connect node with chat.send + player.kick capabilities (omit tps.read to test 422).
	var kicked []bridge.Kick
	var kickMu sync.Mutex
	connectStubMCNode(t, env.engine, env.engine.Config.Nodes[0], nodeSecret, []string{"chat.send", "player.kick"}, func(env bridge.Envelope) (any, *bridge.Error) {
		switch env.Type {
		case "chat.send":
			return map[string]any{"accepted": true}, nil
		case "player.kick":
			var k bridge.Kick
			_ = json.Unmarshal(env.Payload, &k)
			kickMu.Lock()
			kicked = append(kicked, k)
			kickMu.Unlock()
			return map[string]any{"kicked": true}, nil
		default:
			return nil, &bridge.Error{Code: "INVALID_INPUT", Message: "bad"}
		}
	})

	// Action forbidden by node config (command.execute not in node.Actions).
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/nodes/survival/actions", token, "", map[string]any{
		"type": "command.execute", "payload": bridge.Command{Command: "list", ActorID: "admin"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unconfigured node action, got %d: %s", rec.Code, rec.Body.String())
	}
	// Action allowed in config but missing from node capabilities (tps.read) -> 422.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/nodes/survival/actions", token, "", map[string]any{
		"type": "tps.read", "payload": map[string]any{},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unsupported capability, got %d: %s", rec.Code, rec.Body.String())
	}
	// Valid action chat.send -> 200.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/nodes/survival/actions", token, "", map[string]any{
		"type": "chat.send", "payload": bridge.Broadcast{Text: "hello mc", OriginID: "admin"},
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"accepted":true`) {
		t.Fatalf("POST /nodes/survival/actions = %d: %s", rec.Code, rec.Body.String())
	}

	// DELETE /api/v1/bindings/{network}/{name} triggers player.kick on connected node.
	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/bindings/main/Steve", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("DELETE /bindings = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "bindings.changed")
	kickMu.Lock()
	if len(kicked) != 1 || kicked[0].Player.Name != "Steve" {
		kickMu.Unlock()
		t.Fatalf("expected player.kick for Steve on unbind, got %+v", kicked)
	}
	kickMu.Unlock()

	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/bindings/main/Steve", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already-removed binding, got %d", rec.Code)
	}

	// Players & Inventory endpoints.
	ctx := context.Background()
	join1, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "Steve", IdentityMode: "offline"}})
	join2, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "Alex", IdentityMode: "offline"}})
	left2, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "Alex", IdentityMode: "offline"}})
	for i, step := range []struct {
		typ string
		raw []byte
	}{
		{"player.joined", join1},
		{"player.joined", join2},
		{"player.left", left2},
	} {
		if err := env.engine.Players.Apply(ctx, env.engine.Config.Nodes[0], bridge.Envelope{
			ProtocolVersion: bridge.Version, Kind: "event", Type: step.typ, MessageID: fmt.Sprintf("p-%d", i),
			NodeID: "survival", BootID: "boot-test-1", Sequence: uint64(i + 1), OccurredAt: time.Now().UTC(), Payload: step.raw,
		}); err != nil {
			t.Fatalf("Players.Apply %d: %v", i, err)
		}
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/players?network_id=main", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /players = %d: %s", rec.Code, rec.Body.String())
	}
	var playerList struct {
		Items []struct {
			Online bool          `json:"online"`
			Player bridge.Player `json:"player"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &playerList); err != nil || len(playerList.Items) != 2 {
		t.Fatalf("expected 2 players, got %s (err=%v)", rec.Body.String(), err)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/players?network_id=main&online=true", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /players?online=true = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &playerList); err != nil || len(playerList.Items) != 1 || playerList.Items[0].Player.Name != "Steve" {
		t.Fatalf("expected only Steve online, got %s", rec.Body.String())
	}

	// Inventory missing -> 404, saved -> 200.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/inventory?network_id=main&server_id=survival&player_name=Steve", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 missing inventory, got %d", rec.Code)
	}
	if err := env.engine.Inventory.Save(ctx, env.engine.Config.Nodes[0], bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", IdentityMode: "offline"},
		CapturedAt:    time.Now().UTC(),
		FormatVersion: 1,
		Data:          json.RawMessage(`{"slots":[{"slot":0,"id":"minecraft:apple","count":4}]}`),
	}); err != nil {
		t.Fatalf("Inventory.Save: %v", err)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/inventory?network_id=main&server_id=survival&player_name=Steve", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "minecraft:apple") {
		t.Fatalf("GET /inventory = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAdminImportsWorkflow(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", strings.Repeat("m", 32))
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref, IdentityMode: "offline", SessionAuthority: true,
		}}
	})
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)

	// Empty sources list.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/imports/sources", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("GET /imports/sources = %d: %s", rec.Code, rec.Body.String())
	}

	// Too small upload rejected.
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/imports/sources", "127.0.0.1:8080", "", token, "application/octet-stream", "", []byte("tiny"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on tiny upload, got %d", rec.Code)
	}

	// Upload valid SQLite fixture.
	rawDB := createTestShitBotSQLite(t)
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/imports/sources", "127.0.0.1:8080", "", token, "application/octet-stream", "", rawDB)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /imports/sources = %d: %s", rec.Code, rec.Body.String())
	}
	var uploaded struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil || uploaded.ID == "" {
		t.Fatalf("unexpected upload response: %s (%v)", rec.Body.String(), err)
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/imports/sources", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), uploaded.ID) {
		t.Fatalf("expected uploaded source in list, got %d: %s", rec.Code, rec.Body.String())
	}

	// Preview excluding second row.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/imports/previews", token, "", map[string]any{
		"sources": []map[string]string{{"id": uploaded.ID, "network_id": "main", "identity_mode": "offline"}},
		"exclude": []string{uploaded.ID + ":2"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /imports/previews = %d: %s", rec.Code, rec.Body.String())
	}
	var report struct {
		ID       string `json:"id"`
		Ready    bool   `json:"ready"`
		Added    int    `json:"added"`
		Excluded int    `json:"excluded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Ready || report.Added != 1 || report.Excluded != 1 {
		t.Fatalf("unexpected preview report: %+v", report)
	}

	// GET report & missing report.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/imports/"+report.ID, token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /imports/{id} = %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/imports/does-not-exist", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown import id, got %d", rec.Code)
	}

	// Commit + idempotent re-commit.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/imports/"+report.ID+"/commit", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"committed_at"`) {
		t.Fatalf("POST /imports/{id}/commit = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "import.completed")

	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/imports/"+report.ID+"/commit", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("idempotent re-commit = %d: %s", rec.Code, rec.Body.String())
	}

	// Confirm binding exists.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/bindings?network_id=main", token, "", nil)
	if !strings.Contains(rec.Body.String(), "LegacySteve") || strings.Contains(rec.Body.String(), "LegacyAlex") {
		t.Fatalf("unexpected bindings after commit: %s", rec.Body.String())
	}

	// Restore.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/imports/"+report.ID+"/restore", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"restored_at"`) {
		t.Fatalf("POST /imports/{id}/restore = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "import.restored")

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/bindings?network_id=main", token, "", nil)
	if strings.Contains(rec.Body.String(), "LegacySteve") {
		t.Fatalf("expected LegacySteve removed after restore: %s", rec.Body.String())
	}

	// Delete source.
	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/imports/sources/"+uploaded.ID, token, "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /imports/sources/{id} = %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/imports/sources/"+uploaded.ID, token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting already deleted source, got %d", rec.Code)
	}
}

func TestAdminTemplatesWorkflowAndRenderEndpoints(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", strings.Repeat("t", 32))
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref, IdentityMode: "offline", SessionAuthority: true,
		}}
	})
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)

	// Built-in templates seeded.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/templates", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ultra.inventory") {
		t.Fatalf("GET /templates = %d: %s", rec.Code, rec.Body.String())
	}

	// Invalid template archive rejected.
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/templates", "127.0.0.1:8080", "", token, "application/zip", "", []byte("not-a-zip"))
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_PACKAGE" {
		t.Fatalf("expected INVALID_PACKAGE, got %d: %s", rec.Code, rec.Body.String())
	}

	// Import custom template ZIP.
	manifestJSON, _ := json.Marshal(render.Manifest{
		APIVersion: 1, ID: "custom.card", Name: "Custom Card", Version: "1.0.0",
		Author: "Tester", ProjectURL: "https://example.com/custom-card", License: "MIT",
		Entry: "index.html", Width: 640, Height: 360, Scale: 1, Format: "png",
	})
	tplZip := buildTestZip(t, map[string]string{
		"template.json": string(manifestJSON),
		"index.html":    "<html><body>hello</body></html>",
	})
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/templates", "127.0.0.1:8080", "", token, "application/zip", "", tplZip)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /templates = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "template.imported")
	etag := rec.Header().Get("ETag")
	var tpl rendering.Template
	if err := json.Unmarshal(rec.Body.Bytes(), &tpl); err != nil {
		t.Fatal(err)
	}
	if tpl.ID != "custom.card" || tpl.Draft == "" || etag == "" {
		t.Fatalf("unexpected imported template: %+v etag=%q", tpl, etag)
	}

	// GET template, files list, single file.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/templates/custom.card", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /templates/custom.card = %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/templates/custom.card/files?revision="+tpl.Draft, token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "index.html") {
		t.Fatalf("GET /templates/{id}/files = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/templates/custom.card/file?revision="+tpl.Draft+"&path=index.html", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("GET /templates/{id}/file = %d: %s", rec.Code, rec.Body.String())
	}

	// Draft edit guards & valid draft edit.
	newHTML := "<html><body>updated</body></html>"
	newCSS := "body { color: #fff; }"
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/custom.card/draft", token, "", map[string]any{
		"base_revision": tpl.Draft, "files": map[string]*string{"index.html": &newHTML},
	})
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 on draft without If-Match, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/custom.card/draft", token, `"stale"`, map[string]any{
		"base_revision": tpl.Draft, "files": map[string]*string{"index.html": &newHTML},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on draft with stale If-Match, got %d", rec.Code)
	}
	badManifest := "{}"
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/custom.card/draft", token, etag, map[string]any{
		"base_revision": tpl.Draft, "files": map[string]*string{"template.json": &badManifest},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 editing template.json, got %d", rec.Code)
	}

	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/custom.card/draft", token, etag, map[string]any{
		"base_revision": tpl.Draft,
		"files":         map[string]*string{"index.html": &newHTML, "assets/style.css": &newCSS},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /draft = %d: %s", rec.Code, rec.Body.String())
	}
	etag = rec.Header().Get("ETag")
	if err := json.Unmarshal(rec.Body.Bytes(), &tpl); err != nil {
		t.Fatal(err)
	}
	if len(tpl.Versions) != 2 || tpl.Draft == "" {
		t.Fatalf("expected 2 versions after draft edit, got %+v", tpl)
	}

	// Update defaults.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/custom.card/defaults", token, etag, render.Style{
		Theme: json.RawMessage(`{"accent":"blue"}`), CSS: "h1{margin:0}", Locale: "en-US",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"en-US"`) {
		t.Fatalf("PUT /defaults = %d: %s", rec.Code, rec.Body.String())
	}
	etag = rec.Header().Get("ETag")

	// Publish draft.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/templates/custom.card/publish", token, etag, map[string]string{
		"version_revision": tpl.Draft,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /publish = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "template.published")
	etag = rec.Header().Get("ETag")
	if err := json.Unmarshal(rec.Body.Bytes(), &tpl); err != nil {
		t.Fatal(err)
	}
	if tpl.Published != tpl.Draft {
		t.Fatalf("expected published=%q, got %q", tpl.Draft, tpl.Published)
	}

	// Custom template has no builtin to restore.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/templates/custom.card/restore", token, etag, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 restoring custom template without builtin, got %d", rec.Code)
	}

	// Edit, publish, and restore a builtin template (ultra.inventory).
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/templates/ultra.inventory", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /templates/ultra.inventory = %d", rec.Code)
	}
	builtinETag := rec.Header().Get("ETag")
	var builtinTpl rendering.Template
	_ = json.Unmarshal(rec.Body.Bytes(), &builtinTpl)
	origPublished := builtinTpl.Published

	customNote := "/* edited */"
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/templates/ultra.inventory/draft", token, builtinETag, map[string]any{
		"base_revision": origPublished,
		"files":         map[string]*string{"custom.css": &customNote},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("draft edit builtin = %d: %s", rec.Code, rec.Body.String())
	}
	builtinETag = rec.Header().Get("ETag")
	_ = json.Unmarshal(rec.Body.Bytes(), &builtinTpl)

	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/templates/ultra.inventory/publish", token, builtinETag, map[string]string{
		"version_revision": builtinTpl.Draft,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("publish builtin draft = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "template.published")
	builtinETag = rec.Header().Get("ETag")

	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/templates/ultra.inventory/restore", token, builtinETag, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore builtin = %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &builtinTpl)
	if builtinTpl.Published != origPublished {
		t.Fatalf("expected restored published=%q, got %q", origPublished, builtinTpl.Published)
	}

	// Render data provider, unconfigured render, and cached render resource.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/rendering/providers/core.online", token, "", map[string]string{"network_id": "main"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"players"`) {
		t.Fatalf("POST /rendering/providers/core.online = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/rendering/providers/core.missing", token, "", map[string]string{"network_id": "main"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/renders", token, "", render.Request{
		TemplateID: "custom.card", Data: json.RawMessage(`{}`),
	})
	if rec.Code != http.StatusServiceUnavailable || decodeAPIErrorCode(t, rec.Body.Bytes()) != "RENDERER_UNAVAILABLE" {
		t.Fatalf("expected RENDERER_UNAVAILABLE, got %d: %s", rec.Code, rec.Body.String())
	}

	// Cached resource retrieval + missing resource.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/renders/resources/missing", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing resource, got %d", rec.Code)
	}
	resID := securefs.ID()
	pngStub := []byte("\x89PNG\r\n\x1a\nstub")
	sum := sha256.Sum256(pngStub)
	metaBytes, _ := json.Marshal(render.Result{
		ResourceID: resID, MIME: "image/png", Width: 1, Height: 1,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(pngStub)),
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Minute),
	})
	cacheDir := filepath.Join(env.dir, "cache", "renders")
	if err := os.WriteFile(filepath.Join(cacheDir, resID+".image"), pngStub, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, resID+".json"), metaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/renders/resources/"+resID, token, "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), pngStub) {
		t.Fatalf("GET /renders/resources/{id} = %d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("expected sandbox CSP header, got %q", rec.Header().Get("Content-Security-Policy"))
	}
}

func TestAdminPluginsLifecycleAndProvider(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		ref := writeTestSecret(t, dir, "survival.token", strings.Repeat("p", 32))
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: ref, IdentityMode: "offline", SessionAuthority: true,
		}}
	})
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)

	// Initially empty.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/plugins", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("GET /plugins = %d: %s", rec.Code, rec.Body.String())
	}

	manifestJSON, _ := json.Marshal(sdkextension.Manifest{
		APIVersion: 1, ID: "test.greeter", Name: "Greeter", Version: "1.0.0",
		Author: "Tester", ProjectURL: "https://example.com/greeter", License: "MIT",
		Entry: "main.js", Capabilities: []string{"commands", "render.provider"},
		Commands:     []sdkextension.Command{{Name: "greetcmd", CooldownSeconds: 1}},
		Providers:    []string{"hello"},
		ConfigSchema: json.RawMessage(`{"type":"object","properties":{"prefix":{"type":"string"}},"additionalProperties":false}`),
	})
	pluginZip := buildTestZip(t, map[string]string{
		"plugin.json": string(manifestJSON),
		"main.js": `
let prefix = "hi";
exports.init = function(cfg) { if (cfg && cfg.prefix) prefix = cfg.prefix; };
exports.onCommand = function(req) { return prefix + " " + req.actor.display_name; };
exports.providers = {
  hello: function(arg) { return { greeting: prefix + ":" + (arg && arg.who ? arg.who : "world") }; }
};
`,
	})
	rec = doAdminRaw(t, env.handler, http.MethodPost, "/api/v1/plugins", "127.0.0.1:8080", "", token, "application/zip", "", pluginZip)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /plugins = %d: %s", rec.Code, rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	var plug extension.Plugin
	if err := json.Unmarshal(rec.Body.Bytes(), &plug); err != nil {
		t.Fatal(err)
	}
	if plug.ID != "test.greeter" || plug.Enabled || plug.ActiveRevision == "" {
		t.Fatalf("unexpected imported plugin: %+v", plug)
	}

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/plugins/test.greeter", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /plugins/test.greeter = %d", rec.Code)
	}

	// Enable validation errors.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/enable", token, "", map[string]any{
		"version_revision": plug.ActiveRevision,
	})
	if rec.Code != http.StatusPreconditionRequired {
		t.Fatalf("expected 428 enabling without If-Match, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/enable", token, `"stale"`, map[string]any{
		"version_revision": plug.ActiveRevision,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 enabling with stale If-Match, got %d", rec.Code)
	}
	// Over-privileged grant -> 403 FORBIDDEN.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/enable", token, etag, map[string]any{
		"version_revision": plug.ActiveRevision,
		"grant":            sdkextension.Grant{Capabilities: []string{"storage"}, Networks: []string{"main"}},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for undeclared capability, got %d: %s", rec.Code, rec.Body.String())
	}
	// Invalid config against schema -> 400 INVALID_INPUT.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/enable", token, etag, map[string]any{
		"version_revision": plug.ActiveRevision,
		"grant":            sdkextension.Grant{Capabilities: []string{"commands", "render.provider"}, Networks: []string{"main"}},
		"configuration":    map[string]any{"unknown_field": true},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for schema mismatch, got %d: %s", rec.Code, rec.Body.String())
	}

	// Valid enable.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/enable", token, etag, map[string]any{
		"version_revision": plug.ActiveRevision,
		"grant":            sdkextension.Grant{Capabilities: []string{"commands", "render.provider"}, Networks: []string{"main"}},
		"configuration":    map[string]any{"prefix": "hola"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/{id}/enable = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "plugin.state")
	etag = rec.Header().Get("ETag")
	_ = json.Unmarshal(rec.Body.Bytes(), &plug)
	if !plug.Enabled || plug.State != "running" {
		t.Fatalf("expected plugin running, got %+v", plug)
	}

	// Invoke plugin provider.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/providers/hello", token, "", map[string]string{"who": "Steve"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hola:Steve") {
		t.Fatalf("POST /plugins/{id}/providers/hello = %d: %s", rec.Code, rec.Body.String())
	}

	// Cannot delete while enabled.
	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/plugins/test.greeter", token, etag, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting enabled plugin, got %d", rec.Code)
	}

	// Disable then delete.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/plugins/test.greeter/disable", token, etag, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/{id}/disable = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "plugin.state")
	etag = rec.Header().Get("ETag")
	_ = json.Unmarshal(rec.Body.Bytes(), &plug)
	if plug.Enabled || plug.State != "disabled" {
		t.Fatalf("expected disabled plugin, got %+v", plug)
	}

	rec = doAdminJSON(t, env.handler, http.MethodDelete, "/api/v1/plugins/test.greeter", token, etag, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /plugins/{id} = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/plugins/test.greeter", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after uninstall, got %d", rec.Code)
	}
}

func TestAdminTasksPauseAndManualRun(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		nodeTok := writeTestSecret(t, dir, "survival.token", strings.Repeat("x", 32))
		botTok := writeTestSecret(t, dir, "bot.token", strings.Repeat("y", 32))
		cfg.Connections = []config.Connection{{
			ID: "qq-bot", Type: "fake.bot", Enabled: true, Endpoint: "ws://127.0.0.1:3001", Token: botTok, AccountID: "10001",
		}}
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: nodeTok, IdentityMode: "offline", SessionAuthority: true,
		}}
		cfg.Routes = []config.Route{{
			ID: "main-group", ConnectionID: "qq-bot",
			Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "9001"}, Kind: "group"},
			NodeIDs:      []string{"survival"},
		}}
		cfg.Tasks = []config.Task{
			{
				ID: "announce-on", Name: "Announce", Enabled: true,
				Schedule: config.TaskSchedule{Kind: "interval", EverySeconds: 300},
				Action:   config.TaskAction{Kind: "bot.message", RouteID: "main-group", Text: "scheduled ping"},
			},
			{
				ID: "announce-off", Name: "Disabled", Enabled: false,
				Schedule: config.TaskSchedule{Kind: "interval", EverySeconds: 300},
				Action:   config.TaskAction{Kind: "bot.message", RouteID: "main-group", Text: "disabled ping"},
			},
		}
	})
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)
	reqID := fmt.Sprintf("%013d-%s", time.Now().UTC().UnixMilli(), securefs.ID())

	// Before engine.Start(): tasks snapshot is paused and manual run returns 503.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/tasks", token, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /tasks before start = %d", rec.Code)
	}
	var snap task.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.Paused || snap.Reason == "" || len(snap.Items) != 2 {
		t.Fatalf("expected paused snapshot before start, got %+v", snap)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{
		"request_id": reqID, "revision": snap.Revision,
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when scheduler paused, got %d: %s", rec.Code, rec.Body.String())
	}

	// Start engine -> tasks become active.
	if err := env.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	<-env.adapters["qq-bot"].runReady

	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/tasks", token, "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Paused || snap.Items[0].NextAt == nil || snap.Items[1].NextAt != nil {
		t.Fatalf("unexpected active snapshot: %+v", snap)
	}

	// Guard checks on manual run.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{"request_id": reqID})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing revision, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{"request_id": reqID, "revision": "stale"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 stale revision, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-off/run", token, "", map[string]string{"request_id": reqID, "revision": snap.Revision})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 disabled task, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/missing/run", token, "", map[string]string{"request_id": reqID, "revision": snap.Revision})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 missing task, got %d", rec.Code)
	}

	// Trigger valid manual run.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{
		"request_id": reqID, "revision": snap.Revision,
	})
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("POST /tasks/announce-on/run = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/api/v1/task-runs/"+reqID {
		t.Fatalf("Location = %q, want /api/v1/task-runs/%s", got, reqID)
	}

	// Wait for adapter delivery and succeeded tasks.changed event.
	select {
	case msg := <-env.adapters["qq-bot"].sentCh:
		if msg.Message.PlainText() != "scheduled ping" {
			t.Fatalf("unexpected task message: %+v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for bot.message task execution")
	}
	for {
		ev := waitForEvent(t, evCh, "tasks.changed")
		var run task.Run
		if json.Unmarshal(ev.Data, &run) == nil && run.ID == reqID && run.Status == "succeeded" {
			break
		}
	}

	// Idempotent replay returns 200 with succeeded run.
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{
		"request_id": reqID, "revision": snap.Revision,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on idempotent replay, got %d: %s", rec.Code, rec.Body.String())
	}

	// Immediate second manual run hits RATE_LIMITED.
	reqID2 := fmt.Sprintf("%013d-%s", time.Now().UTC().Add(time.Second).UnixMilli(), securefs.ID())
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/announce-on/run", token, "", map[string]string{
		"request_id": reqID2, "revision": snap.Revision,
	})
	if rec.Code != http.StatusTooManyRequests || decodeAPIErrorCode(t, rec.Body.Bytes()) != "RATE_LIMITED" {
		t.Fatalf("expected RATE_LIMITED, got %d: %s", rec.Code, rec.Body.String())
	}

	// List & Get task runs.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/task-runs?task_id=announce-on&limit=10&offset=0", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), reqID) {
		t.Fatalf("GET /task-runs = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/task-runs/"+reqID, token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"succeeded"`) {
		t.Fatalf("GET /task-runs/{id} = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/task-runs/nonexistent", token, "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown task run, got %d", rec.Code)
	}

	// Closing tasks marks snapshot paused again.
	env.engine.Tasks.Close()
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/tasks", token, "", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || !snap.Paused {
		t.Fatalf("expected paused after Tasks.Close, got %+v (err=%v)", snap, err)
	}
}

func TestAdminWebUIToggleAndUpdates(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	token := env.engine.CurrentAdminToken()
	evCh := subscribeEvents(t, env.engine.Events)
	pages := env.handler.Pages()

	// WebUI enabled initially.
	rec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/webui", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("GET /webui = %d: %s", rec.Code, rec.Body.String())
	}
	pageRec := doAdminRaw(t, pages, http.MethodGet, "/", "127.0.0.1:8080", "", "", "", "", nil)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("Pages GET / while enabled = %d", pageRec.Code)
	}
	// Pages enforces Host/Origin policy too.
	badPage := doAdminRaw(t, pages, http.MethodGet, "/", "evil.example:8080", "", "", "", "", nil)
	if badPage.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on Pages bad host, got %d", badPage.Code)
	}

	// Missing enabled field -> 400.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/webui", token, "", map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing enabled, got %d", rec.Code)
	}

	// Disable WebUI.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/webui", token, "", map[string]bool{"enabled": false})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("PUT /webui false = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "webui.changed")
	pageRec = doAdminRaw(t, pages, http.MethodGet, "/", "127.0.0.1:8080", "", "", "", "", nil)
	if pageRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on Pages when disabled, got %d", pageRec.Code)
	}

	// Re-enable WebUI.
	rec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/webui", token, "", map[string]bool{"enabled": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("PUT /webui true = %d: %s", rec.Code, rec.Body.String())
	}
	waitForEvent(t, evCh, "webui.changed")
	pageRec = doAdminRaw(t, pages, http.MethodGet, "/", "127.0.0.1:8080", "", "", "", "", nil)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on Pages when re-enabled, got %d", pageRec.Code)
	}

	// Updates disabled by default -> GET disabled, check/install -> 422 UNSUPPORTED_CAPABILITY.
	rec = doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/updates", token, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"disabled"`) {
		t.Fatalf("GET /updates = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/updates/check", token, "", nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on POST /updates/check, got %d", rec.Code)
	}
	rec = doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/updates/install", token, "", map[string]string{
		"version": "1.0.0", "sha256": strings.Repeat("0", 64),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on POST /updates/install, got %d", rec.Code)
	}
}

func TestAdminSSEStreamEventsAndReplay(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	token := env.engine.CurrentAdminToken()

	// Invalid Last-Event-ID rejected before stream begins.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-SBU-Client", "sbu-test")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Last-Event-ID", "not-a-uint")
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, rec.Body.Bytes()) != "INVALID_INPUT" {
		t.Fatalf("expected INVALID_INPUT on bad Last-Event-ID, got %d: %s", rec.Code, rec.Body.String())
	}

	// Real HTTP server for deterministic SSE streaming + ResponseController flushing.
	srv := httptest.NewUnstartedServer(nil)
	sseHandler := New(env.engine, func() any { return map[string]any{"ok": true} }, srv.Listener.Addr().String())
	srv.Config.Handler = sseHandler
	srv.Start()
	t.Cleanup(srv.Close)

	env.engine.Events.Publish("ev.one", map[string]int{"n": 1})
	env.engine.Events.Publish("ev.two", map[string]int{"n": 2})

	openSSE := func(lastID string) (*http.Response, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events", nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		r.Header.Set("X-SBU-Client", "sbu-test")
		r.Header.Set("Authorization", "Bearer "+token)
		if lastID != "" {
			r.Header.Set("Last-Event-ID", lastID)
		}
		resp, err := (&http.Client{}).Do(r)
		if err != nil {
			cancel()
			t.Fatalf("SSE GET failed: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			cancel()
			_ = resp.Body.Close()
			t.Fatalf("SSE status = %d", resp.StatusCode)
		}
		return resp, cancel
	}

	// Replay from Last-Event-ID=1 -> receives ev.two, ": connected", then live ev.three.
	resp, cancel := openSSE("1")
	scanner := bufio.NewScanner(resp.Body)
	lines := make(chan string, 32)
	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()

	readUntil := func(substr string) string {
		var collected []string
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("SSE stream closed before seeing %q (saw: %v)", substr, collected)
				}
				collected = append(collected, line)
				if strings.Contains(line, substr) {
					return strings.Join(collected, "\n")
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for SSE %q (saw: %v)", substr, collected)
			}
		}
	}

	replayed := readUntil("event: ev.two")
	if strings.Contains(replayed, "event: ev.one") {
		t.Fatalf("did not expect ev.one when Last-Event-ID=1, got:\n%s", replayed)
	}
	readUntil(`"n":2`)
	readUntil(": connected")

	env.engine.Events.Publish("ev.three", map[string]string{"live": "ok"})
	live := readUntil(`"live":"ok"`)
	if !strings.Contains(live, "event: ev.three") {
		t.Fatalf("expected live ev.three block, got:\n%s", live)
	}

	cancel()
	_ = resp.Body.Close()
	<-scanDone

	// Out-of-window Last-Event-ID -> emits reset event.
	respReset, cancelReset := openSSE("99999")
	resetScan := bufio.NewScanner(respReset.Body)
	var resetText strings.Builder
	for resetScan.Scan() {
		line := resetScan.Text()
		resetText.WriteString(line)
		resetText.WriteByte('\n')
		if strings.Contains(line, "replay_window_expired") {
			break
		}
	}
	cancelReset()
	_ = respReset.Body.Close()
	if !strings.Contains(resetText.String(), "event: reset") || !strings.Contains(resetText.String(), "replay_window_expired") {
		t.Fatalf("expected reset event for out-of-window Last-Event-ID, got:\n%s", resetText.String())
	}
}
