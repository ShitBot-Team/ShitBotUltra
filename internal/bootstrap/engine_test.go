package bootstrap

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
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
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	sdkextension "github.com/ShitBot-Team/ShitBotUltra/sdk/extension"
	"github.com/coder/websocket"
	"gopkg.in/yaml.v3"
)

type capturedBotSend struct {
	Conversation adapter.Conversation
	Message      adapter.Message
}

type fakeBotAdapter struct {
	id        string
	typ       string
	mu        sync.Mutex
	status    adapter.Status
	sink      adapter.Sink
	runReady  chan struct{}
	runExit   chan error
	sent      []capturedBotSend
	sentCh    chan capturedBotSend
	sendErr   error
	sendErrMu sync.Mutex
}

func newFakeBotAdapter(id, typ string) *fakeBotAdapter {
	return &fakeBotAdapter{
		id:       id,
		typ:      typ,
		status:   adapter.Status{ID: id, Type: typ, State: "connected", Capabilities: []string{"text", "image"}},
		runReady: make(chan struct{}),
		runExit:  make(chan error, 1),
		sentCh:   make(chan capturedBotSend, 64),
	}
}

func (a *fakeBotAdapter) Run(ctx context.Context, sink adapter.Sink) error {
	a.mu.Lock()
	a.sink = sink
	a.mu.Unlock()
	close(a.runReady)
	select {
	case <-ctx.Done():
		return nil
	case err := <-a.runExit:
		return err
	}
}

func (a *fakeBotAdapter) Send(_ context.Context, conv adapter.Conversation, msg adapter.Message) (adapter.Receipt, error) {
	a.sendErrMu.Lock()
	err := a.sendErr
	a.sendErrMu.Unlock()
	if err != nil {
		return adapter.Receipt{}, err
	}
	rec := capturedBotSend{Conversation: conv, Message: msg}
	a.mu.Lock()
	a.sent = append(a.sent, rec)
	a.mu.Unlock()
	a.sentCh <- rec
	return adapter.Receipt{MessageID: "rcpt-" + securefs.ID()}, nil
}

func (a *fakeBotAdapter) Status() adapter.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

func (a *fakeBotAdapter) setSendErr(err error) {
	a.sendErrMu.Lock()
	a.sendErr = err
	a.sendErrMu.Unlock()
}

func (a *fakeBotAdapter) emit(t *testing.T, event adapter.Event) {
	t.Helper()
	<-a.runReady
	a.mu.Lock()
	sink := a.sink
	a.mu.Unlock()
	if err := sink(context.Background(), event); err != nil {
		t.Fatalf("adapter sink returned error: %v", err)
	}
}

func (a *fakeBotAdapter) waitSent(t *testing.T) capturedBotSend {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case msg := <-a.sentCh:
		return msg
	case <-timer.C:
		t.Fatal("timed out waiting for bot adapter Send")
		return capturedBotSend{}
	}
}

func (a *fakeBotAdapter) assertNoMoreSent(t *testing.T) {
	t.Helper()
	select {
	case extra := <-a.sentCh:
		t.Fatalf("unexpected extra bot message sent: %+v", extra)
	default:
	}
}

func writeBootstrapSecret(t *testing.T, dir, name, val string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "secrets", name), []byte(val+"\n"), 0o600); err != nil {
		t.Fatalf("write secret %s: %v", name, err)
	}
	return "file:" + name
}

func buildPluginArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type engineTestHarness struct {
	engine   *Engine
	dir      string
	db       *sqlite.Store
	adapters map[string]*fakeBotAdapter
}

func newTestEngineHarness(t *testing.T, mutate func(dir string, cfg *config.Config)) *engineTestHarness {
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
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("db.Close: %v", err)
		}
	})

	adapters := map[string]*fakeBotAdapter{}
	factories := map[string]adapter.Factory{
		"fake.bot": func(ac adapter.Config) (adapter.Adapter, error) {
			a := newFakeBotAdapter(ac.ID, "fake.bot")
			adapters[ac.ID] = a
			return a, nil
		},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := New(context.Background(), dir, cfg, cs, db, logger, factories)
	if err != nil {
		t.Fatalf("bootstrap.New: %v", err)
	}
	t.Cleanup(engine.Close)

	return &engineTestHarness{engine: engine, dir: dir, db: db, adapters: adapters}
}

func subscribeBootstrapEvents(t *testing.T, bus *events.Bus) <-chan events.Event {
	t.Helper()
	_, ch, cancel, ok := bus.Subscribe(0)
	if !ok {
		t.Fatal("events.Subscribe failed")
	}
	t.Cleanup(cancel)
	return ch
}

func waitBootstrapEvent(t *testing.T, ch <-chan events.Event, wantType string) events.Event {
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
			t.Fatalf("timed out waiting for event %q", wantType)
		}
	}
}

type fakeMCNodeConn struct {
	conn      *websocket.Conn
	node      config.Node
	bootID    string
	seq       atomic.Uint64
	writeMu   sync.Mutex
	requests  chan bridge.Envelope
	cancel    context.CancelFunc
	done      chan struct{}
	srv       *httptest.Server
	closeOnce sync.Once
}

func connectFakeMCNode(t *testing.T, engine *Engine, node config.Node, token string, caps []string, handler func(bridge.Envelope) (any, *bridge.Error)) *fakeMCNodeConn {
	t.Helper()
	evCh := subscribeBootstrapEvents(t, engine.Events)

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

	const bootID = "boot-node-1"
	helloPayload, _ := json.Marshal(bridge.Hello{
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
		SBU:             "sbu-bridge-v1",
		Kind:            "control",
		Type:            "hello",
		MessageID:       securefs.ID(),
		NodeID:          node.ID,
		BootID:          bootID,
		Sequence:        0,
		OccurredAt:      time.Now().UTC(),
		Payload:         helloPayload,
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

	mc := &fakeMCNodeConn{
		conn:     conn,
		node:     node,
		bootID:   bootID,
		requests: make(chan bridge.Envelope, 64),
		cancel:   cancel,
		done:     make(chan struct{}),
		srv:      srv,
	}

	go func() {
		defer close(mc.done)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var env bridge.Envelope
			if json.Unmarshal(data, &env) != nil || env.Kind != "request" {
				continue
			}
			mc.requests <- env
			var payload any
			var remoteErr *bridge.Error
			if handler != nil {
				payload, remoteErr = handler(env)
			} else {
				payload = map[string]any{"ok": true}
			}
			rawPayload, _ := json.Marshal(payload)
			resp := bridge.Envelope{
				ProtocolVersion: bridge.Version,
				SBU:             "sbu-bridge-v1",
				Kind:            "response",
				Type:            env.Type,
				MessageID:       securefs.ID(),
				RequestID:       env.RequestID,
				NodeID:          node.ID,
				BootID:          bootID,
				Sequence:        mc.seq.Add(1),
				OccurredAt:      time.Now().UTC(),
				Payload:         rawPayload,
				Error:           remoteErr,
			}
			rawResp, _ := json.Marshal(resp)
			mc.writeMu.Lock()
			_ = conn.Write(ctx, websocket.MessageText, rawResp)
			mc.writeMu.Unlock()
		}
	}()

	t.Cleanup(mc.Close)

	for {
		ev := waitBootstrapEvent(t, evCh, "node.connected")
		var data map[string]string
		if json.Unmarshal(ev.Data, &data) == nil && data["node_id"] == node.ID {
			return mc
		}
	}
}

func (mc *fakeMCNodeConn) Close() {
	mc.closeOnce.Do(func() {
		mc.cancel()
		_ = mc.conn.CloseNow()
		<-mc.done
		mc.srv.Close()
	})
}

func (mc *fakeMCNodeConn) waitRequest(t *testing.T, wantType string) bridge.Envelope {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case env := <-mc.requests:
			if wantType == "" || env.Type == wantType {
				return env
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for node %s request %q", mc.node.ID, wantType)
			return bridge.Envelope{}
		}
	}
}

