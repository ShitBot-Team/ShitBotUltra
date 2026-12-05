package onebotv11

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"github.com/coder/websocket"
)

func wsURL(httpURL string) string {
	return "ws" + strings.TrimPrefix(httpURL, "http")
}

func baseOneBotConfig(endpoint string) adapter.Config {
	return adapter.Config{
		ID:             "ob-main",
		Endpoint:       endpoint,
		Token:          "secret-token",
		AccountID:      "10000001",
		QueueSize:      8,
		RequestTimeout: 500 * time.Millisecond,
	}
}

func TestNewValidationAndDefaults(t *testing.T) {
	invalid := []struct {
		name string
		cfg  adapter.Config
	}{
		{name: "empty endpoint", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok"}},
		{name: "http scheme", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok", Endpoint: "http://127.0.0.1:8080"}},
		{name: "https scheme", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok", Endpoint: "https://127.0.0.1:8080"}},
		{name: "missing hostname", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok", Endpoint: "ws:///onebot"}},
		{name: "userinfo present", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok", Endpoint: "ws://u:p@127.0.0.1:8080"}},
		{name: "query string present", cfg: adapter.Config{ID: "ob", AccountID: "10001", Token: "tok", Endpoint: "ws://127.0.0.1:8080/ws?access_token=1"}},
		{name: "missing id", cfg: adapter.Config{AccountID: "10001", Token: "tok", Endpoint: "ws://127.0.0.1:8080"}},
		{name: "missing account id", cfg: adapter.Config{ID: "ob", Token: "tok", Endpoint: "ws://127.0.0.1:8080"}},
		{name: "missing token", cfg: adapter.Config{ID: "ob", AccountID: "10001", Endpoint: "ws://127.0.0.1:8080"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.cfg); err == nil {
				t.Fatalf("New(%+v) unexpectedly succeeded", tc.cfg)
			}
		})
	}

	raw, err := New(adapter.Config{
		ID:        "ob-default",
		Endpoint:  "wss://onebot.example.com:8443/ws",
		Token:     "tok",
		AccountID: "10000001",
	})
	if err != nil {
		t.Fatalf("New valid config failed: %v", err)
	}
	c := raw.(*Client)
	if c.cfg.QueueSize != 64 || c.cfg.RequestTimeout != 15*time.Second {
		t.Fatalf("defaults = (QueueSize=%d, RequestTimeout=%v), want (64, 15s)", c.cfg.QueueSize, c.cfg.RequestTimeout)
	}

	status := c.Status()
	wantCaps := []string{"message.text", "message.image", "message.mention", "message.reply", "member.events"}
	if status.ID != "ob-default" || status.Type != "onebot.v11" || status.State != "stopped" || !slices.Equal(status.Capabilities, wantCaps) {
		t.Fatalf("unexpected initial status: %+v", status)
	}
	// Mutating returned Capabilities must not mutate internal client state.
	status.Capabilities[0] = "tampered"
	if c.Status().Capabilities[0] != "message.text" {
		t.Fatal("Status().Capabilities did not return a defensive copy")
	}
}

func TestOpaqueIDUnmarshal(t *testing.T) {
	var parsed struct {
		Num opaqueID `json:"num"`
		Str opaqueID `json:"str"`
		Nil opaqueID `json:"nil"`
	}
	raw := `{"num":9007199254740993,"str":"12345678901234567890","nil":null}`
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("Unmarshal valid opaqueIDs failed: %v", err)
	}
	if parsed.Num != "9007199254740993" || parsed.Str != "12345678901234567890" || parsed.Nil != "" {
		t.Fatalf("unexpected opaqueID values: %+v", parsed)
	}

	for _, bad := range []string{`12.5`, `1e5`, `1E5`, `+123`, `true`, `{}`} {
		var id opaqueID
		if err := json.Unmarshal([]byte(bad), &id); err == nil {
			t.Fatalf("Unmarshal(%s) unexpectedly succeeded with %q", bad, id)
		}
	}
}

func TestDecodeEvent(t *testing.T) {
	cfg := baseOneBotConfig("ws://127.0.0.1:8080")

	t.Run("group array segments and role mapping", func(t *testing.T) {
		frame := `{
			"time": 1700000000,
			"self_id": 10000001,
			"post_type": "message",
			"message_type": "group",
			"message_id": 9007199254740995,
			"user_id": 20000002,
			"group_id": "30000003",
			"sender": {"nickname": "Nick", "card": "CardName", "role": "owner"},
			"message": [
				{"type": "reply", "data": {"id": 888888}},
				{"type": "at", "data": {"qq": 40000004}},
				{"type": "text", "data": {"text": " hello "}},
				{"type": "image", "data": {"url": "https://img.example.com/a.png"}},
				{"type": "face", "data": {"id": 1}}
			]
		}`
		ev, ok := decodeEvent(cfg, []byte(frame))
		if !ok {
			t.Fatal("expected group message to decode")
		}
		if ev.ConnectionID != cfg.ID || ev.ID != "9007199254740995" || ev.Type != "message" {
			t.Fatalf("unexpected event header: %+v", ev)
		}
		if !ev.OccurredAt.Equal(time.Unix(1700000000, 0).UTC()) {
			t.Fatalf("OccurredAt = %v, want %v", ev.OccurredAt, time.Unix(1700000000, 0).UTC())
		}
		if ev.Conversation.Platform != "qq.numeric" || ev.Conversation.Scope != "global" || ev.Conversation.Kind != "group" || ev.Conversation.ID != "30000003" {
			t.Fatalf("unexpected conversation: %+v", ev.Conversation)
		}
		if ev.Sender.ID != "20000002" || ev.Sender.Platform != "qq.numeric" || ev.Sender.Scope != "global" || ev.Sender.DisplayName != "CardName" {
			t.Fatalf("unexpected sender: %+v", ev.Sender)
		}
		if !slices.Equal(ev.Sender.Roles, []string{"owner", "moderator", "member"}) {
			t.Fatalf("unexpected owner roles: %v", ev.Sender.Roles)
		}
		if len(ev.Message.Segments) != 5 {
			t.Fatalf("segment count = %d, want 5: %+v", len(ev.Message.Segments), ev.Message.Segments)
		}
		if ev.Message.Segments[0].Type != "reply" || ev.Message.Segments[0].MessageID != "888888" {
			t.Fatalf("unexpected reply segment: %+v", ev.Message.Segments[0])
		}
		if ev.Message.Segments[1].Type != "mention" || ev.Message.Segments[1].Target == nil || ev.Message.Segments[1].Target.ID != "40000004" || ev.Message.Segments[1].Target.Platform != "qq.numeric" || ev.Message.Segments[1].Target.Scope != "global" {
			t.Fatalf("unexpected mention segment: %+v", ev.Message.Segments[1])
		}
		if ev.Message.Segments[2].Type != "text" || ev.Message.Segments[2].Text != " hello " {
			t.Fatalf("unexpected text segment: %+v", ev.Message.Segments[2])
		}
		if ev.Message.Segments[3].Type != "image" || ev.Message.Segments[3].URL != "https://img.example.com/a.png" {
			t.Fatalf("unexpected image segment: %+v", ev.Message.Segments[3])
		}
		if ev.Message.Segments[4].Type != "text" || ev.Message.Segments[4].Text != "[face]" {
			t.Fatalf("unexpected fallback segment: %+v", ev.Message.Segments[4])
		}
	})

	t.Run("private string message and admin role", func(t *testing.T) {
		frame := `{
			"time": 1700000001,
			"self_id": "10000001",
			"post_type": "message",
			"message_type": "private",
			"message_id": "msg-priv-1",
			"user_id": "20000003",
			"sender": {"nickname": "Alex", "role": "admin"},
			"message": "ping"
		}`
		ev, ok := decodeEvent(cfg, []byte(frame))
		if !ok {
			t.Fatal("expected private message to decode")
		}
		if ev.Conversation.Kind != "private" || ev.Conversation.ID != "20000003" || ev.Conversation.Scope != "global" {
			t.Fatalf("unexpected private conversation: %+v", ev.Conversation)
		}
		if ev.Sender.DisplayName != "Alex" || !slices.Equal(ev.Sender.Roles, []string{"moderator", "member"}) {
			t.Fatalf("unexpected private sender: %+v", ev.Sender)
		}
		if ev.Message.PlainText() != "ping" {
			t.Fatalf("PlainText = %q, want ping", ev.Message.PlainText())
		}
	})

	t.Run("group increase and decrease notices", func(t *testing.T) {
		for _, tc := range []struct {
			noticeType string
			wantType   string
		}{
			{noticeType: "group_increase", wantType: "member.joined"},
			{noticeType: "group_decrease", wantType: "member.left"},
		} {
			frame := `{
				"time": 1700000002,
				"self_id": 10000001,
				"post_type": "notice",
				"notice_type": "` + tc.noticeType + `",
				"user_id": 20000004,
				"group_id": 30000003
			}`
			ev, ok := decodeEvent(cfg, []byte(frame))
			if !ok {
				t.Fatalf("expected %s notice to decode", tc.noticeType)
			}
			sum := sha256.Sum256([]byte(tc.noticeType + ":30000003:20000004:1700000002"))
			wantID := "notice:" + hex.EncodeToString(sum[:])
			if ev.Type != tc.wantType || ev.ID != wantID || ev.Conversation.Kind != "group" || !slices.Equal(ev.Sender.Roles, []string{"member"}) {
				t.Fatalf("unexpected notice event: %+v", ev)
			}
		}
	})

	t.Run("rejected events", func(t *testing.T) {
		tooManySegs := strings.Repeat(`{"type":"text","data":{"text":"a"}},`, 64) + `{"type":"text","data":{"text":"b"}}`
		maxSegs := strings.Repeat(`{"type":"text","data":{"text":"a"}},`, 63) + `{"type":"text","data":{"text":"b"}}`

		if _, ok := decodeEvent(cfg, []byte(`{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":[`+maxSegs+`]}`)); !ok {
			t.Fatal("expected 64 segments to succeed")
		}
		if _, ok := decodeEvent(cfg, []byte(`{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":"`+strings.Repeat("x", 16000)+`"}`)); !ok {
			t.Fatal("expected 16000-byte message to succeed")
		}

		rejected := []struct {
			name string
			raw  string
		}{
			{name: "invalid json", raw: `{`},
			{name: "wrong self_id", raw: `{"time":1,"self_id":999,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":"hi"}`},
			{name: "missing user_id", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","message":"hi"}`},
			{name: "self echo", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"10000001","message":"hi"}`},
			{name: "unknown conversation", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_id":"1","user_id":"2","message":"hi"}`},
			{name: "missing message_id", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","user_id":"2","message":"hi"}`},
			{name: "invalid message field", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":123}`},
			{name: "over 64 segments", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":[` + tooManySegs + `]}`},
			{name: "over 16000 bytes", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2","message":"` + strings.Repeat("x", 16001) + `"}`},
			{name: "unsupported notice", raw: `{"time":1,"self_id":10000001,"post_type":"notice","notice_type":"group_recall","user_id":"2","group_id":"3"}`},
			{name: "meta_event", raw: `{"time":1,"self_id":10000001,"post_type":"meta_event","message_type":"private","user_id":"2"}`},
			{name: "control char in user_id", raw: `{"time":1,"self_id":10000001,"post_type":"message","message_type":"private","message_id":"1","user_id":"2\n3","message":"hi"}`},
		}
		for _, tc := range rejected {
			if _, ok := decodeEvent(cfg, []byte(tc.raw)); ok {
				t.Errorf("%s: expected decodeEvent to reject frame", tc.name)
			}
		}
	})
}

func TestSendValidationAndOffline(t *testing.T) {
	raw, err := New(baseOneBotConfig("ws://127.0.0.1:8080"))
	if err != nil {
		t.Fatal(err)
	}
	c := raw.(*Client)

	validTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30000003"},
		Kind:     "group",
	}

	// Offline when valid target and message are supplied without Run().
	if _, err := c.Send(context.Background(), validTarget, adapter.Text("hi")); !errors.Is(err, adapter.ErrOffline) {
		t.Fatalf("offline Send = %v, want ErrOffline", err)
	}

	// Target validation and scope/platform/kind restrictions.
	if _, err := c.Send(context.Background(), adapter.Conversation{}, adapter.Text("hi")); err == nil {
		t.Fatal("expected empty target to fail")
	}
	for _, badTarget := range []adapter.Conversation{
		{Identity: adapter.Identity{Platform: "qq.official", Scope: "global", ID: "1"}, Kind: "group"},
		{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "10000001", ID: "1"}, Kind: "group"},
		{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "1"}, Kind: "channel"},
		{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "1"}, Kind: "thread"},
	} {
		if _, err := c.Send(context.Background(), badTarget, adapter.Text("hi")); !errors.Is(err, adapter.ErrUnsupported) {
			t.Fatalf("Send(%+v) = %v, want ErrUnsupported", badTarget, err)
		}
	}

	// Segment count, length, media and mention restrictions.
	if _, err := c.Send(context.Background(), validTarget, adapter.Message{}); err == nil {
		t.Fatal("expected 0 segments to fail")
	}
	tooMany := make([]adapter.Segment, 65)
	for i := range tooMany {
		tooMany[i] = adapter.Segment{Type: "text", Text: "a"}
	}
	if _, err := c.Send(context.Background(), validTarget, adapter.Message{Segments: tooMany}); err == nil {
		t.Fatal("expected 65 segments to fail")
	}
	if _, err := c.Send(context.Background(), validTarget, adapter.Text(strings.Repeat("a", 16001))); err == nil {
		t.Fatal("expected >16000 bytes text to fail")
	}
	if _, err := c.Send(context.Background(), validTarget, adapter.Message{
		Segments: []adapter.Segment{
			{Type: "image", Data: make([]byte, 9<<20)},
			{Type: "image", Data: make([]byte, 8<<20)},
		},
	}); err == nil {
		t.Fatal("expected cumulative image data >16 MiB to fail")
	}
	for _, badURL := range []string{"", "ftp://example.com/a.png", "https://user:pass@example.com/a.png", "https:///a.png"} {
		if _, err := c.Send(context.Background(), validTarget, adapter.Message{
			Segments: []adapter.Segment{{Type: "image", URL: badURL}},
		}); err == nil {
			t.Fatalf("expected invalid media URL %q to fail", badURL)
		}
	}
	for _, badMention := range []*adapter.Identity{
		nil,
		{Platform: "qq.numeric", Scope: "global", ID: ""},
		{Platform: "qq.official", Scope: "global", ID: "123"},
		{Platform: "qq.numeric", Scope: "10000001", ID: "123"},
	} {
		if _, err := c.Send(context.Background(), validTarget, adapter.Message{
			Segments: []adapter.Segment{{Type: "mention", Target: badMention}},
		}); !errors.Is(err, adapter.ErrUnsupported) {
			t.Fatalf("bad mention %+v = %v, want ErrUnsupported", badMention, err)
		}
	}
	if _, err := c.Send(context.Background(), validTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "audio", URL: "https://example.com/a.mp3"}},
	}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("unsupported segment = %v, want ErrUnsupported", err)
	}
}

