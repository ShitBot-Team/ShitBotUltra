package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"github.com/coder/websocket"
)

type payload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

func (c *Client) identifyData() map[string]any {
	return map[string]any{
		"token":   c.cfg.Token,
		"intents": c.opts.Intents,
		"shard":   c.opts.Shard,
		"properties": map[string]string{
			"os":      runtime.GOOS,
			"browser": "ShitBotUltra",
			"device":  "ShitBotUltra",
		},
	}
}

func (c *Client) connect(ctx context.Context, sink adapter.Sink) error {
	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()

	c.mu.RLock()
	sessionID, resumeURL, sequence := c.sessionID, c.resumeGatewayURL, c.sequence
	c.mu.RUnlock()
	resuming := sessionID != "" && sequence != nil

	rawGateway := resumeURL
	if !resuming || rawGateway == "" {
		data, err := c.jsonRequest(dialCtx, http.MethodGet, "/gateway/bot", nil, false)
		if err != nil {
			return err
		}
		var gateway struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(data, &gateway) != nil {
			return errors.New("DISCORD_GATEWAY_INVALID")
		}
		rawGateway = gateway.URL
	}

	wsURL, err := validateGatewayURL(rawGateway, c.baseURL)
	if err != nil {
		c.mu.Lock()
		c.resumeGatewayURL = ""
		c.mu.Unlock()
		return err
	}

	conn, response, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient:      c.http,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return errors.New("DISCORD_GATEWAY_CONNECT_FAILED")
	}
	conn.SetReadLimit(4 << 20)
	sctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(sctx, func() { _ = conn.CloseNow() })
	defer func() { cancel(); stop(); _ = conn.CloseNow() }()

	helloCtx, helloCancel := context.WithTimeout(sctx, 15*time.Second)
	typ, data, err := conn.Read(helloCtx)
	helloCancel()
	if err != nil || typ != websocket.MessageText {
		return errors.New("DISCORD_HELLO_MISSING")
	}
	var hello payload
	var interval struct {
		Milliseconds int64 `json:"heartbeat_interval"`
	}
	if json.Unmarshal(data, &hello) != nil || hello.Op != 10 || json.Unmarshal(hello.D, &interval) != nil || interval.Milliseconds < 1000 || interval.Milliseconds > 300000 {
		return errors.New("DISCORD_HELLO_INVALID")
	}

	write := func(op int, value any) error {
		encoded, err := json.Marshal(map[string]any{"op": op, "d": value})
		if err != nil {
			return errors.New("DISCORD_GATEWAY_PAYLOAD_INVALID")
		}
		wctx, wcancel := context.WithTimeout(sctx, c.cfg.RequestTimeout)
		defer wcancel()
		if err := conn.Write(wctx, websocket.MessageText, encoded); err != nil {
			return errors.New("DISCORD_GATEWAY_WRITE_FAILED")
		}
		return nil
	}

	if resuming {
		err = write(6, map[string]any{
			"token":      c.cfg.Token,
			"session_id": sessionID,
			"seq":        *sequence,
		})
	} else {
		err = write(2, c.identifyData())
	}
	if err != nil {
		return err
	}

	frames := make(chan payload, 32)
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
				readErrors <- errors.New("DISCORD_BINARY_FRAME")
				return
			}
			var frame payload
			if json.Unmarshal(data, &frame) != nil {
				readErrors <- errors.New("DISCORD_FRAME_INVALID")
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

	// Discord requests first heartbeat after heartbeat_interval * jitter in [0, 1].
	firstJitter := time.Duration(float64(interval.Milliseconds)*rand.Float64()) * time.Millisecond
	if firstJitter < 500*time.Millisecond {
		firstJitter = 500 * time.Millisecond
	}
	firstHB := time.NewTimer(firstJitter)
	defer firstHB.Stop()
	var heartbeat *time.Ticker
	var hbChan <-chan time.Time
	defer func() {
		if heartbeat != nil {
			heartbeat.Stop()
		}
	}()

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
			return gatewayFailure(c, readErr)
		case <-login.C:
			if !c.ready.Load() {
				return errors.New("DISCORD_LOGIN_TIMEOUT")
			}
		case <-firstHB.C:
			if err := sendHeartbeat(); err != nil {
				return err
			}
			heartbeat = time.NewTicker(time.Duration(interval.Milliseconds) * time.Millisecond)
			hbChan = heartbeat.C
		case <-hbChan:
			if !acknowledged {
				return errors.New("DISCORD_HEARTBEAT_TIMEOUT")
			}
			if err := sendHeartbeat(); err != nil {
				return err
			}
		case frame := <-frames:
			if frame.S != nil {
				seq := *frame.S
				c.mu.Lock()
				c.sequence = &seq
				c.mu.Unlock()
			}
			switch frame.Op {
			case 0:
				if frame.T == "READY" {
					var ready struct {
						SessionID        string `json:"session_id"`
						ResumeGatewayURL string `json:"resume_gateway_url"`
						User             struct {
							ID string `json:"id"`
						} `json:"user"`
					}
					if json.Unmarshal(frame.D, &ready) != nil || ready.SessionID == "" || !adapter.ValidID(ready.User.ID) {
						return errors.New("DISCORD_READY_INVALID")
					}
					c.mu.Lock()
					c.sessionID, c.resumeGatewayURL, c.botID = ready.SessionID, ready.ResumeGatewayURL, ready.User.ID
					c.mu.Unlock()
					c.ready.Store(true)
					c.setState("connected", "")
					login.Stop()
				} else if frame.T == "RESUMED" || resuming {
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
					return errors.New("DISCORD_DISPATCH_BEFORE_LOGIN")
				}
				if frame.T != "READY" && frame.T != "RESUMED" {
					c.mu.RLock()
					botID := c.botID
					c.mu.RUnlock()
					if event, ok := decodeEvent(c.cfg, botID, frame); ok {
						c.remember(event)
						if err := sink(sctx, event); err != nil {
							c.dropped.Add(1)
							return adapter.ErrBusy
						}
					}
				}
			case 1:
				if err := sendHeartbeat(); err != nil {
					return err
				}
			case 7:
				return errors.New("DISCORD_RECONNECT_REQUESTED")
			case 9:
				var resumable bool
				if json.Unmarshal(frame.D, &resumable) != nil || !resumable {
					c.mu.Lock()
					c.sessionID, c.resumeGatewayURL, c.sequence = "", "", nil
					c.mu.Unlock()
				}
				return errors.New("DISCORD_INVALID_SESSION")
			case 11:
				acknowledged = true
			}
		}
	}
}

