package minecraft

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"github.com/coder/websocket"
)

const (
	maxMessage         = 3 << 20
	bridgeSBUClientTag = "sbu-bridge-v1"
)

type Handler interface {
	HandleGame(context.Context, config.Node, bridge.Envelope) (any, error)
	GameConnected(context.Context, config.Node, string)
	GameDisconnected(context.Context, config.Node, string)
	GameHeartbeat(context.Context, config.Node, string)
}

type NodeStatus struct {
	ID               string                    `json:"id"`
	NetworkID        string                    `json:"network_id"`
	ServerID         string                    `json:"server_id"`
	Connected        bool                      `json:"connected"`
	BootID           string                    `json:"boot_id,omitempty"`
	Platform         string                    `json:"platform,omitempty"`
	ProtocolVersion  int                       `json:"protocol_version,omitempty"`
	MCAPIVersion     string                    `json:"mc_api_version,omitempty"`
	AdapterVersion   string                    `json:"adapter_version,omitempty"`
	MinecraftVersion string                    `json:"minecraft_version,omitempty"`
	Features         []string                  `json:"features,omitempty"`
	Compatibility    *bridge.Compatibility     `json:"compatibility,omitempty"`
	LastErrorCode    string                    `json:"last_error_code,omitempty"`
	LastErrorMessage string                    `json:"last_error_message,omitempty"`
	LastAttemptAt    time.Time                 `json:"last_attempt_at,omitempty"`
	Capabilities     []string                  `json:"capabilities"`
	AllowedActions   []string                  `json:"allowed_actions"`
	Since            time.Time                 `json:"since,omitempty"`
	Telemetry        *bridge.ServerPerformance `json:"telemetry,omitempty"`
}

type Hub struct {
	ctx              context.Context
	db               storage.Database
	nodes            map[string]config.Node
	tokens           map[string]string
	handler          Handler
	coreVersion      string
	compatNotifier   func(CompatEvent)
	mu               sync.RWMutex
	clients          map[string]*session
	connecting       map[string]bool
	lastRejected     map[string]rejectedNodeSnapshot
	compatNotifiedAt map[string]time.Time
	closed           bool
	wg               sync.WaitGroup
}

type session struct {
	hub              *Hub
	node             atomic.Pointer[config.Node]
	proto            protocolAdapter
	protocolVersion  int
	hello            bridge.Hello
	compat           bridge.Compatibility
	conn             *websocket.Conn
	ctx              context.Context
	cancel           context.CancelFunc
	since            time.Time
	sequence         atomic.Uint64
	writeMu          sync.Mutex
	mu               sync.Mutex
	pending          map[string]chan bridge.Envelope
	queue            chan bridge.Envelope
	cursor           uint64
	snapshotRequired bool
	telemetry        *bridge.ServerPerformance
	telemetryAt      time.Time
}

func (s *session) currentNode() config.Node {
	if p := s.node.Load(); p != nil {
		return *p
	}
	return config.Node{}
}

func (s *session) setNode(n config.Node) {
	cp := n
	cp.Actions = append([]string{}, n.Actions...)
	s.node.Store(&cp)
}

func cloneNode(n config.Node) config.Node {
	cp := n
	cp.Actions = append([]string{}, n.Actions...)
	return cp
}

func New(ctx context.Context, db storage.Database, nodes []config.Node, tokens map[string]string, handler Handler) *Hub {
	copiedTokens := make(map[string]string, len(tokens))
	for k, v := range tokens {
		copiedTokens[k] = v
	}
	h := &Hub{
		ctx:              ctx,
		db:               db,
		nodes:            map[string]config.Node{},
		tokens:           copiedTokens,
		handler:          handler,
		clients:          map[string]*session{},
		connecting:       map[string]bool{},
		lastRejected:     map[string]rejectedNodeSnapshot{},
		compatNotifiedAt: map[string]time.Time{},
	}
	for _, n := range nodes {
		h.nodes[n.ID] = cloneNode(n)
	}
	return h
}

// SetCoreVersion sets the running Core version reported during Bridge handshakes.
func (h *Hub) SetCoreVersion(version string) {
	h.mu.Lock()
	h.coreVersion = strings.TrimSpace(version)
	h.mu.Unlock()
}

