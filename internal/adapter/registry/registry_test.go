package registry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type stubAdapter struct {
	cfg adapter.Config
}

func (s *stubAdapter) Run(context.Context, adapter.Sink) error { return nil }

func (s *stubAdapter) Send(context.Context, adapter.Conversation, adapter.Message) (adapter.Receipt, error) {
	return adapter.Receipt{}, nil
}

func (s *stubAdapter) Status() adapter.Status {
	return adapter.Status{ID: s.cfg.ID, Type: "stub", State: "stopped"}
}

func TestRegistryRegisterAndCreate(t *testing.T) {
	r := New()
	if r == nil {
		t.Fatal("New() returned nil")
	}

	if _, err := r.Create("missing", adapter.Config{}); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("Create on unregistered kind = %v, want not registered error", err)
	}

	firstCalled := 0
	if err := r.Register("onebot.v11", func(cfg adapter.Config) (adapter.Adapter, error) {
		firstCalled++
		return &stubAdapter{cfg: cfg}, nil
	}); err != nil {
		t.Fatalf("Register valid kind failed: %v", err)
	}

	// Duplicate registration must fail without overwriting the original factory.
	err := r.Register("onebot.v11", func(cfg adapter.Config) (adapter.Adapter, error) {
		t.Fatal("overwritten factory should never be called")
		return nil, nil
	})
	if err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("duplicate Register = %v, want already registered error", err)
	}

	wantCfg := adapter.Config{
		ID:        "ob-1",
		Endpoint:  "ws://127.0.0.1:8080/ws",
		Token:     "secret",
		AccountID: "123456",
		QueueSize: 32,
	}
	a, err := r.Create("onebot.v11", wantCfg)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if firstCalled != 1 {
		t.Fatalf("first factory call count = %d, want 1", firstCalled)
	}
	stub, ok := a.(*stubAdapter)
	if !ok {
		t.Fatalf("Create returned %T, want *stubAdapter", a)
	}
	if stub.cfg.ID != wantCfg.ID || stub.cfg.AccountID != wantCfg.AccountID || stub.cfg.QueueSize != wantCfg.QueueSize {
		t.Fatalf("factory received %+v, want %+v", stub.cfg, wantCfg)
	}

	// Factory errors must propagate directly.
	factoryErr := errors.New("bad config from factory")
	if err := r.Register("failing", func(adapter.Config) (adapter.Adapter, error) {
		return nil, factoryErr
	}); err != nil {
		t.Fatalf("Register failing kind failed: %v", err)
	}
	if _, err := r.Create("failing", adapter.Config{}); !errors.Is(err, factoryErr) {
		t.Fatalf("Create error = %v, want %v", err, factoryErr)
	}
}

func TestRegistryValidation(t *testing.T) {
	r := New()
	noop := func(adapter.Config) (adapter.Adapter, error) { return &stubAdapter{}, nil }

	invalidKinds := []struct {
		name string
		kind string
	}{
		{name: "empty", kind: ""},
		{name: "leading whitespace", kind: " onebot"},
		{name: "trailing whitespace", kind: "onebot "},
		{name: "control newline", kind: "one\nbot"},
		{name: "control nul", kind: "one\x00bot"},
		{name: "invalid utf8", kind: "\xff"},
		{name: "over 256 bytes", kind: strings.Repeat("a", 257)},
	}
	for _, tc := range invalidKinds {
		t.Run(tc.name, func(t *testing.T) {
			if err := r.Register(tc.kind, noop); err == nil {
				t.Fatalf("Register(%q) unexpectedly succeeded", tc.kind)
			}
		})
	}

	if err := r.Register("qq.official", nil); err == nil {
		t.Fatal("Register with nil factory unexpectedly succeeded")
	}

	// Boundary: exactly 256 bytes is allowed by adapter.ValidID.
	maxKind := strings.Repeat("k", 256)
	if err := r.Register(maxKind, noop); err != nil {
		t.Fatalf("Register(256 chars) failed: %v", err)
	}
	if _, err := r.Create(maxKind, adapter.Config{}); err != nil {
		t.Fatalf("Create(256 chars) failed: %v", err)
	}
}

func TestRegistryConcurrentAccess(t *testing.T) {
	r := New()
	const workers = 24
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(i int) {
			defer wg.Done()
			kind := fmt.Sprintf("kind-%d", i%6)
			_ = r.Register(kind, func(cfg adapter.Config) (adapter.Adapter, error) {
				return &stubAdapter{cfg: cfg}, nil
			})
			a, err := r.Create(kind, adapter.Config{ID: kind})
			if err != nil {
				t.Errorf("Create(%q) failed after Register: %v", kind, err)
				return
			}
			if a.Status().ID != kind {
				t.Errorf("Status().ID = %q, want %q", a.Status().ID, kind)
			}
		}(i)
	}
	wg.Wait()
}
