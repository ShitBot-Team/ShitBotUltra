package qqofficial

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var (
	tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	tinyJPG = []byte("\xff\xd8\xff\xe0\x00\x10JFIF")
	tinyGIF = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00")
)

func baseQQConfig(endpoint string) adapter.Config {
	return adapter.Config{
		ID:             "qq-main",
		AccountID:      "102000001",
		Token:          "app-secret-xyz",
		Endpoint:       endpoint,
		QueueSize:      8,
		RequestTimeout: time.Second,
	}
}

func newTestClientWithServer(t *testing.T, srv *httptest.Server, customize func(*adapter.Config)) *Client {
	t.Helper()
	cfg := baseQQConfig(srv.URL)
	if customize != nil {
		customize(&cfg)
	}
	raw, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	c := raw.(*Client)
	baseTransport := srv.Client().Transport
	targetHost := strings.TrimPrefix(srv.URL, "https://")
	c.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.bot.qq.com" {
			clone := req.Clone(req.Context())
			clone.URL.Host = targetHost
			return baseTransport.RoundTrip(clone)
		}
		return baseTransport.RoundTrip(req)
	})
	return c
}

func TestValidateConfigAndNew(t *testing.T) {
	if err := ValidateConfig(adapter.Config{ID: "qq", AccountID: "102000001"}); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}

	rawProd, err := New(adapter.Config{ID: "qq", AccountID: "102000001", Token: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	prod := rawProd.(*Client)
	if prod.baseURL != productionAPI || prod.opts.Intents != defaultIntents || !slices.Equal(prod.opts.Shard, []int{0, 1}) || prod.cfg.QueueSize != 64 || prod.cfg.RequestTimeout != 15*time.Second {
		t.Fatalf("unexpected defaults: baseURL=%q opts=%+v cfg=%+v", prod.baseURL, prod.opts, prod.cfg)
	}

	rawSandbox, err := New(adapter.Config{
		ID:        "qq-sb",
		AccountID: "102000001",
		Token:     "sec",
		Endpoint:  "https://custom.example.com/",
		Options:   json.RawMessage(`{"sandbox":true,"intents":512,"shard":[1,4]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	sb := rawSandbox.(*Client)
	if sb.baseURL != "https://custom.example.com" || sb.opts.Intents != 512 || !slices.Equal(sb.opts.Shard, []int{1, 4}) {
		t.Fatalf("unexpected custom client: baseURL=%q opts=%+v", sb.baseURL, sb.opts)
	}

	// Empty endpoint with sandbox=true selects sandboxAPI.
	opts, ep, err := options(adapter.Config{Options: json.RawMessage(`{"sandbox":true}`)})
	if err != nil || !opts.Sandbox || ep != sandboxAPI {
		t.Fatalf("sandbox endpoint = (%q, %v), want %q", ep, err, sandboxAPI)
	}

	// Invalid ValidateConfig cases.
	invalidValidate := []struct {
		name string
		cfg  adapter.Config
	}{
		{name: "empty id", cfg: adapter.Config{AccountID: "102"}},
		{name: "empty account id", cfg: adapter.Config{ID: "qq"}},
		{name: "slash in account id", cfg: adapter.Config{ID: "qq", AccountID: "102/3"}},
		{name: "question mark in account id", cfg: adapter.Config{ID: "qq", AccountID: "102?3"}},
		{name: "unknown option field", cfg: adapter.Config{ID: "qq", AccountID: "102", Options: json.RawMessage(`{"extra":1}`)}},
		{name: "trailing json object", cfg: adapter.Config{ID: "qq", AccountID: "102", Options: json.RawMessage(`{}{}`)}},
		{name: "intents exceed uint32", cfg: jsonRaw.RawMessageCfg(`{"intents":4294967296}`)},
		{name: "shard wrong len", cfg: jsonRaw.RawMessageCfg(`{"shard":[0]}`)},
		{name: "shard equal index and count", cfg: jsonRaw.RawMessageCfg(`{"shard":[2,2]}`)},
		{name: "shard negative", cfg: jsonRaw.RawMessageCfg(`{"shard":[-1,2]}`)},
		{name: "shard count > 1024", cfg: jsonRaw.RawMessageCfg(`{"shard":[0,1025]}`)},
		{name: "http endpoint", cfg: adapter.Config{ID: "qq", AccountID: "102", Endpoint: "http://api.bot.qq.com"}},
		{name: "endpoint with path", cfg: adapter.Config{ID: "qq", AccountID: "102", Endpoint: "https://api.bot.qq.com/v2"}},
		{name: "endpoint with userinfo", cfg: adapter.Config{ID: "qq", AccountID: "102", Endpoint: "https://u@api.bot.qq.com"}},
		{name: "endpoint with query", cfg: adapter.Config{ID: "qq", AccountID: "102", Endpoint: "https://api.bot.qq.com?x=1"}},
		{name: "endpoint with fragment", cfg: adapter.Config{ID: "qq", AccountID: "102", Endpoint: "https://api.bot.qq.com#frag"}},
	}
	for _, tc := range invalidValidate {
		t.Run(tc.name, func(t *testing.T) {
			if ValidateConfig(tc.cfg) == nil {
				t.Fatalf("ValidateConfig(%+v) unexpectedly succeeded", tc.cfg)
			}
		})
	}

	if _, err := New(adapter.Config{ID: "qq", AccountID: "102"}); err == nil {
		t.Fatal("New without Token unexpectedly succeeded")
	}
	if _, err := New(adapter.Config{ID: "qq", AccountID: "102", Token: "t", QueueSize: 4097}); err == nil {
		t.Fatal("New with QueueSize > 4096 unexpectedly succeeded")
	}

	st := prod.Status()
	if st.Type != "qq.official" || st.State != "stopped" {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	st.Capabilities[0] = "mutated"
	if prod.Status().Capabilities[0] != "message.text" {
		t.Fatal("Status().Capabilities did not return a copy")
	}
}

// Helper for concise test option cases; local to tests.
var jsonRaw helperCfg

type helperCfg struct{}

func (helperCfg) RawMessageCfg(opt string) adapter.Config {
	return adapter.Config{ID: "qq", AccountID: "102", Options: json.RawMessage(opt)}
}

var _ = jsonRaw

func TestDecodeEvent(t *testing.T) {
	cfg := baseQQConfig(productionAPI)
	ts := "2026-11-29T12:00:00.123456Z"
	botID := "bot-open-id"

	t.Run("group message with msg_idx deduplication and display name/role precedence", func(t *testing.T) {
		ev, ok := decodeEvent(cfg, botID, payload{
			T: "GROUP_AT_MESSAGE_CREATE",
			D: json.RawMessage(`{
				"id":"msg-native-1",
				"group_openid":"grp-open-1",
				"content":" <@!bot-open-id>  hello <@other> ",
				"timestamp":"` + ts + `",
				"msg_seq":9,
				"message_scene":{"ext":["foo=bar","msg_idx=42"]},
				"author":{"id":"user-open-1","username":"UserName","member_nickname":"GroupNick","member_role":"owner"},
				"member":{"nick":"ShouldNotWin"},
				"attachments":[
					{"url":"//cdn.qq.com/pic.png","content_type":"image/png"},
					{"url":"https://cdn.qq.com/voice.amr","content_type":"audio/amr"},
					{"url":"ftp://bad.example/a.png","content_type":"image/png"}
				]
			}`),
		})
		if !ok {
			t.Fatal("expected GROUP_AT_MESSAGE_CREATE to decode")
		}
		sum := sha256.Sum256([]byte("msg-native-1\x00msg_idx=42"))
		wantID := "message:" + hex.EncodeToString(sum[:])
		if ev.ID != wantID || ev.MessageID != "msg-native-1" || ev.ReplyID() != "msg-native-1" {
			t.Fatalf("unexpected IDs: ID=%q MessageID=%q ReplyID=%q", ev.ID, ev.MessageID, ev.ReplyID())
		}
		if ev.Conversation.Platform != "qq.official" || ev.Conversation.Scope != cfg.AccountID || ev.Conversation.Kind != "group" || ev.Conversation.ID != "grp-open-1" {
			t.Fatalf("unexpected conversation: %+v", ev.Conversation)
		}
		if ev.Sender.Platform != "qq.official" || ev.Sender.Scope != cfg.AccountID || ev.Sender.ID != "user-open-1" || ev.Sender.DisplayName != "GroupNick" {
			t.Fatalf("unexpected sender: %+v", ev.Sender)
		}
		if !slices.Equal(ev.Sender.Roles, []string{"owner", "moderator", "member"}) {
			t.Fatalf("unexpected owner roles: %v", ev.Sender.Roles)
		}
		if len(ev.Message.Segments) != 2 || ev.Message.Segments[0].Type != "text" || ev.Message.Segments[0].Text != "hello <@other>" {
			t.Fatalf("unexpected text segment: %+v", ev.Message.Segments)
		}
		if ev.Message.Segments[1].Type != "image" || ev.Message.Segments[1].URL != "https://cdn.qq.com/pic.png" {
			t.Fatalf("unexpected image segment: %+v", ev.Message.Segments[1])
		}
	})

	t.Run("c2c message with msg_seq fallback and admin role", func(t *testing.T) {
		ev, ok := decodeEvent(cfg, botID, payload{
			T: "C2C_MESSAGE_CREATE",
			D: json.RawMessage(`{
				"id":"c2c-1",
				"content":"<@102000001> hi",
				"timestamp":"` + ts + `",
				"msg_seq":3,
				"author":{"id":"c2c-user-1","member_role":"admin"}
			}`),
		})
		if !ok {
			t.Fatal("expected C2C_MESSAGE_CREATE to decode")
		}
		sum := sha256.Sum256([]byte("c2c-1\x00seq=3"))
		if ev.ID != "message:"+hex.EncodeToString(sum[:]) || ev.MessageID != "c2c-1" {
			t.Fatalf("unexpected c2c IDs: ID=%q MessageID=%q", ev.ID, ev.MessageID)
		}
		if ev.Conversation.Platform != "qq.official" || ev.Conversation.Kind != "private" || ev.Conversation.ID != "c2c-user-1" {
			t.Fatalf("unexpected c2c conversation: %+v", ev.Conversation)
		}
		if ev.Sender.DisplayName != "c2c-user-1" || !slices.Equal(ev.Sender.Roles, []string{"moderator", "member"}) {
			t.Fatalf("unexpected c2c sender: %+v", ev.Sender)
		}
		if ev.Message.PlainText() != "hi" {
			t.Fatalf("PlainText = %q, want hi", ev.Message.PlainText())
		}
	})

	t.Run("channel and direct messages use qq.channel platform and channel role rules", func(t *testing.T) {
		chEv, ok := decodeEvent(cfg, botID, payload{
			T: "AT_MESSAGE_CREATE",
			D: json.RawMessage(`{
				"id":"ch-msg-1",
				"channel_id":"chan-10",
				"guild_id":"guild-10",
				"content":"status",
				"timestamp":"` + ts + `",
				"author":{"id":"ch-user-1","username":"User","member_role":"owner"},
				"member":{"nick":"ChanNick","roles":["99","5"]}
			}`),
		})
		if !ok {
			t.Fatal("expected AT_MESSAGE_CREATE to decode")
		}
		if chEv.ID != "ch-msg-1" || chEv.Conversation.Platform != "qq.channel" || chEv.Conversation.Scope != cfg.AccountID || chEv.Conversation.Kind != "channel" || chEv.Conversation.ID != "chan-10" {
			t.Fatalf("unexpected channel event: %+v", chEv)
		}
		if chEv.Sender.DisplayName != "ChanNick" || !slices.Equal(chEv.Sender.Roles, []string{"moderator", "member"}) {
			t.Fatalf("unexpected channel sender (role 5 should grant moderator, not owner): %+v", chEv.Sender)
		}

		// Custom role only -> member; role "4" -> owner.
		dmEv, ok := decodeEvent(cfg, botID, payload{
			T: "DIRECT_MESSAGE_CREATE",
			D: json.RawMessage(`{
				"id":"dm-1",
				"guild_id":"dm-guild-1",
				"content":"secret",
				"timestamp":"` + ts + `",
				"author":{"id":"ch-user-2","username":"DMUser"},
				"member":{"roles":["42"]}
			}`),
		})
		if !ok {
			t.Fatal("expected DIRECT_MESSAGE_CREATE to decode")
		}
		if dmEv.Conversation.Platform != "qq.channel" || dmEv.Conversation.Kind != "private" || dmEv.Conversation.ID != "dm-guild-1" || !slices.Equal(dmEv.Sender.Roles, []string{"member"}) {
			t.Fatalf("unexpected DM event: %+v", dmEv)
		}
	})

	t.Run("ignored and rejected events", func(t *testing.T) {
		rejected := []payload{
			{T: "GROUP_ADD_ROBOT", D: json.RawMessage(`{}`)},
			{T: "GROUP_DEL_ROBOT", D: json.RawMessage(`{}`)},
			{T: "FRIEND_DEL", D: json.RawMessage(`{}`)},
			// Missing author.id even with legacy member_openid/user_openid must be rejected.
			{T: "GROUP_AT_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","group_openid":"g1","timestamp":"` + ts + `","author":{"member_openid":"m1","user_openid":"u1"}}`)},
			// Bot or self echo rejected.
			{T: "GROUP_AT_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","group_openid":"g1","timestamp":"` + ts + `","author":{"id":"u1","bot":true}}`)},
			{T: "GROUP_AT_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","group_openid":"g1","timestamp":"` + ts + `","author":{"id":"` + botID + `"}}`)},
			// Bad timestamp / missing conversation ID / >16000 bytes.
			{T: "GROUP_AT_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","group_openid":"g1","timestamp":"bad","author":{"id":"u1"}}`)},
			{T: "GROUP_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","timestamp":"` + ts + `","author":{"id":"u1"}}`)},
			{T: "C2C_MESSAGE_CREATE", D: json.RawMessage(`{"id":"1","content":"` + strings.Repeat("a", 16001) + `","timestamp":"` + ts + `","author":{"id":"u1"}}`)},
		}
		for i, frame := range rejected {
			if _, ok := decodeEvent(cfg, botID, frame); ok {
				t.Errorf("case %d (%s): expected decodeEvent to reject frame", i, frame.T)
			}
		}
	})
}