// SetCompatNotifier registers an optional callback invoked (rate-limited) when an
// authenticated node connects with an outdated version or is rejected as incompatible.
func (h *Hub) SetCompatNotifier(fn func(CompatEvent)) {
	h.mu.Lock()
	h.compatNotifier = fn
	h.mu.Unlock()
}

func (h *Hub) notifyCompat(event CompatEvent) {
	now := time.Now()
	key := compatNoticeKey(event.NodeID, event.Compatibility)
	h.mu.Lock()
	fn := h.compatNotifier
	if fn == nil {
		h.mu.Unlock()
		return
	}
	if last, ok := h.compatNotifiedAt[key]; ok && now.Sub(last) < time.Minute {
		h.mu.Unlock()
		return
	}
	// Bound rate-limit map size across long-lived processes.
	if len(h.compatNotifiedAt) > 512 {
		for k, ts := range h.compatNotifiedAt {
			if now.Sub(ts) >= time.Minute {
				delete(h.compatNotifiedAt, k)
			}
		}
		if len(h.compatNotifiedAt) > 512 {
			clear(h.compatNotifiedAt)
		}
	}
	h.compatNotifiedAt[key] = now
	h.mu.Unlock()
	fn(event)
}

// Reconcile atomically updates registered nodes and tokens. Live sessions whose
// credentials or structural metadata changed (or were removed) are disconnected;
// sessions with only Actions or LoginGate changes are updated in place.
func (h *Hub) Reconcile(nodes []config.Node, tokens map[string]string) bool {
	nextNodes := make(map[string]config.Node, len(nodes))
	for _, n := range nodes {
		nextNodes[n.ID] = cloneNode(n)
	}
	nextTokens := make(map[string]string, len(tokens))
	for k, v := range tokens {
		nextTokens[k] = v
	}

	h.mu.Lock()
	changed := len(nextNodes) != len(h.nodes) || len(nextTokens) != len(h.tokens)
	if !changed {
		for id, next := range nextNodes {
			old, ok := h.nodes[id]
			if !ok ||
				old.NetworkID != next.NetworkID ||
				old.ServerID != next.ServerID ||
				old.Token != next.Token ||
				old.IdentityMode != next.IdentityMode ||
				old.SessionAuthority != next.SessionAuthority ||
				old.LoginGate != next.LoginGate ||
				!slices.Equal(old.Actions, next.Actions) ||
				h.tokens[id] != nextTokens[id] {
				changed = true
				break
			}
		}
	}
	oldNodes := h.nodes
	oldTokens := h.tokens
	h.nodes = nextNodes
	h.tokens = nextTokens
	for id := range h.lastRejected {
		if _, exists := nextNodes[id]; !exists {
			delete(h.lastRejected, id)
		}
	}
	var toCancel []*session
	for id, sess := range h.clients {
		next, exists := nextNodes[id]
		old := oldNodes[id]
		if !exists ||
			nextTokens[id] != oldTokens[id] ||
			next.NetworkID != old.NetworkID ||
			next.ServerID != old.ServerID ||
			next.IdentityMode != old.IdentityMode ||
			next.SessionAuthority != old.SessionAuthority {
			toCancel = append(toCancel, sess)
			continue
		}
		sess.setNode(next)
	}
	h.mu.Unlock()
	for _, sess := range toCancel {
		sess.cancel()
	}
	return changed
}

