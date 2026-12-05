package fault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

func TestErrorNewAndIs(t *testing.T) {
	err := New("BIND_CONFLICT", "player already bound")
	if err.Error() != "BIND_CONFLICT: player already bound" {
		t.Fatalf("unexpected Error() string: %q", err.Error())
	}

	var fe *Error
	if !errors.As(err, &fe) {
		t.Fatal("expected errors.As to match *Error")
	}
	raw, marshalErr := json.Marshal(fe)
	if marshalErr != nil {
		t.Fatalf("json.Marshal failed: %v", marshalErr)
	}
	if string(raw) != `{"code":"BIND_CONFLICT","message":"player already bound"}` {
		t.Fatalf("unexpected JSON serialization: %s", raw)
	}

	wrapped := fmt.Errorf("request failed: %w", err)
	if !Is(err, "BIND_CONFLICT") {
		t.Fatal("expected Is to match direct *Error")
	}
	if !Is(wrapped, "BIND_CONFLICT") {
		t.Fatal("expected Is to match wrapped *Error")
	}
	if Is(wrapped, "OTHER_CODE") {
		t.Fatal("expected Is not to match different code")
	}
	if Is(errors.New("plain error"), "BIND_CONFLICT") {
		t.Fatal("expected Is to return false for non-*Error")
	}
	if Is(nil, "BIND_CONFLICT") {
		t.Fatal("expected Is to return false for nil")
	}
}

func TestPublic(t *testing.T) {
	custom := &Error{Code: "INVALID_INPUT", Message: "参数无效"}
	tests := []struct {
		name        string
		err         error
		wantCode    string
		wantMessage string
	}{
		{
			name:        "direct deadline exceeded",
			err:         context.DeadlineExceeded,
			wantCode:    "DEADLINE_EXCEEDED",
			wantMessage: "操作超时",
		},
		{
			name:        "wrapped deadline exceeded",
			err:         fmt.Errorf("query timed out: %w", context.DeadlineExceeded),
			wantCode:    "DEADLINE_EXCEEDED",
			wantMessage: "操作超时",
		},
		{
			name:        "direct canceled",
			err:         context.Canceled,
			wantCode:    "CANCELED",
			wantMessage: "操作已取消",
		},
		{
			name:        "wrapped canceled",
			err:         fmt.Errorf("aborted: %w", context.Canceled),
			wantCode:    "CANCELED",
			wantMessage: "操作已取消",
		},
		{
			name:        "direct fault error",
			err:         custom,
			wantCode:    "INVALID_INPUT",
			wantMessage: "参数无效",
		},
		{
			name:        "wrapped fault error",
			err:         fmt.Errorf("handler: %w", custom),
			wantCode:    "INVALID_INPUT",
			wantMessage: "参数无效",
		},
		{
			name:        "internal driver error redacted",
			err:         errors.New("sqlite: database disk image is malformed at /secret/path"),
			wantCode:    "INTERNAL",
			wantMessage: "服务暂时不可用",
		},
		{
			name:        "os error redacted",
			err:         os.ErrPermission,
			wantCode:    "INTERNAL",
			wantMessage: "服务暂时不可用",
		},
		{
			name:        "nil error yields internal",
			err:         nil,
			wantCode:    "INTERNAL",
			wantMessage: "服务暂时不可用",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Public(tc.err)
			if got == nil {
				t.Fatal("Public returned nil")
			}
			if got.Code != tc.wantCode || got.Message != tc.wantMessage {
				t.Fatalf("Public(%v) = %+v, want {Code:%q Message:%q}", tc.err, got, tc.wantCode, tc.wantMessage)
			}
		})
	}
}