func (mc *fakeMCNodeConn) assertNoRequest(t *testing.T) {
	t.Helper()
	select {
	case env := <-mc.requests:
		t.Fatalf("unexpected request on node %s: %+v", mc.node.ID, env)
	default:
	}
}

func TestEngineValidationAndLifecycle(t *testing.T) {
	// Credential reuse and unknown adapter factory validation errors.
	t.Run("new_rejects_reused_credentials_and_unknown_adapter", func(t *testing.T) {
		dir := t.TempDir()
		cs, cfg, err := config.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		db, err := sqlite.Open(context.Background(), filepath.Join(dir, "data", "core.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		// Node secret matching admin token (both >=32 chars so Secret() accepts them before New checks distinctness).
		sharedAdminSecret := strings.Repeat("z", 32)
		if err := config.WriteAdminSecret(dir, cfg.HTTP.AdminToken, sharedAdminSecret); err != nil {
			t.Fatal(err)
		}
		cfgNodeDup := cfg
		cfgNodeDup.Nodes = []config.Node{{
			ID: "n1", NetworkID: "main", ServerID: "n1",
			Token: writeBootstrapSecret(t, dir, "dup.token", sharedAdminSecret), IdentityMode: "offline", SessionAuthority: true,
		}}
		if _, err := New(context.Background(), dir, cfgNodeDup, cs, db, logger, nil); err == nil || !strings.Contains(err.Error(), "distinct") {
			t.Fatalf("expected distinct credentials error, got %v", err)
		}

		// Bot secret matching node secret.
		nodeSecret := strings.Repeat("a", 32)
		nodeRef := writeBootstrapSecret(t, dir, "node.token", nodeSecret)
		botDupRef := writeBootstrapSecret(t, dir, "botdup.token", nodeSecret)
		cfgBotDup := cfg
		cfgBotDup.Nodes = []config.Node{{
			ID: "n1", NetworkID: "main", ServerID: "n1", Token: nodeRef, IdentityMode: "offline", SessionAuthority: true,
		}}
		cfgBotDup.Connections = []config.Connection{{
			ID: "c1", Type: "fake.bot", Enabled: true, Token: botDupRef,
		}}
		if _, err := New(context.Background(), dir, cfgBotDup, cs, db, logger, map[string]adapter.Factory{
			"fake.bot": func(ac adapter.Config) (adapter.Adapter, error) { return newFakeBotAdapter(ac.ID, "fake.bot"), nil },
		}); err == nil || !strings.Contains(err.Error(), "must not reuse") {
			t.Fatalf("expected bot credential reuse error, got %v", err)
		}

		// Unknown adapter type.
		botUniqueRef := writeBootstrapSecret(t, dir, "botok.token", strings.Repeat("b", 32))
		cfgUnknown := cfg
		cfgUnknown.Connections = []config.Connection{{
			ID: "c1", Type: "missing.adapter", Enabled: true, Token: botUniqueRef,
		}}
		if _, err := New(context.Background(), dir, cfgUnknown, cs, db, logger, nil); err == nil || !strings.Contains(err.Error(), "not registered") {
			t.Fatalf("expected unregistered adapter error, got %v", err)
		}
	})

	// Full Engine Start / Recover / AdapterStatus / AdminToken / executeTask / adapter.error / Close.
	nodeSecret := strings.Repeat("n", 32)
	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		nodeRef := writeBootstrapSecret(t, dir, "survival.token", nodeSecret)
		botRef1 := writeBootstrapSecret(t, dir, "bot1.token", strings.Repeat("b", 32))
		botRef2 := writeBootstrapSecret(t, dir, "bot2.token", strings.Repeat("c", 32))
		cfg.Connections = []config.Connection{
			{ID: "z-bot", Type: "fake.bot", Enabled: true, Token: botRef1},
			{ID: "a-bot", Type: "fake.bot", Enabled: true, Token: botRef2},
			{ID: "disabled-bot", Type: "fake.bot", Enabled: false, Token: "file:missing.token"},
		}
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: nodeRef,
			IdentityMode: "offline", SessionAuthority: true,
			Actions: []string{"chat.send", "command.execute"},
		}}
		cfg.Routes = []config.Route{{
			ID: "r-a", ConnectionID: "a-bot",
			Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "100"}, Kind: "group"},
			NodeIDs:      []string{"survival"},
		}}
	})

	// Admin token accessors & secret conflict checks.
	if !h.engine.IsDefaultAdminToken() || h.engine.CurrentAdminToken() != config.DefaultAdminToken {
		t.Fatal("expected initial default admin token")
	}
	if !h.engine.TokenConflictsWithOtherSecret(nodeSecret) {
		t.Fatal("expected TokenConflictsWithOtherSecret to detect node secret")
	}
	h.engine.SetAdminToken("rotated-token-123")
	if h.engine.IsDefaultAdminToken() || h.engine.CurrentAdminToken() != "rotated-token-123" {
		t.Fatal("SetAdminToken failed")
	}

	// AdapterStatus returns enabled adapters sorted by ID.
	statuses := h.engine.AdapterStatus()
	if len(statuses) != 2 || statuses[0].ID != "a-bot" || statuses[1].ID != "z-bot" {
		t.Fatalf("unexpected AdapterStatus: %+v", statuses)
	}

	// Seed an unclosed player session before Start() to verify Players.Recover().
	startedAt := time.Now().UTC().Add(-20 * time.Second).UnixMilli()
	lastSeenAt := time.Now().UTC().Add(-5 * time.Second).UnixMilli()
	if _, err := h.db.ExecContext(context.Background(), `INSERT INTO player_stats(network_id,player_name,player_uuid,identity_mode,total_seconds,session_started_at,last_seen_at,node_id,boot_id)
		VALUES('main','RecoverPlayer','','offline',10,?,?,'survival','old-boot')`, startedAt, lastSeenAt); err != nil {
		t.Fatalf("seed unclosed session: %v", err)
	}

	evCh := subscribeBootstrapEvents(t, h.engine.Events)
	if err := h.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	<-h.adapters["a-bot"].runReady
	<-h.adapters["z-bot"].runReady

	prof, err := h.engine.Players.Get(context.Background(), "main", "RecoverPlayer")
	if err != nil {
		t.Fatalf("Players.Get after Recover: %v", err)
	}
	if prof.Online || prof.TotalSeconds < 25 {
		t.Fatalf("expected recovered offline session with >=25s, got %+v", prof)
	}

	// Adapter exiting with error while engine is running publishes adapter.error.
	h.adapters["z-bot"].runExit <- errors.New("connection lost")
	errEv := waitBootstrapEvent(t, evCh, "adapter.error")
	if !strings.Contains(string(errEv.Data), `"z-bot"`) {
		t.Fatalf("expected z-bot in adapter.error, got %s", string(errEv.Data))
	}

	// executeTask branches (bot.message, chat.send, command.execute, errors).
	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-msg", Action: config.TaskAction{Kind: "bot.message", RouteID: "r-a", Text: "hello task"},
	}, "run-1"); err != nil {
		t.Fatalf("executeTask bot.message failed: %v", err)
	}
	sent := h.adapters["a-bot"].waitSent(t)
	if sent.Message.PlainText() != "hello task" {
		t.Fatalf("unexpected bot.message text: %+v", sent)
	}

	h.adapters["a-bot"].setSendErr(adapter.ErrOffline)
	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-offline", Action: config.TaskAction{Kind: "bot.message", RouteID: "r-a", Text: "fail"},
	}, "run-2"); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE on ErrOffline, got %v", err)
	}
	h.adapters["a-bot"].setSendErr(nil)

	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-missing", Action: config.TaskAction{Kind: "bot.message", RouteID: "missing", Text: "x"},
	}, "run-3"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND on missing route, got %v", err)
	}
	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-badkind", Action: config.TaskAction{Kind: "unknown", Text: "x"},
	}, "run-4"); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT on unknown task kind, got %v", err)
	}

	mc := connectFakeMCNode(t, h.engine, h.engine.Config.Nodes[0], nodeSecret, []string{"chat.send", "command.execute"}, nil)
	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-chat", Action: config.TaskAction{Kind: "chat.send", NodeID: "survival", Text: "task broadcast"},
	}, "run-5"); err != nil {
		t.Fatalf("executeTask chat.send: %v", err)
	}
	reqChat := mc.waitRequest(t, "chat.send")
	if !strings.Contains(string(reqChat.Payload), "task:run-5") {
		t.Fatalf("unexpected chat.send payload: %s", string(reqChat.Payload))
	}
	if err := h.engine.executeTask(context.Background(), config.Task{
		ID: "t-cmd", Action: config.TaskAction{Kind: "command.execute", NodeID: "survival", Text: "list"},
	}, "run-6"); err != nil {
		t.Fatalf("executeTask command.execute: %v", err)
	}
	reqCmd := mc.waitRequest(t, "command.execute")
	if !strings.Contains(string(reqCmd.Payload), `"command":"list"`) {
		t.Fatalf("unexpected command.execute payload: %s", string(reqCmd.Payload))
	}

	// Idempotent double Close().
	mc.Close()
	h.engine.Close()
	h.engine.Close()
}

