package rendering

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
)

func writeDummyExecutable(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dummy-browser.bin")
	if err := os.WriteFile(p, []byte("not-a-real-browser"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustNewService(t *testing.T, opts Options) *Service {
	t.Helper()
	svc, err := New(context.Background(), t.TempDir(), opts)
	if err != nil {
		t.Fatalf("New service failed: %v", err)
	}
	t.Cleanup(svc.Close)
	return svc
}

func writeResourceFixture(t *testing.T, svc *Service, id string, img []byte, expiresAt time.Time, overrideSHA string) render.Result {
	t.Helper()
	sum := sha256.Sum256(img)
	shaHex := hex.EncodeToString(sum[:])
	if overrideSHA != "" {
		shaHex = overrideSHA
	}
	now := time.Now().UTC()
	res := render.Result{
		ResourceID: id,
		MIME:       "image/png",
		Width:      900,
		Height:     1100,
		SHA256:     shaHex,
		Size:       int64(len(img)),
		CreatedAt:  now,
		ExpiresAt:  expiresAt,
	}
	if err := securefs.AtomicWrite(filepath.Join(svc.dir, id+".image"), img); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if err := securefs.AtomicWrite(filepath.Join(svc.dir, id+".json"), raw); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestServiceNewValidationAndBrowserLifecycle(t *testing.T) {
	dir := t.TempDir()
	dummyExe := writeDummyExecutable(t)

	invalidOpts := []Options{
		{Concurrency: 0, QueueSize: 1, Timeout: time.Second},
		{Concurrency: 5, QueueSize: 1, Timeout: time.Second},
		{Concurrency: 1, QueueSize: 0, Timeout: time.Second},
		{Concurrency: 1, QueueSize: 65, Timeout: time.Second},
		{Concurrency: 1, QueueSize: 1, Timeout: 500 * time.Millisecond},
		{Concurrency: 1, QueueSize: 1, Timeout: 3 * time.Minute},
		{Concurrency: 1, QueueSize: 1, Timeout: time.Second, BrowserPath: filepath.Join(dir, "missing"), BrowserVersion: "142.0.0.0"},
		{Concurrency: 1, QueueSize: 1, Timeout: time.Second, BrowserPath: dir, BrowserVersion: "142.0.0.0"},
		{Concurrency: 1, QueueSize: 1, Timeout: time.Second, BrowserPath: dummyExe, BrowserVersion: ""},
	}
	for i, opts := range invalidOpts {
		if _, err := New(context.Background(), t.TempDir(), opts); err == nil {
			t.Errorf("case %d: expected New(%+v) to fail", i, opts)
		}
	}

	svc := mustNewService(t, Options{Concurrency: 2, QueueSize: 4, Timeout: 2 * time.Second})
	if svc.Enabled() {
		t.Fatal("expected Enabled() == false before setting browser")
	}
	templates, err := svc.Catalog.List()
	if err != nil || len(templates) != 4 {
		t.Fatalf("expected 4 seeded builtin templates, got %d err=%v", len(templates), err)
	}

	// SetBrowser validation errors.
	if err := svc.SetBrowser(dummyExe, ""); err == nil {
		t.Fatal("expected error setting path without version")
	}
	if err := svc.SetBrowser("", "HeadlessChrome/142.0.0.0"); err == nil {
		t.Fatal("expected error setting version without path")
	}
	if err := svc.SetBrowser(filepath.Join(dir, "nope"), "142.0"); err == nil {
		t.Fatal("expected error setting missing path")
	}
	if err := svc.SetBrowser(dir, "142.0"); err == nil {
		t.Fatal("expected error setting directory path")
	}

	if err := svc.SetBrowser("  "+dummyExe+"  ", "  HeadlessChrome/142.0.7444.59  "); err != nil {
		t.Fatalf("SetBrowser failed: %v", err)
	}
	if !svc.Enabled() {
		t.Fatal("expected Enabled() == true after SetBrowser")
	}
	gotPath, gotVer := svc.BrowserInfo()
	if gotPath != dummyExe || gotVer != "HeadlessChrome/142.0.7444.59" {
		t.Fatalf("BrowserInfo() = (%q, %q)", gotPath, gotVer)
	}

	// Clearing browser disables renderer.
	if err := svc.SetBrowser("", ""); err != nil {
		t.Fatalf("clearing SetBrowser failed: %v", err)
	}
	if svc.Enabled() {
		t.Fatal("expected Enabled() == false after clearing browser")
	}

	// Closed service rejects SetBrowser.
	svc.Close()
	if err := svc.SetBrowser(dummyExe, "HeadlessChrome/142.0.7444.59"); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close, got %v", err)
	}
}

func TestServiceProviders(t *testing.T) {
	svc := mustNewService(t, Options{Concurrency: 1, QueueSize: 2, Timeout: time.Second})

	if err := svc.RegisterProvider("BadID", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}); err == nil {
		t.Fatal("expected error for invalid provider ID")
	}
	if err := svc.RegisterProvider("valid.provider", nil); err == nil {
		t.Fatal("expected error for nil provider")
	}

	var received []byte
	err := svc.RegisterProvider("echo", func(ctx context.Context, req json.RawMessage) (json.RawMessage, error) {
		received = append([]byte(nil), req...)
		// Mutate slice passed into provider to verify caller slice is protected.
		if len(req) > 0 {
			req[0] = 'X'
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		t.Fatalf("RegisterProvider failed: %v", err)
	}
	// Duplicate registration rejected.
	if err := svc.RegisterProvider("echo", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}); err == nil {
		t.Fatal("expected error on duplicate provider registration")
	}

	if _, err := svc.Provider(context.Background(), "missing", json.RawMessage(`{}`)); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for unknown provider, got %v", err)
	}

	callerReq := json.RawMessage(`{"ping":1}`)
	out, err := svc.Provider(context.Background(), "echo", callerReq)
	if err != nil {
		t.Fatalf("Provider failed: %v", err)
	}
	if string(out) != `{"ok":true}` || string(received) != `{"ping":1}` || string(callerReq) != `{"ping":1}` {
		t.Fatalf("unexpected provider IO: out=%s received=%s callerReq=%s", out, received, callerReq)
	}

	// Provider returning invalid JSON or empty bytes is rejected.
	if err := svc.RegisterProvider("badjson", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{invalid`), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Provider(context.Background(), "badjson", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected error for invalid provider JSON response")
	}
	if err := svc.RegisterProvider("empty", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Provider(context.Background(), "empty", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected error for empty provider JSON response")
	}

	// Provider respecting timeout context.
	if err := svc.RegisterProvider("slow", func(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := svc.Provider(shortCtx, "slow", json.RawMessage(`{}`)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded from slow provider, got %v", err)
	}

	svc.Close()
	if err := svc.RegisterProvider("afterclose", func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}); err == nil {
		t.Fatal("expected RegisterProvider after Close to fail")
	}
	if _, err := svc.Provider(context.Background(), "echo", json.RawMessage(`{}`)); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close, got %v", err)
	}
}

func TestServiceRenderConcurrencyQueueAndValidation(t *testing.T) {
	dummyExe := writeDummyExecutable(t)
	svc := mustNewService(t, Options{
		BrowserPath:    dummyExe,
		BrowserVersion: "HeadlessChrome/142.0.7444.59",
		Concurrency:    2,
		QueueSize:      2,
		Timeout:        time.Second,
	})

	// 1. Unconfigured browser fails with RENDERER_UNAVAILABLE.
	noBrowser := mustNewService(t, Options{Concurrency: 1, QueueSize: 1, Timeout: time.Second})
	if _, err := noBrowser.Render(context.Background(), render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{}`)}); !fault.Is(err, "RENDERER_UNAVAILABLE") {
		t.Fatalf("expected RENDERER_UNAVAILABLE, got %v", err)
	}

	// 2. Queue full -> immediate BUSY.
	totalCap := cap(svc.queue) // Concurrency + QueueSize = 4
	if totalCap != 4 {
		t.Fatalf("unexpected queue capacity %d, want 4", totalCap)
	}
	for i := 0; i < totalCap; i++ {
		svc.queue <- struct{}{}
	}
	if _, err := svc.Render(context.Background(), render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{}`)}); !fault.Is(err, "BUSY") {
		t.Fatalf("expected BUSY when queue is full, got %v", err)
	}
	for i := 0; i < totalCap; i++ {
		<-svc.queue
	}

	// 3. Slots saturated -> QueueSize requests wait in queue, extra request gets BUSY,
	//    and waiting requests abort cleanly on context cancellation without leaking queue tokens.
	for i := 0; i < cap(svc.slots); i++ {
		svc.slots <- struct{}{}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	waitReady := make(chan struct{})
	var queuedMu sync.Mutex
	queuedCtxs := make([]context.CancelFunc, 0, 2)

	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		queuedCtxs = append(queuedCtxs, cancel)
		wg.Add(1)
		go func(c context.Context) {
			defer wg.Done()
			_, err := svc.Render(c, render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{}`)})
			errs <- err
		}(ctx)
	}
	// Wait until both goroutines enter s.queue.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(svc.queue) == 2 {
			close(waitReady)
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-waitReady:
	default:
		t.Fatal("timed out waiting for queued renders to enter queue")
	}

	// Now queue has 2 items; slots=2, queue cap=4 -> fill remaining 2 queue slots and confirm next gets BUSY.
	svc.queue <- struct{}{}
	svc.queue <- struct{}{}
	if _, err := svc.Render(context.Background(), render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{}`)}); !fault.Is(err, "BUSY") {
		t.Fatalf("expected BUSY when Concurrency+QueueSize saturated, got %v", err)
	}
	<-svc.queue
	<-svc.queue

	// Cancel the two queued requests and verify they exit with context.Canceled and drain svc.queue.
	queuedMu.Lock()
	for _, cancel := range queuedCtxs {
		cancel()
	}
	queuedMu.Unlock()
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from waiting render, got %v", err)
		}
	}
	if len(svc.queue) != 0 {
		t.Fatalf("expected svc.queue drained after cancel, len=%d", len(svc.queue))
	}
	for i := 0; i < cap(svc.slots); i++ {
		<-svc.slots
	}

	// 4. Schema & dimension validation cases (all fail before Chromium launch).
	// Import an unpublished template to verify unpublished check.
	mUnpub := validTemplateManifest("unpub.tpl", "1.0.0")
	var zBuf bytes.Buffer
	zw := zip.NewWriter(&zBuf)
	rawM, _ := json.Marshal(mUnpub)
	w1, _ := zw.Create("template.json")
	_, _ = w1.Write(rawM)
	w2, _ := zw.Create("index.html")
	_, _ = w2.Write([]byte("<html></html>"))
	_ = zw.Close()
	if _, err := svc.Catalog.Import(context.Background(), bytes.NewReader(zBuf.Bytes())); err != nil {
		t.Fatal(err)
	}

	validInv := json.RawMessage(`{"player":{"name":"Steve"},"captured_at":"2026-01-01T00:00:00Z","data":{}}`)
	validationCases := []struct {
		name     string
		req      render.Request
		wantCode string
	}{
		{
			name:     "unknown template",
			req:      render.Request{TemplateID: "no.such.template", Data: json.RawMessage(`{}`)},
			wantCode: "NOT_FOUND",
		},
		{
			name:     "unpublished template without revision",
			req:      render.Request{TemplateID: "unpub.tpl", Data: json.RawMessage(`{"title":"hi"}`)},
			wantCode: "NOT_FOUND",
		},
		{
			name:     "missing required schema fields",
			req:      render.Request{TemplateID: "ultra.inventory", Data: json.RawMessage(`{"player":{"name":"Steve"}}`)},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "invalid data json",
			req:      render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{bad`)},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "invalid theme json",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Theme: json.RawMessage(`{bad`)},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "oversized css",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, CSS: string(bytes.Repeat([]byte("a"), (64<<10)+1))},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "oversized locale",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Locale: "123456789012345678901234567890123"},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "width below min",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Width: 32},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "width above max",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Width: 5000},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "height below min",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Height: 63},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "height above max",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Height: 9000},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "scale NaN",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Scale: math.NaN()},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "scale Inf",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Scale: math.Inf(1)},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "scale too high",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Scale: 3.5},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "total pixels exceed 32e6",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Width: 4096, Height: 4096, Scale: 2},
			wantCode: "INVALID_INPUT",
		},
		{
			name:     "unsupported format",
			req:      render.Request{TemplateID: "ultra.inventory", Data: validInv, Format: "webp"},
			wantCode: "INVALID_INPUT",
		},
	}

	for _, tc := range validationCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.Render(context.Background(), tc.req); !fault.Is(err, tc.wantCode) {
				t.Fatalf("%s: got %v, want %s", tc.name, err, tc.wantCode)
			}
		})
	}

	// Closed service rejects Render.
	svc.Close()
	if _, err := svc.Render(context.Background(), render.Request{TemplateID: "baizhou.online", Data: json.RawMessage(`{}`)}); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close, got %v", err)
	}
}

