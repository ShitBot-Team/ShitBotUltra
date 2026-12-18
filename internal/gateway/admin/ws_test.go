package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/coder/websocket"
)

func TestAdminWebSocketStream(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	defer env.engine.Close()

	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = New(env.engine, func() any {
		return map[string]any{"component": "shitbotteam.ultra.core"}
	}, srv.Listener.Addr().String())
	srv.Start()
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Missing or invalid sbu header/query must be rejected with 400 before auth/loopback check.
	_, resp, err := websocket.Dial(ctx, wsURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for ws dial missing sbu, got err=%v resp=%v", err, resp)
	}
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=invalid_tag", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for ws dial invalid sbu, got err=%v resp=%v", err, resp)
	}

	// Loopback ws dial with wrong Bearer token must still be rejected with 401.
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-test", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer wrong-token"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for loopback ws dial with wrong token, got err=%v resp=%v", err, resp)
	}

	// Loopback ws dial with ?sbu=sbu-test and NO token succeeds (browser WebSocket client).
	connNoTok, _, err := websocket.Dial(ctx, wsURL+"?sbu=sbu-test", nil)
	if err != nil {
		t.Fatalf("loopback no-token ws dial with ?sbu=sbu-test failed: %v", err)
	}
	_ = connNoTok.Close(websocket.StatusNormalClosure, "ok")

	// Authenticated connection with X-SBU-Client header receives connected handshake, pong, and live events.
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"X-SBU-Client":  {"sbu-test"},
			"Authorization": {"Bearer " + config.DefaultAdminToken},
		},
	})
	if err != nil {
		t.Fatalf("authenticated ws dial failed: %v", err)
	}
	defer conn.CloseNow()

	_, rawHello, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hello frame failed: %v", err)
	}
	var hello struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "connected" {
		t.Fatalf("expected connected frame, got %s (err=%v)", string(rawHello), err)
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatalf("write ping frame failed: %v", err)
	}
	_, rawPong, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read pong frame failed: %v", err)
	}
	if err := json.Unmarshal(rawPong, &hello); err != nil || hello.Type != "pong" {
		t.Fatalf("expected pong frame, got %s (err=%v)", string(rawPong), err)
	}

	env.engine.Events.Publish("webui.changed", map[string]bool{"enabled": true})
	_, rawEvt, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read live event frame failed: %v", err)
	}
	var evt struct {
		ID   uint64 `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(rawEvt, &evt); err != nil || evt.ID == 0 || evt.Type != "webui.changed" {
		t.Fatalf("expected webui.changed event frame, got %s (err=%v)", string(rawEvt), err)
	}
}

func TestDesktopTokenSurvivesAdminTokenRotationLoopbackOnly(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	defer env.engine.Close()

	const desktopToken = "desktop-trust-token-0123456789abcdef0123456789"
	env.engine.SetDesktopToken(desktopToken)

	rec := doAdminRaw(t, env.handler, http.MethodPut, "/api/v1/admin-token", "127.0.0.1:8080", "", config.DefaultAdminToken, "application/json", "", []byte(`{"new_token":"rotated-webui-token-2026"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin token rotation failed: %d %s", rec.Code, rec.Body.String())
	}

	// Non-loopback RemoteAddr (192.0.2.1:1234) must reject DesktopToken.
	reqRemote := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	reqRemote.Host = "127.0.0.1:8080"
	reqRemote.RemoteAddr = "192.0.2.1:1234"
	reqRemote.Header.Set("X-SBU-Client", "sbu-test")
	reqRemote.Header.Set("Authorization", "Bearer "+desktopToken)
	recRemote := httptest.NewRecorder()
	env.handler.ServeHTTP(recRemote, reqRemote)
	if recRemote.Code != http.StatusUnauthorized {
		t.Fatalf("expected non-loopback request with desktop token to fail 401, got %d", recRemote.Code)
	}

	// Loopback TCP peer must remain authorized using DesktopToken even after WebUI changed admin token.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-SBU-Client", "sbu-test")
	req.Header.Set("Authorization", "Bearer "+desktopToken)
	recLocal := httptest.NewRecorder()
	env.handler.ServeHTTP(recLocal, req)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("expected loopback request with desktop token to stay authorized (200), got %d: %s", recLocal.Code, recLocal.Body.String())
	}

	// Using DesktopToken to collide with admin_token must be rejected.
	reqCollision := httptest.NewRequest(http.MethodPut, "/api/v1/admin-token", strings.NewReader(`{"new_token":"`+desktopToken+`"}`))
	reqCollision.Host = "127.0.0.1:8080"
	reqCollision.RemoteAddr = "127.0.0.1:54321"
	reqCollision.Header.Set("X-SBU-Client", "sbu-test")
	reqCollision.Header.Set("Authorization", "Bearer rotated-webui-token-2026")
	reqCollision.Header.Set("Content-Type", "application/json")
	recCollision := httptest.NewRecorder()
	env.handler.ServeHTTP(recCollision, reqCollision)
	if recCollision.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when admin_token tries to reuse desktop token, got %d", recCollision.Code)
	}
}