func extractHubSBUClient(r *http.Request) string {
	if vals := r.Header.Values("X-SBU-Client"); len(vals) > 0 {
		if len(vals) != 1 {
			return ""
		}
		return vals[0]
	}
	if vals := r.Header.Values("sbu"); len(vals) > 0 {
		if len(vals) != 1 {
			return ""
		}
		return vals[0]
	}
	return ""
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.Header.Get("Origin") != "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !config.ValidSBUClient(extractHubSBUClient(r)) {
		http.Error(w, "invalid or missing sbu client header", http.StatusBadRequest)
		return
	}
	nodeID := r.Header.Get("X-SBU-Node-ID")
	authHeader := r.Header.Get("Authorization")
	token := strings.TrimPrefix(authHeader, "Bearer ")
	h.mu.RLock()
	node, ok := h.nodes[nodeID]
	expectedToken := h.tokens[node.ID]
	h.mu.RUnlock()
	if !ok || !strings.HasPrefix(authHeader, "Bearer ") || subtle.ConstantTimeCompare([]byte(token), []byte(expectedToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h.mu.Lock()
	curNode, curOK := h.nodes[nodeID]
	curToken := h.tokens[nodeID]
	if !curOK || subtle.ConstantTimeCompare([]byte(token), []byte(curToken)) != 1 {
		h.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	node = curNode
	if h.closed || h.clients[node.ID] != nil || h.connecting[node.ID] {
		h.mu.Unlock()
		http.Error(w, "node already connected or shutting down", http.StatusConflict)
		return
	}
	h.connecting[node.ID] = true
	h.wg.Add(1)
	h.mu.Unlock()
	defer h.wg.Done()
	defer func() { h.mu.Lock(); delete(h.connecting, node.ID); h.mu.Unlock() }()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessage)
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.CloseNow() })
	defer stop()
	handshakeCtx, handshakeCancel := context.WithTimeout(ctx, 10*time.Second)
	_, data, err := conn.Read(handshakeCtx)
	handshakeCancel()
	if err != nil {
		return
	}
	var first bridge.Envelope
	if json.Unmarshal(data, &first) != nil || !config.ValidSBUClient(first.SBU) || first.Kind != "control" || first.Type != "hello" || first.NodeID != node.ID || !adapter.ValidID(first.MessageID) || first.Sequence != 0 || first.OccurredAt.IsZero() {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
		return
	}
	h.mu.RLock()
	coreVersion := h.coreVersion
	h.mu.RUnlock()
	protoAdapter, protoOK := selectProtocolAdapter(first.ProtocolVersion)
	var hello bridge.Hello
	if protoOK {
		var decodeErr error
		hello, decodeErr = protoAdapter.decodeHello(first)
		if decodeErr != nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
			return
		}
	} else {
		// Decode best-effort metadata so Core can display the attempted version and tell the user to update.
		_ = json.Unmarshal(first.Payload, &hello)
		if hello.ProtocolVersion == 0 {
			hello.ProtocolVersion = first.ProtocolVersion
		}
		if hello.BootID != "" && hello.BootID != first.BootID {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
			return
		}
		if hello.NodeID != "" && hello.NodeID != node.ID {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
			return
		}
		if hello.NetworkID != "" && hello.NetworkID != node.NetworkID {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
			return
		}
		if hello.ServerID != "" && hello.ServerID != node.ServerID {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
			return
		}
		h.rejectIncompatible(ctx, conn, node, first.BootID, hello, bridge.EvaluateCompatibility(hello, coreVersion))
		return
	}
	if first.BootID != hello.BootID || hello.ProtocolVersion != first.ProtocolVersion || hello.NodeID != node.ID || hello.NetworkID != node.NetworkID || hello.ServerID != node.ServerID || !adapter.ValidID(hello.BootID) || len(hello.Capabilities) > 64 {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid handshake")
		return
	}
	if !adapter.ValidID(hello.Platform) || !adapter.ValidID(hello.AdapterVersion) || !adapter.ValidID(hello.MinecraftVersion) || validateOptionalHelloMetadata(hello) != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid node metadata")
		return
	}
	for _, capability := range hello.Capabilities {
		if !adapter.ValidID(capability) {
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid capability")
			return
		}
	}
	compat := bridge.EvaluateCompatibility(hello, coreVersion)
	if compat.Status == bridge.CompatIncompatible {
		h.rejectIncompatible(ctx, conn, node, hello.BootID, hello, compat)
		return
	}
	s := &session{
		hub:              h,
		proto:            protoAdapter,
		protocolVersion:  protoAdapter.version(),
		hello:            hello,
		compat:           compat,
		conn:             conn,
		ctx:              ctx,
		cancel:           cancel,
		since:            time.Now().UTC(),
		pending:          map[string]chan bridge.Envelope{},
		queue:            make(chan bridge.Envelope, 64),
		snapshotRequired: node.SessionAuthority,
	}
	s.setNode(node)
	err = h.db.QueryRowContext(ctx, "SELECT sequence FROM bridge_cursors WHERE node_id=? AND boot_id=?", node.ID, hello.BootID).Scan(&s.cursor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return
	}
	welcome := protoAdapter.buildWelcome(bridge.Welcome{
		ProtocolVersion:    protoAdapter.version(),
		CoreVersion:        coreVersion,
		MinProtocolVersion: bridge.MinProtocolVersion,
		MaxProtocolVersion: bridge.MaxProtocolVersion,
		SessionID:          securefs.ID(),
		ServerTime:         time.Now().UTC(),
		HeartbeatSeconds:   20,
		MaxMessageBytes:    maxMessage,
		ResumeSequence:     s.cursor,
		SnapshotRequired:   s.snapshotRequired,
		Features:           slices.Clone(bridge.KnownFeatures),
		Compatibility:      cloneCompatibility(&compat),
	})
	h.mu.Lock()
	curNode, curOK = h.nodes[node.ID]
	curToken = h.tokens[node.ID]
	if h.closed || !curOK || subtle.ConstantTimeCompare([]byte(token), []byte(curToken)) != 1 || curNode.NetworkID != node.NetworkID || curNode.ServerID != node.ServerID || curNode.IdentityMode != node.IdentityMode || curNode.SessionAuthority != node.SessionAuthority {
		h.mu.Unlock()
		return
	}
	s.setNode(curNode)
	node = curNode
	h.clients[node.ID] = s
	delete(h.lastRejected, node.ID)
	h.mu.Unlock()
	connected := false
	defer func() {
		cancel()
		_ = conn.CloseNow()
		h.mu.Lock()
		if h.clients[node.ID] == s {
			delete(h.clients, node.ID)
		}
		h.mu.Unlock()
		if connected {
			cleanupCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			h.handler.GameDisconnected(cleanupCtx, s.currentNode(), hello.BootID)
		}
	}()
	if err := s.write(ctx, "control", "welcome", "", welcome, nil); err != nil {
		return
	}
	connected = true
	h.handler.GameConnected(ctx, s.currentNode(), hello.BootID)
	if compat.Status == bridge.CompatOutdated {
		h.notifyCompat(CompatEvent{
			NodeID:           node.ID,
			NetworkID:        node.NetworkID,
			ServerID:         node.ServerID,
			ProtocolVersion:  hello.ProtocolVersion,
			MCAPIVersion:     hello.MCAPIVersion,
			AdapterVersion:   hello.AdapterVersion,
			MinecraftVersion: hello.MinecraftVersion,
			Compatibility:    compat,
		})
	}
	var workers sync.WaitGroup
	workers.Add(3)
	go func() { defer workers.Done(); s.process() }()
	go func() { defer workers.Done(); s.heartbeat() }()
	go func() { defer workers.Done(); s.telemetryLoop() }()
	s.read()
	cancel()
	_ = conn.CloseNow()
	workers.Wait()
}

