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
	readNonTelemetry := func() []byte {
		t.Helper()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read ws frame failed: %v", err)
			}
			var probe struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(raw, &probe); err != nil {
				t.Fatalf("decode ws frame failed: %v (%s)", err, string(raw))
			}
			if probe.Type == "telemetry" {
				continue
			}
			return raw
		}
	}
	rawPong := readNonTelemetry()
	if err := json.Unmarshal(rawPong, &hello); err != nil || hello.Type != "pong" {
		t.Fatalf("expected pong frame, got %s (err=%v)", string(rawPong), err)
	}

	env.engine.Events.Publish("webui.changed", map[string]bool{"enabled": true})
	rawEvt := readNonTelemetry()
	var evt struct {
		ID   uint64 `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(rawEvt, &evt); err != nil || evt.ID == 0 || evt.Type != "webui.changed" {
		t.Fatalf("expected webui.changed event frame, got %s (err=%v)", string(rawEvt), err)
	}
}

func TestAdminWebSocketTelemetryStream(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	if err := env.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	defer env.engine.Close()

	// Wait briefly for the warm-up sample so CPU percent is populated.
	time.Sleep(350 * time.Millisecond)

	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = New(env.engine, func() any {
		return map[string]any{"component": "shitbotteam.ultra.core"}
	}, srv.Listener.Addr().String())
	srv.Start()
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?sbu=sbu-webui"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.CloseNow()

	type telemetryFrame struct {
		ID   uint64 `json:"id"`
		Type string `json:"type"`
		Data struct {
			HostMetrics *struct {
				MeasuredAt time.Time `json:"measured_at"`
				CPUPercent *float64  `json:"cpu_percent"`
				Goroutines int       `json:"goroutines"`
			} `json:"host_metrics"`
			Nodes    []any `json:"nodes"`
			Adapters []any `json:"adapters"`
		} `json:"data"`
	}

	readTelemetry := func() telemetryFrame {
		t.Helper()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read telemetry frame failed: %v", err)
			}
			var frame telemetryFrame
			if err := json.Unmarshal(raw, &frame); err != nil {
				t.Fatalf("decode frame failed: %v (%s)", err, string(raw))
			}
			if frame.Type == "telemetry" {
				return frame
			}
		}
	}

	first := readTelemetry()
	if first.ID != 0 || first.Data.HostMetrics == nil || first.Data.Nodes == nil || first.Data.Adapters == nil {
		t.Fatalf("unexpected initial telemetry frame: %+v", first)
	}
	if first.Data.HostMetrics.Goroutines < 1 {
		t.Fatalf("expected positive goroutines count in initial telemetry: %+v", first.Data.HostMetrics)
	}

	// Engine's 2s sampler ticker and WS handler's 2s push ticker are unsynchronized;
	// wait until a telemetry frame carries a newer sample than the initial frame.
	var second telemetryFrame
	for {
		second = readTelemetry()
		if second.ID != 0 || second.Data.HostMetrics == nil {
			t.Fatalf("unexpected subsequent telemetry frame: %+v", second)
		}
		if second.Data.HostMetrics.MeasuredAt.After(first.Data.HostMetrics.MeasuredAt) {
			break
		}
	}
	if second.Data.HostMetrics.CPUPercent == nil {
		t.Fatalf("expected non-nil cpu_percent in second telemetry frame: %+v", second.Data.HostMetrics)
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

func TestAdminWebSocketSingleUseTicket(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	defer env.engine.Close()

	// Rotate to a custom token so both remote-style and token-bound checks apply.
	const customToken = "ws-ticket-custom-admin-token-2026"
	rotRec := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", config.DefaultAdminToken, "", map[string]string{
		"new_token": customToken,
	})
	if rotRec.Code != http.StatusOK {
		t.Fatalf("PUT /admin-token failed: %d %s", rotRec.Code, rotRec.Body.String())
	}

	// Missing sbu header rejected with 400 on POST /api/v1/ws/ticket.
	noSBU := httptest.NewRequest(http.MethodPost, "/api/v1/ws/ticket", nil)
	noSBU.Host = "127.0.0.1:8080"
	noSBU.RemoteAddr = "127.0.0.1:54321"
	noSBU.Header.Set("Authorization", "Bearer "+customToken)
	noSBURec := httptest.NewRecorder()
	env.handler.ServeHTTP(noSBURec, noSBU)
	if noSBURec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing sbu on POST /ws/ticket, got %d: %s", noSBURec.Code, noSBURec.Body.String())
	}

	// Mint ticket via HTTP handler.
	mintTicket := func(token string) string {
		t.Helper()
		rec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/ws/ticket", token, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/ws/ticket = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Ticket    string `json:"ticket"`
			ExpiresIn int    `json:"expires_in"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Ticket == "" || body.ExpiresIn != 30 {
			t.Fatalf("unexpected ticket response: %+v", body)
		}
		return body.Ticket
	}

	// Start live WS server backed by the same handler.
	srv := httptest.NewUnstartedServer(nil)
	env.handler.hosts = append(env.handler.hosts, srv.Listener.Addr().String())
	srv.Config.Handler = env.handler
	srv.Start()
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Valid ticket with missing sbu still fails with 400 (and ticket is not bypassed).
	t1 := mintTicket(customToken)
	_, resp, err := websocket.Dial(ctx, wsURL+"?ticket="+t1, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 missing sbu with valid ticket, got err=%v resp=%v", err, resp)
	}

	// Same-origin browser upgrade with ?sbu=sbu-webui&ticket=<ticket> succeeds once and receives connected frame.
	conn, _, err := websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&ticket="+t1, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {srv.URL}},
	})
	if err != nil {
		t.Fatalf("ticket-authenticated ws dial failed: %v", err)
	}
	_, rawHello, err := conn.Read(ctx)
	if err != nil {
		conn.CloseNow()
		t.Fatalf("read connected frame failed: %v", err)
	}
	var hello struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "connected" {
		conn.CloseNow()
		t.Fatalf("expected connected frame, got %s (err=%v)", string(rawHello), err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "ok")

	// Reusing the exact same ticket fails with 401 (even on loopback).
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&ticket="+t1, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused ticket, got err=%v resp=%v", err, resp)
	}

	// Invalid ticket fails with 401 (even on loopback).
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&ticket=bogus-ticket", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid ticket, got err=%v resp=%v", err, resp)
	}

	// Ticket minted before admin token rotation fails with 401 after rotation.
	t2 := mintTicket(customToken)
	rotRec = doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/admin-token", customToken, "", map[string]string{
		"new_token": "ws-ticket-rotated-admin-token-2026",
	})
	if rotRec.Code != http.StatusOK {
		t.Fatalf("second PUT /admin-token failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&ticket="+t2, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on ticket after token rotation, got err=%v resp=%v", err, resp)
	}

	// Tokenless loopback POST /api/v1/ws/ticket mints a loopbackOnly ticket rejected from non-loopback RemoteAddr.
	loopbackNoTokTicket := mintTicket("")
	remoteNoTokReq := httptest.NewRequest(http.MethodGet, "/api/v1/ws?sbu=sbu-webui&ticket="+loopbackNoTokTicket, nil)
	remoteNoTokReq.Host = "127.0.0.1:8080"
	remoteNoTokReq.RemoteAddr = "192.0.2.1:1234"
	remoteNoTokRec := httptest.NewRecorder()
	env.handler.ServeHTTP(remoteNoTokRec, remoteNoTokReq)
	if remoteNoTokRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when tokenless loopback ticket redeemed from non-loopback, got %d: %s", remoteNoTokRec.Code, remoteNoTokRec.Body.String())
	}

	// DesktopToken ticket is rejected from non-loopback RemoteAddr (401).
	const desktopToken = "ws-desktop-trust-token-0123456789abcdef012345"
	env.engine.SetDesktopToken(desktopToken)
	desktopTicket := mintTicket(desktopToken)
	remoteDesktopReq := httptest.NewRequest(http.MethodGet, "/api/v1/ws?sbu=sbu-webui&ticket="+desktopTicket, nil)
	remoteDesktopReq.Host = "127.0.0.1:8080"
	remoteDesktopReq.RemoteAddr = "192.0.2.1:1234"
	remoteDesktopRec := httptest.NewRecorder()
	env.handler.ServeHTTP(remoteDesktopRec, remoteDesktopReq)
	if remoteDesktopRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when desktopToken ticket redeemed from non-loopback, got %d: %s", remoteDesktopRec.Code, remoteDesktopRec.Body.String())
	}

	// Duplicate ticket query params return 401.
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&ticket=a&ticket=b", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on duplicate ticket query params, got err=%v resp=%v", err, resp)
	}

	// Cross-origin Origin: http://evil.example returns 403 on both /api/v1/ws and /api/v1/ws/ticket.
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"http://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin /api/v1/ws, got err=%v resp=%v", err, resp)
	}
	crossTicketReq := httptest.NewRequest(http.MethodPost, "/api/v1/ws/ticket", nil)
	crossTicketReq.Host = "127.0.0.1:8080"
	crossTicketReq.RemoteAddr = "127.0.0.1:54321"
	crossTicketReq.Header.Set("X-SBU-Client", "sbu-webui")
	crossTicketReq.Header.Set("Origin", "http://evil.example")
	crossTicketRec := httptest.NewRecorder()
	env.handler.ServeHTTP(crossTicketRec, crossTicketReq)
	if crossTicketRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin /api/v1/ws/ticket, got %d: %s", crossTicketRec.Code, crossTicketRec.Body.String())
	}

	// Invalid after query parameter returns 400.
	_, resp, err = websocket.Dial(ctx, wsURL+"?sbu=sbu-webui&after=abc", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid after=abc, got err=%v resp=%v", err, resp)
	}
}
