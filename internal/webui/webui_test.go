package webui

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

type failingFS struct{}

func (failingFS) Open(string) (fs.File, error) {
	return nil, errors.New("read failed")
}

func assertSecurityHeaders(t *testing.T, h http.Header) {
	t.Helper()
	want := map[string]string{
		"Cache-Control":           "no-store",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
}

func TestNewStatusToggleAndAssetSelection(t *testing.T) {
	svc := New(false)
	if svc.Status().Enabled {
		t.Fatal("expected New(false).Status().Enabled = false")
	}
	svc.SetEnabled(true)
	if !svc.Status().Enabled {
		t.Fatal("expected Status().Enabled = true after SetEnabled(true)")
	}
	svc.SetEnabled(false)
	if svc.Status().Enabled {
		t.Fatal("expected Status().Enabled = false after SetEnabled(false)")
	}

	// Verify asset tree selection matches the recorded source.sha256 rule.
	assetsSub, err := fs.Sub(embedded, "assets")
	if err != nil {
		t.Fatal(err)
	}
	wantAssets, err := fs.ReadFile(assetsSub, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	wantServed := wantAssets
	if recorded, err := embedded.ReadFile("optimized/dist/source.sha256"); err == nil && strings.TrimSpace(string(recorded)) == digest(assetsSub) {
		if distHTML, err := embedded.ReadFile("optimized/dist/index.html"); err == nil {
			wantServed = distHTML
		}
	}

	svcEnabled := New(true)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	svcEnabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != string(wantServed) {
		t.Fatal("served index.html does not match expected embedded bundle selection")
	}
}

func TestDigest(t *testing.T) {
	fsA := fstest.MapFS{
		"index.html":    {Data: []byte("<h1>hi</h1>")},
		"sub":           {Mode: fs.ModeDir},
		"sub/app.js":    {Data: []byte("console.log(1)")},
	}
	fsSame := fstest.MapFS{
		"index.html": {Data: []byte("<h1>hi</h1>")},
		"sub/app.js": {Data: []byte("console.log(1)")},
	}
	fsChanged := fstest.MapFS{
		"index.html": {Data: []byte("<h1>hi</h1>")},
		"sub/app.js": {Data: []byte("console.log(2)")},
	}

	dA := digest(fsA)
	if len(dA) != 64 {
		t.Fatalf("expected 64-char sha256 hex, got %q", dA)
	}
	if dA != digest(fsSame) {
		t.Fatal("expected empty directory presence not to alter digest")
	}
	if dA == digest(fsChanged) {
		t.Fatal("expected content change to alter digest")
	}
	if got := digest(failingFS{}); got != "" {
		t.Fatalf("expected failing FS digest = \"\", got %q", got)
	}
}

func TestServeHTTPSecurityHeadersDisabledAndMethods(t *testing.T) {
	svc := New(false)

	// Disabled service returns 404 for GET and POST (before method check) with security headers.
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/", nil)
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("disabled %s / = %d, want 404", method, rec.Code)
		}
		assertSecurityHeaders(t, rec.Header())
	}

	svc.SetEnabled(true)

	// Enabled service rejects non-GET/HEAD with 405 and Allow header.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/", nil)
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("enabled %s / = %d, want 405", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
			t.Fatalf("Allow header = %q, want 'GET, HEAD'", allow)
		}
		assertSecurityHeaders(t, rec.Header())
	}

	// GET / and GET /index.html return identical 200 OK content.
	recRoot := httptest.NewRecorder()
	svc.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", recRoot.Code)
	}
	assertSecurityHeaders(t, recRoot.Header())
	if !strings.Contains(recRoot.Body.String(), "ShitBotUltra") {
		t.Fatal("expected GET / body to contain ShitBotUltra")
	}

	recIndex := httptest.NewRecorder()
	svc.ServeHTTP(recIndex, httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if recIndex.Code != http.StatusOK || recIndex.Body.String() != recRoot.Body.String() {
		t.Fatalf("GET /index.html mismatch: code=%d", recIndex.Code)
	}

	// HEAD / returns 200 with empty body and matching Content-Type.
	recHead := httptest.NewRecorder()
	svc.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/", nil))
	if recHead.Code != http.StatusOK {
		t.Fatalf("HEAD / = %d, want 200", recHead.Code)
	}
	if recHead.Body.Len() != 0 {
		t.Fatalf("expected empty body for HEAD /, got %d bytes", recHead.Body.Len())
	}
	assertSecurityHeaders(t, recHead.Header())

	// Static PNG asset served cleanly.
	recPNG := httptest.NewRecorder()
	svc.ServeHTTP(recPNG, httptest.NewRequest(http.MethodGet, "/favicon.png", nil))
	if recPNG.Code != http.StatusOK || recPNG.Body.Len() == 0 {
		t.Fatalf("GET /favicon.png = (%d, len=%d), want (200, >0)", recPNG.Code, recPNG.Body.Len())
	}
	if ct := recPNG.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("GET /favicon.png Content-Type = %q, want image/png", ct)
	}
}

func TestServeHTTPPathValidationAndNonRegularFiles(t *testing.T) {
	svc := &Service{
		files: fstest.MapFS{
			"index.html": {Data: []byte("<html>ok</html>")},
			"sub":        {Mode: fs.ModeDir | 0o755},
			"sub/a.js":   {Data: []byte("export default 1;")},
			"pipe":       {Mode: fs.ModeNamedPipe | 0o600},
			"dangling":   {Mode: fs.ModeSymlink | 0o777, Data: []byte("nonexistent")},
		},
	}
	svc.SetEnabled(true)

	notFoundPaths := []string{
		"/missing.js",
		"/sub",
		"/sub/",
		"/pipe",
		"/dangling",
		"/../secret",
		"/./index.html",
		"/sub//a.js",
		"/index.html/",
	}
	for _, p := range notFoundPaths {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = p
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %q = %d, want 404", p, rec.Code)
		}
		assertSecurityHeaders(t, rec.Header())
	}

	// ReadFile failure after Stat returns 404.
	svcFail := &Service{files: failingFS{}}
	svcFail.SetEnabled(true)
	rec := httptest.NewRecorder()
	svcFail.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("failingFS GET / = %d, want 404", rec.Code)
	}
	assertSecurityHeaders(t, rec.Header())
}

func TestServeHTTPConcurrentToggle(t *testing.T) {
	svc := New(true)
	var wg sync.WaitGroup

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				svc.SetEnabled((id+j)%2 == 0)
				_ = svc.Status()
			}
		}(i)
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				rec := httptest.NewRecorder()
				svc.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
				if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
					t.Errorf("unexpected status code during concurrent toggle: %d", rec.Code)
				}
				assertSecurityHeaders(t, rec.Header())
			}
		}()
	}

	wg.Wait()
}