func (h *Hub) rejectIncompatible(ctx context.Context, conn *websocket.Conn, node config.Node, bootID string, hello bridge.Hello, compat bridge.Compatibility) {
	safeStr := func(v string) string {
		if len(v) > 64 || !adapter.ValidID(v) {
			return ""
		}
		return v
	}
	mcAPIVer := safeStr(hello.MCAPIVersion)
	adapterVer := safeStr(hello.AdapterVersion)
	mcVer := safeStr(hello.MinecraftVersion)
	platform := safeStr(hello.Platform)
	safeBoot := safeStr(bootID)
	if safeBoot == "" {
		safeBoot = "unknown"
	}
	compat.ClientMCAPIVersion = mcAPIVer
	compat.ClientAdapterVersion = adapterVer
	now := time.Now().UTC()
	h.mu.Lock()
	if _, exists := h.nodes[node.ID]; exists {
		h.lastRejected[node.ID] = rejectedNodeSnapshot{
			ProtocolVersion:  hello.ProtocolVersion,
			MCAPIVersion:     mcAPIVer,
			AdapterVersion:   adapterVer,
			MinecraftVersion: mcVer,
			Platform:         platform,
			Compatibility:    *cloneCompatibility(&compat),
			ErrorCode:        "INCOMPATIBLE_VERSION",
			ErrorMessage:     compat.Message,
			AttemptedAt:      now,
		}
	}
	h.mu.Unlock()
	h.notifyCompat(CompatEvent{
		NodeID:           node.ID,
		NetworkID:        node.NetworkID,
		ServerID:         node.ServerID,
		ProtocolVersion:  hello.ProtocolVersion,
		MCAPIVersion:     mcAPIVer,
		AdapterVersion:   adapterVer,
		MinecraftVersion: mcVer,
		Compatibility:    compat,
	})
	payload, err := json.Marshal(bridge.HandshakeRejected{
		Code:                  "INCOMPATIBLE_VERSION",
		Message:               compat.Message,
		ClientProtocolVersion: hello.ProtocolVersion,
		CoreProtocolVersion:   bridge.Version,
		MinProtocolVersion:    bridge.MinProtocolVersion,
		MaxProtocolVersion:    bridge.MaxProtocolVersion,
		Compatibility:         compat,
	})
	if err == nil {
		env := bridge.Envelope{
			ProtocolVersion: bridge.Version,
			SBU:             bridgeSBUClientTag,
			Kind:            "control",
			Type:            "handshake.rejected",
			MessageID:       securefs.ID(),
			NodeID:          node.ID,
			BootID:          safeBoot,
			Sequence:        1,
			OccurredAt:      now,
			Payload:         payload,
			Error:           &bridge.Error{Code: "INCOMPATIBLE_VERSION", Message: compat.Message},
		}
		if data, marshalErr := json.Marshal(env); marshalErr == nil && len(data) <= maxMessage {
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.Write(writeCtx, websocket.MessageText, data)
			cancel()
		}
	}
	_ = conn.Close(websocket.StatusPolicyViolation, "incompatible version")
}