func TestServiceResourceReadExpiryAndCleanup(t *testing.T) {
	svc := mustNewService(t, Options{Concurrency: 1, QueueSize: 1, Timeout: time.Second})

	// Invalid IDs return NOT_FOUND.
	for _, badID := range []string{"", "short", "INVALID_UPPER_CASE_32_CHARS_0000", "../12345678901234567890123456789012", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if _, _, err := svc.Resource(badID); !fault.Is(err, "NOT_FOUND") {
			t.Errorf("Resource(%q) = %v, want NOT_FOUND", badID, err)
		}
	}

	// Active resource succeeds with exact metadata and payload.
	activeID := securefs.ID()
	activeBytes := []byte("fake-png-payload")
	wantMeta := writeResourceFixture(t, svc, activeID, activeBytes, time.Now().UTC().Add(5*time.Minute), "")
	gotMeta, gotBytes, err := svc.Resource(activeID)
	if err != nil {
		t.Fatalf("Resource(active) failed: %v", err)
	}
	if gotMeta.ResourceID != wantMeta.ResourceID || gotMeta.SHA256 != wantMeta.SHA256 || !bytes.Equal(gotBytes, activeBytes) {
		t.Fatalf("Resource(active) mismatch: meta=%+v bytes=%q", gotMeta, gotBytes)
	}

	// Expired resource returns NOT_FOUND.
	expiredID := securefs.ID()
	writeResourceFixture(t, svc, expiredID, []byte("expired-bytes"), time.Now().UTC().Add(-time.Minute), "")
	if _, _, err := svc.Resource(expiredID); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for expired resource, got %v", err)
	}

	// Tampered image file triggers digest mismatch.
	tamperedID := securefs.ID()
	writeResourceFixture(t, svc, tamperedID, []byte("original"), time.Now().UTC().Add(5*time.Minute), "")
	if err := os.WriteFile(filepath.Join(svc.dir, tamperedID+".image"), []byte("corrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Resource(tamperedID); err == nil {
		t.Fatal("expected error for tampered resource digest mismatch")
	}

	// Corrupt JSON and orphan .image fixtures for cleanupLocked.
	corruptID := securefs.ID()
	if err := os.WriteFile(filepath.Join(svc.dir, corruptID+".json"), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc.dir, corruptID+".image"), []byte("orphan-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	orphanID := securefs.ID()
	if err := os.WriteFile(filepath.Join(svc.dir, orphanID+".image"), []byte("no-json"), 0o600); err != nil {
		t.Fatal(err)
	}

	svc.mu.Lock()
	err = svc.cleanupLocked()
	svc.mu.Unlock()
	if err != nil {
		t.Fatalf("cleanupLocked failed: %v", err)
	}

	// Expired, corrupt, and orphan files are gone; active and valid tampered metadata remain.
	for _, removed := range []string{
		expiredID + ".json", expiredID + ".image",
		corruptID + ".json", corruptID + ".image",
		orphanID + ".image",
	} {
		if _, err := os.Stat(filepath.Join(svc.dir, removed)); !os.IsNotExist(err) {
			t.Errorf("expected %q removed by cleanupLocked, err=%v", removed, err)
		}
	}
	if _, _, err := svc.Resource(activeID); err != nil {
		t.Fatalf("expected active resource preserved after cleanupLocked, got %v", err)
	}
}
