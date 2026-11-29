package qqofficial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type apiCode int64

func (c *apiCode) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	value := string(data)
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return err
	}
	*c = apiCode(n)
	return nil
}

type errorEnvelope struct {
	Code    apiCode `json:"code"`
	ErrCode apiCode `json:"err_code"`
}

func (e errorEnvelope) code() int64 {
	if e.Code != 0 {
		return int64(e.Code)
	}
	return int64(e.ErrCode)
}

func (e *APIError) Error() string {
	return fmt.Sprintf("QQ_API_REJECTED (HTTP %d, code %d)", e.Status, e.Code)
}

func errorCode(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		return fmt.Sprintf("QQ_API_%d_HTTP_%d", api.Code, api.Status)
	}
	var closed *gatewayError
	if errors.As(err, &closed) {
		return closed.Error()
	}
	if errors.Is(err, adapter.ErrBusy) {
		return "QQ_CAPACITY_EXCEEDED"
	}
	if errors.Is(err, adapter.ErrUnknownResult) {
		return "QQ_RESULT_UNKNOWN"
	}
	if errors.Is(err, adapter.ErrOffline) {
		return "QQ_OFFLINE"
	}
	if errors.Is(err, adapter.ErrUnsupported) {
		return "QQ_UNSUPPORTED_CAPABILITY"
	}
	if err != nil {
		// Only our fixed internal identifiers are exposed. Network errors and
		// response text can contain credentials, URLs or user-controlled data.
		code := err.Error()
		if strings.HasPrefix(code, "QQ_") && len(code) <= 80 && !strings.ContainsFunc(code, func(r rune) bool { return r != '_' && (r < 'A' || r > 'Z') }) {
			return code
		}
		return "QQ_CONNECTION_LOST"
	}
	return ""
}

// Access tokens are shared by concurrent senders. Refresh only within the
// official 60-second overlap; earlier refreshes can return the old token.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" && time.Until(c.expires) > 45*time.Second {
		return c.token, nil
	}
	data, _ := json.Marshal(map[string]string{"appId": c.cfg.AccountID, "clientSecret": c.cfg.Token})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, productionAPI+"/app/getAppAccessToken", bytes.NewReader(data))
	if err != nil {
		return "", errors.New("QQ_TOKEN_REQUEST_FAILED")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return "", errors.New("QQ_TOKEN_REQUEST_FAILED")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return "", errors.New("QQ_TOKEN_RESPONSE_INVALID")
	}
	var result struct {
		errorEnvelope
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	if json.Unmarshal(body, &result) != nil {
		return "", errors.New("QQ_TOKEN_RESPONSE_INVALID")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || result.code() != 0 {
		return "", &APIError{Status: response.StatusCode, Code: result.code()}
	}
	// QQ has returned both a JSON string and a JSON number for expires_in.
	var expiry string
	if json.Unmarshal(result.ExpiresIn, &expiry) != nil {
		expiry = string(result.ExpiresIn)
	}
	seconds, err := strconv.ParseInt(expiry, 10, 64)
	if err != nil || seconds < 1 || seconds > 24*60*60 || result.AccessToken == "" || len(result.AccessToken) > 8192 {
		return "", errors.New("QQ_TOKEN_RESPONSE_INVALID")
	}
	c.token, c.expires = result.AccessToken, time.Now().Add(time.Duration(seconds)*time.Second)
	return c.token, nil
}

// request performs exactly one HTTP operation. A message POST is never
// repeated after transport errors, token errors, rate limits or server errors.
func (c *Client) request(ctx context.Context, method, path, contentType string, payload []byte, mutation bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("QQ_REQUEST_INVALID")
	}
	req.Header.Set("Authorization", "QQBot "+token)
	req.Header.Set("X-Union-Appid", c.cfg.AccountID)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if mutation {
			return nil, adapter.ErrUnknownResult
		}
		return nil, errors.New("QQ_REQUEST_FAILED")
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if readErr != nil || len(body) > 2<<20 {
		if mutation {
			return nil, adapter.ErrUnknownResult
		}
		return nil, errors.New("QQ_RESPONSE_INVALID")
	}
	var result errorEnvelope
	decodeErr := json.Unmarshal(body, &result)
	if mutation && resp.StatusCode >= 500 {
		return nil, adapter.ErrUnknownResult
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (decodeErr == nil && result.code() != 0) {
		apiErr := &APIError{Status: resp.StatusCode, Code: result.code()}
		c.diagnostic(errorCode(apiErr))
		if resp.StatusCode == http.StatusUnauthorized || result.code() == 40014 || result.code() == 11243 || result.code() == 11244 {
			// Refresh before the next operation, without replaying this POST.
			c.tokenMu.Lock()
			if c.token == token {
				c.expires = time.Time{}
			}
			c.tokenMu.Unlock()
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			delay := time.Second
			if seconds, parseErr := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); parseErr == nil && seconds > 0 {
				delay = time.Duration(min(seconds, 3600)) * time.Second
			} else if until, parseErr := http.ParseTime(resp.Header.Get("Retry-After")); parseErr == nil && until.After(time.Now()) {
				delay = min(time.Until(until), time.Hour)
			}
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
		return nil, errors.New("QQ_RESPONSE_INVALID")
	}
	return body, nil
}

func (c *Client) invalidateToken() {
	c.tokenMu.Lock()
	c.expires = time.Time{}
	c.tokenMu.Unlock()
}

func (c *Client) jsonRequest(ctx context.Context, method, path string, value any, mutation bool) ([]byte, error) {
	var data []byte
	var err error
	if value != nil {
		data, err = json.Marshal(value)
	}
	if err != nil {
		return nil, errors.New("QQ_REQUEST_INVALID")
	}
	return c.request(ctx, method, path, "application/json", data, mutation)
}