func (s *session) write(ctx context.Context, kind, typ, requestID string, payload any, remoteErr *bridge.Error) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	e := bridge.Envelope{ProtocolVersion: s.protocolVersion, SBU: bridgeSBUClientTag, Kind: kind, Type: typ, MessageID: securefs.ID(), RequestID: requestID, NodeID: s.currentNode().ID, BootID: s.hello.BootID, OccurredAt: time.Now().UTC(), Payload: data, Error: remoteErr}
	return s.writeEnvelope(ctx, e)
}

func (s *session) writeEnvelope(ctx context.Context, e bridge.Envelope) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if e.SBU == "" {
		e.SBU = bridgeSBUClientTag
	}
	e.Sequence = s.sequence.Add(1)
	if e.Sequence > bridge.MaxSequence {
		return fault.New("SESSION_EXPIRED", "连接序号已耗尽")
	}
	data, err := s.proto.encodeEnvelope(e)
	if err != nil {
		return err
	}
	if len(data) > maxMessage {
		return fault.New("INVALID_INPUT", "Bridge 消息过大")
	}
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.conn.Write(writeCtx, websocket.MessageText, data)
}

func (s *session) read() {
	var last uint64
	for {
		kind, data, err := s.conn.Read(s.ctx)
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			return
		}
		e, err := s.proto.decodeEnvelope(data)
		if err != nil {
			return
		}
		if !config.ValidSBUClient(e.SBU) {
			_ = s.conn.Close(websocket.StatusPolicyViolation, "invalid sbu")
			return
		}
		if e.ProtocolVersion != s.protocolVersion || e.NodeID != s.currentNode().ID || e.BootID != s.hello.BootID || !adapter.ValidID(e.MessageID) || !adapter.ValidID(e.Type) || len(e.Type) > 128 || e.OccurredAt.IsZero() || e.Sequence == 0 || e.Sequence > bridge.MaxSequence || e.Sequence <= last {
			return
		}
		last = e.Sequence
		if e.Kind == "response" {
			s.mu.Lock()
			ch := s.pending[e.RequestID]
			s.mu.Unlock()
			if ch != nil {
				select {
				case ch <- e:
				default:
				}
			}
			continue
		}
		if e.Kind != "event" && e.Kind != "request" {
			return
		}
		if e.Kind == "request" && (!adapter.ValidID(e.RequestID) || e.Deadline == nil || e.TimeoutMS < 1 || e.TimeoutMS > 30000) {
			s.respondError(e, fault.New("INVALID_INPUT", "请求缺少有效期限"))
			continue
		}
		select {
		case s.queue <- e:
		case <-s.ctx.Done():
			return
		default:
			if e.Kind == "request" {
				s.respondError(e, fault.New("BUSY", "节点请求队列已满"))
			} else {
				return
			}
		}
	}
}

func (s *session) respondError(e bridge.Envelope, err error) {
	public := fault.Public(err)
	_ = s.write(s.ctx, "response", e.Type, e.RequestID, nil, &bridge.Error{Code: public.Code, Message: public.Message})
}

