package minecraft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/coder/websocket"
	"github.com/santhosh-tekuri/jsonschema/v5"
)

type stubHandler struct {
	mu           sync.Mutex
	handleFn     func(context.Context, config.Node, bridge.Envelope) (any, error)
	connected    chan string
	disconnected chan string
	heartbeats   chan string
	handled      []bridge.Envelope
}

func newStubHandler(fn func(context.Context, config.Node, bridge.Envelope) (any, error)) *stubHandler {
	return &stubHandler{
		handleFn:     fn,
		connected:    make(chan string, 16),
		disconnected: make(chan string, 16),
		heartbeats:   make(chan string, 16),
	}
}

func (h *stubHandler) HandleGame(ctx context.Context, node config.Node, env bridge.Envelope) (any, error) {
	h.mu.Lock()
	h.handled = append(h.handled, env)
	fn := h.handleFn
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, node, env)
	}
	return nil, nil
}

func (h *stubHandler) GameConnected(_ context.Context, node config.Node, bootID string) {
	h.connected <- node.ID + ":" + bootID
}

func (h *stubHandler) GameDisconnected(_ context.Context, node config.Node, bootID string) {
	h.disconnected <- node.ID + ":" + bootID
}

func (h *stubHandler) GameHeartbeat(_ context.Context, node config.Node, bootID string) {
	select {
	case h.heartbeats <- node.ID + ":" + bootID:
	default:
	}
}

func (h *stubHandler) handledCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.handled)
}

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func setupHub(t *testing.T, nodes []config.Node, tokens map[string]string, h Handler) (*Hub, *httptest.Server, *sqlite.Store) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "bridge.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	hub := New(ctx, store, nodes, tokens, h)
	srv := httptest.NewServer(hub)
	// Register cleanups after Open/New/NewServer so LIFO closes srv -> hub -> store before TempDir cleanup.
	t.Cleanup(func() { _ = store.Close() })
	t.Cleanup(hub.Close)
	t.Cleanup(srv.Close)
	return hub, srv, store
}

func testNode(id string, authority bool) config.Node {
	return config.Node{
		ID:               id,
		NetworkID:        "main-net",
		ServerID:         "srv-" + id,
		Token:            "file:" + id + ".token",
		IdentityMode:     "online",
		SessionAuthority: authority,
		LoginGate:        true,
		Actions:          []string{"chat.send", "player.kick", "command.execute"},
	}
}

func defaultHello(node config.Node, bootID string) bridge.Hello {
	return bridge.Hello{
		ProtocolVersion:  bridge.Version,
		AdapterVersion:   "1.0.0",
		NodeID:           node.ID,
		NetworkID:        node.NetworkID,
		ServerID:         node.ServerID,
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           bootID,
		Capabilities:     []string{"chat.send", "player.kick"},
	}
}

func makeHelloEnvelope(node config.Node, bootID string, hello bridge.Hello) bridge.Envelope {
	payload, _ := json.Marshal(hello)
	return bridge.Envelope{
		ProtocolVersion: bridge.Version,
		SBU:             "sbu-test",
		Kind:            "control",
		Type:            "hello",
		MessageID:       "hello-" + bootID,
		NodeID:          node.ID,
		BootID:          bootID,
		Sequence:        0,
		OccurredAt:      time.Now().UTC(),
		Payload:         payload,
	}
}

func waitNodeIdle(t *testing.T, hub *Hub, nodeID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hub.mu.RLock()
		busy := hub.connecting[nodeID] || hub.clients[nodeID] != nil
		hub.mu.RUnlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for node %s slot to clear", nodeID)
}

func dialNode(t *testing.T, srvURL, nodeID, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return websocket.Dial(ctx, wsURL(srvURL), &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-SBU-Client":  []string{"sbu-test"},
			"X-SBU-Node-ID": []string{nodeID},
			"Authorization": []string{"Bearer " + token},
		},
		CompressionMode: websocket.CompressionDisabled,
	})
}

func connectAndHandshake(t *testing.T, srvURL string, node config.Node, token, bootID string) (*websocket.Conn, bridge.Envelope, bridge.Welcome) {
	t.Helper()
	conn, resp, err := dialNode(t, srvURL, node.ID, token)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dialNode failed: %v", err)
	}
	writeEnv(t, conn, makeHelloEnvelope(node, bootID, defaultHello(node, bootID)))
	env := readEnv(t, conn)
	var welcome bridge.Welcome
	if err := json.Unmarshal(env.Payload, &welcome); err != nil {
		_ = conn.CloseNow()
		t.Fatalf("unmarshal welcome failed: %v", err)
	}
	return conn, env, welcome
}

func writeEnv(t *testing.T, conn *websocket.Conn, env bridge.Envelope) {
	t.Helper()
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("ws Write failed: %v", err)
	}
}

func readEnv(t *testing.T, conn *websocket.Conn) bridge.Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("ws Read failed: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("ws frame type = %v, want text", typ)
	}
	var env bridge.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("unmarshal envelope failed: %v (raw=%s)", err, data)
	}
	return env
}

func waitDisconnected(t *testing.T, h *stubHandler, want string) {
	t.Helper()
	select {
	case got := <-h.disconnected:
		if got != want {
			t.Fatalf("GameDisconnected = %q, want %q", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for GameDisconnected(%q)", want)
	}
}

func TestServeHTTPAuthOriginAndConflict(t *testing.T) {
	node := testNode("survival", true)
	h := newStubHandler(nil)
	hub, srv, _ := setupHub(t, []config.Node{node}, map[string]string{node.ID: "node-secret"}, h)

	// Non-GET rejected with 403.
	resp, err := http.Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST status = %d, want 403", resp.StatusCode)
	}

	// Non-empty Origin rejected with 403.
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("X-SBU-Client", "sbu-test")
	req.Header.Set("X-SBU-Node-ID", node.ID)
	req.Header.Set("Authorization", "Bearer node-secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin header status = %d, want 403", resp.StatusCode)
	}

	// Missing or invalid X-SBU-Client / sbu header rejected with 400 BEFORE node/token auth.
	for _, tc := range []struct {
		name   string
		header string
		value  string
	}{
		{name: "missing sbu", header: "", value: ""},
		{name: "invalid prefix", header: "X-SBU-Client", value: "mc-plugin"},
		{name: "underscore after sbu", header: "X-SBU-Client", value: "sbu_plugin"},
		{name: "trailing hyphen", header: "X-SBU-Client", value: "sbu-"},
		{name: "fallback invalid sbu", header: "sbu", value: "bad tag"},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		req.Header.Set("X-SBU-Node-ID", node.ID)
		req.Header.Set("Authorization", "Bearer node-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", tc.name, resp.StatusCode)
		}
	}

	// Unknown node, missing Bearer prefix, wrong token -> 401.
	for _, tc := range []struct {
		name   string
		nodeID string
		auth   string
	}{
		{name: "unknown node", nodeID: "unknown", auth: "Bearer node-secret"},
		{name: "missing bearer prefix", nodeID: node.ID, auth: "Basic node-secret"},
		{name: "wrong token", nodeID: node.ID, auth: "Bearer wrong"},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		req.Header.Set("X-SBU-Client", "sbu-test")
		req.Header.Set("X-SBU-Node-ID", tc.nodeID)
		req.Header.Set("Authorization", tc.auth)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", tc.name, resp.StatusCode)
		}
	}

	// Connect once, then duplicate connection gets 409 Conflict.
	conn, _, _ := connectAndHandshake(t, srv.URL, node, "node-secret", "boot-1")
	_, dupResp, dupErr := dialNode(t, srv.URL, node.ID, "node-secret")
	if dupResp != nil && dupResp.Body != nil {
		_ = dupResp.Body.Close()
	}
	if dupErr == nil || dupResp == nil || dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate dial = (resp=%v, err=%v), want 409 Conflict", dupResp, dupErr)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")
	waitDisconnected(t, h, "survival:boot-1")

	// After Hub.Close(), new upgrades are rejected with 409 Conflict.
	hub.Close()
	_, closedResp, closedErr := dialNode(t, srv.URL, node.ID, "node-secret")
	if closedResp != nil && closedResp.Body != nil {
		_ = closedResp.Body.Close()
	}
	if closedErr == nil || closedResp == nil || closedResp.StatusCode != http.StatusConflict {
		t.Fatalf("post-Close dial = (resp=%v, err=%v), want 409 Conflict", closedResp, closedErr)
	}
}

