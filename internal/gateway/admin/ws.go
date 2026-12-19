package admin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/coder/websocket"
)

const (
	wsTicketTTL   = 30 * time.Second
	wsTicketLimit = 256
)

func (h *Handler) issueWSTicket(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	isLocal := isLoopbackRemoteAddr(r.RemoteAddr) && isLoopbackHost(r.Host)
	auth := r.Header.Get("Authorization")
	adminTok := h.engine.CurrentAdminToken()
	desktopTok := h.engine.DesktopToken()
	boundToken := adminTok
	loopbackOnly := true
	bindDesktop := false
	if auth != "" {
		if !strings.HasPrefix(auth, "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "需要管理凭据"}})
			return
		}
		supplied := strings.TrimPrefix(auth, "Bearer ")
		switch {
		case adminTok != "" && subtle.ConstantTimeCompare([]byte(supplied), []byte(adminTok)) == 1:
			boundToken = adminTok
			loopbackOnly = false
		case desktopTok != "" && isLocal && subtle.ConstantTimeCompare([]byte(supplied), []byte(desktopTok)) == 1:
			boundToken = desktopTok
			loopbackOnly = true
			bindDesktop = true
		default:
			w.Header().Set("WWW-Authenticate", "Bearer")
			respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "需要管理凭据"}})
			return
		}
	} else if !isLocal {
		w.Header().Set("WWW-Authenticate", "Bearer")
		respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "需要管理凭据"}})
		return
	}

	h.wsTicketMu.Lock()
	for id, entry := range h.wsTickets {
		if !now.Before(entry.expiresAt) {
			delete(h.wsTickets, id)
		}
	}
	if len(h.wsTickets) >= wsTicketLimit {
		h.wsTicketMu.Unlock()
		writeError(w, fault.New("BUSY", "WebSocket 票据请求过于频繁，请稍后重试"))
		return
	}
	ticket := securefs.ID()
	h.wsTickets[ticket] = wsTicket{
		token:        boundToken,
		loopbackOnly: loopbackOnly,
		bindDesktop:  bindDesktop,
		expiresAt:    now.Add(wsTicketTTL),
	}
	h.wsTicketMu.Unlock()

	respond(w, http.StatusOK, map[string]any{
		"ticket":     ticket,
		"expires_in": int(wsTicketTTL / time.Second),
	})
}

func (h *Handler) validateAndConsumeWSTicket(ticket string, isLocal bool) bool {
	now := time.Now()
	h.wsTicketMu.Lock()
	entry, ok := h.wsTickets[ticket]
	if ok {
		delete(h.wsTickets, ticket)
	}
	h.wsTicketMu.Unlock()
	if !ok || !now.Before(entry.expiresAt) {
		return false
	}
	if entry.loopbackOnly && !isLocal {
		return false
	}
	if entry.bindDesktop {
		desktopTok := h.engine.DesktopToken()
		return isLocal && desktopTok != "" && subtle.ConstantTimeCompare([]byte(entry.token), []byte(desktopTok)) == 1
	}
	adminTok := h.engine.CurrentAdminToken()
	return adminTok != "" && subtle.ConstantTimeCompare([]byte(entry.token), []byte(adminTok)) == 1
}

func (h *Handler) buildTelemetryPayload() map[string]any {
	return map[string]any{
		"host_metrics": h.engine.LatestHostMetrics(),
		"nodes":        h.engine.Hub.Status(),
		"adapters":     h.engine.AdapterStatus(),
	}
}

func (h *Handler) streamWebSocket(w http.ResponseWriter, r *http.Request) {
	if !config.ValidSBUClient(extractAdminSBUClient(r)) {
		writeError(w, fault.New("INVALID_REQUEST", "请求缺少合法的 sbu 标识校验字段"))
		return
	}
	after := uint64(0)
	rawAfter := r.URL.Query().Get("after")
	if rawAfter == "" {
		rawAfter = r.Header.Get("Last-Event-ID")
	}
	if rawAfter != "" {
		value, err := strconv.ParseUint(rawAfter, 10, 64)
		if err != nil {
			writeError(w, fault.New("INVALID_INPUT", "after / Last-Event-ID 无效"))
			return
		}
		after = value
	}

	backlog, ch, cancel, ok := h.engine.Events.Subscribe(after)
	if !ok {
		writeError(w, fault.New("BUSY", "事件订阅数已达到上限"))
		return
	}
	defer cancel()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)

	ctx, stopConn := context.WithCancel(r.Context())
	defer stopConn()

	var writeMu sync.Mutex
	sendFrame := func(payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		writeCtx, writeCancel := context.WithTimeout(ctx, 10*time.Second)
		defer writeCancel()
		return conn.Write(writeCtx, websocket.MessageText, data)
	}

	if err := sendFrame(map[string]any{
		"id":   0,
		"type": "connected",
		"time": time.Now().UTC(),
		"data": map[string]any{"protocol": "ws-v1"},
	}); err != nil {
		return
	}

	for _, event := range backlog {
		if err := sendFrame(event); err != nil {
			return
		}
	}

	if err := sendFrame(map[string]any{
		"id":   0,
		"type": "telemetry",
		"time": time.Now().UTC(),
		"data": h.buildTelemetryPayload(),
	}); err != nil {
		return
	}

	go func() {
		defer stopConn()
		for {
			msgType, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if msgType == websocket.MessageText {
				var msg struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(data, &msg) == nil && msg.Type == "ping" {
					if err := sendFrame(map[string]any{"id": 0, "type": "pong", "time": time.Now().UTC(), "data": map[string]any{}}); err != nil {
						return
					}
				}
			}
		}
	}()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	telemetryTicker := time.NewTicker(2 * time.Second)
	defer telemetryTicker.Stop()

	sendEvent := func(event events.Event) error {
		return sendFrame(event)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-ch:
			if !ok {
				return
			}
			if err := sendEvent(event); err != nil {
				return
			}
		case <-telemetryTicker.C:
			if err := sendFrame(map[string]any{
				"id":   0,
				"type": "telemetry",
				"time": time.Now().UTC(),
				"data": h.buildTelemetryPayload(),
			}); err != nil {
				return
			}
		case <-ticker.C:
			writeMu.Lock()
			pingCtx, pingCancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pingCtx)
			pingCancel()
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}
