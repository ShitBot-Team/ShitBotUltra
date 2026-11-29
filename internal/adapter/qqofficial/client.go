// Package qqofficial implements QQ's application-token and WebSocket APIs.
// Platform identifiers are opaque application-scoped IDs, never numeric QQ IDs.
package qqofficial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

const (
	productionAPI           = "https://api.bot.qq.com"
	sandboxAPI              = "https://sandbox.api.sgroup.qq.com"
	defaultIntents   uint64 = 1 << 25 // QQ groups and C2C; other permissions are opt-in.
	maxReplyContexts        = 4096
)

type Options struct {
	Sandbox bool   `json:"sandbox"`
	Intents uint64 `json:"intents"`
	Shard   []int  `json:"shard,omitempty"`
}

func options(cfg adapter.Config) (Options, string, error) {
	var result Options
	if len(cfg.Options) != 0 && string(bytes.TrimSpace(cfg.Options)) != "null" {
		decoder := json.NewDecoder(bytes.NewReader(cfg.Options))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&result); err != nil {
			return result, "", errors.New("invalid QQ official options")
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return result, "", errors.New("QQ official options require one JSON object")
		}
	}
	if result.Intents == 0 {
		result.Intents = defaultIntents
	}
	if result.Intents > 0xffffffff {
		return result, "", errors.New("QQ intents must fit an unsigned 32-bit bitmask")
	}
	if len(result.Shard) == 0 {
		result.Shard = []int{0, 1}
	}
	if len(result.Shard) != 2 || result.Shard[0] < 0 || result.Shard[1] < 1 || result.Shard[0] >= result.Shard[1] || result.Shard[1] > 1024 {
		return result, "", errors.New("QQ shard must be [index, count] with 0 <= index < count <= 1024")
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = productionAPI
		if result.Sandbox {
			endpoint = sandboxAPI
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return result, "", errors.New("QQ endpoint must be an HTTPS API origin")
	}
	return result, strings.TrimRight(endpoint, "/"), nil
}

// ValidateConfig performs no I/O and does not require a resolved AppSecret.
func ValidateConfig(cfg adapter.Config) error {
	if !adapter.ValidID(cfg.ID) || !adapter.ValidID(cfg.AccountID) || strings.ContainsAny(cfg.AccountID, "/\\?#") {
		return errors.New("QQ official requires a connection ID and application ID")
	}
	_, _, err := options(cfg)
	return err
}

type replyContext struct {
	conversation string
	sender       adapter.Identity
	expires      time.Time
	sequence     uint32
}

type Client struct {
	cfg      adapter.Config
	opts     Options
	baseURL  string
	http     *http.Client
	capacity chan struct{}
	running  atomic.Bool
	dropped  atomic.Uint64
	ready    atomic.Bool

	mu         sync.RWMutex
	state      adapter.Status
	botID      string
	sessionID  string
	sequence   *int64
	runContext context.Context
	replies    map[string]*replyContext
	retryAfter time.Time

	tokenMu sync.Mutex
	token   string
	expires time.Time
}

func New(cfg adapter.Config) (adapter.Adapter, error) {
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.Token == "" {
		return nil, errors.New("QQ official requires an AppSecret")
	}
	opts, endpoint, _ := options(cfg)
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 64
	}
	if cfg.QueueSize > 4096 {
		return nil, errors.New("QQ request capacity is too large")
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 15 * time.Second
	}
	client := &Client{
		cfg: cfg, opts: opts, baseURL: endpoint,
		http:     &http.Client{Timeout: cfg.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("QQ redirects are refused") }},
		capacity: make(chan struct{}, cfg.QueueSize), replies: map[string]*replyContext{},
		state: adapter.Status{ID: cfg.ID, Type: "qq.official", State: "stopped", Since: time.Now().UTC(), Capabilities: []string{"message.text", "message.image", "message.reply", "message.mention.channel"}},
	}
	return client, nil
}

func (c *Client) setState(state, code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.State, c.state.LastError, c.state.Since = state, code, time.Now().UTC()
}

func (c *Client) diagnostic(code string) {
	c.mu.Lock()
	c.state.LastError = code
	c.mu.Unlock()
}

func (c *Client) Status() adapter.Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := c.state
	result.Capabilities = append([]string{}, result.Capabilities...)
	result.Dropped = c.dropped.Load()
	return result
}

func (c *Client) Run(ctx context.Context, sink adapter.Sink) (resultErr error) {
	if sink == nil {
		return errors.New("QQ official requires an event sink")
	}
	if !c.running.CompareAndSwap(false, true) {
		return errors.New("QQ official adapter is already running")
	}
	c.mu.Lock()
	c.runContext = ctx
	c.mu.Unlock()
	defer func() {
		c.ready.Store(false)
		c.mu.Lock()
		c.runContext = nil
		c.sessionID, c.sequence = "", nil
		clear(c.replies)
		c.mu.Unlock()
		if resultErr != nil && ctx.Err() == nil {
			c.setState("failed", errorCode(resultErr))
		} else {
			c.setState("stopped", "")
		}
		c.running.Store(false)
	}()
	// Refresh cannot share the gateway heartbeat loop: an HTTP timeout or a
	// sender holding tokenMu must not prevent gateway ACK processing.
	refreshCtx, refreshCancel := context.WithCancel(ctx)
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-refreshCtx.Done():
				return
			case <-ticker.C:
				requestCtx, requestCancel := context.WithTimeout(refreshCtx, c.cfg.RequestTimeout)
				_, err := c.accessToken(requestCtx)
				requestCancel()
				if err != nil && refreshCtx.Err() == nil {
					c.diagnostic("QQ_TOKEN_REFRESH_FAILED")
				}
			}
		}
	}()
	defer func() { refreshCancel(); <-refreshDone }()
	backoff := time.Second
	for ctx.Err() == nil {
		c.setState("connecting", "")
		started := time.Now()
		err := c.connect(ctx, sink)
		c.ready.Store(false)
		if ctx.Err() != nil {
			return nil
		}
		var closed *gatewayError
		if errors.As(err, &closed) && closed.fatal {
			return err
		}
		c.setState("reconnecting", errorCode(err))
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		delay := backoff
		if closed != nil && closed.code == 4008 {
			delay = max(delay, time.Minute)
		}
		timer := time.NewTimer(delay + time.Duration(rand.Int64N(int64(delay/2)+1)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		backoff = min(backoff*2, time.Minute)
	}
	return nil
}
