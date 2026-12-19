package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/coder/websocket"
)

func startFakeAdminSMTP(t *testing.T) (host string, port int, captured func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	var mu sync.Mutex
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				writeLine := func(s string) { _, _ = fmt.Fprintf(c, "%s\r\n", s) }
				writeLine("220 127.0.0.1 ESMTP ready")
				inData := false
				var body strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					trimmed := strings.TrimRight(line, "\r\n")
					if inData {
						if trimmed == "." {
							inData = false
							mu.Lock()
							messages = append(messages, body.String())
							mu.Unlock()
							body.Reset()
							writeLine("250 2.0.0 OK")
							continue
						}
						body.WriteString(trimmed + "\n")
						continue
					}
					upper := strings.ToUpper(trimmed)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						writeLine("250-127.0.0.1")
						writeLine("250 AUTH PLAIN LOGIN")
					case strings.HasPrefix(upper, "AUTH PLAIN"):
						writeLine("235 2.7.0 Authentication successful")
					case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
						writeLine("250 2.1.5 Ok")
					case upper == "DATA":
						inData = true
						writeLine("354 End data with <CR><LF>.<CR><LF>")
					case upper == "NOOP":
						writeLine("250 2.0.0 Ok")
					case upper == "QUIT":
						writeLine("221 2.0.0 Bye")
						return
					default:
						writeLine("250 Ok")
					}
				}
			}(conn)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(messages)
	}
}