func TestHandshakeValidationAndStatus(t *testing.T) {
	nodeB := testNode("zeta", false)
	nodeA := testNode("alpha", true)
	h := newStubHandler(nil)
	hub, srv, _ := setupHub(t, []config.Node{nodeB, nodeA}, map[string]string{
		nodeA.ID: "tok-a",
		nodeB.ID: "tok-b",
	}, h)

	// Initial Status() is sorted lexicographically by ID and copies slices.
	statuses := hub.Status()
	if len(statuses) != 2 || statuses[0].ID != "alpha" || statuses[1].ID != "zeta" {
		t.Fatalf("initial Status() order unexpected: %+v", statuses)
	}
	if statuses[0].Connected || len(statuses[0].Capabilities) != 0 || statuses[0].Capabilities == nil {
		t.Fatalf("unexpected disconnected status[0]: %+v", statuses[0])
	}
	statuses[0].AllowedActions[0] = "tampered"
	if hub.Status()[0].AllowedActions[0] != "chat.send" {
		t.Fatal("Status().AllowedActions did not return a defensive copy")
	}

	// Invalid hello frames must close with PolicyViolation (1008).
	tooManyCaps := make([]string, 65)
	for i := range tooManyCaps {
		tooManyCaps[i] = fmt.Sprintf("cap.%d", i)
	}
	invalidHellos := []struct {
		name string
		raw  func() []byte
	}{
		{name: "bad json", raw: func() []byte { return []byte("{") }},
		{name: "missing sbu", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.SBU = ""
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "invalid sbu", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.SBU = "invalid_client"
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "wrong envelope version", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.ProtocolVersion = 2
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "wrong kind", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.Kind = "event"
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "mismatched network_id", raw: func() []byte {
			hl := defaultHello(nodeA, "b1")
			hl.NetworkID = "other-net"
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
		{name: "mismatched server_id", raw: func() []byte {
			hl := defaultHello(nodeA, "b1")
			hl.ServerID = "wrong-srv"
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
		{name: "mismatched boot_id", raw: func() []byte {
			hl := defaultHello(nodeA, "b2")
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
		{name: "non-zero sequence", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.Sequence = 1
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "zero occurred_at", raw: func() []byte {
			e := makeHelloEnvelope(nodeA, "b1", defaultHello(nodeA, "b1"))
			e.OccurredAt = time.Time{}
			b, _ := json.Marshal(e)
			return b
		}},
		{name: "invalid platform", raw: func() []byte {
			hl := defaultHello(nodeA, "b1")
			hl.Platform = " paper"
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
		{name: "over 64 capabilities", raw: func() []byte {
			hl := defaultHello(nodeA, "b1")
			hl.Capabilities = tooManyCaps
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
		{name: "invalid capability", raw: func() []byte {
			hl := defaultHello(nodeA, "b1")
			hl.Capabilities = []string{"chat.send", "bad\ncap"}
			b, _ := json.Marshal(makeHelloEnvelope(nodeA, "b1", hl))
			return b
		}},
	}
	for _, tc := range invalidHellos {
		t.Run(tc.name, func(t *testing.T) {
			conn, resp, err := dialNode(t, srv.URL, nodeA.ID, "tok-a")
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if err != nil {
				t.Fatalf("dialNode failed: %v", err)
			}
			defer conn.CloseNow()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := conn.Write(ctx, websocket.MessageText, tc.raw()); err != nil {
				t.Fatalf("Write hello failed: %v", err)
			}
			if tc.name == "wrong envelope version" {
				_, rejRaw, rejErr := conn.Read(ctx)
				if rejErr != nil {
					t.Fatalf("expected handshake.rejected before close, got %v", rejErr)
				}
				var rejEnv bridge.Envelope
				if err := json.Unmarshal(rejRaw, &rejEnv); err != nil || rejEnv.Kind != "control" || rejEnv.Type != "handshake.rejected" {
					t.Fatalf("unexpected rejection frame: err=%v raw=%s", err, rejRaw)
				}
			}
			_, _, readErr := conn.Read(ctx)
			if code := websocket.CloseStatus(readErr); code != websocket.StatusPolicyViolation {
				t.Fatalf("close status = %d (err=%v), want 1008 PolicyViolation", code, readErr)
			}
			_ = conn.CloseNow()
			waitNodeIdle(t, hub, nodeA.ID)
		})
	}
	waitNodeIdle(t, hub, nodeA.ID)

	// Valid handshake on alpha verifies welcome fields, GameConnected, and Status().
	conn, welcomeEnv, welcome := connectAndHandshake(t, srv.URL, nodeA, "tok-a", "boot-ok")
	if welcomeEnv.ProtocolVersion != bridge.Version || welcomeEnv.SBU != bridgeSBUClientTag || welcomeEnv.Kind != "control" || welcomeEnv.Type != "welcome" || welcomeEnv.Sequence != 1 || welcomeEnv.NodeID != nodeA.ID || welcomeEnv.BootID != "boot-ok" {
		t.Fatalf("unexpected welcome envelope: %+v", welcomeEnv)
	}
	if welcome.ProtocolVersion != bridge.Version || welcome.SessionID == "" || welcome.ServerTime.IsZero() || welcome.HeartbeatSeconds != 20 || welcome.MaxMessageBytes != maxMessage || welcome.ResumeSequence != 0 || !welcome.SnapshotRequired {
		t.Fatalf("unexpected welcome payload: %+v", welcome)
	}
	select {
	case got := <-h.connected:
		if got != "alpha:boot-ok" {
			t.Fatalf("GameConnected = %q, want alpha:boot-ok", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for GameConnected")
	}
	st := hub.Status()
	if !st[0].Connected || st[0].BootID != "boot-ok" || st[0].Platform != "paper" || !slices.Equal(st[0].Capabilities, []string{"chat.send", "player.kick"}) || st[0].Since.IsZero() {
		t.Fatalf("connected Status()[0] unexpected: %+v", st[0])
	}
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	waitDisconnected(t, h, "alpha:boot-ok")

	// Fallback `sbu` header on upgrade also succeeds when X-SBU-Client is omitted.
	dialCtx, dialCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer dialCancel()
	connFallback, respFallback, err := websocket.Dial(dialCtx, wsURL(srv.URL), &websocket.DialOptions{
		HTTPHeader: http.Header{
			"sbu":           []string{"sbu-paper-1.21"},
			"X-SBU-Node-ID": []string{nodeB.ID},
			"Authorization": []string{"Bearer tok-b"},
		},
		CompressionMode: websocket.CompressionDisabled,
	})
	if respFallback != nil && respFallback.Body != nil {
		_ = respFallback.Body.Close()
	}
	if err != nil {
		t.Fatalf("fallback sbu header dial failed: %v", err)
	}
	writeEnv(t, connFallback, makeHelloEnvelope(nodeB, "boot-fb", defaultHello(nodeB, "boot-fb")))
	fbWelcome := readEnv(t, connFallback)
	if fbWelcome.SBU != bridgeSBUClientTag || fbWelcome.Type != "welcome" {
		t.Fatalf("unexpected fallback welcome: %+v", fbWelcome)
	}
	_ = connFallback.Close(websocket.StatusNormalClosure, "bye")
	waitDisconnected(t, h, "zeta:boot-fb")
}

func TestCursorPersistenceAuthoritySnapshotAndRejection(t *testing.T) {
	authNode := testNode("auth", true)
	leafNode := testNode("leaf", false)
	rejectNext := false
	var mu sync.Mutex

	h := newStubHandler(func(_ context.Context, _ config.Node, env bridge.Envelope) (any, error) {
		mu.Lock()
		shouldReject := rejectNext
		mu.Unlock()
		if shouldReject {
			return nil, fault.New("INVALID_PLAYER", "bad player")
		}
		return nil, nil
	})
	_, srv, store := setupHub(t, []config.Node{authNode, leafNode}, map[string]string{
		authNode.ID: "tok-auth",
		leafNode.ID: "tok-leaf",
	}, h)

	// 1. Authority node sending player.joined before players.snapshot -> snapshot.required and disconnect.
	conn1, _, w1 := connectAndHandshake(t, srv.URL, authNode, "tok-auth", "boot-1")
	if !w1.SnapshotRequired || w1.ResumeSequence != 0 {
		t.Fatalf("w1 = %+v, want SnapshotRequired=true ResumeSequence=0", w1)
	}
	joinedPayload, _ := json.Marshal(bridge.PlayerEvent{Player: bridge.Player{Name: "Steve", IdentityMode: "online"}})
	writeEnv(t, conn1, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "player.joined",
		MessageID: "ev-1", NodeID: authNode.ID, BootID: "boot-1", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: joinedPayload,
	})
	resp1 := readEnv(t, conn1)
	if resp1.Kind != "control" || resp1.Type != "snapshot.required" {
		t.Fatalf("expected snapshot.required, got %+v", resp1)
	}
	_ = conn1.CloseNow()
	waitDisconnected(t, h, "auth:boot-1")
	if h.handledCount() != 0 {
		t.Fatalf("HandleGame should not run when snapshot.required triggered, got %d", h.handledCount())
	}

	// 2. Authority node sends players.snapshot (seq=1) -> ack(1), chat.message (seq=2) -> ack(2),
	//    then rejected event (seq=3) -> event.rejected(message_id, INVALID_PLAYER) & disconnect without advancing cursor.
	conn2, _, _ := connectAndHandshake(t, srv.URL, authNode, "tok-auth", "boot-1")
	snapPayload, _ := json.Marshal(bridge.OnlineSnapshot{Players: []bridge.Player{{Name: "Steve", IdentityMode: "online"}}})
	writeEnv(t, conn2, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "players.snapshot",
		MessageID: "ev-snap-1", NodeID: authNode.ID, BootID: "boot-1", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: snapPayload,
	})
	ack1 := readEnv(t, conn2)
	if ack1.SBU != bridgeSBUClientTag || ack1.Kind != "control" || ack1.Type != "ack" || !strings.Contains(string(ack1.Payload), `"sequence":1`) {
		t.Fatalf("expected ack sequence 1, got %+v", ack1)
	}

	chatPayload, _ := json.Marshal(bridge.Chat{Player: bridge.Player{Name: "Steve", IdentityMode: "online"}, Text: "hi"})
	writeEnv(t, conn2, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message",
		MessageID: "ev-chat-2", NodeID: authNode.ID, BootID: "boot-1", Sequence: 2, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	})
	ack2 := readEnv(t, conn2)
	if ack2.Kind != "control" || ack2.Type != "ack" || !strings.Contains(string(ack2.Payload), `"sequence":2`) {
		t.Fatalf("expected ack sequence 2, got %+v", ack2)
	}

	mu.Lock()
	rejectNext = true
	mu.Unlock()
	writeEnv(t, conn2, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "player.left",
		MessageID: "ev-bad-3", NodeID: authNode.ID, BootID: "boot-1", Sequence: 3, OccurredAt: time.Now().UTC(), Payload: joinedPayload,
	})
	rej := readEnv(t, conn2)
	if rej.Kind != "control" || rej.Type != "event.rejected" || !strings.Contains(string(rej.Payload), `"message_id":"ev-bad-3"`) || !strings.Contains(string(rej.Payload), `"code":"INVALID_PLAYER"`) {
		t.Fatalf("expected event.rejected for ev-bad-3, got %+v", rej)
	}
	_ = conn2.CloseNow()
	waitDisconnected(t, h, "auth:boot-1")

	var persisted uint64
	if err := store.QueryRowContext(context.Background(), "SELECT sequence FROM bridge_cursors WHERE node_id=? AND boot_id=?", authNode.ID, "boot-1").Scan(&persisted); err != nil {
		t.Fatalf("query bridge_cursors failed: %v", err)
	}
	if persisted != 2 {
		t.Fatalf("persisted cursor = %d, want 2", persisted)
	}

	// 3. Reconnect with same boot_id: ResumeSequence == 2; stale events <= 2 acked without HandleGame or snapshot.required!
	mu.Lock()
	rejectNext = false
	beforeHandled := len(h.handled)
	mu.Unlock()
	conn3, _, w3 := connectAndHandshake(t, srv.URL, authNode, "tok-auth", "boot-1")
	if w3.ResumeSequence != 2 || !w3.SnapshotRequired {
		t.Fatalf("reconnect welcome = %+v, want ResumeSequence=2 SnapshotRequired=true", w3)
	}
	writeEnv(t, conn3, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message",
		MessageID: "ev-stale-1", NodeID: authNode.ID, BootID: "boot-1", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	})
	staleAck := readEnv(t, conn3)
	if staleAck.Kind != "control" || staleAck.Type != "ack" || !strings.Contains(string(staleAck.Payload), `"sequence":2`) {
		t.Fatalf("expected stale ack sequence 2, got %+v", staleAck)
	}
	if h.handledCount() != beforeHandled {
		t.Fatal("HandleGame must not be called for already-acked sequence <= cursor")
	}
	// Fresh players.snapshot at seq=3 advances cursor to 3.
	writeEnv(t, conn3, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "players.snapshot",
		MessageID: "ev-snap-3", NodeID: authNode.ID, BootID: "boot-1", Sequence: 3, OccurredAt: time.Now().UTC(), Payload: snapPayload,
	})
	ack3 := readEnv(t, conn3)
	if ack3.Kind != "control" || ack3.Type != "ack" || !strings.Contains(string(ack3.Payload), `"sequence":3`) {
		t.Fatalf("expected ack sequence 3, got %+v", ack3)
	}
	_ = conn3.Close(websocket.StatusNormalClosure, "done")
	waitDisconnected(t, h, "auth:boot-1")

	// 4. New boot_id starts cursor at 0.
	conn4, _, w4 := connectAndHandshake(t, srv.URL, authNode, "tok-auth", "boot-2")
	if w4.ResumeSequence != 0 {
		t.Fatalf("new boot_id ResumeSequence = %d, want 0", w4.ResumeSequence)
	}
	_ = conn4.Close(websocket.StatusNormalClosure, "done")
	waitDisconnected(t, h, "auth:boot-2")

	// 5. Non-authority node has SnapshotRequired=false and accepts chat.message immediately.
	connLeaf, _, wLeaf := connectAndHandshake(t, srv.URL, leafNode, "tok-leaf", "boot-leaf")
	if wLeaf.SnapshotRequired {
		t.Fatal("non-authority node should have SnapshotRequired=false")
	}
	writeEnv(t, connLeaf, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message",
		MessageID: "leaf-1", NodeID: leafNode.ID, BootID: "boot-leaf", Sequence: 1, OccurredAt: time.Now().UTC(), Payload: chatPayload,
	})
	leafAck := readEnv(t, connLeaf)
	if leafAck.Type != "ack" || !strings.Contains(string(leafAck.Payload), `"sequence":1`) {
		t.Fatalf("leaf ack unexpected: %+v", leafAck)
	}
	_ = connLeaf.Close(websocket.StatusNormalClosure, "done")
	waitDisconnected(t, h, "leaf:boot-leaf")
}

func TestInboundRequestsQueueAndFrameValidation(t *testing.T) {
	node := testNode("lobby", false)
	var (
		mu             sync.Mutex
		handlerStarted = make(chan struct{}, 4)
		releaseHandler chan struct{}
	)
	h := newStubHandler(func(ctx context.Context, _ config.Node, env bridge.Envelope) (any, error) {
		mu.Lock()
		rel := releaseHandler
		mu.Unlock()
		if rel != nil {
			select {
			case handlerStarted <- struct{}{}:
			default:
			}
			select {
			case <-rel:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		switch env.RequestID {
		case "req-ok", "req-skew":
			return bridge.LoginDecision{Allowed: true}, nil
		case "req-fault":
			return nil, fault.New("BIND_DENIED", "not bound")
		case "req-internal":
			return nil, errors.New("sqlite file /var/lib/sbu/secret.db locked")
		case "req-timeout":
			<-ctx.Done()
			return nil, ctx.Err()
		default:
			return map[string]any{"ok": true}, nil
		}
	})
	hub, srv, _ := setupHub(t, []config.Node{node}, map[string]string{node.ID: "tok-lobby"}, h)

	conn, _, _ := connectAndHandshake(t, srv.URL, node, "tok-lobby", "boot-req")

	// 1. Invalid request metadata (missing request_id / deadline / timeout_ms out of range) -> INVALID_INPUT without calling HandleGame.
	badDeadline := time.Now().Add(5 * time.Second)
	for i, badReq := range []bridge.Envelope{
		{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize", MessageID: "m1", RequestID: "", NodeID: node.ID, BootID: "boot-req", Sequence: 1, OccurredAt: time.Now().UTC(), Deadline: &badDeadline, TimeoutMS: 1000},
		{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize", MessageID: "m2", RequestID: "r2", NodeID: node.ID, BootID: "boot-req", Sequence: 2, OccurredAt: time.Now().UTC(), Deadline: nil, TimeoutMS: 1000},
		{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize", MessageID: "m3", RequestID: "r3", NodeID: node.ID, BootID: "boot-req", Sequence: 3, OccurredAt: time.Now().UTC(), Deadline: &badDeadline, TimeoutMS: 0},
		{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize", MessageID: "m4", RequestID: "r4", NodeID: node.ID, BootID: "boot-req", Sequence: 4, OccurredAt: time.Now().UTC(), Deadline: &badDeadline, TimeoutMS: 30001},
	} {
		writeEnv(t, conn, badReq)
		resp := readEnv(t, conn)
		if resp.Kind != "response" || resp.Error == nil || resp.Error.Code != "INVALID_INPUT" {
			t.Fatalf("bad request %d response = %+v, want INVALID_INPUT", i, resp)
		}
	}

	// 2. Expired deadline (>30s in past) -> DEADLINE_EXCEEDED without calling HandleGame.
	seq := uint64(5)
	expiredDeadline := time.Now().Add(-35 * time.Second)
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-exp", RequestID: "req-exp", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &expiredDeadline, TimeoutMS: 5000,
	})
	expResp := readEnv(t, conn)
	if expResp.Error == nil || expResp.Error.Code != "DEADLINE_EXCEEDED" || expResp.RequestID != "req-exp" {
		t.Fatalf("expired request resp = %+v, want DEADLINE_EXCEEDED", expResp)
	}
	if h.handledCount() != 0 {
		t.Fatalf("HandleGame called %d times for invalid/expired requests, want 0", h.handledCount())
	}

	// 3. Skewed deadline (10s in past, within 30s clock skew allowance) -> allowed to run.
	seq++
	skewDeadline := time.Now().Add(-10 * time.Second)
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-skew", RequestID: "req-skew", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &skewDeadline, TimeoutMS: 5000,
	})
	skewResp := readEnv(t, conn)
	if skewResp.Error != nil || !strings.Contains(string(skewResp.Payload), `"allowed":true`) {
		t.Fatalf("skewed request resp = %+v, want allowed=true", skewResp)
	}

	// 4. Fault, internal error sanitization, and handler deadline exceeded.
	future := time.Now().Add(5 * time.Second)
	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-fault", RequestID: "req-fault", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 5000,
	})
	faultResp := readEnv(t, conn)
	if faultResp.Error == nil || faultResp.Error.Code != "BIND_DENIED" || faultResp.Error.Message != "not bound" {
		t.Fatalf("fault resp = %+v, want BIND_DENIED", faultResp)
	}

	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-int", RequestID: "req-internal", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 5000,
	})
	intResp := readEnv(t, conn)
	if intResp.Error == nil || intResp.Error.Code != "INTERNAL" || strings.Contains(intResp.Error.Message, "secret.db") {
		t.Fatalf("internal error resp = %+v, want sanitized INTERNAL", intResp)
	}

	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-to", RequestID: "req-timeout", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 40,
	})
	toResp := readEnv(t, conn)
	if toResp.Error == nil || toResp.Error.Code != "DEADLINE_EXCEEDED" {
		t.Fatalf("timeout resp = %+v, want DEADLINE_EXCEEDED", toResp)
	}

	// 5. Queue overflow (64 queued items while handler is blocked):
	//    overflow request -> BUSY (stays connected); overflow event -> disconnects.
	rel := make(chan struct{})
	mu.Lock()
	releaseHandler = rel
	mu.Unlock()

	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-block", RequestID: "req-block", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 5000,
	})
	<-handlerStarted

	for i := range 64 {
		seq++
		writeEnv(t, conn, bridge.Envelope{
			ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
			MessageID: fmt.Sprintf("m-q-%d", i), RequestID: fmt.Sprintf("r-q-%d", i), NodeID: node.ID, BootID: "boot-req",
			Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 5000,
		})
	}
	// Wait deterministically for read() to fill all 64 slots in session.queue.
	hub.mu.RLock()
	sess := hub.clients[node.ID]
	hub.mu.RUnlock()
	deadlineWait := time.Now().Add(3 * time.Second)
	for len(sess.queue) < 64 && time.Now().Before(deadlineWait) {
		time.Sleep(2 * time.Millisecond)
	}
	if len(sess.queue) != 64 {
		t.Fatalf("session.queue len = %d, want 64", len(sess.queue))
	}

	// 66th message is a request -> must return BUSY without dropping the connection.
	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "request", Type: "login.authorize",
		MessageID: "m-busy", RequestID: "req-busy", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Deadline: &future, TimeoutMS: 5000,
	})
	busyResp := readEnv(t, conn)
	if busyResp.Error == nil || busyResp.Error.Code != "BUSY" || busyResp.RequestID != "req-busy" {
		t.Fatalf("queue overflow request resp = %+v, want BUSY", busyResp)
	}

	// 67th message is an event while queue is still full -> read() closes session!
	seq++
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message",
		MessageID: "m-ev-drop", NodeID: node.ID, BootID: "boot-req",
		Sequence: seq, OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{}`),
	})
	waitDisconnected(t, h, "lobby:boot-req")
	close(rel)
	_ = conn.CloseNow()
	waitNodeIdle(t, hub, node.ID)

	// 6. Invalid inbound frames (non-monotonic sequence, wrong node_id, binary frame, post-hello control) disconnect cleanly.
	invalidFrames := []struct {
		name string
		send func(*websocket.Conn)
	}{
		{
			name: "non-monotonic sequence",
			send: func(c *websocket.Conn) {
				writeEnv(t, c, bridge.Envelope{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message", MessageID: "e1", NodeID: node.ID, BootID: "boot-bad", Sequence: 2, OccurredAt: time.Now().UTC()})
				_ = readEnv(t, c) // ack(2)
				writeEnv(t, c, bridge.Envelope{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message", MessageID: "e2", NodeID: node.ID, BootID: "boot-bad", Sequence: 2, OccurredAt: time.Now().UTC()})
			},
		},
		{
			name: "mismatched node_id",
			send: func(c *websocket.Conn) {
				writeEnv(t, c, bridge.Envelope{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "event", Type: "chat.message", MessageID: "e1", NodeID: "other", BootID: "boot-bad", Sequence: 1, OccurredAt: time.Now().UTC()})
			},
		},
		{
			name: "control kind after hello",
			send: func(c *websocket.Conn) {
				writeEnv(t, c, bridge.Envelope{ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "control", Type: "hello", MessageID: "e1", NodeID: node.ID, BootID: "boot-bad", Sequence: 1, OccurredAt: time.Now().UTC()})
			},
		},
		{
			name: "binary frame",
			send: func(c *websocket.Conn) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = c.Write(ctx, websocket.MessageBinary, []byte{0xde, 0xad})
			},
		},
	}
	mu.Lock()
	releaseHandler = nil
	mu.Unlock()
	for _, tc := range invalidFrames {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := connectAndHandshake(t, srv.URL, node, "tok-lobby", "boot-bad")
			tc.send(c)
			waitDisconnected(t, h, "lobby:boot-bad")
			_ = c.CloseNow()
			waitNodeIdle(t, hub, node.ID)
		})
	}

	// 7. Invalid or missing SBU in read() loop closes with StatusPolicyViolation (1008).
	for _, tc := range []struct {
		name string
		sbu  string
	}{
		{name: "missing sbu in read loop", sbu: ""},
		{name: "invalid sbu in read loop", sbu: "invalid_tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := connectAndHandshake(t, srv.URL, node, "tok-lobby", "boot-bad-sbu")
			writeEnv(t, c, bridge.Envelope{
				ProtocolVersion: bridge.Version, SBU: tc.sbu, Kind: "event", Type: "chat.message",
				MessageID: "e-bad-sbu", NodeID: node.ID, BootID: "boot-bad-sbu", Sequence: 1, OccurredAt: time.Now().UTC(),
			})
			readCtx, readCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer readCancel()
			_, _, readErr := c.Read(readCtx)
			if code := websocket.CloseStatus(readErr); code != websocket.StatusPolicyViolation {
				t.Fatalf("close status = %d (err=%v), want 1008 PolicyViolation", code, readErr)
			}
			_ = c.CloseNow()
			waitDisconnected(t, h, "lobby:boot-bad-sbu")
			waitNodeIdle(t, hub, node.ID)
		})
	}
}

func TestHubRequestOutboundActionsAndOutcomes(t *testing.T) {
	node := testNode("survival", false)
	// Node allows chat.send, player.kick, command.execute; client only advertises chat.send, player.kick.
	h := newStubHandler(nil)
	hub, srv, _ := setupHub(t, []config.Node{node}, map[string]string{node.ID: "tok-surv"}, h)

	// Offline node -> NODE_OFFLINE.
	if _, err := hub.Request(context.Background(), node.ID, "chat.send", bridge.Broadcast{Text: "hi", OriginID: "o1"}); !fault.Is(err, "NODE_OFFLINE") {
		t.Fatalf("offline Request = %v, want NODE_OFFLINE", err)
	}

	conn, _, _ := connectAndHandshake(t, srv.URL, node, "tok-surv", "boot-out")
	defer conn.CloseNow()

	// Not in node.Actions -> FORBIDDEN.
	if _, err := hub.Request(context.Background(), node.ID, "tps.read", map[string]any{}); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("forbidden action Request = %v, want FORBIDDEN", err)
	}
	// In node.Actions, missing from hello.Capabilities -> UNSUPPORTED_CAPABILITY.
	if _, err := hub.Request(context.Background(), node.ID, "command.execute", bridge.Command{Command: "say hi", ActorID: "u1"}); !fault.Is(err, "UNSUPPORTED_CAPABILITY") {
		t.Fatalf("unsupported capability Request = %v, want UNSUPPORTED_CAPABILITY", err)
	}

	// Success, remote fault error, and mismatched response type.
	clientSeq := uint64(0)
	nextMsg := func() string {
		clientSeq++
		return fmt.Sprintf("cli-resp-%d", clientSeq)
	}

	// 1. Success response.
	errCh := make(chan error, 1)
	resCh := make(chan json.RawMessage, 1)
	go func() {
		raw, err := hub.Request(context.Background(), node.ID, "chat.send", bridge.Broadcast{Text: "hello mc", OriginID: "qq:1"})
		resCh <- raw
		errCh <- err
	}()
	reqEnv := readEnv(t, conn)
	if reqEnv.Kind != "request" || reqEnv.SBU != bridgeSBUClientTag || reqEnv.Type != "chat.send" || reqEnv.Sequence != 2 || reqEnv.IdempotencyKey == "" || reqEnv.IdempotencyKey != reqEnv.RequestID || reqEnv.Deadline == nil || reqEnv.TimeoutMS < 1 || reqEnv.TimeoutMS > 15000 {
		t.Fatalf("unexpected outbound request envelope: %+v", reqEnv)
	}
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "response", Type: "chat.send",
		MessageID: nextMsg(), RequestID: reqEnv.RequestID, NodeID: node.ID, BootID: "boot-out",
		Sequence: clientSeq, OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{"delivered":true}`),
	})
	if err := <-errCh; err != nil {
		t.Fatalf("Request success failed: %v", err)
	}
	if got := string(<-resCh); got != `{"delivered":true}` {
		t.Fatalf("Request payload = %s, want {\"delivered\":true}", got)
	}

	// 2. Remote error response preserves fault Code & Message.
	go func() {
		raw, err := hub.Request(context.Background(), node.ID, "player.kick", bridge.Kick{Player: bridge.Player{Name: "Steve", IdentityMode: "online"}, Reason: "bye"})
		resCh <- raw
		errCh <- err
	}()
	reqKick := readEnv(t, conn)
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "response", Type: "player.kick",
		MessageID: nextMsg(), RequestID: reqKick.RequestID, NodeID: node.ID, BootID: "boot-out",
		Sequence: clientSeq, OccurredAt: time.Now().UTC(), Error: &bridge.Error{Code: "NOT_ONLINE", Message: "player offline"},
	})
	<-resCh
	if err := <-errCh; !fault.Is(err, "NOT_ONLINE") {
		t.Fatalf("remote error Request = %v, want NOT_ONLINE", err)
	}

	// 3. Mismatched response Type -> RESULT_UNKNOWN.
	go func() {
		raw, err := hub.Request(context.Background(), node.ID, "chat.send", bridge.Broadcast{Text: "mismatch", OriginID: "o"})
		resCh <- raw
		errCh <- err
	}()
	reqMis := readEnv(t, conn)
	writeEnv(t, conn, bridge.Envelope{
		ProtocolVersion: bridge.Version, SBU: "sbu-test", Kind: "response", Type: "player.kick",
		MessageID: nextMsg(), RequestID: reqMis.RequestID, NodeID: node.ID, BootID: "boot-out",
		Sequence: clientSeq, OccurredAt: time.Now().UTC(), Payload: json.RawMessage(`{}`),
	})
	<-resCh
	if err := <-errCh; !fault.Is(err, "RESULT_UNKNOWN") {
		t.Fatalf("mismatched response type = %v, want RESULT_UNKNOWN", err)
	}

	// 4. Caller timeout -> RESULT_UNKNOWN (never auto-retried).
	toCtx, toCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer toCancel()
	if _, err := hub.Request(toCtx, node.ID, "chat.send", bridge.Broadcast{Text: "timeout", OriginID: "o"}); !fault.Is(err, "RESULT_UNKNOWN") {
		t.Fatalf("timed-out Request = %v, want RESULT_UNKNOWN", err)
	}
	_ = readEnv(t, conn) // drain the single sent request envelope

	// 5. Oversized payload (> maxMessage) -> RESULT_UNKNOWN from Hub.Request, and direct writeEnvelope boundary checks.
	huge := bridge.Broadcast{Text: strings.Repeat("x", maxMessage), OriginID: "o"}
	if _, err := hub.Request(context.Background(), node.ID, "chat.send", huge); !fault.Is(err, "RESULT_UNKNOWN") {
		t.Fatalf("oversized Request = %v, want RESULT_UNKNOWN", err)
	}
	hub.mu.RLock()
	sess := hub.clients[node.ID]
	hub.mu.RUnlock()
	if err := sess.write(context.Background(), "request", "chat.send", "id-huge", huge, nil); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("direct write >3MiB = %v, want INVALID_INPUT", err)
	}
	savedSeq := sess.sequence.Load()
	sess.sequence.Store(bridge.MaxSequence)
	if err := sess.writeEnvelope(context.Background(), bridge.Envelope{}); !fault.Is(err, "SESSION_EXPIRED") {
		t.Fatalf("writeEnvelope at MaxSequence = %v, want SESSION_EXPIRED", err)
	}
	sess.sequence.Store(savedSeq)

	// 6. Pending request limit (64) -> 65th returns BUSY.
	pendCtx, pendCancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(64)
	for range 64 {
		go func() {
			defer wg.Done()
			_, _ = hub.Request(pendCtx, node.ID, "chat.send", bridge.Broadcast{Text: "hold", OriginID: "o"})
		}()
	}
	for range 64 {
		_ = readEnv(t, conn)
	}
	// Ensure all 64 pending slots are occupied before firing the 65th.
	waitBusy := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitBusy) {
		sess.mu.Lock()
		n := len(sess.pending)
		sess.mu.Unlock()
		if n == 64 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := hub.Request(context.Background(), node.ID, "chat.send", bridge.Broadcast{Text: "65th", OriginID: "o"}); !fault.Is(err, "BUSY") {
		t.Fatalf("65th pending Request = %v, want BUSY", err)
	}
	pendCancel()
	wg.Wait()

	// 7. Disconnect while request is pending -> RESULT_UNKNOWN.
	discErr := make(chan error, 1)
	go func() {
		_, err := hub.Request(context.Background(), node.ID, "chat.send", bridge.Broadcast{Text: "inflight", OriginID: "o"})
		discErr <- err
	}()
	_ = readEnv(t, conn)
	_ = conn.Close(websocket.StatusNormalClosure, "drop")
	waitDisconnected(t, h, "survival:boot-out")
	if err := <-discErr; !fault.Is(err, "RESULT_UNKNOWN") {
		t.Fatalf("disconnected in-flight Request = %v, want RESULT_UNKNOWN", err)
	}
}