func TestRememberReplyContexts(t *testing.T) {
	raw, err := New(baseQQConfig(productionAPI))
	if err != nil {
		t.Fatal(err)
	}
	c := raw.(*Client)
	now := time.Now().UTC()

	// Expired for qq.channel (5m TTL) when 10m old, valid for qq.official (1h TTL).
	channelOld := adapter.Event{
		ID:           "dedup-1",
		MessageID:    "native-1",
		OccurredAt:   now.Add(-10 * time.Minute),
		Conversation: adapter.Conversation{Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "ch-1"}, Kind: "channel"},
		Sender:       adapter.Actor{Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "u-1"}},
	}
	c.remember(channelOld)
	if len(c.replies) != 0 {
		t.Fatalf("expected expired qq.channel event not to be remembered, got %d", len(c.replies))
	}

	officialOld := channelOld
	officialOld.Conversation.Platform = "qq.official"
	officialOld.Conversation.Kind = "group"
	c.remember(officialOld)
	if len(c.replies) != 1 {
		t.Fatalf("expected 10m-old qq.official event to be remembered, got %d", len(c.replies))
	}
	key := officialOld.Conversation.Key() + "\x1f" + officialOld.ReplyID()
	c.replies[key].sequence = 3
	// Remembering duplicate key must keep existing sequence.
	c.remember(officialOld)
	if c.replies[key].sequence != 3 {
		t.Fatalf("duplicate remember reset sequence to %d, want 3", c.replies[key].sequence)
	}

	// Fill up to maxReplyContexts and ensure earliest expiring entry is evicted when 4097th arrives.
	c.replies = map[string]*replyContext{}
	for i := range maxReplyContexts {
		ev := adapter.Event{
			ID:           fmt.Sprintf("msg-%04d", i),
			OccurredAt:   now.Add(-30*time.Minute + time.Duration(i)*100*time.Millisecond),
			Conversation: officialOld.Conversation,
			Sender:       officialOld.Sender,
		}
		c.remember(ev)
	}
	if len(c.replies) != maxReplyContexts {
		t.Fatalf("reply map size = %d, want %d", len(c.replies), maxReplyContexts)
	}
	evOverflow := adapter.Event{
		ID:           "msg-overflow",
		OccurredAt:   now,
		Conversation: officialOld.Conversation,
		Sender:       officialOld.Sender,
	}
	c.remember(evOverflow)
	if len(c.replies) != maxReplyContexts {
		t.Fatalf("reply map size after eviction = %d, want %d", len(c.replies), maxReplyContexts)
	}
	earliestKey := officialOld.Conversation.Key() + "\x1fmsg-0000"
	if _, stillPresent := c.replies[earliestKey]; stillPresent {
		t.Fatal("expected earliest expiring reply context msg-0000 to be evicted")
	}
	newestKey := officialOld.Conversation.Key() + "\x1fmsg-overflow"
	if _, present := c.replies[newestKey]; !present {
		t.Fatal("expected newest reply context msg-overflow to be retained")
	}
}