func TestAdminPasswordResetEndpointsAndSMTP(t *testing.T) {
	smtpHost, smtpPort, captured := startFakeAdminSMTP(t)
	var nodeTok string
	var nodeCfg config.Node
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		nodeTok = strings.Repeat("n", 32)
		if err := securefs.AtomicWrite(dir+"/secrets/survival.token", []byte(nodeTok+"\n")); err != nil {
			t.Fatal(err)
		}
		nodeCfg = config.Node{
			ID:               "survival",
			NetworkID:        "main",
			ServerID:         "survival",
			Token:            "file:survival.token",
			IdentityMode:     "offline",
			SessionAuthority: true,
			Actions:          []string{"password.reset", "password.change"},
		}
		cfg.Nodes = []config.Node{nodeCfg}
		cfg.PasswordReset = config.PasswordResetConfig{
			Enabled:                 true,
			CooldownSeconds:         30,
			TemporaryPasswordLength: 10,
			AllowCustomPassword:     true,
			RequireForceChange:      true,
			DeliveryMode:            "admin",
			ExecutionMode:           "bridge",
			CommandTemplate:         "authme password {player} {password}",
			SMTP: config.SMTPConfig{
				Enabled:     true,
				Host:        smtpHost,
				Port:        smtpPort,
				Security:    "none",
				Username:    "bot@example.com",
				FromAddress: "bot@example.com",
				FromName:    "Ultra",
			},
		}
	})

	// Connect fake MC node supporting password.reset.
	hubSrv := httptest.NewServer(env.engine.Hub)
	defer hubSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(hubSrv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-SBU-Client":  {"sbu-test"},
			"X-SBU-Node-ID": {nodeCfg.ID},
			"Authorization": {"Bearer " + nodeTok},
		},
	})
	if err != nil {
		t.Fatalf("hub dial: %v", err)
	}
	defer conn.CloseNow()

	helloPayload, _ := json.Marshal(bridge.Hello{
		ProtocolVersion:  bridge.Version,
		AdapterVersion:   "1.0.0",
		NodeID:           nodeCfg.ID,
		NetworkID:        nodeCfg.NetworkID,
		ServerID:         nodeCfg.ServerID,
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           "boot-1",
		Capabilities:     []string{"password.reset", "password.change"},
	})
	helloEnv, _ := json.Marshal(bridge.Envelope{
		ProtocolVersion: bridge.Version,
		SBU:             "sbu-bridge-v1",
		Kind:            "control",
		Type:            "hello",
		MessageID:       securefs.ID(),
		NodeID:          nodeCfg.ID,
		BootID:          "boot-1",
		Sequence:        0,
		OccurredAt:      time.Now().UTC(),
		Payload:         helloPayload,
	})
	if err := conn.Write(ctx, websocket.MessageText, helloEnv); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}
	go func() {
		seq := uint64(1)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var reqEnv bridge.Envelope
			if json.Unmarshal(data, &reqEnv) != nil || reqEnv.Kind != "request" {
				continue
			}
			rawRes, _ := json.Marshal(bridge.PasswordOperationResult{
				Player:             bridge.Player{Name: "Steve", IdentityMode: "offline"},
				Accepted:           true,
				Plugin:             "AuthMe",
				ForceChangeApplied: true,
				Message:            "ok",
			})
			respEnv, _ := json.Marshal(bridge.Envelope{
				ProtocolVersion: bridge.Version,
				SBU:             "sbu-bridge-v1",
				Kind:            "response",
				Type:            reqEnv.Type,
				MessageID:       securefs.ID(),
				RequestID:       reqEnv.RequestID,
				NodeID:          nodeCfg.ID,
				BootID:          "boot-1",
				Sequence:        seq,
				OccurredAt:      time.Now().UTC(),
				Payload:         rawRes,
			})
			seq++
			_ = conn.Write(ctx, websocket.MessageText, respEnv)
		}
	}()

	// 1. Create a 16-char SMTP secret via /api/v1/secrets (*.smtp).
	recSec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/secrets", config.DefaultAdminToken, "", map[string]string{
		"name":  "qq.smtp",
		"value": "abcdefghijklmnop",
	})
	if recSec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for 16-char *.smtp secret, got %d: %s", recSec.Code, recSec.Body.String())
	}

	// 2. Test SMTP endpoint.
	recSMTP := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/password-resets/test-smtp", config.DefaultAdminToken, "", map[string]any{
		"host":           smtpHost,
		"port":           smtpPort,
		"security":       "none",
		"username":       "bot@example.com",
		"password_ref":   "file:qq.smtp",
		"from_address":   "bot@example.com",
		"from_name":      "Ultra",
		"test_recipient": "player@example.com",
	})
	if recSMTP.Code != http.StatusOK {
		t.Fatalf("expected 200 from test-smtp, got %d: %s", recSMTP.Code, recSMTP.Body.String())
	}
	if got := len(captured()); got != 1 {
		t.Fatalf("expected 1 test email delivered to fake SMTP, got %d", got)
	}

	// 3. Set recovery email and verify list.
	recEmail := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/password-resets/emails", config.DefaultAdminToken, "", map[string]string{
		"network_id":  "main",
		"player_name": "Steve",
		"email":       "steve@example.com",
	})
	if recEmail.Code != http.StatusOK {
		t.Fatalf("PUT email failed: %d %s", recEmail.Code, recEmail.Body.String())
	}
	recListEmails := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/password-resets/emails?network_id=main", config.DefaultAdminToken, "", nil)
	if recListEmails.Code != http.StatusOK || !strings.Contains(recListEmails.Body.String(), "steve@example.com") {
		t.Fatalf("GET emails unexpected: %d %s", recListEmails.Code, recListEmails.Body.String())
	}

	// 4. Trigger admin reset -> returns generated temporary password and persists audit record (without password).
	recReset := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/password-resets", config.DefaultAdminToken, "", map[string]any{
		"network_id":    "main",
		"player_name":   "Steve",
		"delivery_mode": "admin",
	})
	if recReset.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/password-resets failed: %d %s", recReset.Code, recReset.Body.String())
	}
	var outcome struct {
		GeneratedPassword string `json:"generated_password"`
		Plugin            string `json:"plugin"`
	}
	if err := json.Unmarshal(recReset.Body.Bytes(), &outcome); err != nil || len(outcome.GeneratedPassword) != 10 || outcome.Plugin != "AuthMe" {
		t.Fatalf("unexpected reset outcome: %s (err=%v)", recReset.Body.String(), err)
	}

	recAudit := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/password-resets?network_id=main", config.DefaultAdminToken, "", nil)
	if recAudit.Code != http.StatusOK || !strings.Contains(recAudit.Body.String(), "Steve") || strings.Contains(recAudit.Body.String(), outcome.GeneratedPassword) {
		t.Fatalf("audit endpoint unexpected or leaked password: %d %s", recAudit.Code, recAudit.Body.String())
	}
}