func TestBotCommandsBuiltinAndCustom(t *testing.T) {
	nodeSecret := strings.Repeat("m", 32)
	conv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "9001"}, Kind: "group"}
	noCmdConv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "9002"}, Kind: "group"}
	adminSender := adapter.Actor{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"}, DisplayName: "AdminUser", Roles: []string{"admin"},
	}
	memberSender := adapter.Actor{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10002"}, DisplayName: "MemberUser", Roles: []string{"member"},
	}

	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		nodeRef := writeBootstrapSecret(t, dir, "survival.token", nodeSecret)
		botRef := writeBootstrapSecret(t, dir, "bot.token", strings.Repeat("d", 32))
		cfg.Binding.KickOnUnbind = true
		cfg.Connections = []config.Connection{{
			ID: "qq", Type: "fake.bot", Enabled: true, Token: botRef,
		}}
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: nodeRef,
			IdentityMode: "offline", SessionAuthority: true, LoginGate: true,
			Actions: []string{"chat.send", "player.kick", "command.execute", "inventory.read", "tps.read"},
		}}
		cfg.Routes = []config.Route{
			{ID: "cmd-route", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"survival"}, Commands: true, ToGame: true, ToBot: true},
			{ID: "nocmd-route", ConnectionID: "qq", Conversation: noCmdConv, NodeIDs: []string{"survival"}, Commands: false, ToGame: true},
		}
		cfg.Commands = []config.Command{
			{Name: "wl", NodeID: "survival", Template: "whitelist add {player} {0}", Arguments: []string{"[a-z]+"}, Roles: []string{"admin"}, RequireBinding: true, CooldownSeconds: 10},
			{Name: "say", NodeID: "survival", Template: "say {0}", Arguments: []string{"[A-Za-z0-9_]+"}, CooldownSeconds: 2},
		}
	})

	var (
		perfMu     sync.Mutex
		perfResp   any
		perfErr    *bridge.Error
		invMu      sync.Mutex
		invResp    any
		invErr     *bridge.Error
		execCmds   []bridge.Command
		kickedList []bridge.Kick
		reqMu      sync.Mutex
	)
	now := time.Now().UTC()
	tpsVal, msptVal := 19.85, 11.20
	perfResp = bridge.ServerPerformance{MeasuredAt: now, TPS: &tpsVal, MSPT: &msptVal, OnlinePlayers: 1, MaxPlayers: 20}
	invResp = bridge.InventorySnapshot{
		Player: bridge.Player{Name: "Steve", IdentityMode: "offline"}, CapturedAt: now, FormatVersion: 1,
		Data: json.RawMessage(`{"slots":[{"slot":0,"id":"minecraft:diamond_sword","count":1}]}`),
	}

	mc := connectFakeMCNode(t, h.engine, h.engine.Config.Nodes[0], nodeSecret,
		[]string{"chat.send", "player.kick", "command.execute", "inventory.read", "tps.read"},
		func(env bridge.Envelope) (any, *bridge.Error) {
			switch env.Type {
			case "tps.read":
				perfMu.Lock()
				defer perfMu.Unlock()
				return perfResp, perfErr
			case "inventory.read":
				invMu.Lock()
				defer invMu.Unlock()
				return invResp, invErr
			case "command.execute":
				var c bridge.Command
				_ = json.Unmarshal(env.Payload, &c)
				reqMu.Lock()
				execCmds = append(execCmds, c)
				reqMu.Unlock()
				return map[string]bool{"ok": true}, nil
			case "player.kick":
				var k bridge.Kick
				_ = json.Unmarshal(env.Payload, &k)
				reqMu.Lock()
				kickedList = append(kickedList, k)
				reqMu.Unlock()
				return map[string]bool{"kicked": true}, nil
			default:
				return map[string]bool{"ok": true}, nil
			}
		},
	)

	// Import & enable a plugin command (/hi) before Start() so Start() launches it.
	manifestRaw, _ := json.Marshal(sdkextension.Manifest{
		APIVersion: 1, ID: "test.cmdplugin", Name: "Cmd Plugin", Version: "1.0.0",
		Author: "Tester", ProjectURL: "https://example.com/cmdplugin", License: "MIT",
		Entry: "main.js", Capabilities: []string{"commands"},
		Commands: []sdkextension.Command{{Name: "hi", CooldownSeconds: 1}},
	})
	pluginZip := buildPluginArchive(t, map[string]string{
		"plugin.json": string(manifestRaw),
		"main.js":     `exports.onCommand = function(req) { return "plugin-hi:" + req.actor.display_name; };`,
	})
	plug, err := h.engine.Plugins.Import(context.Background(), bytes.NewReader(pluginZip))
	if err != nil {
		t.Fatalf("Plugins.Import: %v", err)
	}
	if _, err := h.engine.Plugins.Enable(context.Background(), plug.ID, plug.ActiveRevision, plug.Revision, sdkextension.Grant{
		Capabilities: []string{"commands"}, Networks: []string{"main"}, Routes: []string{"cmd-route"},
	}, nil); err != nil {
		t.Fatalf("Plugins.Enable: %v", err)
	}

	if err := h.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	bot := h.adapters["qq"]
	evCh := subscribeBootstrapEvents(t, h.engine.Events)

	var eventSeq int
	sendCmd := func(sender adapter.Actor, c adapter.Conversation, text, msgID string) {
		eventSeq++
		bot.emit(t, adapter.Event{
			ConnectionID: "qq",
			ID:           fmt.Sprintf("cmd-evt-%d", eventSeq),
			MessageID:    msgID,
			Type:         "message",
			Conversation: c,
			Sender:       sender,
			Message:      adapter.Text(text),
			OccurredAt:   time.Now().UTC(),
		})
	}
	expectReply := func(wantSubstr, wantReplyTo string) string {
		t.Helper()
		msg := bot.waitSent(t)
		got := msg.Message.PlainText()
		if !strings.Contains(got, wantSubstr) {
			t.Fatalf("reply = %q, want substring %q", got, wantSubstr)
		}
		if wantReplyTo != "" && msg.Message.ReplyTo != wantReplyTo {
			t.Fatalf("ReplyTo = %q, want %q", msg.Message.ReplyTo, wantReplyTo)
		}
		return got
	}

	// /help (also tests MessageID preservation for ReplyTo).
	sendCmd(memberSender, conv, "/help", "platform-msg-42")
	helpText := expectReply("/bind", "platform-msg-42")
	for _, cmd := range []string{"/unbind", "/bindings", "/online", "/profile", "/inventory", "/tps"} {
		if !strings.Contains(helpText, cmd) {
			t.Fatalf("/help missing %s: %q", cmd, helpText)
		}
	}

	// Quote syntax error.
	sendCmd(memberSender, conv, `/bind "unterminated`, "")
	expectReply("命令格式无效", "cmd-evt-2")

	// /bindings when empty.
	sendCmd(memberSender, conv, "/bindings", "")
	expectReply("尚未绑定玩家", "")

	// /bind usage error.
	sendCmd(memberSender, conv, "/bind Steve", "")
	expectReply("用法：/bind", "")

	// Authorize login -> denied with bind code -> wrong code -> right quoted code.
	authorize := func(name string) bridge.LoginDecision {
		payload, _ := json.Marshal(bridge.LoginRequest{Player: bridge.Player{Name: name, IdentityMode: "offline"}})
		res, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
			Kind: "request", Type: "login.authorize", Payload: payload,
		})
		if err != nil {
			t.Fatalf("HandleGame login.authorize(%s): %v", name, err)
		}
		return res.(bridge.LoginDecision)
	}

	decBedrock := authorize("Bedrock User")
	if decBedrock.Allowed || decBedrock.Code == "" {
		t.Fatalf("expected denied login with code, got %+v", decBedrock)
	}
	sendCmd(adminSender, conv, `/bind "Bedrock User" 00000000`, "")
	expectReply("验证码无效", "")
	sendCmd(adminSender, conv, fmt.Sprintf(`/bind "Bedrock User" %s`, decBedrock.Code), "")
	expectReply("已绑定 Bedrock User", "")
	waitBootstrapEvent(t, evCh, "bindings.changed")

	if decAfter := authorize("Bedrock User"); !decAfter.Allowed {
		t.Fatalf("expected Bedrock User allowed after /bind, got %+v", decAfter)
	}

	// Bind a second player (Steve) to adminSender so adminSender has 2 bindings.
	decSteve := authorize("Steve")
	if decSteve.Allowed || decSteve.Code == "" {
		t.Fatalf("expected Steve denied with code, got %+v", decSteve)
	}
	sendCmd(adminSender, conv, "/bind Steve "+decSteve.Code, "")
	expectReply("已绑定 Steve", "")
	waitBootstrapEvent(t, evCh, "bindings.changed")

	// /bindings lists both.
	sendCmd(adminSender, conv, "/bindings", "")
	expectReply("Bedrock User、Steve", "")

	// /profile with >1 binding and no arg asks to specify name.
	sendCmd(adminSender, conv, "/profile", "")
	expectReply("请在命令中指定玩家名", "")

	// /unbind usage error, forbidden unbind by other user, and valid unbind triggering player.kick.
	sendCmd(memberSender, conv, "/unbind", "")
	expectReply("用法：/unbind", "")
	sendCmd(memberSender, conv, `/unbind "Bedrock User"`, "")
	expectReply("不能解绑其他账号的玩家", "")
	sendCmd(adminSender, conv, `/unbind "Bedrock User"`, "")
	expectReply("已解绑 Bedrock User", "")
	waitBootstrapEvent(t, evCh, "bindings.changed")
	mc.waitRequest(t, "player.kick")
	reqMu.Lock()
	if len(kickedList) != 1 || kickedList[0].Player.Name != "Bedrock User" {
		reqMu.Unlock()
		t.Fatalf("expected player.kick for Bedrock User, got %+v", kickedList)
	}
	reqMu.Unlock()

	// Seed player online state via HandleGame players.snapshot.
	snapBytes, _ := json.Marshal(bridge.OnlineSnapshot{Players: []bridge.Player{{Name: "Steve", IdentityMode: "offline"}}})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "players.snapshot", MessageID: "snap-1",
		NodeID: "survival", BootID: "boot-node-1", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: snapBytes,
	}); err != nil {
		t.Fatalf("HandleGame players.snapshot: %v", err)
	}

	// /online text fallback.
	sendCmd(memberSender, conv, "/online", "")
	expectReply("在线玩家 1：Steve", "")

	// /profile implicit single binding (adminSender now has only Steve) and missing player.
	sendCmd(adminSender, conv, "/profile", "")
	expectReply("Steve：在线", "")
	sendCmd(adminSender, conv, "/profile GhostPlayer", "")
	expectReply("尚无此玩家的游戏会话记录", "")

	// /inventory: implicit binding fetches fresh snapshot via Hub inventory.read and caches it.
	sendCmd(adminSender, conv, "/inventory", "")
	expectReply("已保存 Steve 的背包快照", "")
	mc.waitRequest(t, "inventory.read")

	// /inventory forbidden when queried by non-owner.
	sendCmd(memberSender, conv, "/inventory Steve", "")
	expectReply("背包只允许绑定账号查看", "")

	// /inventory falls back to cached SQLite snapshot when node inventory.read fails.
	invMu.Lock()
	invErr = &bridge.Error{Code: "UNAVAILABLE", Message: "offline"}
	invMu.Unlock()
	sendCmd(adminSender, conv, "/inventory Steve", "")
	expectReply("已保存 Steve 的背包快照", "")
	mc.waitRequest(t, "inventory.read")

	// /tps validation, live metrics, stale metrics, and invalid NaN metrics.
	sendCmd(memberSender, conv, "/tps extra", "")
	expectReply("用法：/tps", "")
	sendCmd(memberSender, conv, "/tps", "")
	expectReply("survival：19.85 TPS / 11.20 MSPT", "")
	mc.waitRequest(t, "tps.read")

	perfMu.Lock()
	staleTPS := 20.0
	perfResp = bridge.ServerPerformance{MeasuredAt: time.Now().UTC().Add(-2 * time.Minute), TPS: &staleTPS}
	perfMu.Unlock()
	sendCmd(memberSender, conv, "/tps", "")
	expectReply("不可用（METRIC_UNAVAILABLE）", "")
	mc.waitRequest(t, "tps.read")

	perfMu.Lock()
	nanTPS := math.NaN()
	perfResp = bridge.ServerPerformance{MeasuredAt: time.Now().UTC(), TPS: &nanTPS}
	perfMu.Unlock()
	// Note: json.Marshal fails on NaN -> node sends empty/invalid payload -> METRIC_UNAVAILABLE; use negative TPS to test INVALID_RESPONSE!
	perfMu.Lock()
	negTPS := -1.0
	perfResp = bridge.ServerPerformance{MeasuredAt: time.Now().UTC(), TPS: &negTPS}
	perfMu.Unlock()
	sendCmd(memberSender, conv, "/tps", "")
	expectReply("不可用（INVALID_RESPONSE）", "")
	mc.waitRequest(t, "tps.read")

	// Custom commands: RequireBinding check, role check, argument check, valid execution with {player} & {0}, cooldown, no-binding command.
	sendCmd(memberSender, conv, "/wl beta", "")
	expectReply("恰好绑定一个玩家", "")

	// Give memberSender a binding so RequireBinding passes and role check is exercised.
	if err := h.engine.Bindings.Add(context.Background(), binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "MemberPlayer", IdentityMode: "offline"},
		Owner:     &memberSender.Identity,
	}); err != nil {
		t.Fatal(err)
	}
	sendCmd(memberSender, conv, "/wl beta", "")
	expectReply("没有执行此命令的权限", "")

	sendCmd(adminSender, conv, "/wl 123", "")
	expectReply("参数不符合配置规则", "")

	sendCmd(adminSender, conv, "/wl beta", "")
	expectReply("游戏节点已确认执行", "")
	cmdEnv := mc.waitRequest(t, "command.execute")
	var gotCmd bridge.Command
	_ = json.Unmarshal(cmdEnv.Payload, &gotCmd)
	if gotCmd.Command != "whitelist add Steve beta" || gotCmd.ActorID != adminSender.Key() {
		t.Fatalf("unexpected executed custom command: %+v", gotCmd)
	}

	// Cooldown hit on immediate second call.
	sendCmd(adminSender, conv, "/wl gamma", "")
	expectReply("仍在冷却中", "")

	// Unbound command (/say).
	sendCmd(memberSender, conv, "/say hello_world", "")
	expectReply("游戏节点已确认执行", "")
	mc.waitRequest(t, "command.execute")

	// Plugin command (/hi).
	sendCmd(memberSender, conv, "/hi", "")
	expectReply("plugin-hi:MemberUser", "")

	// Unknown command fallback.
	sendCmd(memberSender, conv, "/notacommand", "")
	expectReply("未知命令", "")

	// Route with Commands: false ignores /help (neither runs command nor forwards to game),
	// verified deterministically using a subsequent non-command message on the same conversation.
	sendCmd(memberSender, noCmdConv, "/help", "")
	sendCmd(memberSender, noCmdConv, "plain chat after slash", "")
	chatEnv := mc.waitRequest(t, "chat.send")
	var bc bridge.Broadcast
	_ = json.Unmarshal(chatEnv.Payload, &bc)
	if !strings.Contains(bc.Text, "plain chat after slash") {
		t.Fatalf("expected plain chat after ignored /help, got %+v", bc)
	}
	bot.assertNoMoreSent(t)
	mc.assertNoRequest(t)
}

