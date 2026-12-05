package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

// APIError deliberately excludes response messages, bodies, URLs and tokens.
type APIError struct {
	Status int
	Code   int64
}

type errorEnvelope struct {
	Code       int64   `json:"code"`
	RetryAfter float64 `json:"retry_after"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("DISCORD_API_REJECTED (HTTP %d, code %d)", e.Status, e.Code)
}

func errorCode(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		return fmt.Sprintf("DISCORD_API_%d_HTTP_%d", api.Code, api.Status)
	}
	var closed *gatewayError
	if errors.As(err, &closed) {
		return closed.Error()
	}
	if errors.Is(err, adapter.ErrBusy) {
		return "DISCORD_CAPACITY_EXCEEDED"
	}
	if errors.Is(err, adapter.ErrUnknownResult) {
		return "DISCORD_RESULT_UNKNOWN"
	}
	if errors.Is(err, adapter.ErrOffline) {
		return "DISCORD_OFFLINE"
	}
	if errors.Is(err, adapter.ErrUnsupported) {
		return "DISCORD_UNSUPPORTED_CAPABILITY"
	}
	if err != nil {
		code := err.Error()
		if strings.HasPrefix(code, "DISCORD_") && len(code) <= 80 && !strings.ContainsFunc(code, func(r rune) bool { return r != '_' && (r < 'A' || r > 'Z') && (r < '0' || r > '9') }) {
			return code
		}
		return "DISCORD_CONNECTION_LOST"
	}
	return ""
}

// request performs one REST v10 call. A message POST is never retried on
// transport errors or 5xx responses, returning ErrUnknownResult instead.
func (c *Client) request(ctx context.Context, method, path, contentType string, payload []byte, mutation bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/v10"+path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("DISCORD_REQUEST_INVALID")
	}
	req.Header.Set("Authorization", "Bot "+c.cfg.Token)
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/ShitBot-Team/ShitBotUltra, 1.0)")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if mutation {
			return nil, adapter.ErrUnknownResult
		}
		return nil, errors.New("DISCORD_REQUEST_FAILED")
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if readErr != nil || len(body) > 2<<20 {
		if mutation {
			return nil, adapter.ErrUnknownResult
		}
		return nil, errors.New("DISCORD_RESPONSE_INVALID")
	}
	if mutation && resp.StatusCode >= 500 {
		return nil, adapter.ErrUnknownResult
	}
	var envelope errorEnvelope
	decodeErr := error(nil)
	if len(bytes.TrimSpace(body)) > 0 {
		decodeErr = json.Unmarshal(body, &envelope)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode, Code: envelope.Code}
		c.diagnostic(errorCode(apiErr))
		if resp.StatusCode == http.StatusTooManyRequests {
			delay := retryDelay(resp.Header.Get("Retry-After"), envelope.RetryAfter)
			c.mu.Lock()
			c.retryAfter = time.Now().Add(delay)
			c.mu.Unlock()
			return nil, errors.Join(adapter.ErrBusy, apiErr)
		}
		return nil, apiErr
	}
	if decodeErr != nil {
		if mutation {
			return nil, adapter.ErrUnknownResult
		}
		return nil, errors.New("DISCORD_RESPONSE_INVALID")
	}
	return body, nil
}

func retryDelay(header string, bodySeconds float64) time.Duration {
	delay := time.Second
	if seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64); err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds > 0 {
		delay = min(time.Duration(seconds*float64(time.Second)), time.Hour)
	} else if !math.IsNaN(bodySeconds) && !math.IsInf(bodySeconds, 0) && bodySeconds > 0 {
		delay = min(time.Duration(bodySeconds*float64(time.Second)), time.Hour)
	}
	return max(delay, 250*time.Millisecond)
}

func (c *Client) jsonRequest(ctx context.Context, method, path string, value any, mutation bool) ([]byte, error) {
	var data []byte
	var err error
	if value != nil {
		data, err = json.Marshal(value)
		if err != nil {
			return nil, errors.New("DISCORD_REQUEST_INVALID")
		}
	}
	return c.request(ctx, method, path, "application/json", data, mutation)
}
