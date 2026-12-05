// Package discord implements Discord Gateway v10 WebSocket and REST v10 APIs.
package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

const (
	defaultAPI              = "https://discord.com"
	defaultIntents   uint64 = (1 << 0) | (1 << 9) | (1 << 12) | (1 << 15) // Guilds, GuildMessages, DirectMessages, MessageContent.
	maxReplyContexts        = 4096
)

var snowflake = regexp.MustCompile(`^[1-9][0-9]{5,22}$`)

type Options struct {
	Intents uint64 `json:"intents"`
	Shard   []int  `json:"shard,omitempty"`
}

func options(cfg adapter.Config) (Options, string, error) {
	var result Options
	if len(cfg.Options) != 0 && string(bytes.TrimSpace(cfg.Options)) != "null" {
		decoder := json.NewDecoder(bytes.NewReader(cfg.Options))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&result); err != nil {
			return result, "", errors.New("invalid Discord options")
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return result, "", errors.New("Discord options require one JSON object")
		}
	}
	if result.Intents == 0 {
		result.Intents = defaultIntents
	}
	if result.Intents > 0x7fffffff {
		return result, "", errors.New("Discord intents must fit a supported Gateway bitmask")
	}
	if len(result.Shard) == 0 {
		result.Shard = []int{0, 1}
	}
	if len(result.Shard) != 2 || result.Shard[0] < 0 || result.Shard[1] < 1 || result.Shard[0] >= result.Shard[1] || result.Shard[1] > 1024 {
		return result, "", errors.New("Discord shard must be [index, count] with 0 <= index < count <= 1024")
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = defaultAPI
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return result, "", errors.New("Discord endpoint must be an HTTPS API origin")
	}
	return result, strings.TrimRight(endpoint, "/"), nil
}

// ValidateConfig performs no I/O and does not require a resolved Bot token.
func ValidateConfig(cfg adapter.Config) error {
	if !adapter.ValidID(cfg.ID) || !snowflake.MatchString(cfg.AccountID) {
		return errors.New("Discord requires a connection ID and numeric bot/application ID")
	}
	_, _, err := options(cfg)
	return err
}

type replyContext struct {
	conversation string
	expires      time.Time
}

type Client struct {
	cfg      adapter.Config
	opts     Options
	baseURL  string
	http     *http.Client
	capacity chan struct{}
	dropped  atomic.Uint64
	ready    atomic.Bool
	running  atomic.Bool

	mu               sync.RWMutex
	state            adapter.Status
	botID            string
	sessionID        string
	resumeGatewayURL string
	sequence         *int64
	runContext       context.Context
	replies          map[string]*replyContext
	retryAfter       time.Time
}

func New(cfg adapter.Config) (adapter.Adapter, error) {
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.Token == "" {
		return nil, errors.New("Discord requires a Bot token")
	}
	opts, endpoint, _ := options(cfg)
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 64
	}
	if cfg.QueueSize > 4096 {
		return nil, errors.New("Discord request capacity is too large")
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 15 * time.Second
	}
	return &Client{
		cfg: cfg, opts: opts, baseURL: endpoint,
		http: &http.Client{
			Timeout:       cfg.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Discord redirects are refused") },
		},
		capacity: make(chan struct{}, cfg.QueueSize),
		replies:  map[string]*replyContext{},
		state: adapter.Status{
			ID:           cfg.ID,
			Type:         "discord",
			State:        "stopped",
			Since:        time.Now().UTC(),
			Capabilities: []string{"message.text", "message.image", "message.reply", "message.mention.channel"},
		},
	}, nil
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
		return errors.New("Discord requires an event sink")
	}
	if !c.running.CompareAndSwap(false, true) {
		return errors.New("Discord adapter is already running")
	}
	c.mu.Lock()
	c.runContext = ctx
	c.mu.Unlock()
	defer func() {
		c.ready.Store(false)
		c.mu.Lock()
		c.runContext = nil
		c.sessionID, c.resumeGatewayURL, c.sequence = "", "", nil
		clear(c.replies)
		c.mu.Unlock()
		if resultErr != nil && ctx.Err() == nil {
			c.setState("failed", errorCode(resultErr))
		} else {
			c.setState("stopped", "")
		}
		c.running.Store(false)
	}()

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