func TestMessageForwardingBotAndGame(t *testing.T) {
	node1Secret := strings.Repeat("1", 32)
	node2Secret := strings.Repeat("2", 32)
	conv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "5001"}, Kind: "group"}
	noFwdConv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "5002"}, Kind: "group"}
	sender := adapter.Actor{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "70001"}, DisplayName: "Chatter",
	}

	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		n1Ref := writeBootstrapSecret(t, dir, "n1.token", node1Secret)
		n2Ref := writeBootstrapSecret(t, dir, "n2.token", node2Secret)
		botRef := writeBootstrapSecret(t, dir, "bot.token", strings.Repeat("b", 32))
		cfg.Binding.KickOnUnbind = false
		cfg.Connections = []config.Connection{{
			ID: "qq", Type: "fake.bot", Enabled: true, Token: botRef,
		}}
		cfg.Nodes = []config.Node{
			{ID: "n1", NetworkID: "main", ServerID: "srv1", Token: n1Ref, IdentityMode: "offline", SessionAuthority: true, Actions: []string{"chat.send"}},
			{ID: "n2", NetworkID: "main", ServerID: "srv2", Token: n2Ref, IdentityMode: "offline", Actions: []string{"chat.send"}},
		}
		// Two routes sharing the same conversation and overlapping node n1 to verify deduplication.
		cfg.Routes = []config.Route{
			{
				ID: "r1", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"n1"},
				ToGame: true, ToBot: true, Commands: true, Notifications: true, UnbindOnLeave: true,
				BotPrefix: "[QQ] ", GamePrefix: "[MC] ",
			},
			{
				ID: "r2", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"n1", "n2"},
				ToGame: true, ToBot: true, Commands: false, Notifications: true, UnbindOnLeave: true,
				BotPrefix: "[QQ] ", GamePrefix: "[MC] ",
			},
			{
				ID: "r-nofwd", ConnectionID: "qq", Conversation: noFwdConv, NodeIDs: []string{"n1"},
				ToGame: false, ToBot: false, Commands: true, Notifications: false,
			},
		}
	})

	mc1 := connectFakeMCNode(t, h.engine, h.engine.Config.Nodes[0], node1Secret, []string{"chat.send"}, nil)
	mc2 := connectFakeMCNode(t, h.engine, h.engine.Config.Nodes[1], node2Secret, []string{"chat.send"}, nil)

	if err := h.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	bot := h.adapters["qq"]
	evCh := subscribeBootstrapEvents(t, h.engine.Events)

	// 1) Bot -> Game forwarding with rich segments + deduplication across r1 & r2.
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-1", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC(),
		Message: adapter.Message{Segments: []adapter.Segment{
			{Type: "reply", MessageID: "prev"},
			{Type: "mention"},
			{Type: "text", Text: " hello §aMinecraft "},
			{Type: "image"},
		}},
	})
	env1 := mc1.waitRequest(t, "chat.send")
	env2 := mc2.waitRequest(t, "chat.send")
	var bc1, bc2 bridge.Broadcast
	_ = json.Unmarshal(env1.Payload, &bc1)
	_ = json.Unmarshal(env2.Payload, &bc2)
	if bc1.OriginID != "qq:b2g-1" || bc2.OriginID != "qq:b2g-1" {
		t.Fatalf("unexpected OriginIDs: %q, %q", bc1.OriginID, bc2.OriginID)
	}
	if !strings.Contains(bc1.Text, "[QQ] Chatter: [@用户] hello Minecraft [图片]") {
		t.Fatalf("unexpected cleaned broadcast text: %q", bc1.Text)
	}
	// Duplicate event ID + stale/future timestamps + ToGame=false route are ignored,
	// verified with a sentinel valid event on the same shard queue.
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-1", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC(), Message: adapter.Text("duplicate ignored"),
	})
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-stale", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC().Add(-5 * time.Minute), Message: adapter.Text("stale ignored"),
	})
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-future", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC().Add(2 * time.Minute), Message: adapter.Text("future ignored"),
	})
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-2", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC(), Message: adapter.Text("sentinel"),
	})
	sentinelEnv := mc1.waitRequest(t, "chat.send")
	_ = mc2.waitRequest(t, "chat.send")
	if !strings.Contains(string(sentinelEnv.Payload), "sentinel") {
		t.Fatalf("expected sentinel message next, got %s", string(sentinelEnv.Payload))
	}
	mc1.assertNoRequest(t)

	// ToGame: false route does not forward non-slash messages (sentinel /help proves queue drained).
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "nofwd-1", Type: "message", Conversation: noFwdConv, Sender: sender,
		OccurredAt: time.Now().UTC(), Message: adapter.Text("should not forward"),
	})
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "nofwd-help", Type: "message", Conversation: noFwdConv, Sender: sender,
		OccurredAt: time.Now().UTC(), Message: adapter.Text("/help"),
	})
	_ = bot.waitSent(t)
	mc1.assertNoRequest(t)

	// Offline node during Bot -> Game forwarding emits delivery.failed.
	mc2.Close()
	for {
		ev := waitBootstrapEvent(t, evCh, "node.disconnected")
		if strings.Contains(string(ev.Data), `"n2"`) {
			break
		}
	}
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "b2g-3", Type: "message", Conversation: conv, Sender: sender,
		OccurredAt: time.Now().UTC(), Message: adapter.Text("after n2 left"),
	})
	_ = mc1.waitRequest(t, "chat.send")
	failEv := waitBootstrapEvent(t, evCh, "delivery.failed")
	if !strings.Contains(string(failEv.Data), `"n2"`) {
		t.Fatalf("expected delivery.failed for n2, got %s", string(failEv.Data))
	}

	// member.joined welcome & member.left UnbindOnLeave.
	if err := h.engine.Bindings.Add(context.Background(), binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "LeavePlayer", IdentityMode: "offline"},
		Owner:     &sender.Identity,
	}); err != nil {
		t.Fatal(err)
	}
	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "join-1", Type: "member.joined", Conversation: conv, Sender: sender, OccurredAt: time.Now().UTC(),
	})
	welcome := bot.waitSent(t)
	if !strings.Contains(welcome.Message.PlainText(), "欢迎 Chatter") {
		t.Fatalf("unexpected welcome message: %+v", welcome)
	}
	bot.assertNoMoreSent(t)

	bot.emit(t, adapter.Event{
		ConnectionID: "qq", ID: "leave-1", Type: "member.left", Conversation: conv, Sender: sender, OccurredAt: time.Now().UTC(),
	})
	waitBootstrapEvent(t, evCh, "bindings.changed")
	if _, err := h.engine.Bindings.Find(context.Background(), "main", "LeavePlayer"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected LeavePlayer unbound on member.left, got err=%v", err)
	}

	// 2) Game -> Bot forwarding & notifications & anti-echo.
	// server.ready -> single notification deduplicated across r1 & r2.
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "server.ready", MessageID: "ready-1",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 1, OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("HandleGame server.ready: %v", err)
	}
	readyMsg := bot.waitSent(t)
	if !strings.Contains(readyMsg.Message.PlainText(), "服务器 srv1 已就绪") {
		t.Fatalf("unexpected server.ready message: %+v", readyMsg)
	}
	bot.assertNoMoreSent(t)

	// player.joined & player.left notifications.
	joinPayload, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "GameSteve", IdentityMode: "offline"}})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "player.joined", MessageID: "pj-1",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 2, OccurredAt: time.Now().UTC(), Payload: joinPayload,
	}); err != nil {
		t.Fatalf("HandleGame player.joined: %v", err)
	}
	if m := bot.waitSent(t); !strings.Contains(m.Message.PlainText(), "GameSteve 加入了游戏") {
		t.Fatalf("unexpected join notification: %+v", m)
	}
	bot.assertNoMoreSent(t)

	// chat.message without OriginID -> forwarded once across r1 & r2.
	chatPayload, _ := json.Marshal(bridge.Chat{
		Player: bridge.Player{Name: "GameSteve", IdentityMode: "offline"}, Text: "hi from mc!",
	})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-1",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 3, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	}); err != nil {
		t.Fatalf("HandleGame chat.message: %v", err)
	}
	gmMsg := bot.waitSent(t)
	if gmMsg.Message.PlainText() != "[MC] [srv1] GameSteve: hi from mc!" {
		t.Fatalf("unexpected game->bot chat: %q", gmMsg.Message.PlainText())
	}
	bot.assertNoMoreSent(t)

	// Anti-echo (OriginID != ""), duplicate MessageID, and stale OccurredAt are NOT forwarded.
	echoPayload, _ := json.Marshal(bridge.Chat{
		Player: bridge.Player{Name: "GameSteve", IdentityMode: "offline"}, Text: "echo", OriginID: "qq:123",
	})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-echo",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 4, OccurredAt: time.Now().UTC(), Payload: echoPayload,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-1",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 5, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-stale",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 6, OccurredAt: time.Now().UTC().Add(-time.Minute), Payload: chatPayload,
	}); err != nil {
		t.Fatal(err)
	}
	bot.assertNoMoreSent(t)

	// Identity mode conflict rejected.
	badModePayload, _ := json.Marshal(bridge.Chat{
		Player: bridge.Player{Name: "OnlineP", UUID: "11111111-1111-1111-1111-111111111111", IdentityMode: "online"}, Text: "hi",
	})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-badmode",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 7, OccurredAt: time.Now().UTC(), Payload: badModePayload,
	}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT, got %v", err)
	}

	// Adapter Send error during Game -> Bot emits delivery.failed with mapped error code.
	bot.setSendErr(adapter.ErrOffline)
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "chat.message", MessageID: "gm-fail",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 8, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	}); err != nil {
		t.Fatal(err)
	}
	dlvFail := waitBootstrapEvent(t, evCh, "delivery.failed")
	if !strings.Contains(string(dlvFail.Data), `"UNAVAILABLE"`) {
		t.Fatalf("expected UNAVAILABLE delivery.failed, got %s", string(dlvFail.Data))
	}

	// server.telemetry validates negative extended metrics and stores valid telemetry payloads.
	negCPU := -0.5
	badPerfPayload, _ := json.Marshal(bridge.ServerPerformance{
		MeasuredAt: time.Now().UTC(), CPUPercent: &negCPU, OnlinePlayers: 1, MaxPlayers: 10,
	})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "server.telemetry", MessageID: "tel-bad",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 9, OccurredAt: time.Now().UTC(), Payload: badPerfPayload,
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for negative cpu_percent, got %v", err)
	}

	okTPS := 19.75
	okCPU := 23.5
	okPerfPayload, _ := json.Marshal(bridge.ServerPerformance{
		MeasuredAt: time.Now().UTC(), TPS: &okTPS, OnlinePlayers: 2, MaxPlayers: 20,
		CPUPercent: &okCPU, SystemUsedMemoryBytes: 4 << 30, SystemTotalMemoryBytes: 16 << 30,
	})
	if _, err := h.engine.HandleGame(context.Background(), h.engine.Config.Nodes[0], bridge.Envelope{
		ProtocolVersion: bridge.Version, Kind: "event", Type: "server.telemetry", MessageID: "tel-ok",
		NodeID: "n1", BootID: "boot-node-1", Sequence: 10, OccurredAt: time.Now().UTC(), Payload: okPerfPayload,
	}); err != nil {
		t.Fatalf("HandleGame server.telemetry: %v", err)
	}
}

