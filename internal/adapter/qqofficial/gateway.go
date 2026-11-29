package qqofficial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"github.com/coder/websocket"
)

type payload struct {
	Op int             `json:"op"`
	ID string          `json:"id,omitempty"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

func (c *Client) connect(ctx context.Context, sink adapter.Sink) error {
	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()
	data, err := c.jsonRequest(dialCtx, http.MethodGet, "/gateway", nil, false)
	if err != nil {
		return err
	}
	var gateway struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(data, &gateway) != nil {
		return errors.New("QQ_GATEWAY_INVALID")
	}
	u, err := url.Parse(gateway.URL)
	base, _ := url.Parse(c.baseURL)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || !gatewayHost(u.Hostname(), base.Hostname()) {
		return errors.New("QQ_GATEWAY_INVALID")
	}
	conn, response, err := websocket.Dial(dialCtx, gateway.URL, &websocket.DialOptions{HTTPClient: c.http, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return errors.New("QQ_GATEWAY_CONNECT_FAILED")
	}
	conn.SetReadLimit(2 << 20)
	sctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(sctx, func() { _ = conn.CloseNow() })
	defer func() { cancel(); stop(); _ = conn.CloseNow() }()
	helloCtx, helloCancel := context.WithTimeout(sctx, 15*time.Second)
	typ, data, err := conn.Read(helloCtx)
	helloCancel()
	if err != nil || typ != websocket.MessageText {
		return errors.New("QQ_HELLO_MISSING")
	}
	var hello payload
	var interval struct {
		Milliseconds int64 `json:"heartbeat_interval"`
	}
	if json.Unmarshal(data, &hello) != nil || hello.Op != 10 || json.Unmarshal(hello.D, &interval) != nil || interval.Milliseconds < 1000 || interval.Milliseconds > 300000 {
		return errors.New("QQ_HELLO_INVALID")
	}
	token, err := c.accessToken(sctx)
	if err != nil {
		return err
	}
	write := func(op int, value any) error {
		data, err := json.Marshal(map[string]any{"op": op, "d": value})
		if err != nil {
			return errors.New("QQ_GATEWAY_PAYLOAD_INVALID")
		}
		wctx, wcancel := context.WithTimeout(sctx, c.cfg.RequestTimeout)
		defer wcancel()
		if err := conn.Write(wctx, websocket.MessageText, data); err != nil {
			return errors.New("QQ_GATEWAY_WRITE_FAILED")
		}
		return nil
	}
	c.mu.RLock()
	sessionID, sequence := c.sessionID, c.sequence
	c.mu.RUnlock()
	resuming := sessionID != "" && sequence != nil
	if resuming {
		err = write(6, map[string]any{"token": "QQBot " + token, "session_id": sessionID, "seq": *sequence})
	} else {
		err = write(2, map[string]any{"token": "QQBot " + token, "intents": c.opts.Intents, "shard": c.opts.Shard})
	}
	if err != nil {
		return err
	}
	frames := make(chan payload, 16)
	readDone := make(chan struct{})
	readErrors := make(chan error, 1)
	go func() {
		defer close(readDone)
		for {
			typ, data, err := conn.Read(sctx)
			if err != nil {
				readErrors <- err
				return
			}
			if typ != websocket.MessageText {
				readErrors <- errors.New("QQ_BINARY_FRAME")
				return
			}
			var frame payload
			if json.Unmarshal(data, &frame) != nil {
				readErrors <- errors.New("QQ_FRAME_INVALID")
				return
			}
			select {
			case frames <- frame:
			case <-sctx.Done():
				readErrors <- sctx.Err()
				return
			}
		}
	}()
	defer func() { cancel(); _ = conn.CloseNow(); <-readDone }()
	heartbeat := time.NewTicker(time.Duration(interval.Milliseconds) * time.Millisecond)
	defer heartbeat.Stop()
	login := time.NewTimer(30 * time.Second)
	defer login.Stop()
	acknowledged := true
	sendHeartbeat := func() error {
		c.mu.RLock()
		seq := c.sequence
		c.mu.RUnlock()
		acknowledged = false
		return write(1, seq)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case readErr := <-readErrors:
			return c.gatewayFailure(readErr)
		case <-login.C:
			if !c.ready.Load() {
				return errors.New("QQ_LOGIN_TIMEOUT")
			}
		case <-heartbeat.C:
			if !acknowledged {
				return errors.New("QQ_HEARTBEAT_TIMEOUT")
			}
			if err := sendHeartbeat(); err != nil {
				return err
			}
		case frame := <-frames:
			switch frame.Op {
			case 0:
				if frame.T == "READY" {
					var ready struct {
						SessionID string `json:"session_id"`
						User      struct {
							ID string `json:"id"`
						} `json:"user"`
					}
					if json.Unmarshal(frame.D, &ready) != nil || ready.SessionID == "" || !adapter.ValidID(ready.User.ID) {
						return errors.New("QQ_READY_INVALID")
					}
					c.mu.Lock()
					c.sessionID, c.botID = ready.SessionID, ready.User.ID
					c.mu.Unlock()
					c.ready.Store(true)
					c.setState("connected", "")
					login.Stop()
				} else if frame.T == "RESUMED" || resuming {
					// Replayed Dispatch frames precede RESUMED; receiving one means
					// Resume was accepted, so their asynchronous replies may be sent.
					if !c.ready.Load() {
						c.ready.Store(true)
						c.setState("connected", "")
					}
					login.Stop()
					if frame.T == "RESUMED" {
						resuming = false
					}
				}
				if !c.ready.Load() {
					return errors.New("QQ_DISPATCH_BEFORE_LOGIN")
				}
				if frame.T != "READY" && frame.T != "RESUMED" {
					c.mu.RLock()
					botID := c.botID
					c.mu.RUnlock()
					event, ok := decodeEvent(c.cfg, botID, frame)
					if ok {
						c.remember(event)
						if err := sink(sctx, event); err != nil {
							c.dropped.Add(1)
							// Keep the last accepted cursor; Resume may redeliver this
							// event instead of silently losing it at the bounded sink.
							return adapter.ErrBusy
						}
					}
				}
				if frame.S != nil {
					seq := *frame.S
					c.mu.Lock()
					c.sequence = &seq
					c.mu.Unlock()
				}
			case 1:
				if err := sendHeartbeat(); err != nil {
					return err
				}
			case 7:
				return errors.New("QQ_RECONNECT_REQUESTED")
			case 9:
				var resumable bool
				if json.Unmarshal(frame.D, &resumable) != nil || !resumable {
					c.mu.Lock()
					c.sessionID, c.sequence = "", nil
					c.mu.Unlock()
				}
				return errors.New("QQ_INVALID_SESSION")
			case 11:
				acknowledged = true
			}
		}
	}
}

func gatewayHost(host, apiHost string) bool {
	return host == apiHost || host == "api.bot.qq.com" || host == "api.sgroup.qq.com" || host == "sandbox.api.sgroup.qq.com"
}

type gatewayError struct {
	code  int
	fatal bool
}

func (e *gatewayError) Error() string { return fmt.Sprintf("QQ_GATEWAY_%d", e.code) }

func (c *Client) gatewayFailure(err error) error {
	code := int(websocket.CloseStatus(err))
	if code < 0 {
		return errors.New(errorCode(err))
	}
	closed := &gatewayError{code: code}
	switch code {
	case 4004:
		c.invalidateToken()
	case 4001, 4002, 4010, 4011, 4012, 4013, 4014, 4914, 4915:
		closed.fatal = true
	case 4006, 4007:
		c.mu.Lock()
		c.sessionID, c.sequence = "", nil
		c.mu.Unlock()
	default:
		if code >= 4900 && code <= 4913 {
			c.mu.Lock()
			c.sessionID, c.sequence = "", nil
			c.mu.Unlock()
		}
		// 4008 (rate limited) and 4009 (connection expired) may Resume.
	}
	return closed
}
