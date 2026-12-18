package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/coder/websocket"
)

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