func TestObservedConversationUpdates(t *testing.T) {
	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		botRef := writeBootstrapSecret(t, dir, "bot.token", strings.Repeat("z", 32))
		cfg.Connections = []config.Connection{{
			ID: "qq", Type: "fake.bot", Enabled: true, Token: botRef,
		}}
		// Deliberately configure NO routes to prove observation happens pre-routing.
	})
	evCh := subscribeBootstrapEvents(t, h.engine.Events)

	makeEvent := func(connID, id, typ, convID string, occurred time.Time) adapter.Event {
		return adapter.Event{
			ConnectionID: connID,
			ID:           id,
			Type:         typ,
			Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: convID}, Kind: "group"},
			Sender:       adapter.Actor{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "42"}, DisplayName: "SecretName"},
			Message:      adapter.Text("secret message body"),
			OccurredAt:   occurred,
		}
	}

	now := time.Now().UTC()
	// Ignored inputs: non-message, unregistered connection, stale, future, zero time, invalid ID.
	h.engine.ObserveConversation(makeEvent("qq", "e1", "member.joined", "100", now))
	h.engine.ObserveConversation(makeEvent("unknown-conn", "e2", "message", "100", now))
	h.engine.ObserveConversation(makeEvent("qq", "e3", "message", "100", now.Add(-3*time.Minute)))
	h.engine.ObserveConversation(makeEvent("qq", "e4", "message", "100", now.Add(time.Minute)))
	h.engine.ObserveConversation(makeEvent("qq", "e5", "message", "100", time.Time{}))
	h.engine.ObserveConversation(makeEvent("qq", " bad ", "message", "100", now))
	if got := h.engine.Conversations(); len(got) != 0 {
		t.Fatalf("expected 0 observed conversations for invalid inputs, got %d", len(got))
	}

	// Start engine and deliver unrouted message through adapter Sink.
	if err := h.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	h.adapters["qq"].emit(t, makeEvent("qq", "sink-1", "message", "conv-first", time.Now().UTC()))
	ev := waitBootstrapEvent(t, evCh, "conversation.observed")
	if strings.Contains(string(ev.Data), "secret message body") || strings.Contains(string(ev.Data), "SecretName") {
		t.Fatalf("conversation.observed leaked sensitive fields: %s", string(ev.Data))
	}

	advanceClock := func(prev time.Time) {
		deadline := time.Now().Add(time.Second)
		for !time.Now().UTC().After(prev) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Microsecond)
		}
	}

	// Observe a second conversation -> becomes newest at index 0.
	prevTime := h.engine.Conversations()[0].LastSeenAt
	advanceClock(prevTime)
	h.engine.ObserveConversation(makeEvent("qq", "e-second", "message", "conv-second", time.Now().UTC()))
	waitBootstrapEvent(t, evCh, "conversation.observed")

	list := h.engine.Conversations()
	if len(list) != 2 || list[0].Conversation.ID != "conv-second" || list[1].Conversation.ID != "conv-first" {
		t.Fatalf("unexpected ordering after second conversation: %+v", list)
	}

	// Re-observing conv-first updates LastSeenAt and moves it to index 0 WITHOUT emitting conversation.observed.
	advanceClock(list[0].LastSeenAt)
	h.engine.ObserveConversation(makeEvent("qq", "e-first-again", "message", "conv-first", time.Now().UTC()))
	list = h.engine.Conversations()
	if len(list) != 2 || list[0].Conversation.ID != "conv-first" {
		t.Fatalf("expected conv-first promoted to index 0, got %+v", list)
	}

	// Confirm no extra conversation.observed event was emitted for repeat observation.
	select {
	case unexpected := <-evCh:
		if unexpected.Type == "conversation.observed" {
			t.Fatalf("unexpected duplicate conversation.observed event: %+v", unexpected)
		}
	default:
	}

	// Fill up to observedConversationLimit (256) and verify 257th evicts the oldest entry.
	for i := 0; i < observedConversationLimit-2; i++ {
		h.engine.ObserveConversation(makeEvent("qq", fmt.Sprintf("fill-%d", i), "message", fmt.Sprintf("conv-fill-%03d", i), time.Now().UTC()))
	}
	if got := len(h.engine.Conversations()); got != observedConversationLimit {
		t.Fatalf("expected %d conversations at cap, got %d", observedConversationLimit, got)
	}
	// Pin one entry with the strictly oldest LastSeenAt so eviction is 100% deterministic.
	const targetOldest = "conv-second"
	h.engine.conversationMu.Lock()
	for k, v := range h.engine.conversations {
		if v.Conversation.ID == targetOldest {
			v.LastSeenAt = now.Add(-time.Minute)
			h.engine.conversations[k] = v
		}
	}
	h.engine.conversationMu.Unlock()

	advanceClock(h.engine.Conversations()[0].LastSeenAt)
	h.engine.ObserveConversation(makeEvent("qq", "overflow-1", "message", "conv-overflow", time.Now().UTC()))
	after := h.engine.Conversations()
	if len(after) != observedConversationLimit {
		t.Fatalf("expected cap %d preserved after overflow, got %d", observedConversationLimit, len(after))
	}
	if after[0].Conversation.ID != "conv-overflow" {
		t.Fatalf("expected conv-overflow at index 0, got %q", after[0].Conversation.ID)
	}
	for _, item := range after {
		if item.Conversation.ID == targetOldest {
			t.Fatalf("expected oldest conversation %q to be evicted", targetOldest)
		}
	}
}