func TestAccessTokenAndHTTPRequest(t *testing.T) {
	var (
		mu             sync.Mutex
		tokenCalls     int
		nextTokenResp  string
		nextTokenCode  int
		nextAPIStatus  int
		nextAPIBody    string
		nextRetryAfter string
		redirectNext   bool
	)
	nextTokenCode = http.StatusOK
	nextTokenResp = `{"access_token":"tok-1","expires_in":7200}`
	nextAPIStatus = http.StatusOK
	nextAPIBody = `{}`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			tokenCalls++
			w.WriteHeader(nextTokenCode)
			_, _ = w.Write([]byte(nextTokenResp))
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			if redirectNext {
				redirectNext = false
				http.Redirect(w, r, "/ok", http.StatusFound)
				return
			}
			if nextRetryAfter != "" {
				w.Header().Set("Retry-After", nextRetryAfter)
			}
			w.WriteHeader(nextAPIStatus)
			_, _ = w.Write([]byte(nextAPIBody))
		}
	}))
	defer srv.Close()

	c := newTestClientWithServer(t, srv, nil)

	// 1. Numeric expires_in and caching (>45s remaining).
	tok, err := c.accessToken(context.Background())
	if err != nil || tok != "tok-1" {
		t.Fatalf("accessToken = (%q, %v), want tok-1", tok, err)
	}
	tok2, err := c.accessToken(context.Background())
	if err != nil || tok2 != "tok-1" {
		t.Fatalf("cached accessToken = (%q, %v)", tok2, err)
	}
	mu.Lock()
	if tokenCalls != 1 {
		mu.Unlock()
		t.Fatalf("tokenCalls = %d, want 1 (cached)", tokenCalls)
	}
	// Force expiry within 45s overlap window and switch expires_in to JSON string.
	c.tokenMu.Lock()
	c.expires = time.Now().Add(30 * time.Second)
	c.tokenMu.Unlock()
	nextTokenResp = `{"access_token":"tok-2","expires_in":"3600"}`
	mu.Unlock()

	tok3, err := c.accessToken(context.Background())
	if err != nil || tok3 != "tok-2" {
		t.Fatalf("refreshed string-expiry accessToken = (%q, %v), want tok-2", tok3, err)
	}

	// 2. Invalid token responses.
	c.invalidateToken()
	for _, bad := range []string{
		`{"access_token":"","expires_in":100}`,
		`{"access_token":"x","expires_in":0}`,
		`{"access_token":"x","expires_in":86401}`,
		`{"code":"40014","access_token":"x","expires_in":100}`,
	} {
		mu.Lock()
		nextTokenResp = bad
		mu.Unlock()
		if _, err := c.accessToken(context.Background()); err == nil {
			t.Fatalf("expected invalid token payload %s to fail", bad)
		}
	}

	// Restore valid token.
	mu.Lock()
	nextTokenResp = `{"access_token":"tok-valid","expires_in":7200}`
	mu.Unlock()

	// 3. Mutation 5xx, malformed 2xx JSON, and redirect refusal yield ErrUnknownResult without retrying POST.
	mu.Lock()
	nextAPIStatus = http.StatusInternalServerError
	nextAPIBody = `{"code":50000}`
	mu.Unlock()
	if _, err := c.jsonRequest(context.Background(), http.MethodPost, "/v2/groups/g/messages", map[string]string{"a": "b"}, true); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("5xx mutation = %v, want ErrUnknownResult", err)
	}

	mu.Lock()
	nextAPIStatus = http.StatusOK
	nextAPIBody = `not-json`
	mu.Unlock()
	if _, err := c.jsonRequest(context.Background(), http.MethodPost, "/v2/groups/g/messages", map[string]string{"a": "b"}, true); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("malformed 2xx mutation = %v, want ErrUnknownResult", err)
	}
	if _, err := c.jsonRequest(context.Background(), http.MethodGet, "/gateway", nil, false); err == nil || err.Error() != "QQ_RESPONSE_INVALID" {
		t.Fatalf("malformed 2xx GET = %v, want QQ_RESPONSE_INVALID", err)
	}

	mu.Lock()
	redirectNext = true
	mu.Unlock()
	if _, err := c.jsonRequest(context.Background(), http.MethodPost, "/v2/groups/g/messages", map[string]string{"a": "b"}, true); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("redirect mutation = %v, want ErrUnknownResult", err)
	}

	// 4. Token-invalidation error code (11243 via err_code string) invalidates cached token.
	mu.Lock()
	nextAPIStatus = http.StatusBadRequest
	nextAPIBody = `{"err_code":"11243","message":"secret response text"}`
	mu.Unlock()
	_, err = c.jsonRequest(context.Background(), http.MethodPost, "/v2/groups/g/messages", map[string]string{"a": "b"}, true)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest || apiErr.Code != 11243 {
		t.Fatalf("11243 err = %v, want APIError(400, 11243)", err)
	}
	if strings.Contains(apiErr.Error(), "secret response text") {
		t.Fatal("APIError leaked response message text")
	}
	c.tokenMu.Lock()
	expired := !c.expires.After(time.Now())
	c.tokenMu.Unlock()
	if !expired {
		t.Fatal("expected error code 11243 to invalidate cached token")
	}

	// 5. HTTP 429 joins ErrBusy and APIError and sets retryAfter.
	mu.Lock()
	nextAPIStatus = http.StatusTooManyRequests
	nextAPIBody = `{"code":22009}`
	nextRetryAfter = "2"
	mu.Unlock()
	_, err = c.jsonRequest(context.Background(), http.MethodPost, "/v2/groups/g/messages", map[string]string{"a": "b"}, true)
	if !errors.Is(err, adapter.ErrBusy) || !errors.As(err, &apiErr) || apiErr.Code != 22009 {
		t.Fatalf("429 err = %v, want joined ErrBusy + APIError(22009)", err)
	}
	c.mu.RLock()
	hasRetryAfter := c.retryAfter.After(time.Now())
	c.mu.RUnlock()
	if !hasRetryAfter {
		t.Fatal("expected 429 Retry-After to set c.retryAfter")
	}

	// 6. errorCode sanitization.
	cases := []struct {
		err  error
		want string
	}{
		{err: nil, want: ""},
		{err: &APIError{Status: 403, Code: 304003}, want: "QQ_API_304003_HTTP_403"},
		{err: &gatewayError{code: 4014, fatal: true}, want: "QQ_GATEWAY_4014"},
		{err: adapter.ErrBusy, want: "QQ_CAPACITY_EXCEEDED"},
		{err: adapter.ErrUnknownResult, want: "QQ_RESULT_UNKNOWN"},
		{err: adapter.ErrOffline, want: "QQ_OFFLINE"},
		{err: adapter.ErrUnsupported, want: "QQ_UNSUPPORTED_CAPABILITY"},
		{err: errors.New("QQ_MESSAGE_EMPTY"), want: "QQ_MESSAGE_EMPTY"},
		{err: errors.New("QQ_lowercase_secret=tok"), want: "QQ_CONNECTION_LOST"},
		{err: errors.New("dial tcp 10.0.0.1:443 token=secret"), want: "QQ_CONNECTION_LOST"},
	}
	for _, tc := range cases {
		if got := errorCode(tc.err); got != tc.want {
			t.Errorf("errorCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestSendValidationAndPayloads(t *testing.T) {
	type recordedReq struct {
		Method      string
		Path        string
		ContentType string
		Auth        string
		AppID       string
		Body        []byte
	}
	var (
		mu             sync.Mutex
		reqs           []recordedReq
		omitFileInfo   bool
		omitReceiptID  bool
	)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/app/getAppAccessToken" {
			_, _ = w.Write([]byte(`{"access_token":"tok-send","expires_in":7200}`))
			return
		}
		reqs = append(reqs, recordedReq{
			Method:      r.Method,
			Path:        r.URL.Path,
			ContentType: r.Header.Get("Content-Type"),
			Auth:        r.Header.Get("Authorization"),
			AppID:       r.Header.Get("X-Union-Appid"),
			Body:        body,
		})
		if strings.HasSuffix(r.URL.Path, "/files") {
			if omitFileInfo {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_, _ = w.Write([]byte(`{"file_info":"fi-123"}`))
			return
		}
		if omitReceiptID {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"sent-msg-1"}`))
	}))
	defer srv.Close()

	c := newTestClientWithServer(t, srv, nil)
	groupTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.official", Scope: c.cfg.AccountID, ID: "grp-1"},
		Kind:     "group",
	}
	privTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.official", Scope: c.cfg.AccountID, ID: "usr-1"},
		Kind:     "private",
	}
	chanTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "chan-1"},
		Kind:     "channel",
	}
	dmTarget := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "dm-1"},
		Kind:     "private",
	}

	// Offline check before runContext/ready are set.
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("offline")); !errors.Is(err, adapter.ErrOffline) {
		t.Fatalf("offline Send = %v, want ErrOffline", err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.mu.Lock()
	c.runContext = runCtx
	c.mu.Unlock()
	c.ready.Store(true)

	// Target & segment validation failures.
	for _, badTarget := range []adapter.Conversation{
		{Identity: adapter.Identity{Platform: "qq.official", Scope: "other-app", ID: "grp-1"}, Kind: "group"},
		{Identity: adapter.Identity{Platform: "qq.official", Scope: c.cfg.AccountID, ID: "ch-1"}, Kind: "channel"},
		{Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "grp-1"}, Kind: "group"},
		{Identity: adapter.Identity{Platform: "discord", Scope: c.cfg.AccountID, ID: "ch-1"}, Kind: "channel"},
	} {
		if _, err := c.Send(context.Background(), badTarget, adapter.Text("x")); !errors.Is(err, adapter.ErrUnsupported) {
			t.Fatalf("bad target %+v = %v, want ErrUnsupported", badTarget, err)
		}
	}

	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{}); err == nil || err.Error() != "QQ_MESSAGE_INVALID" {
		t.Fatalf("0 segments = %v, want QQ_MESSAGE_INVALID", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("   <@!123>  ")); err == nil || err.Error() != "QQ_MESSAGE_EMPTY" {
		t.Fatalf("mention-only stripped empty message = %v, want QQ_MESSAGE_EMPTY", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text(strings.Repeat("a", 16001))); err == nil || err.Error() != "QQ_TEXT_TOO_LONG" {
		t.Fatalf(">16000 text = %v, want QQ_TEXT_TOO_LONG", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{
			{Type: "image", Data: tinyPNG},
			{Type: "image", Data: tinyPNG},
		},
	}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("2 images = %v, want ErrUnsupported", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "reply", MessageID: "r1"}},
	}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("reply segment = %v, want ErrUnsupported", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "image", URL: "ftp://example.com/a.png"}},
	}); err == nil || err.Error() != "QQ_MEDIA_URL_INVALID" {
		t.Fatalf("ftp image URL = %v, want QQ_MEDIA_URL_INVALID", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "image", Data: tinyGIF}},
	}); err == nil || err.Error() != "QQ_IMAGE_FORMAT_UNSUPPORTED" {
		t.Fatalf("GIF image = %v, want QQ_IMAGE_FORMAT_UNSUPPORTED", err)
	}
	over5MiB := append(append([]byte{}, tinyPNG...), make([]byte, 5<<20)...)
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "image", Data: over5MiB}},
	}); err == nil || err.Error() != "QQ_IMAGE_TOO_LARGE" {
		t.Fatalf("5MiB+ PNG on qq.official = %v, want QQ_IMAGE_TOO_LARGE", err)
	}
	over16MiB := append(append([]byte{}, tinyPNG...), make([]byte, 16<<20)...)
	if _, err := c.Send(context.Background(), chanTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "image", Data: over16MiB}},
	}); err == nil || err.Error() != "QQ_IMAGE_TOO_LARGE" {
		t.Fatalf("16MiB+ PNG on qq.channel = %v, want QQ_IMAGE_TOO_LARGE", err)
	}

	// Unrecognized / expired ReplyTo rejected.
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		ReplyTo:  "missing-msg",
		Segments: []adapter.Segment{{Type: "text", Text: "reply"}},
	}); err == nil || err.Error() != "QQ_REPLY_EXPIRED_OR_UNRECOGNIZED" {
		t.Fatalf("unrecognized ReplyTo = %v, want QQ_REPLY_EXPIRED_OR_UNRECOGNIZED", err)
	}

	// Remember group incoming event to test passive replies, literal mention stripping, and mention rules.
	senderID := adapter.Identity{Platform: "qq.official", Scope: c.cfg.AccountID, ID: "sender-1"}
	otherID := adapter.Identity{Platform: "qq.official", Scope: c.cfg.AccountID, ID: "other-1"}
	c.remember(adapter.Event{
		ID:           "dedup-r1",
		MessageID:    "native-r1",
		OccurredAt:   time.Now().UTC(),
		Conversation: groupTarget,
		Sender:       adapter.Actor{Identity: senderID},
	})
	// Active mention or mentioning a different user on qq.official must be rejected.
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "text", Text: "hi"}, {Type: "mention", Target: &senderID}},
	}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("active qq.official mention = %v, want ErrUnsupported", err)
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		ReplyTo:  "native-r1",
		Segments: []adapter.Segment{{Type: "text", Text: "hi"}, {Type: "mention", Target: &otherID}},
	}); !errors.Is(err, adapter.ErrUnsupported) {
		t.Fatalf("passive qq.official mention of non-sender = %v, want ErrUnsupported", err)
	}

	// Valid passive reply mentioning the sender + literal mention stripped -> msg_seq 2!
	// (Note: the previous failed passive send incremented entry.sequence to 1; this send gets 2.)
	c.diagnostic("PRIOR_DIAGNOSTIC")
	receipt, err := c.Send(context.Background(), groupTarget, adapter.Message{
		ReplyTo: "native-r1",
		Segments: []adapter.Segment{
			{Type: "mention", Target: &senderID},
			{Type: "text", Text: "<@sender-1> Server online"},
		},
	})
	if err != nil || receipt.MessageID != "sent-msg-1" {
		t.Fatalf("valid qq.official passive reply = (%+v, %v)", receipt, err)
	}
	if c.Status().LastError != "" {
		t.Fatalf("expected successful Send to clear LastError, got %q", c.Status().LastError)
	}

	// Private qq.official binary PNG upload + rich-media message.
	if _, err := c.Send(context.Background(), privTarget, adapter.Message{
		Segments: []adapter.Segment{
			{Type: "text", Text: "inventory"},
			{Type: "image", Data: tinyPNG},
		},
	}); err != nil {
		t.Fatalf("qq.official private image Send failed: %v", err)
	}

	// Channel multipart JPEG upload with ReplyTo and mention.
	c.remember(adapter.Event{
		ID:           "ch-r1",
		OccurredAt:   time.Now().UTC(),
		Conversation: chanTarget,
		Sender:       adapter.Actor{Identity: adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "ch-u1"}},
	})
	chMention := adapter.Identity{Platform: "qq.channel", Scope: c.cfg.AccountID, ID: "ch-u2"}
	if _, err := c.Send(context.Background(), chanTarget, adapter.Message{
		ReplyTo: "ch-r1",
		Segments: []adapter.Segment{
			{Type: "mention", Target: &chMention},
			{Type: "text", Text: " look"},
			{Type: "image", Data: tinyJPG},
		},
	}); err != nil {
		t.Fatalf("qq.channel multipart Send failed: %v", err)
	}

	// Channel DM with URL image.
	if _, err := c.Send(context.Background(), dmTarget, adapter.Message{
		Segments: []adapter.Segment{
			{Type: "text", Text: "dm img"},
			{Type: "image", URL: "https://cdn.example.com/pic.png"},
		},
	}); err != nil {
		t.Fatalf("qq.channel DM URL image Send failed: %v", err)
	}

	mu.Lock()
	recorded := append([]recordedReq(nil), reqs...)
	mu.Unlock()
	if len(recorded) != 5 {
		t.Fatalf("HTTP request count = %d, want 5", len(recorded))
	}

	// Check 1: group passive reply.
	if recorded[0].Path != "/v2/groups/grp-1/messages" || recorded[0].Auth != "QQBot tok-send" || recorded[0].AppID != c.cfg.AccountID {
		t.Fatalf("req[0] header/path unexpected: %+v", recorded[0])
	}
	var gMsg map[string]any
	if err := json.Unmarshal(recorded[0].Body, &gMsg); err != nil {
		t.Fatal(err)
	}
	if gMsg["content"] != " Server online" || gMsg["msg_id"] != "native-r1" || gMsg["msg_type"] != float64(0) || gMsg["msg_seq"] != float64(2) {
		t.Fatalf("unexpected group message body: %v", gMsg)
	}

	// Check 2 & 3: private upload (/files with srv_send_msg=false) -> /messages with msg_type=7.
	if recorded[1].Path != "/v2/users/usr-1/files" || recorded[2].Path != "/v2/users/usr-1/messages" {
		t.Fatalf("unexpected private upload paths: %s -> %s", recorded[1].Path, recorded[2].Path)
	}
	var uploadReq map[string]any
	if err := json.Unmarshal(recorded[1].Body, &uploadReq); err != nil {
		t.Fatal(err)
	}
	if uploadReq["srv_send_msg"] != false || uploadReq["file_type"] != float64(1) || uploadReq["file_name"] != "ultra.png" || uploadReq["file_data"] != base64.StdEncoding.EncodeToString(tinyPNG) {
		t.Fatalf("unexpected upload payload: %v", uploadReq)
	}
	var privMsg map[string]any
	if err := json.Unmarshal(recorded[2].Body, &privMsg); err != nil {
		t.Fatal(err)
	}
	if privMsg["msg_type"] != float64(7) || privMsg["media"].(map[string]any)["file_info"] != "fi-123" {
		t.Fatalf("unexpected rich media payload: %v", privMsg)
	}

	// Check 4: channel multipart JPEG upload.
	if recorded[3].Path != "/channels/chan-1/messages" {
		t.Fatalf("req[3] path = %q, want /channels/chan-1/messages", recorded[3].Path)
	}
	mediaType, params, err := mime.ParseMediaType(recorded[3].ContentType)
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("req[3] Content-Type = %q (%v)", recorded[3].ContentType, err)
	}
	mr := multipart.NewReader(bytes.NewReader(recorded[3].Body), params["boundary"])
	parts := map[string]string{}
	var fileName string
	var fileBytes []byte
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		if p.FormName() == "file_image" {
			fileName = p.FileName()
			fileBytes = b
		} else {
			parts[p.FormName()] = string(b)
		}
	}
	if parts["content"] != "<@ch-u2> look" || parts["msg_id"] != "ch-r1" || fileName != "ultra.jpg" || !bytes.Equal(fileBytes, tinyJPG) {
		t.Fatalf("unexpected multipart fields: parts=%v fileName=%q len=%d", parts, fileName, len(fileBytes))
	}

	// Check 5: channel DM JSON image URL.
	if recorded[4].Path != "/dms/dm-1/messages" || !strings.Contains(string(recorded[4].Body), `"image":"https://cdn.example.com/pic.png"`) {
		t.Fatalf("unexpected DM request: path=%q body=%s", recorded[4].Path, recorded[4].Body)
	}

	// Missing file_info fails with QQ_MEDIA_UPLOAD_INVALID before /messages POST.
	mu.Lock()
	omitFileInfo = true
	beforeCount := len(reqs)
	mu.Unlock()
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		Segments: []adapter.Segment{{Type: "image", URL: "https://cdn.example.com/a.png"}},
	}); err == nil || err.Error() != "QQ_MEDIA_UPLOAD_INVALID" {
		t.Fatalf("missing file_info = %v, want QQ_MEDIA_UPLOAD_INVALID", err)
	}
	mu.Lock()
	if len(reqs) != beforeCount+1 {
		mu.Unlock()
		t.Fatalf("expected only /files POST when file_info missing, got %d extra requests", len(reqs)-beforeCount)
	}
	omitFileInfo = false
	omitReceiptID = true
	mu.Unlock()

	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("missing id")); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("missing receipt id = %v, want ErrUnknownResult", err)
	}

	// Sequence overflow returns ErrBusy.
	c.mu.Lock()
	c.replies[groupTarget.Key()+"\x1fnative-r1"].sequence = ^uint32(0)
	c.mu.Unlock()
	if _, err := c.Send(context.Background(), groupTarget, adapter.Message{
		ReplyTo:  "native-r1",
		Segments: []adapter.Segment{{Type: "text", Text: "overflow"}},
	}); !errors.Is(err, adapter.ErrBusy) {
		t.Fatalf("msg_seq overflow = %v, want ErrBusy", err)
	}

	// Rate limit retryAfter and full capacity return ErrBusy.
	c.mu.Lock()
	c.retryAfter = time.Now().Add(time.Minute)
	c.mu.Unlock()
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("throttled")); !errors.Is(err, adapter.ErrBusy) {
		t.Fatalf("retryAfter active = %v, want ErrBusy", err)
	}
	c.mu.Lock()
	c.retryAfter = time.Time{}
	c.mu.Unlock()
	for range cap(c.capacity) {
		c.capacity <- struct{}{}
	}
	if _, err := c.Send(context.Background(), groupTarget, adapter.Text("full")); !errors.Is(err, adapter.ErrBusy) {
		t.Fatalf("full capacity = %v, want ErrBusy", err)
	}
}

func TestGatewayProtocolErrorsAndCloseCodes(t *testing.T) {
	if !gatewayHost("127.0.0.1", "127.0.0.1") || !gatewayHost("api.bot.qq.com", "127.0.0.1") || !gatewayHost("api.sgroup.qq.com", "127.0.0.1") || !gatewayHost("sandbox.api.sgroup.qq.com", "127.0.0.1") {
		t.Fatal("expected official and API gateway hosts to be allowed")
	}
	if gatewayHost("evil.example.com", "127.0.0.1") {
		t.Fatal("expected untrusted gateway host to be rejected")
	}

	// Gateway close code handling matrix.
	rawMatrix, err := New(baseQQConfig(productionAPI))
	if err != nil {
		t.Fatal(err)
	}
	c := rawMatrix.(*Client)
	c.sessionID, c.sequence = "sess-1", ptrInt64(42)
	c.token, c.expires = "tok", time.Now().Add(time.Hour)

	// 4004 invalidates token while preserving session/not fatal.
	err4004 := c.gatewayFailure(websocket.CloseError{Code: 4004, Reason: "auth"})
	var ge *gatewayError
	if !errors.As(err4004, &ge) || ge.fatal || ge.code != 4004 || errorCode(err4004) != "QQ_GATEWAY_4004" {
		t.Fatalf("4004 handling unexpected: %v", err4004)
	}
	c.tokenMu.Lock()
	tokenInvalidated := c.expires.IsZero()
	c.tokenMu.Unlock()
	if !tokenInvalidated || c.sessionID != "sess-1" {
		t.Fatalf("4004 should invalidate token and preserve sessionID, got expired=%v session=%q", tokenInvalidated, c.sessionID)
	}

	// 4008 and 4009 preserve session for Resume.
	for _, code := range []websocket.StatusCode{4008, 4009} {
		err := c.gatewayFailure(websocket.CloseError{Code: code})
		if !errors.As(err, &ge) || ge.fatal || c.sessionID != "sess-1" || c.sequence == nil {
			t.Fatalf("close code %d should preserve session for resume", code)
		}
	}

	// Fatal codes.
	for _, code := range []websocket.StatusCode{4001, 4002, 4010, 4011, 4012, 4013, 4014, 4914, 4915} {
		err := c.gatewayFailure(websocket.CloseError{Code: code})
		if !errors.As(err, &ge) || !ge.fatal {
			t.Fatalf("close code %d should be fatal, got %+v", code, err)
		}
	}

	// Session-clearing codes (4006, 4007, 4900..4913).
	for _, code := range []websocket.StatusCode{4006, 4007, 4900, 4913} {
		c.sessionID, c.sequence = "sess-x", ptrInt64(9)
		err := c.gatewayFailure(websocket.CloseError{Code: code})
		if !errors.As(err, &ge) || ge.fatal || c.sessionID != "" || c.sequence != nil {
			t.Fatalf("close code %d should clear session without being fatal", code)
		}
	}

	// Direct connect() failure cases on a fast local TLS server.
	var (
		mu          sync.Mutex
		gatewayURL  string
		wsScenario  func(context.Context, *websocket.Conn)
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			_, _ = w.Write([]byte(`{"access_token":"tok-gw","expires_in":7200}`))
		case "/gateway":
			mu.Lock()
			u := gatewayURL
			mu.Unlock()
			_, _ = w.Write([]byte(`{"url":` + mustJSON(t, u) + `}`))
		case "/ws":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			mu.Lock()
			fn := wsScenario
			mu.Unlock()
			if fn != nil {
				fn(r.Context(), conn)
			}
		}
	}))
	defer srv.Close()

	gwClient := newTestClientWithServer(t, srv, nil)
	wsAddr := "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/ws"

	// Invalid /gateway URLs.
	for _, badGW := range []string{
		"ws://" + strings.TrimPrefix(srv.URL, "https://") + "/ws",
		"https://" + strings.TrimPrefix(srv.URL, "https://") + "/ws",
		"wss://evil.example.com/ws",
		wsAddr + "?v=10",
	} {
		mu.Lock()
		gatewayURL = badGW
		mu.Unlock()
		if err := gwClient.connect(context.Background(), func(context.Context, adapter.Event) error { return nil }); err == nil || err.Error() != "QQ_GATEWAY_INVALID" {
			t.Fatalf("gateway URL %q = %v, want QQ_GATEWAY_INVALID", badGW, err)
		}
	}

	mu.Lock()
	gatewayURL = wsAddr
	mu.Unlock()

	scenarios := []struct {
		name    string
		wantErr string
		setup   func(*Client)
		fn      func(context.Context, *websocket.Conn)
		verify  func(*testing.T, *Client)
	}{
		{
			name:    "invalid hello interval",
			wantErr: "QQ_HELLO_INVALID",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":100}}`))
			},
		},
		{
			name:    "dispatch before READY",
			wantErr: "QQ_DISPATCH_BEFORE_LOGIN",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx) // Identify
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"GROUP_AT_MESSAGE_CREATE","s":1,"d":{}}`))
			},
		},
		{
			name:    "invalid READY payload",
			wantErr: "QQ_READY_INVALID",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"READY","d":{"session_id":"","user":{"id":"b1"}}}`))
			},
		},
		{
			name:    "binary frame after hello",
			wantErr: "QQ_BINARY_FRAME",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3})
			},
		},
		{
			name:    "malformed JSON frame",
			wantErr: "QQ_FRAME_INVALID",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{bad`))
			},
		},
		{
			name:    "op 7 reconnect requested",
			wantErr: "QQ_RECONNECT_REQUESTED",
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":7}`))
			},
		},
		{
			name:    "op 9 non-resumable clears session",
			wantErr: "QQ_INVALID_SESSION",
			setup:   func(cl *Client) { cl.sessionID, cl.sequence = "old-s", ptrInt64(7) },
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":9,"d":false}`))
			},
			verify: func(t *testing.T, cl *Client) {
				if cl.sessionID != "" || cl.sequence != nil {
					t.Fatalf("expected non-resumable Op 9 to clear session, got %q / %v", cl.sessionID, cl.sequence)
				}
			},
		},
		{
			name:    "op 9 resumable preserves session",
			wantErr: "QQ_INVALID_SESSION",
			setup:   func(cl *Client) { cl.sessionID, cl.sequence = "keep-s", ptrInt64(8) },
			fn: func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":5000}}`))
				_, _, _ = conn.Read(ctx)
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":9,"d":true}`))
			},
			verify: func(t *testing.T, cl *Client) {
				if cl.sessionID != "keep-s" || cl.sequence == nil || *cl.sequence != 8 {
					t.Fatalf("expected resumable Op 9 to preserve session, got %q / %v", cl.sessionID, cl.sequence)
				}
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			gwClient.ready.Store(false)
			gwClient.sessionID, gwClient.sequence = "", nil
			if sc.setup != nil {
				sc.setup(gwClient)
			}
			mu.Lock()
			wsScenario = sc.fn
			mu.Unlock()
			err := gwClient.connect(context.Background(), func(context.Context, adapter.Event) error { return nil })
			if err == nil || err.Error() != sc.wantErr {
				t.Fatalf("connect() = %v, want %q", err, sc.wantErr)
			}
			if sc.verify != nil {
				sc.verify(t, gwClient)
			}
		})
	}
}