func (s *session) process() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case e := <-s.queue:
			if e.Kind == "event" && e.Sequence <= s.cursor {
				_ = s.write(s.ctx, "control", "ack", "", map[string]uint64{"sequence": s.cursor}, nil)
				continue
			}
			if e.Kind == "event" && s.snapshotRequired && e.Type != "players.snapshot" {
				_ = s.write(s.ctx, "control", "snapshot.required", "", nil, nil)
				s.cancel()
				return
			}
			timeout := 15 * time.Second
			if e.Kind == "request" {
				// A bounded skew allowance is additional to, not a replacement for,
				// the receiver's monotonic timeout budget.
				remaining := time.Until(*e.Deadline) + 30*time.Second
				if remaining <= 0 {
					s.respondError(e, fault.New("DEADLINE_EXCEEDED", "请求已过期"))
					continue
				}
				timeout = min(time.Duration(e.TimeoutMS)*time.Millisecond, remaining)
			}
			curNode := s.currentNode()
			ctx, cancel := context.WithTimeout(s.ctx, timeout)
			value, err := s.hub.handler.HandleGame(ctx, curNode, e)
			cancel()
			if e.Kind == "request" {
				if err != nil {
					s.respondError(e, err)
				} else {
					_ = s.write(s.ctx, "response", e.Type, e.RequestID, value, nil)
				}
				continue
			}
			if err != nil {
				_ = s.write(s.ctx, "control", "event.rejected", "", map[string]string{"message_id": e.MessageID, "code": fault.Public(err).Code}, nil)
				s.cancel()
				return
			}
			cursorUpsert := `INSERT INTO bridge_cursors(node_id,boot_id,sequence,updated_at) VALUES(?,?,?,?) ON CONFLICT(node_id,boot_id) DO UPDATE SET sequence=MAX(bridge_cursors.sequence,excluded.sequence),updated_at=excluded.updated_at`
			switch s.hub.db.Dialect() {
			case storage.DialectPostgres:
				cursorUpsert = `INSERT INTO bridge_cursors(node_id,boot_id,sequence,updated_at) VALUES(?,?,?,?) ON CONFLICT(node_id,boot_id) DO UPDATE SET sequence=GREATEST(bridge_cursors.sequence,excluded.sequence),updated_at=excluded.updated_at`
			case storage.DialectMySQL:
				cursorUpsert = `INSERT INTO bridge_cursors(node_id,boot_id,sequence,updated_at) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE sequence=GREATEST(sequence,VALUES(sequence)),updated_at=VALUES(updated_at)`
			}
			_, err = s.hub.db.ExecContext(s.ctx, cursorUpsert, curNode.ID, s.hello.BootID, e.Sequence, time.Now().UnixMilli())
			if err != nil {
				s.cancel()
				return
			}
			s.cursor = e.Sequence
			if e.Type == "players.snapshot" {
				s.snapshotRequired = false
			}
			if err := s.write(s.ctx, "control", "ack", "", map[string]uint64{"sequence": s.cursor}, nil); err != nil {
				s.cancel()
				return
			}
		}
	}
}

func (s *session) heartbeat() {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			err := s.conn.Ping(ctx)
			if err == nil {
				s.hub.handler.GameHeartbeat(ctx, s.currentNode(), s.hello.BootID)
			}
			cancel()
			if err != nil {
				s.cancel()
				return
			}
		}
	}
}

func (s *session) telemetryLoop() {
	if !slices.Contains(s.hello.Capabilities, "tps.read") {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			curNode := s.currentNode()
			if !slices.Contains(curNode.Actions, "tps.read") {
				continue
			}
			s.mu.Lock()
			recent := time.Since(s.telemetryAt) < 10*time.Second
			s.mu.Unlock()
			if recent {
				continue
			}
			ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
			_, _ = s.hub.Request(ctx, curNode.ID, "tps.read", struct{}{})
			cancel()
		}
	}
}

func (s *session) setTelemetry(perf bridge.ServerPerformance) {
	if perf.MeasuredAt.IsZero() {
		perf.MeasuredAt = time.Now().UTC()
	}
	copyPerf := perf
	s.mu.Lock()
	s.telemetry = &copyPerf
	s.telemetryAt = time.Now()
	s.mu.Unlock()
}

func (h *Hub) UpdateTelemetry(nodeID string, perf bridge.ServerPerformance) bool {
	h.mu.RLock()
	s := h.clients[nodeID]
	h.mu.RUnlock()
	if s == nil {
		return false
	}
	s.setTelemetry(perf)
	return true
}