func TestBotPasswordResetChangeAndSetEmail(t *testing.T) {
	var resetReqs []bridge.PasswordResetRequest
	var changeReqs []bridge.PasswordChangeRequest
	var mu sync.Mutex
	nodeSecret := strings.Repeat("m", 32)
	conv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "9001"}, Kind: "group"}

	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		nodeRef := writeBootstrapSecret(t, dir, "survival.token", nodeSecret)
		botRef := writeBootstrapSecret(t, dir, "bot.token", strings.Repeat("d", 32))
		cfg.Connections = []config.Connection{{
			ID: "qq", Type: "fake.bot", Enabled: true, Token: botRef,
		}}
		cfg.Nodes = []config.Node{{
			ID: "survival", NetworkID: "main", ServerID: "survival", Token: nodeRef,
			IdentityMode: "offline", SessionAuthority: true, LoginGate: true,
			Actions: []string{"password.reset", "password.change", "command.execute"},
		}}
		cfg.Routes = []config.Route{
			{ID: "cmd-route", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"survival"}, Commands: true, ToGame: true, ToBot: true},
		}
		cfg.PasswordReset = config.PasswordResetConfig{
			Enabled:                 true,
			CooldownSeconds:         60,
			TemporaryPasswordLength: 12,
			AllowCustomPassword:     true,
			RequireForceChange:      true,
			DeliveryMode:            "private_message",
			ExecutionMode:           "bridge",
			CommandTemplate:         "authme password {player} {password}",
		}
	})

	node := h.engine.Config.Nodes[0]
	_ = connectFakeMCNode(t, h.engine, node, nodeSecret, []string{"password.reset", "password.change", "command.execute"}, func(env bridge.Envelope) (any, *bridge.Error) {
		mu.Lock()
		defer mu.Unlock()
		switch env.Type {
		case "password.reset":
			var req bridge.PasswordResetRequest
			_ = json.Unmarshal(env.Payload, &req)
			resetReqs = append(resetReqs, req)
			return bridge.PasswordOperationResult{
				Player:             req.Player,
				Accepted:           true,
				Plugin:             "AuthMe",
				ForceChangeApplied: req.RequireForceChange,
				Message:            "ok",
			}, nil
		case "password.change":
			var req bridge.PasswordChangeRequest
			_ = json.Unmarshal(env.Payload, &req)
			changeReqs = append(changeReqs, req)
			return bridge.PasswordOperationResult{
				Player:   req.Player,
				Accepted: true,
				Plugin:   "AuthMe",
				Message:  "changed",
			}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	})

	owner := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "12345678"}
	if err := h.engine.Bindings.Add(context.Background(), binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Alice", IdentityMode: "offline"},
		Owner:     &owner,
	}); err != nil {
		t.Fatal(err)
	}

	route := h.engine.Config.Routes[0]
	bot := h.adapters[route.ConnectionID]

	// 1. Group /setemail
	h.engine.handleBot(context.Background(), adapter.Event{
		ConnectionID: route.ConnectionID,
		ID:           "msg-email-1",
		MessageID:    "m-e1",
		Type:         "message",
		Conversation: route.Conversation,
		Sender:       adapter.Actor{Identity: owner, DisplayName: "AliceQQ"},
		Message:      adapter.Text("/setemail alice@example.com"),
		OccurredAt:   time.Now().UTC(),
	})
	replyEmail := bot.waitSent(t)
	if !strings.Contains(replyEmail.Message.PlainText(), "已为 Alice 设置找回邮箱") {
		t.Fatalf("unexpected /setemail reply: %q", replyEmail.Message.PlainText())
	}
	gotEmail, err := h.engine.PasswordReset.GetEmail(context.Background(), "main", "Alice")
	if err != nil || gotEmail != "alice@example.com" {
		t.Fatalf("expected stored email alice@example.com, got %q (err=%v)", gotEmail, err)
	}

	// 2. Group /resetpassword -> sends temporary password via private message and masked reply in group.
	h.engine.handleBot(context.Background(), adapter.Event{
		ConnectionID: route.ConnectionID,
		ID:           "msg-reset-1",
		MessageID:    "m-r1",
		Type:         "message",
		Conversation: route.Conversation,
		Sender:       adapter.Actor{Identity: owner, DisplayName: "AliceQQ"},
		Message:      adapter.Text("/resetpassword"),
		OccurredAt:   time.Now().UTC(),
	})
	msg1 := bot.waitSent(t)
	msg2 := bot.waitSent(t)
	var pmMsg, groupMsg capturedBotSend
	for _, m := range []capturedBotSend{msg1, msg2} {
		if m.Conversation.Kind == "private" {
			pmMsg = m
		} else {
			groupMsg = m
		}
	}
	if pmMsg.Conversation.ID != owner.ID || !strings.Contains(pmMsg.Message.PlainText(), "新临时密码：") {
		t.Fatalf("expected temporary password sent via private message, got msg1=%+v msg2=%+v", msg1, msg2)
	}
	mu.Lock()
	if len(resetReqs) != 1 || resetReqs[0].Player.Name != "Alice" || !resetReqs[0].RequireForceChange {
		mu.Unlock()
		t.Fatalf("unexpected bridge reset requests: %+v", resetReqs)
	}
	tempPass := resetReqs[0].TemporaryPassword
	mu.Unlock()
	if strings.Contains(groupMsg.Message.PlainText(), tempPass) {
		t.Fatalf("group chat reply leaked plaintext temporary password: %q", groupMsg.Message.PlainText())
	}

	// 3. Group /changepassword is rejected to avoid password leakage; private chat succeeds.
	h.engine.handleBot(context.Background(), adapter.Event{
		ConnectionID: route.ConnectionID,
		ID:           "msg-chg-group",
		MessageID:    "m-cg1",
		Type:         "message",
		Conversation: route.Conversation,
		Sender:       adapter.Actor{Identity: owner, DisplayName: "AliceQQ"},
		Message:      adapter.Text("/changepassword NewSecret99"),
		OccurredAt:   time.Now().UTC(),
	})
	groupReject := bot.waitSent(t)
	if !strings.Contains(groupReject.Message.PlainText(), "私聊") {
		t.Fatalf("expected group changepassword warning, got %q", groupReject.Message.PlainText())
	}

	// 4. Group /resetpassword must NOT leak plaintext when configured delivery_mode is "reply".
	prReply := h.engine.CurrentConfig().PasswordReset
	prReply.DeliveryMode = "reply"
	nextCfg := h.engine.CurrentConfig()
	nextCfg.PasswordReset = prReply
	nextState := *h.engine.configCache.Load()
	nextState.cfg = nextCfg
	h.engine.configCache.Store(&nextState)
	if live, _, err := ResolvePasswordResetSettings(h.engine.Dir, prReply); err == nil {
		h.engine.PasswordReset.UpdateSettings(live)
	}
	h.engine.handleBot(context.Background(), adapter.Event{
		ConnectionID: route.ConnectionID,
		ID:           "msg-reset-group-reply",
		MessageID:    "m-rgr1",
		Type:         "message",
		Conversation: route.Conversation,
		Sender:       adapter.Actor{Identity: owner, DisplayName: "AliceQQ"},
		Message:      adapter.Text("/resetpassword"),
		OccurredAt:   time.Now().UTC(),
	})
	replyBlocked := bot.waitSent(t)
	if !strings.Contains(replyBlocked.Message.PlainText(), "私聊") {
		t.Fatalf("expected group /resetpassword with reply mode to be blocked, got %q", replyBlocked.Message.PlainText())
	}
}