func validateGatewayURL(raw, baseAPI string) (string, error) {
	u, err := url.Parse(raw)
	base, _ := url.Parse(baseAPI)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("DISCORD_GATEWAY_INVALID")
	}
	host := strings.ToLower(u.Hostname())
	apiHost := ""
	if base != nil {
		apiHost = strings.ToLower(base.Hostname())
	}
	if host != apiHost && host != "gateway.discord.gg" && !strings.HasSuffix(host, ".discord.gg") {
		return "", errors.New("DISCORD_GATEWAY_INVALID")
	}
	q := u.Query()
	if q.Get("v") == "" {
		q.Set("v", "10")
	}
	if q.Get("encoding") == "" {
		q.Set("encoding", "json")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

type gatewayError struct {
	code  int
	fatal bool
}

func (e *gatewayError) Error() string { return fmt.Sprintf("DISCORD_GATEWAY_%d", e.code) }

func gatewayFailure(c *Client, err error) error {
	code := int(websocket.CloseStatus(err))
	if code < 0 {
		return errors.New(errorCode(err))
	}
	closed := &gatewayError{code: code}
	switch code {
	case 4004, 4010, 4011, 4012, 4013, 4014:
		closed.fatal = true
	case 4007, 4009:
		c.mu.Lock()
		c.sessionID, c.resumeGatewayURL, c.sequence = "", "", nil
		c.mu.Unlock()
	}
	return closed
}