// Request never retries side effects after write, timeout or disconnect. A lost
// response has an unknown outcome and must not be presented as a safe retry.
func (h *Hub) Request(ctx context.Context, nodeID, capability string, payload any) (json.RawMessage, error) {
	h.mu.RLock()
	s := h.clients[nodeID]
	h.mu.RUnlock()
	if s == nil {
		return nil, fault.New("NODE_OFFLINE", "游戏节点离线")
	}
	if !slices.Contains(s.currentNode().Actions, capability) {
		return nil, fault.New("FORBIDDEN", "节点配置未允许该动作")
	}
	if !slices.Contains(s.hello.Capabilities, capability) {
		return nil, fault.New("UNSUPPORTED_CAPABILITY", "游戏节点不支持该动作")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	id := securefs.ID()
	ch := make(chan bridge.Envelope, 1)
	s.mu.Lock()
	if len(s.pending) >= 64 {
		s.mu.Unlock()
		return nil, fault.New("BUSY", "游戏动作队列已满")
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	deadline, _ := ctx.Deadline()
	e := bridge.Envelope{ProtocolVersion: s.protocolVersion, SBU: bridgeSBUClientTag, Kind: "request", Type: capability, MessageID: securefs.ID(), RequestID: id, NodeID: nodeID, BootID: s.hello.BootID, OccurredAt: time.Now().UTC(), Deadline: &deadline, TimeoutMS: max(1, time.Until(deadline).Milliseconds()), IdempotencyKey: id, Payload: data}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := s.writeEnvelope(ctx, e); err != nil {
		return nil, fault.New("RESULT_UNKNOWN", "游戏动作可能已执行，未自动重试")
	}
	select {
	case response := <-ch:
		if response.Type != capability {
			return nil, fault.New("RESULT_UNKNOWN", "游戏动作响应类型不匹配")
		}
		if response.Error != nil {
			return nil, fault.New(response.Error.Code, response.Error.Message)
		}
		if capability == "tps.read" {
			var perf bridge.ServerPerformance
			if json.Unmarshal(response.Payload, &perf) == nil {
				s.setTelemetry(perf)
			}
		}
		return response.Payload, nil
	case <-ctx.Done():
		return nil, fault.New("RESULT_UNKNOWN", "游戏动作超时，执行结果未知")
	case <-s.ctx.Done():
		return nil, fault.New("RESULT_UNKNOWN", "游戏节点断开，执行结果未知")
	}
}

func (h *Hub) Status() []NodeStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	result := make([]NodeStatus, 0, len(h.nodes))
	for _, n := range h.nodes {
		status := NodeStatus{ID: n.ID, NetworkID: n.NetworkID, ServerID: n.ServerID, Capabilities: []string{}, AllowedActions: append([]string{}, n.Actions...)}
		if s := h.clients[n.ID]; s != nil {
			status.Connected = true
			status.BootID = s.hello.BootID
			status.Platform = s.hello.Platform
			status.ProtocolVersion = s.protocolVersion
			status.MCAPIVersion = s.hello.MCAPIVersion
			status.AdapterVersion = s.hello.AdapterVersion
			status.MinecraftVersion = s.hello.MinecraftVersion
			if len(s.hello.Features) > 0 {
				status.Features = slices.Clone(s.hello.Features)
			}
			status.Compatibility = cloneCompatibility(&s.compat)
			status.Capabilities = append([]string{}, s.hello.Capabilities...)
			status.Since = s.since
			s.mu.Lock()
			if s.telemetry != nil {
				copied := *s.telemetry
				status.Telemetry = &copied
			}
			s.mu.Unlock()
		} else if rej, ok := h.lastRejected[n.ID]; ok {
			status.Platform = rej.Platform
			status.ProtocolVersion = rej.ProtocolVersion
			status.MCAPIVersion = rej.MCAPIVersion
			status.AdapterVersion = rej.AdapterVersion
			status.MinecraftVersion = rej.MinecraftVersion
			status.Compatibility = cloneCompatibility(&rej.Compatibility)
			status.LastErrorCode = rej.ErrorCode
			status.LastErrorMessage = rej.ErrorMessage
			status.LastAttemptAt = rej.AttemptedAt
		}
		result = append(result, status)
	}
	slices.SortFunc(result, func(a, b NodeStatus) int { return strings.Compare(a.ID, b.ID) })
	return result
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	for _, s := range h.clients {
		s.cancel()
	}
	h.mu.Unlock()
	h.wg.Wait()
}