func TestResolvePasswordResetNodeForPrefersSubserverAndExactCapability(t *testing.T) {
	proxyTok := strings.Repeat("p", 32)
	resetOnlyTok := strings.Repeat("r", 32)
	changeCapTok := strings.Repeat("c", 32)

	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		pRef := writeBootstrapSecret(t, dir, "a-proxy.token", proxyTok)
		rRef := writeBootstrapSecret(t, dir, "b-reset.token", resetOnlyTok)
		cRef := writeBootstrapSecret(t, dir, "c-change.token", changeCapTok)
		cfg.Nodes = []config.Node{
			{
				ID: "a-proxy", NetworkID: "main", ServerID: "proxy", Token: pRef,
				IdentityMode: "offline", SessionAuthority: true,
				Actions: []string{"password.reset", "password.change", "command.execute"},
			},
			{
				ID: "b-reset", NetworkID: "main", ServerID: "lobby", Token: rRef,
				IdentityMode: "offline", SessionAuthority: false,
				Actions: []string{"password.reset", "command.execute"},
			},
			{
				ID: "c-change", NetworkID: "main", ServerID: "survival", Token: cRef,
				IdentityMode: "offline", SessionAuthority: false,
				Actions: []string{"password.reset", "password.change", "command.execute"},
			},
		}
		cfg.PasswordReset = config.PasswordResetConfig{
			Enabled:       true,
			DeliveryMode:  "admin",
			ExecutionMode: "bridge",
		}
	})

	connectWithPlatform := func(node config.Node, token, platform string, caps []string) {
		t.Helper()
		evCh := subscribeBootstrapEvents(t, h.engine.Events)
		srv := httptest.NewServer(h.engine.Hub)
		t.Cleanup(srv.Close)
		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		hdr := http.Header{
			"X-SBU-Client":  {"sbu-test"},
			"X-SBU-Node-ID": {node.ID},
			"Authorization": {"Bearer " + token},
		}
		conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("dial %s: %v", node.ID, err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		helloPayload, _ := json.Marshal(bridge.Hello{
			ProtocolVersion:  bridge.Version,
			AdapterVersion:   "1.0.0",
			NodeID:           node.ID,
			NetworkID:        node.NetworkID,
			ServerID:         node.ServerID,
			Platform:         platform,
			MinecraftVersion: "1.21.4",
			BootID:           "boot-" + node.ID,
			Capabilities:     caps,
		})
		env, _ := json.Marshal(bridge.Envelope{
			ProtocolVersion: bridge.Version,
			SBU:             "sbu-bridge-v1",
			Kind:            "control",
			Type:            "hello",
			MessageID:       securefs.ID(),
			NodeID:          node.ID,
			BootID:          "boot-" + node.ID,
			Sequence:        0,
			OccurredAt:      time.Now().UTC(),
			Payload:         helloPayload,
		})
		if err := conn.Write(ctx, websocket.MessageText, env); err != nil {
			t.Fatal(err)
		}
		if _, _, err := conn.Read(ctx); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-evCh:
				if ev.Type == "node.connected" {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for node.connected for %s", node.ID)
			}
		}
	}

	nodes := h.engine.CurrentConfig().Nodes
	connectWithPlatform(nodes[0], proxyTok, "velocity", []string{"password.reset", "password.change", "command.execute"})
	connectWithPlatform(nodes[1], resetOnlyTok, "paper", []string{"password.reset", "command.execute"})
	connectWithPlatform(nodes[2], changeCapTok, "paper", []string{"password.reset", "password.change", "command.execute"})

	// Reset must skip velocity proxy "a-proxy" and prefer backend sub-server "b-reset".
	gotResetNode, supportsBridge, err := h.engine.resolvePasswordResetNodeFor(context.Background(), "main", "", "Nobody", false, true)
	if err != nil || !supportsBridge || gotResetNode != "b-reset" {
		t.Fatalf("reset resolved (%q, %v, %v), want (\"b-reset\", true, nil)", gotResetNode, supportsBridge, err)
	}

	// Change must skip both velocity proxy "a-proxy" and reset-only "b-reset", selecting "c-change".
	gotChangeNode, supportsBridge, err := h.engine.resolvePasswordResetNodeFor(context.Background(), "main", "", "Nobody", true, true)
	if err != nil || !supportsBridge || gotChangeNode != "c-change" {
		t.Fatalf("change resolved (%q, %v, %v), want (\"c-change\", true, nil)", gotChangeNode, supportsBridge, err)
	}
}
