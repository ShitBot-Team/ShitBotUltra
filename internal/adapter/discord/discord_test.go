package discord

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func TestValidateConfig(t *testing.T) {
	base := adapter.Config{
		ID:        "dc-main",
		AccountID: "123456789012345678",
	}
	if err := ValidateConfig(base); err != nil {
		t.Fatalf("expected valid default discord config, got %v", err)
	}

	badID := base
	badID.AccountID = "not-a-snowflake"
	if ValidateConfig(badID) == nil {
		t.Fatal("expected invalid snowflake account ID to fail")
	}

	badOpt := base
	badOpt.Options = json.RawMessage(`{"unknown_field": true}`)
	if ValidateConfig(badOpt) == nil {
		t.Fatal("expected unknown option field to fail")
	}

	badShard := base
	badShard.Options = json.RawMessage(`{"shard":[2,2]}`)
	if ValidateConfig(badShard) == nil {
		t.Fatal("expected invalid shard bounds to fail")
	}

	badEndpoint := base
	badEndpoint.Endpoint = "http://discord.com"
	if ValidateConfig(badEndpoint) == nil {
		t.Fatal("expected non-HTTPS endpoint to fail")
	}
}

func TestDecodeEvent(t *testing.T) {
	cfg := adapter.Config{ID: "dc-main", AccountID: "111222333444555666"}
	now := time.Now().UTC().Format(time.RFC3339Nano)

	channelFrame := payload{
		T: "MESSAGE_CREATE",
		D: json.RawMessage(`{
			"id":"999000111222333",
			"channel_id":"888000111222333",
			"guild_id":"777000111222333",
			"type":0,
			"content":"<@111222333444555666> /online",
			"timestamp":"` + now + `",
			"author":{"id":"555000111222333","username":"steve","global_name":"Steve","bot":false},
			"member":{"nick":"BuilderSteve","permissions":"8"},
			"attachments":[{"url":"https://cdn.discordapp.com/attachments/1/2/a.png","content_type":"image/png"}]
		}`),
	}
	ev, ok := decodeEvent(cfg, "111222333444555666", channelFrame)
	if !ok {
		t.Fatal("expected valid channel MESSAGE_CREATE to decode")
	}
	if ev.Conversation.Platform != "discord" || ev.Conversation.Scope != cfg.AccountID || ev.Conversation.Kind != "channel" || ev.Conversation.ID != "888000111222333" {
		t.Fatalf("unexpected conversation: %+v", ev.Conversation)
	}
	if ev.Sender.DisplayName != "BuilderSteve" || len(ev.Sender.Roles) == 0 || ev.Sender.Roles[0] != "moderator" {
		t.Fatalf("unexpected sender: %+v", ev.Sender)
	}
	if ev.Message.PlainText() != "/online" || len(ev.Message.Segments) != 2 || ev.Message.Segments[1].Type != "image" {
		t.Fatalf("unexpected message segments: %+v", ev.Message.Segments)
	}

	dmFrame := payload{
		T: "MESSAGE_CREATE",
		D: json.RawMessage(`{
			"id":"999000111222334",
			"channel_id":"666000111222333",
			"type":0,
			"content":"hello",
			"timestamp":"` + now + `",
			"author":{"id":"555000111222333","username":"alex","bot":false}
		}`),
	}
	dm, ok := decodeEvent(cfg, "111222333444555666", dmFrame)
	if !ok || dm.Conversation.Kind != "private" || dm.Conversation.ID != "666000111222333" {
		t.Fatalf("expected DM event, got ok=%v conv=%+v", ok, dm.Conversation)
	}

	botFrame := payload{
		T: "MESSAGE_CREATE",
		D: json.RawMessage(`{
			"id":"999000111222335",
			"channel_id":"666000111222333",
			"type":0,
			"content":"ignored",
			"timestamp":"` + now + `",
			"author":{"id":"444000111222333","username":"otherbot","bot":true}
		}`),
	}
	if _, ok := decodeEvent(cfg, "111222333444555666", botFrame); ok {
		t.Fatal("expected bot author event to be ignored")
	}
}

func TestSendAndErrorHandling(t *testing.T) {
	var authHeader, lastPath, lastBody string
	statusCode := http.StatusOK
	responseBody := `{"id":"100200300400500600"}`

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		lastPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		lastBody = string(b)
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(responseBody))
	}))
	defer srv.Close()

	cfg := adapter.Config{
		ID:        "dc-main",
		AccountID: "111222333444555666",
		Endpoint:  srv.URL,
		Token:     "test-bot-token",
	}
	raw, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	client := raw.(*Client)
	client.http = srv.Client()

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.mu.Lock()
	client.runContext = runCtx
	client.mu.Unlock()
	client.ready.Store(true)

	target := adapter.Conversation{
		Identity: adapter.Identity{Platform: "discord", Scope: cfg.AccountID, ID: "888000111222333"},
		Kind:     "channel",
	}
	client.remember(adapter.Event{
		ID:           "msg-1",
		MessageID:    "msg-1",
		Conversation: target,
		OccurredAt:   time.Now().UTC(),
	})

	msg := adapter.Message{
		ReplyTo:  "msg-1",
		Segments: []adapter.Segment{{Type: "text", Text: "Server online"}},
	}
	receipt, err := client.Send(context.Background(), target, msg)
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if receipt.MessageID != "100200300400500600" {
		t.Fatalf("unexpected receipt ID: %s", receipt.MessageID)
	}
	if authHeader != "Bot test-bot-token" || lastPath != "/api/v10/channels/888000111222333/messages" || !strings.Contains(lastBody, `"message_id":"msg-1"`) {
		t.Fatalf("unexpected outgoing HTTP request: auth=%q path=%q body=%s", authHeader, lastPath, lastBody)
	}

	if _, err := client.Send(context.Background(), target, adapter.Message{ReplyTo: "unknown-id", Segments: []adapter.Segment{{Type: "text", Text: "x"}}}); err == nil {
		t.Fatal("expected unrecognized reply ID to fail")
	}

	statusCode = http.StatusInternalServerError
	if _, err := client.Send(context.Background(), target, adapter.Text("fail 500")); !errors.Is(err, adapter.ErrUnknownResult) {
		t.Fatalf("expected HTTP 500 on POST to yield ErrUnknownResult, got %v", err)
	}
}

func TestIdentifyPayloadUsesRuntimeOS(t *testing.T) {
	raw, err := New(adapter.Config{
		ID:        "dc-main",
		AccountID: "111222333444555666",
		Token:     "test-bot-token",
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	client := raw.(*Client)
	props, ok := client.identifyData()["properties"].(map[string]string)
	if !ok {
		t.Fatalf("expected properties map, got %T", client.identifyData()["properties"])
	}
	if props["os"] != runtime.GOOS {
		t.Fatalf("identify properties.os = %q, want %q", props["os"], runtime.GOOS)
	}
}