type oneBotActionReq struct {
	Action string         `json:"action"`
	Params map[string]any `json:"params"`
	Echo   string         `json:"echo"`
}

func TestRunLifecycleEventsAndSend(t *testing.T) {
	type capturedAction struct {
		Action string
		Params map[string]any
	}
	var (
		mu          sync.Mutex
		authHeader  string
		actions     []capturedAction
		nextReplyID = "9007199254740999"
		failSend    bool
		badReceipt  bool
	)
	connectedCh := make(chan struct{}, 1)
	sendEventsCh := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeader = r.Header.Get("Authorization")
		mu.Unlock()
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()

		// Push an event BEFORE answering get_login_info; read() must ignore it because session is not ready yet.
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{
			"time":1700000000,"self_id":10000001,"post_type":"message","message_type":"private",
			"message_id":"pre-ready","user_id":"20000001","message":"ignored before ready"
		}`))

		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var req oneBotActionReq
			if err := json.Unmarshal(data, &req); err != nil {
				return
			}
			switch req.Action {
			case "get_login_info":
				resp := `{"status":"ok","retcode":0,"data":{"user_id":10000001},"echo":` + mustJSON(t, req.Echo) + `}`
				if err := conn.Write(ctx, websocket.MessageText, []byte(resp)); err != nil {
					return
				}
				select {
				case connectedCh <- struct{}{}:
				default:
				}
				go func() {
					select {
					case <-sendEventsCh:
					case <-ctx.Done():
						return
					}
					// Now send an invalid JSON frame (skipped), then two valid events.
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{not-json`))
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{
						"time":1700000010,"self_id":10000001,"post_type":"message","message_type":"group",
						"message_id":"ev-1","user_id":"20000002","group_id":"30000003","message":"first"
					}`))
					_ = conn.Write(ctx, websocket.MessageText, []byte(`{
						"time":1700000011,"self_id":10000001,"post_type":"message","message_type":"group",
						"message_id":"ev-2","user_id":"20000002","group_id":"30000003","message":"second"
					}`))
				}()
			case "send_group_msg", "send_private_msg":
				mu.Lock()
				actions = append(actions, capturedAction{Action: req.Action, Params: req.Params})
				shouldFail := failSend
				shouldBadReceipt := badReceipt
				replyID := nextReplyID
				mu.Unlock()
				var resp string
				switch {
				case shouldFail:
					resp = `{"status":"failed","retcode":100,"data":null,"echo":` + mustJSON(t, req.Echo) + `}`
				case shouldBadReceipt:
					resp = `{"status":"ok","retcode":0,"data":{},"echo":` + mustJSON(t, req.Echo) + `}`
				default:
					resp = `{"status":"ok","retcode":0,"data":{"message_id":` + replyID + `},"echo":` + mustJSON(t, req.Echo) + `}`
				}
				if err := conn.Write(ctx, websocket.MessageText, []byte(resp)); err != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()

	raw, err := New(baseOneBotConfig(wsURL(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	c := raw.(*Client)

	events := make(chan adapter.Event, 4)
	sink := func(_ context.Context, ev adapter.Event) error {
		events <- ev
		if ev.ID == "ev-2" {
			return adapter.ErrBusy
		}
		return nil
	}

	runCtx, cancel := context.WithCancel(context.Background())
	var (
		runErr  error
		runDone = make(chan struct{})
	)
	go func() {
		runErr = c.Run(runCtx, sink)
		close(runDone)
	}()
	defer func() {
		cancel()
		<-runDone
	}()

	select {
	case <-connectedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OneBot handshake")
	}

	// Second concurrent Run must fail.
	if err := c.Run(context.Background(), sink); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("concurrent Run = %v, want already running error", err)
	}

	waitStatus(t, c, func(s adapter.Status) bool {
		return s.State == "connected"
	}, "connected state")
	close(sendEventsCh)

	ev1 := <-events
	ev2 := <-events
	if ev1.ID != "ev-1" || ev2.ID != "ev-2" {
		t.Fatalf("unexpected events delivered: %q, %q (pre-ready event should have been ignored)", ev1.ID, ev2.ID)
	}

	waitStatus(t, c, func(s adapter.Status) bool {
		return s.State == "connected" && s.Dropped == 1
	}, "connected state with 1 dropped event")

	mu.Lock()
	gotAuth := authHeader
	mu.Unlock()
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("Authorization header = %q, want Bearer secret-token", gotAuth)
	}

	// Group send with ReplyTo, text, binary image, URL image, mention, and reply segment.
	imgBytes := []byte("png-bytes")
	groupTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30000003"},
		Kind:     "group",
	}
	mentionTarget := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "20000002"}
	receipt, err := c.Send(context.Background(), groupTarget, adapter.Message{
		ReplyTo: "ev-1",
		Segments: []adapter.Segment{
			{Type: "text", Text: "hi"},
			{Type: "image", Data: imgBytes},
			{Type: "image", URL: "https://cdn.example.com/b.png"},
			{Type: "mention", Target: &mentionTarget},
			{Type: "reply", MessageID: "quoted-9"},
		},
	})
	if err != nil {
		t.Fatalf("group Send failed: %v", err)
	}
	if receipt.MessageID != "9007199254740999" {
		t.Fatalf("group Receipt.MessageID = %q, want 9007199254740999", receipt.MessageID)
	}

	// Private send with string receipt message_id.
	mu.Lock()
	nextReplyID = `"priv-msg-42"`
	mu.Unlock()
	privTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "20000002"},
		Kind:     "private",
	}
	receipt, err = c.Send(context.Background(), privTarget, adapter.Text("dm"))
	if err != nil {
		t.Fatalf("private Send failed: %v", err)
	}
	if receipt.MessageID != "priv-msg-42" {
		t.Fatalf("private Receipt.MessageID = %q, want priv-msg-42", receipt.MessageID)
	}

	mu.Lock()
	if len(actions) != 2 {
		mu.Unlock()
		t.Fatalf("recorded action count = %d, want 2", len(actions))
	}
	groupAct, privAct := actions[0], actions[1]
	mu.Unlock()

	if groupAct.Action != "send_group_msg" || groupAct.Params["group_id"] != "30000003" || groupAct.Params["auto_escape"] != true {
		t.Fatalf("unexpected group action: %+v", groupAct)
	}
	rawSegs := mustJSON(t, groupAct.Params["message"])
	wantSubstrings := []string{
		`"type":"reply"`, `"id":"ev-1"`,
		`"type":"text"`, `"text":"hi"`,
		`"file":"base64://` + base64.StdEncoding.EncodeToString(imgBytes) + `"`,
		`"file":"https://cdn.example.com/b.png"`,
		`"type":"at"`, `"qq":"20000002"`,
		`"id":"quoted-9"`,
	}
	for _, sub := range wantSubstrings {
		if !strings.Contains(rawSegs, sub) {
			t.Fatalf("group message JSON %s missing %s", rawSegs, sub)
		}
	}
	if privAct.Action != "send_private_msg" || privAct.Params["user_id"] != "20000002" {
		t.Fatalf("unexpected private action: %+v", privAct)
	}

	// Rejected action response -> error; missing message_id -> ErrUnknownResult.
	mu.Lock()
	failSend = true
	mu.Unlock()
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("rejected")); err == nil || errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("rejected Send = %v, want explicit rejection error (not ErrUnknownResult)", err)
	}
	mu.Lock()
	failSend = false
	badReceipt = true
	mu.Unlock()
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("missing-id")); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("missing message_id Send = %v, want ErrUnknownResult", err)
	}

	// Canceling context stops Run cleanly.
	cancel()
	<-runDone
	if runErr != nil {
		t.Fatalf("Run returned error after cancel: %v", runErr)
	}
	if st := c.Status(); st.State != "stopped" || st.LastError != "" {
		t.Fatalf("final status after cancel = %+v, want stopped with empty LastError", st)
	}
}

func TestRunErrorsTimeoutsAndBusy(t *testing.T) {
	t.Run("account mismatch sets ACCOUNT_MISMATCH", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req oneBotActionReq
			if json.Unmarshal(data, &req) != nil {
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"status":"ok","retcode":0,"data":{"user_id":99999999},"echo":`+mustJSON(t, req.Echo)+`}`))
		}))
		defer srv.Close()

		raw, err := New(baseOneBotConfig(wsURL(srv.URL)))
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Client)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- c.Run(ctx, func(context.Context, adapter.Event) error { return nil }) }()

		waitStatus(t, c, func(s adapter.Status) bool {
			return s.State == "reconnecting" && s.LastError == "ACCOUNT_MISMATCH"
		}, "reconnecting with ACCOUNT_MISMATCH")
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Run error = %v", err)
		}
	})

	t.Run("redirect refused and binary frame trigger CONNECTION_LOST", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirect" {
				http.Redirect(w, r, "/ws", http.StatusFound)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req oneBotActionReq
			if json.Unmarshal(data, &req) != nil {
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"status":"ok","retcode":0,"data":{"user_id":10000001},"echo":`+mustJSON(t, req.Echo)+`}`))
			_ = conn.Write(r.Context(), websocket.MessageBinary, []byte{0x01, 0x02})
			<-r.Context().Done()
		}))
		defer srv.Close()

		// 1. Redirect refused
		raw1, err := New(baseOneBotConfig(wsURL(srv.URL) + "/redirect"))
		if err != nil {
			t.Fatal(err)
		}
		c1 := raw1.(*Client)
		ctx1, cancel1 := context.WithCancel(context.Background())
		done1 := make(chan error, 1)
		go func() { done1 <- c1.Run(ctx1, func(context.Context, adapter.Event) error { return nil }) }()
		waitStatus(t, c1, func(s adapter.Status) bool {
			return s.State == "reconnecting" && s.LastError == "CONNECTION_LOST"
		}, "redirect CONNECTION_LOST")
		cancel1()
		<-done1

		// 2. Binary frame rejected
		raw2, err := New(baseOneBotConfig(wsURL(srv.URL) + "/ws"))
		if err != nil {
			t.Fatal(err)
		}
		c2 := raw2.(*Client)
		ctx2, cancel2 := context.WithCancel(context.Background())
		done2 := make(chan error, 1)
		go func() { done2 <- c2.Run(ctx2, func(context.Context, adapter.Event) error { return nil }) }()
		waitStatus(t, c2, func(s adapter.Status) bool {
			return s.State == "reconnecting" && s.LastError == "CONNECTION_LOST"
		}, "binary frame CONNECTION_LOST")
		cancel2()
		<-done2
	})

	t.Run("action timeout and busy queue yield ErrUnknownResult and ErrBusy", func(t *testing.T) {
		firstSendSeen := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var req oneBotActionReq
				if json.Unmarshal(data, &req) != nil {
					return
				}
				if req.Action == "get_login_info" {
					_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"status":"ok","retcode":0,"data":{"user_id":10000001},"echo":`+mustJSON(t, req.Echo)+`}`))
					continue
				}
				select {
				case firstSendSeen <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				return
			}
		}))
		defer srv.Close()

		cfg := baseOneBotConfig(wsURL(srv.URL))
		cfg.QueueSize = 1
		cfg.RequestTimeout = 150 * time.Millisecond
		raw, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Client)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- c.Run(ctx, func(context.Context, adapter.Event) error { return nil }) }()
		defer func() {
			cancel()
			<-done
		}()

		waitStatus(t, c, func(s adapter.Status) bool { return s.State == "connected" }, "connected")
		target := adapter.Conversation{
			Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30000003"},
			Kind:     "group",
		}

		// Start first Send (never answered -> blocks in pending queue until timeout).
		firstErr := make(chan error, 1)
		go func() {
			_, err := c.Send(context.Background(), target, adapter.Text("slow"))
			firstErr <- err
		}()

		<-firstSendSeen
		// While pending map has 1 entry (QueueSize=1), second Send must immediately return ErrBusy.
		if _, err := c.Send(context.Background(), target, adapter.Text("overflow")); !errors.Is(err, adapter.ErrBusy) {
			t.Fatalf("Send with full pending queue = %v, want ErrBusy", err)
		}
		if err := <-firstErr; !errors.Is(err, adapter.ErrUnknownResult) {
			t.Fatalf("timed-out Send = %v, want ErrUnknownResult", err)
		}
	})

	t.Run("mid-flight disconnect yields ErrUnknownResult", func(t *testing.T) {
		sendSeen := make(chan struct{}, 1)
		closeConn := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var req oneBotActionReq
				if json.Unmarshal(data, &req) != nil {
					return
				}
				if req.Action == "get_login_info" {
					_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"status":"ok","retcode":0,"data":{"user_id":10000001},"echo":`+mustJSON(t, req.Echo)+`}`))
					continue
				}
				select {
				case sendSeen <- struct{}{}:
				default:
				}
				select {
				case <-closeConn:
					_ = conn.Close(websocket.StatusNormalClosure, "bye")
					return
				case <-r.Context().Done():
					return
				}
			}
		}))
		defer srv.Close()

		cfg := baseOneBotConfig(wsURL(srv.URL))
		cfg.RequestTimeout = 5 * time.Second
		raw, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Client)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- c.Run(ctx, func(context.Context, adapter.Event) error { return nil }) }()
		defer func() {
			cancel()
			<-done
		}()

		waitStatus(t, c, func(s adapter.Status) bool { return s.State == "connected" }, "connected")
		target := adapter.Conversation{
			Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30000003"},
			Kind:     "group",
		}

		secondErr := make(chan error, 1)
		go func() {
			_, err := c.Send(context.Background(), target, adapter.Text("disconnect"))
			secondErr <- err
		}()
		<-sendSeen
		close(closeConn)
		if err := <-secondErr; !errors.Is(err, adapter.ErrUnknownResult) {
			t.Fatalf("disconnected Send = %v, want ErrUnknownResult", err)
		}
	})
}

func waitStatus(t *testing.T, c *Client, pred func(adapter.Status) bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pred(c.Status()) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; last status = %+v", desc, c.Status())
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
