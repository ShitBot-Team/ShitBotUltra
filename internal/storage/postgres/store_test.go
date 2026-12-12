package postgres

import (
	"context"
	"testing"
)

func TestEmptyDSNRejected(t *testing.T) {
	if _, err := Open(context.Background(), "   ", 0, 0); err == nil {
		t.Fatal("expected empty postgres DSN to return error")
	}
	if err := TestConnection(context.Background(), ""); err == nil {
		t.Fatal("expected empty postgres test DSN to return error")
	}
}
