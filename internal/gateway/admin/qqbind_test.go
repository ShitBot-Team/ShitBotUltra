package admin

import (
	"net/http"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
)

func TestQQBindEndpointsValidationAndNotFound(t *testing.T) {
	env := newAdminTestEnv(t, func(_ string, _ *config.Config) {})

	// Invalid task ID returns 400.
	code, body := doAdminJSONReq(t, env.handler, http.MethodPost, "/api/v1/qq-official/bind-tasks/not-a-valid-id/poll", nil)
	if code != http.StatusBadRequest || decodeAPIErrorCode(t, body) != "INVALID_INPUT" {
		t.Fatalf("expected 400 INVALID_INPUT for invalid poll id, got %d: %s", code, string(body))
	}

	code, body = doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/qq-official/bind-tasks/bad/qr.png", nil)
	if code != http.StatusBadRequest || decodeAPIErrorCode(t, body) != "INVALID_INPUT" {
		t.Fatalf("expected 400 INVALID_INPUT for invalid qr id, got %d: %s", code, string(body))
	}

	code, body = doAdminJSONReq(t, env.handler, http.MethodDelete, "/api/v1/qq-official/bind-tasks/bad", nil)
	if code != http.StatusBadRequest || decodeAPIErrorCode(t, body) != "INVALID_INPUT" {
		t.Fatalf("expected 400 INVALID_INPUT for invalid delete id, got %d: %s", code, string(body))
	}

	// Well-formed missing task ID returns 404 on poll and qr.png, 204 on DELETE.
	missingID := "0123456789abcdef0123456789abcdef"
	code, body = doAdminJSONReq(t, env.handler, http.MethodPost, "/api/v1/qq-official/bind-tasks/"+missingID+"/poll", nil)
	if code != http.StatusNotFound || decodeAPIErrorCode(t, body) != "NOT_FOUND" {
		t.Fatalf("expected 404 NOT_FOUND for missing poll id, got %d: %s", code, string(body))
	}
	code, body = doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/qq-official/bind-tasks/"+missingID+"/qr.png", nil)
	if code != http.StatusNotFound || decodeAPIErrorCode(t, body) != "NOT_FOUND" {
		t.Fatalf("expected 404 NOT_FOUND for missing qr id, got %d: %s", code, string(body))
	}
	code, _ = doAdminJSONReq(t, env.handler, http.MethodDelete, "/api/v1/qq-official/bind-tasks/"+missingID, nil)
	if code != http.StatusNoContent {
		t.Fatalf("expected 204 for delete missing id, got %d", code)
	}
}