func TestAdminPasswordResetResolvesUnboundOnlinePlayerUUID(t *testing.T) {
	var nodeTok string
	var nodeCfg config.Node
	const steveUUID = "12345678-1234-5678-1234-567812345678"
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		nodeTok = strings.Repeat("u", 32)
		if err := securefs.AtomicWrite(dir+"/secrets/online.token", []byte(nodeTok+"\n")); err != nil {
			t.Fatal(err)
		}
		nodeCfg = config.Node{
			ID:               "survival-online",
			NetworkID:        "main",
			ServerID:         "survival",
			Token:            "file:online.token",
			IdentityMode:     "online",
			SessionAuthority: true,
			Actions:          []string{"password.reset"},
		}
		cfg.Nodes = []config.Node{nodeCfg}
		cfg.PasswordReset = config.PasswordResetConfig{
			Enabled:       true,
			DeliveryMode:  "admin",
			ExecutionMode: "bridge",
		}
	})

	// Seed player_stats with Steve's UUID without creating a binding record.
	nowMs := time.Now().UnixMilli()
	if _, err := env.engine.DB.ExecContext(context.Background(),
		`INSERT INTO player_stats(network_id, player_name, player_uuid, identity_mode, total_seconds, session_started_at, last_seen_at, node_id, boot_id)
		 VALUES(?,?,?,?,0,?,?,?,?)`,
		"main", "Steve", steveUUID, "online", nowMs, nowMs, nodeCfg.ID, "boot-online"); err != nil {
		t.Fatal(err)
	}

	hubSrv := httptest.NewServer(env.engine.Hub)
	defer hubSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(hubSrv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-SBU-Client":  {"sbu-test"},
			"X-SBU-Node-ID": {nodeCfg.ID},
			"Authorization": {"Bearer " + nodeTok},
		},
	})
	if err != nil {
		t.Fatalf("hub dial: %v", err)
	}
	defer conn.CloseNow()

	helloPayload, _ := json.Marshal(bridge.Hello{
		ProtocolVersion:  bridge.Version,
		AdapterVersion:   "1.0.0",
		NodeID:           nodeCfg.ID,
		NetworkID:        nodeCfg.NetworkID,
		ServerID:         nodeCfg.ServerID,
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           "boot-online",
		Capabilities:     []string{"password.reset"},
	})
	helloEnv, _ := json.Marshal(bridge.Envelope{
		ProtocolVersion: bridge.Version,
		SBU:             "sbu-bridge-v1",
		Kind:            "control",
		Type:            "hello",
		MessageID:       securefs.ID(),
		NodeID:          nodeCfg.ID,
		BootID:          "boot-online",
		Sequence:        0,
		OccurredAt:      time.Now().UTC(),
		Payload:         helloPayload,
	})
	if err := conn.Write(ctx, websocket.MessageText, helloEnv); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatal(err)
	}

	gotUUID := make(chan string, 1)
	go func() {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var reqEnv bridge.Envelope
		if json.Unmarshal(data, &reqEnv) != nil || reqEnv.Kind != "request" {
			return
		}
		var req bridge.PasswordResetRequest
		_ = json.Unmarshal(reqEnv.Payload, &req)
		gotUUID <- req.Player.UUID
		rawRes, _ := json.Marshal(bridge.PasswordOperationResult{
			Player:   req.Player,
			Accepted: true,
			Plugin:   "AuthMe",
		})
		respEnv, _ := json.Marshal(bridge.Envelope{
			ProtocolVersion: bridge.Version,
			SBU:             "sbu-bridge-v1",
			Kind:            "response",
			Type:            reqEnv.Type,
			MessageID:       securefs.ID(),
			RequestID:       reqEnv.RequestID,
			NodeID:          nodeCfg.ID,
			BootID:          "boot-online",
			Sequence:        1,
			OccurredAt:      time.Now().UTC(),
			Payload:         rawRes,
		})
		_ = conn.Write(ctx, websocket.MessageText, respEnv)
	}()

	rec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/password-resets", config.DefaultAdminToken, "", map[string]any{
		"network_id":    "main",
		"player_name":   "Steve",
		"delivery_mode": "admin",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for unbound online player reset, got %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case u := <-gotUUID:
		if u != steveUUID {
			t.Fatalf("forwarded player UUID = %q, want %q", u, steveUUID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for forwarded password.reset request")
	}
}