func TestBridgeEnvelopeSchemaIncludesSBUAndNewPayloads(t *testing.T) {
	rawSchema, err := os.ReadFile(filepath.Join("..", "..", "..", "api", "bridge", "v1", "envelope.schema.json"))
	if err != nil {
		t.Fatalf("read envelope.schema.json: %v", err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("envelope.schema.json", strings.NewReader(string(rawSchema))); err != nil {
		t.Fatalf("add schema resource: %v", err)
	}
	schema, err := compiler.Compile("envelope.schema.json")
	if err != nil {
		t.Fatalf("compile envelope.schema.json: %v", err)
	}

	deadline := time.Now().UTC().Add(5 * time.Second)
	mustRaw := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	validate := func(v any) error {
		b := mustRaw(v)
		var decoded any
		if err := json.Unmarshal(b, &decoded); err != nil {
			return err
		}
		return schema.Validate(decoded)
	}

	player := bridge.Player{Name: "Steve", IdentityMode: "offline"}
	validEnvelopes := []bridge.Envelope{
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "request", Type: "password.reset",
			MessageID: "m1", RequestID: "r1", NodeID: "n1", BootID: "b1", Sequence: 1,
			OccurredAt: time.Now().UTC(), Deadline: &deadline, TimeoutMS: 5000,
			Payload: mustRaw(bridge.PasswordResetRequest{Player: player, TemporaryPassword: "temp1234", RequireForceChange: true, Reason: "forgot", ActorID: "qq:1"}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-paper", Kind: "response", Type: "password.reset",
			MessageID: "m2", RequestID: "r1", NodeID: "n1", BootID: "b1", Sequence: 2,
			OccurredAt: time.Now().UTC(),
			Payload:    mustRaw(bridge.PasswordOperationResult{Player: player, Accepted: true, Plugin: "AuthMe", ForceChangeApplied: true}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "request", Type: "password.change",
			MessageID: "m3", RequestID: "r2", NodeID: "n1", BootID: "b1", Sequence: 3,
			OccurredAt: time.Now().UTC(), Deadline: &deadline, TimeoutMS: 5000,
			Payload: mustRaw(bridge.PasswordChangeRequest{Player: player, NewPassword: "newpass123", ActorID: "qq:1"}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "request", Type: "permission.check",
			MessageID: "m4", RequestID: "r3", NodeID: "n1", BootID: "b1", Sequence: 4,
			OccurredAt: time.Now().UTC(), Deadline: &deadline, TimeoutMS: 5000,
			Payload: mustRaw(bridge.PermissionCheckRequest{Player: player, Permission: "sbu.admin"}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-paper", Kind: "response", Type: "permission.check",
			MessageID: "m5", RequestID: "r3", NodeID: "n1", BootID: "b1", Sequence: 5,
			OccurredAt: time.Now().UTC(),
			Payload:    mustRaw(bridge.PermissionCheckResult{Player: player, Permission: "sbu.admin", Allowed: true, Source: "LuckPerms"}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "request", Type: "placeholder.resolve",
			MessageID: "m6", RequestID: "r4", NodeID: "n1", BootID: "b1", Sequence: 6,
			OccurredAt: time.Now().UTC(), Deadline: &deadline, TimeoutMS: 5000,
			Payload: mustRaw(bridge.PlaceholderResolveRequest{Player: player, Text: "%player_name%"}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-paper", Kind: "response", Type: "placeholder.resolve",
			MessageID: "m7", RequestID: "r4", NodeID: "n1", BootID: "b1", Sequence: 7,
			OccurredAt: time.Now().UTC(),
			Payload:    mustRaw(bridge.PlaceholderResolveResult{Player: player, Text: "%player_name%", Result: "Steve"}),
		},
	}
	for i, env := range validEnvelopes {
		if err := validate(env); err != nil {
			t.Fatalf("valid envelope %d (%s/%s) failed schema: %v", i, env.Kind, env.Type, err)
		}
	}

	// Missing or invalid sbu must fail schema validation.
	for _, badSBU := range []string{"", "bad", "sbu_", "sbu-"} {
		bad := validEnvelopes[0]
		bad.SBU = badSBU
		if err := validate(bad); err == nil {
			t.Fatalf("expected schema validation failure for sbu=%q", badSBU)
		}
	}

	// Validate updated hello, welcome, handshake.rejected, and compat.status envelopes.
	compat := bridge.EvaluateCompatibility(bridge.Hello{
		ProtocolVersion:  bridge.Version,
		MCAPIVersion:     "0.2.0",
		AdapterVersion:   "1.0.0",
		NodeID:           "n1",
		NetworkID:        "main",
		ServerID:         "srv",
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           "b1",
	}, "1.0.0")
	compatEnvelopes := []bridge.Envelope{
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-mc-api", Kind: "control", Type: "hello",
			MessageID: "hc1", NodeID: "n1", BootID: "b1", Sequence: 0, OccurredAt: time.Now().UTC(),
			Payload: mustRaw(bridge.Hello{
				ProtocolVersion: bridge.Version, MinProtocolVersion: 1, MaxProtocolVersion: 1,
				ProtocolVersions: []int{1}, MCAPIVersion: "0.2.0", AdapterVersion: "1.0.0",
				NodeID: "n1", NetworkID: "main", ServerID: "srv", Platform: "paper",
				MinecraftVersion: "1.21.4", BootID: "b1", Capabilities: []string{"chat.send"},
				Features: bridge.KnownFeatures,
			}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "control", Type: "welcome",
			MessageID: "wc1", NodeID: "n1", BootID: "b1", Sequence: 1, OccurredAt: time.Now().UTC(),
			Payload: mustRaw(bridge.Welcome{
				ProtocolVersion: bridge.Version, CoreVersion: "1.0.0",
				MinProtocolVersion: 1, MaxProtocolVersion: 1,
				SessionID: "sess-1", ServerTime: time.Now().UTC(),
				HeartbeatSeconds: 30, MaxMessageBytes: 1 << 20, ResumeSequence: 0, SnapshotRequired: false,
				Features: bridge.KnownFeatures, Compatibility: &compat,
			}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "control", Type: "handshake.rejected",
			MessageID: "hr1", NodeID: "n1", BootID: "b1", Sequence: 1, OccurredAt: time.Now().UTC(),
			Payload: mustRaw(bridge.HandshakeRejected{
				Code: "INCOMPATIBLE_VERSION", Message: "update required",
				ClientProtocolVersion: 0, CoreProtocolVersion: 1, MinProtocolVersion: 1, MaxProtocolVersion: 1,
				Compatibility: compat,
			}),
		},
		{
			ProtocolVersion: bridge.Version, SBU: "sbu-bridge-v1", Kind: "control", Type: "compat.status",
			MessageID: "cs1", NodeID: "n1", BootID: "b1", Sequence: 2, OccurredAt: time.Now().UTC(),
			Payload: mustRaw(bridge.CompatStatusNotice{Compatibility: compat}),
		},
	}
	for i, env := range compatEnvelopes {
		if err := validate(env); err != nil {
			t.Fatalf("compat envelope %d (%s/%s) failed schema: %v", i, env.Kind, env.Type, err)
		}
	}
}

func TestVersionCompatibilityHandshakeAndRejection(t *testing.T) {
	node := testNode("survival", false)
	h := newStubHandler(nil)
	hub, srv, _ := setupHub(t, []config.Node{node}, map[string]string{node.ID: "tok-ver"}, h)
	hub.SetCoreVersion("2.0.0")

	var mu sync.Mutex
	var compatEvents []CompatEvent
	hub.SetCompatNotifier(func(ev CompatEvent) {
		mu.Lock()
		compatEvents = append(compatEvents, ev)
		mu.Unlock()
	})

	// 1. Incompatible MC-API (< MinCompatibleMCAPIVersion) -> handshake.rejected + 1008 + recorded in Status() + rate-limited event.
	for range 2 {
		c, resp, err := dialNode(t, srv.URL, node.ID, "tok-ver")
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			t.Fatalf("dialNode failed: %v", err)
		}
		hl := defaultHello(node, "boot-old")
		hl.MCAPIVersion = "0.1.0"
		writeEnv(t, c, makeHelloEnvelope(node, "boot-old", hl))
		rejEnv := readEnv(t, c)
		if rejEnv.Kind != "control" || rejEnv.Type != "handshake.rejected" || rejEnv.Error == nil || rejEnv.Error.Code != "INCOMPATIBLE_VERSION" {
			_ = c.CloseNow()
			t.Fatalf("unexpected rejection envelope: %+v", rejEnv)
		}
		var rej bridge.HandshakeRejected
		if err := json.Unmarshal(rejEnv.Payload, &rej); err != nil || !rej.Compatibility.UpdateRequired || rej.Compatibility.Status != bridge.CompatIncompatible {
			_ = c.CloseNow()
			t.Fatalf("unexpected HandshakeRejected payload: err=%v rej=%+v", err, rej)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _, closeErr := c.Read(ctx)
		cancel()
		if websocket.CloseStatus(closeErr) != websocket.StatusPolicyViolation {
			_ = c.CloseNow()
			t.Fatalf("expected 1008 close after handshake.rejected, got %v", closeErr)
		}
		_ = c.CloseNow()
		waitNodeIdle(t, hub, node.ID)
	}

	st := hub.Status()[0]
	if st.Connected || st.MCAPIVersion != "0.1.0" || st.LastErrorCode != "INCOMPATIBLE_VERSION" || st.Compatibility == nil || st.Compatibility.Status != bridge.CompatIncompatible {
		t.Fatalf("expected rejected version metadata in Status(), got %+v", st)
	}
	mu.Lock()
	eventCount := len(compatEvents)
	mu.Unlock()
	if eventCount != 1 {
		t.Fatalf("expected rate-limited single node.incompatible event, got %d", eventCount)
	}

	// 2. Compatible latest MC-API clears lastRejected and returns full metadata in welcome & Status().
	cOk, respOk, err := dialNode(t, srv.URL, node.ID, "tok-ver")
	if respOk != nil && respOk.Body != nil {
		_ = respOk.Body.Close()
	}
	if err != nil {
		t.Fatalf("dialNode ok failed: %v", err)
	}
	hlOk := defaultHello(node, "boot-ok-ver")
	hlOk.MCAPIVersion = bridge.LatestMCAPIVersion + "-SNAPSHOT"
	hlOk.AdapterVersion = "1.2.0"
	hlOk.MinecraftVersion = "1.21.4"
	hlOk.Features = []string{"compat.v1", "telemetry.push"}
	writeEnv(t, cOk, makeHelloEnvelope(node, "boot-ok-ver", hlOk))
	wEnv := readEnv(t, cOk)
	var welcome bridge.Welcome
	if err := json.Unmarshal(wEnv.Payload, &welcome); err != nil {
		_ = cOk.CloseNow()
		t.Fatalf("unmarshal welcome failed: %v", err)
	}
	if welcome.CoreVersion != "2.0.0" || welcome.Compatibility == nil || welcome.Compatibility.Status != bridge.CompatLatest || len(welcome.Features) == 0 {
		_ = cOk.CloseNow()
		t.Fatalf("unexpected welcome version metadata: %+v", welcome)
	}
	stOk := hub.Status()[0]
	if !stOk.Connected || stOk.ProtocolVersion != bridge.Version || stOk.MCAPIVersion != hlOk.MCAPIVersion || stOk.AdapterVersion != "1.2.0" || stOk.MinecraftVersion != "1.21.4" || stOk.LastErrorCode != "" || stOk.Compatibility == nil || stOk.Compatibility.Status != bridge.CompatLatest {
		_ = cOk.CloseNow()
		t.Fatalf("unexpected connected version metadata in Status(): %+v", stOk)
	}
	_ = cOk.Close(websocket.StatusNormalClosure, "done")
	waitDisconnected(t, h, "survival:boot-ok-ver")

	// 3. Reconcile removing node clears rejected state cleanly.
	cRej, _, _ := dialNode(t, srv.URL, node.ID, "tok-ver")
	hlRej := defaultHello(node, "boot-rej-2")
	hlRej.MCAPIVersion = "0.0.1"
	writeEnv(t, cRej, makeHelloEnvelope(node, "boot-rej-2", hlRej))
	_ = readEnv(t, cRej)
	_ = cRej.CloseNow()
	waitNodeIdle(t, hub, node.ID)
	hub.Reconcile(nil, nil)
	if len(hub.lastRejected) != 0 {
		t.Fatalf("expected Reconcile to prune lastRejected, got %+v", hub.lastRejected)
	}
}