func TestRunIdentifyHeartbeatResumeAndFatalClose(t *testing.T) {
	var (
		mu              sync.Mutex
		attempt         int
		identifyTokens  []string
		resumePayloads  []map[string]any
		heartbeatSeqs   []*int64
	)

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			_, _ = w.Write([]byte(`{"access_token":"tok-gw","expires_in":7200}`))
		case "/gateway":
			_, _ = w.Write([]byte(`{"url":` + mustJSON(t, "wss://"+strings.TrimPrefix(srv.URL, "https://")+"/ws") + `}`))
		case "/ws":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			ctx := r.Context()

			mu.Lock()
			attempt++
			curAttempt := attempt
			mu.Unlock()

			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":10,"d":{"heartbeat_interval":60000}}`))
			_, rawFrame, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var clientMsg payload
			if json.Unmarshal(rawFrame, &clientMsg) != nil {
				return
			}
			if curAttempt == 1 {
				if clientMsg.Op != 2 {
					t.Errorf("attempt 1 op = %d, want 2 (Identify)", clientMsg.Op)
					return
				}
				var idData struct {
					Token   string `json:"token"`
					Intents uint64 `json:"intents"`
					Shard   []int  `json:"shard"`
				}
				_ = json.Unmarshal(clientMsg.D, &idData)
				mu.Lock()
				identifyTokens = append(identifyTokens, idData.Token)
				mu.Unlock()

				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"READY","s":1,"d":{"session_id":"sess-resume-1","user":{"id":"bot-u1"}}}`))
				// Send event s=2 (accepted), then request immediate Op 1 heartbeat and verify sequence=2.
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"GROUP_AT_MESSAGE_CREATE","s":2,"d":{"id":"msg-ok","group_openid":"grp-1","content":"hello","timestamp":"2026-11-29T12:00:00Z","author":{"id":"u-1"}}}`))
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":1}`))

				_, hbRaw, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var hb payload
				if json.Unmarshal(hbRaw, &hb) == nil && hb.Op == 1 {
					var seq *int64
					_ = json.Unmarshal(hb.D, &seq)
					mu.Lock()
					heartbeatSeqs = append(heartbeatSeqs, seq)
					mu.Unlock()
				}
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":11}`))
				// Send event s=3 which sink rejects with ErrBusy -> client must preserve cursor=2 and reconnect!
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"GROUP_AT_MESSAGE_CREATE","s":3,"d":{"id":"msg-busy","group_openid":"grp-1","content":"retry-me","timestamp":"2026-11-29T12:00:01Z","author":{"id":"u-1"}}}`))
				<-ctx.Done()
				return
			}

			// Attempt 2: client must Resume with session_id="sess-resume-1" and seq=2.
			if clientMsg.Op != 6 {
				t.Errorf("attempt 2 op = %d, want 6 (Resume)", clientMsg.Op)
				return
			}
			var resData map[string]any
			_ = json.Unmarshal(clientMsg.D, &resData)
			mu.Lock()
			resumePayloads = append(resumePayloads, resData)
			mu.Unlock()

			// Replay event s=3 BEFORE sending RESUMED, then send RESUMED, then close fatally with 4014.
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"GROUP_AT_MESSAGE_CREATE","s":3,"d":{"id":"msg-busy","group_openid":"grp-1","content":"retry-me","timestamp":"2026-11-29T12:00:01Z","author":{"id":"u-1"}}}`))
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"op":0,"t":"RESUMED","s":4,"d":{}}`))
			_ = conn.Close(4014, "disallowed intents")
		}
	}))
	defer srv.Close()

	c := newTestClientWithServer(t, srv, nil)

	// Guard checks on Run.
	if err := c.Run(context.Background(), nil); err == nil {
		t.Fatal("Run(nil sink) unexpectedly succeeded")
	}

	var (
		evMu      sync.Mutex
		delivered []string
		rejected  bool
	)
	sink := func(_ context.Context, ev adapter.Event) error {
		evMu.Lock()
		defer evMu.Unlock()
		if ev.ID == "msg-busy" && !rejected {
			rejected = true
			return adapter.ErrBusy
		}
		delivered = append(delivered, ev.ID)
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	runDone := make(chan error, 1)
	go func() { runDone <- c.Run(ctx, sink) }()

	// Concurrent Run check while active.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.running.Load() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := c.Run(context.Background(), sink); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("concurrent Run = %v, want already running error", err)
	}

	err := <-runDone
	var ge *gatewayError
	if !errors.As(err, &ge) || !ge.fatal || ge.code != 4014 {
		t.Fatalf("Run finished with %v, want fatal gatewayError 4014", err)
	}
	st := c.Status()
	if st.State != "failed" || st.LastError != "QQ_GATEWAY_4014" || st.Dropped != 1 {
		t.Fatalf("final status = %+v, want failed / QQ_GATEWAY_4014 / Dropped=1", st)
	}

	evMu.Lock()
	gotDelivered := append([]string(nil), delivered...)
	evMu.Unlock()
	if !slices.Equal(gotDelivered, []string{"msg-ok", "msg-busy"}) {
		t.Fatalf("delivered events = %v, want [msg-ok msg-busy]", gotDelivered)
	}

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(identifyTokens, []string{"QQBot tok-gw"}) {
		t.Fatalf("identifyTokens = %v, want [QQBot tok-gw]", identifyTokens)
	}
	if len(heartbeatSeqs) != 1 || heartbeatSeqs[0] == nil || *heartbeatSeqs[0] != 2 {
		t.Fatalf("heartbeat sequence = %v, want 2", heartbeatSeqs)
	}
	if len(resumePayloads) != 1 || resumePayloads[0]["session_id"] != "sess-resume-1" || resumePayloads[0]["seq"] != float64(2) || resumePayloads[0]["token"] != "QQBot tok-gw" {
		t.Fatalf("resumePayloads = %+v, want session_id=sess-resume-1 seq=2", resumePayloads)
	}
}

func ptrInt64(v int64) *int64 { return &v }

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
