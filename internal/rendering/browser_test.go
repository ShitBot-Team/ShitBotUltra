package rendering

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering/chromium"
)

func TestTargetPlatform(t *testing.T) {
	cases := []struct {
		goos, goarch string
		wantPlat     string
		wantExe      string
		supported    bool
	}{
		{"windows", "amd64", "win64", "chrome-headless-shell.exe", true},
		{"windows", "386", "win32", "chrome-headless-shell.exe", true},
		{"linux", "amd64", "linux64", "chrome-headless-shell", true},
		{"darwin", "amd64", "mac-x64", "chrome-headless-shell", true},
		{"darwin", "arm64", "mac-arm64", "chrome-headless-shell", true},
		{"linux", "arm64", "linux-arm64", "chrome-headless-shell", false},
	}
	for _, tc := range cases {
		plat, exe, ok := TargetPlatform(tc.goos, tc.goarch)
		if plat != tc.wantPlat || exe != tc.wantExe || ok != tc.supported {
			t.Fatalf("TargetPlatform(%s,%s) = (%q,%q,%v), want (%q,%q,%v)", tc.goos, tc.goarch, plat, exe, ok, tc.wantPlat, tc.wantExe, tc.supported)
		}
	}
}

func TestValidateDownloadURL(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewBrowserManager(context.Background(), dir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	valid := []struct {
		source, url string
	}{
		{SourceOfficial, "https://storage.googleapis.com/chrome-for-testing-public/142.0.7444.59/win64/chrome-headless-shell-win64.zip"},
		{SourceNpmMirror, "https://cdn.npmmirror.com/binaries/chrome-for-testing/142.0.7444.59/win64/chrome-headless-shell-win64.zip"},
		{SourceCustom, "https://downloads.example.com/chrome-headless-shell.zip"},
	}
	for _, tc := range valid {
		if _, err := mgr.validateDownloadURL(tc.source, tc.url); err != nil {
			t.Fatalf("expected valid URL for %s (%s): %v", tc.source, tc.url, err)
		}
	}

	invalid := []struct {
		source, url string
	}{
		{SourceOfficial, "http://storage.googleapis.com/a.zip"},
		{SourceOfficial, "https://cdn.npmmirror.com/binaries/chrome-for-testing/a.zip"},
		{SourceNpmMirror, "https://evil.example.com/chrome.zip"},
		{SourceCustom, "http://downloads.example.com/chrome.zip"},
		{SourceCustom, "https://user:pass@downloads.example.com/chrome.zip"},
		{SourceCustom, "https://localhost/chrome.zip"},
		{SourceCustom, "https://127.0.0.1/chrome.zip"},
		{SourceCustom, "https://169.254.169.254/latest"},
	}
	for _, tc := range invalid {
		if _, err := mgr.validateDownloadURL(tc.source, tc.url); err == nil {
			t.Fatalf("expected rejected URL for %s (%s)", tc.source, tc.url)
		}
	}
}

func buildTestShellZIP(t *testing.T, platform, exeName string, extraFiles map[string]string, symlinkName string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	rootDir := "chrome-headless-shell-" + platform + "/"
	header := &zip.FileHeader{Name: rootDir + exeName, Method: zip.Deflate}
	header.SetMode(0o755)
	w, err := zw.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("fake-chrome-headless-shell-binary")); err != nil {
		t.Fatal(err)
	}
	for name, content := range extraFiles {
		ew, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ew.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if symlinkName != "" {
		sh := &zip.FileHeader{Name: symlinkName, Method: zip.Store}
		sh.SetMode(os.ModeSymlink | 0o777)
		sw, err := zw.CreateHeader(sh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sw.Write([]byte("/etc/passwd")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func configureTestServer(t *testing.T, mgr *BrowserManager, srv *httptest.Server) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	mgr.testHost = u.Host
	mgr.client = srv.Client()
	mgr.endpoints = browserEndpoints{
		officialLastKnownGood:  srv.URL + "/last-known-good.json",
		officialMilestones:     srv.URL + "/milestones.json",
		officialDownloadBase:   srv.URL + "/official/",
		npmmirrorLastKnownGood: srv.URL + "/last-known-good.json",
		npmmirrorMilestones:    srv.URL + "/milestones.json",
		npmmirrorDownloadBase:  srv.URL + "/mirror/",
	}
}

func TestBrowserManagerVersionsAndDownloadLifecycle(t *testing.T) {
	dir := t.TempDir()
	cs, cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(context.Background(), dir, Options{
		Concurrency: cfg.Rendering.Concurrency,
		QueueSize:   cfg.Rendering.QueueSize,
		Timeout:     time.Duration(cfg.Rendering.TimeoutSeconds) * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()

	platform, exeName, supported := TargetPlatform(runtime.GOOS, runtime.GOARCH)
	if !supported {
		t.Skipf("host platform %s/%s not supported", runtime.GOOS, runtime.GOARCH)
	}

	zipBytes, zipSHA := buildTestShellZIP(t, platform, exeName, map[string]string{
		"chrome-headless-shell-" + platform + "/icudtl.dat": "icu",
	}, "")

	var mu sync.Mutex
	var eventsSeen []string
	var lastPhase string
	mgr, err := NewBrowserManager(context.Background(), dir, renderer, cs, func(kind string, data any) {
		mu.Lock()
		defer mu.Unlock()
		eventsSeen = append(eventsSeen, kind)
		if st, ok := data.(BrowserState); ok {
			lastPhase = st.Task.Phase
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/last-known-good.json":
			payload := map[string]any{
				"channels": map[string]any{
					"Stable": map[string]any{
						"channel": "Stable", "version": "142.0.7444.59", "revision": "1522585",
						"downloads": map[string]any{
							"chrome-headless-shell": []map[string]string{
								{"platform": platform, "url": "https://storage.googleapis.com/chrome-for-testing-public/142.0.7444.59/" + platform + "/chrome-headless-shell-" + platform + ".zip"},
							},
						},
					},
					"Beta": map[string]any{
						"channel": "Beta", "version": "143.0.7499.4", "revision": "1530000",
						"downloads": map[string]any{
							"chrome-headless-shell": []map[string]string{
								{"platform": platform, "url": "https://storage.googleapis.com/chrome-for-testing-public/143.0.7499.4/" + platform + "/chrome-headless-shell-" + platform + ".zip"},
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(payload)
		case "/milestones.json":
			payload := map[string]any{
				"milestones": map[string]any{
					"141": map[string]any{
						"milestone": "141", "version": "141.0.7390.122", "revision": "1510000",
						"downloads": map[string]any{
							"chrome-headless-shell": []map[string]string{
								{"platform": platform, "url": "https://storage.googleapis.com/chrome-for-testing-public/141.0.7390.122/" + platform + "/chrome-headless-shell-" + platform + ".zip"},
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(payload)
		case "/mirror/142.0.7444.59/" + platform + "/chrome-headless-shell-" + platform + ".zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	configureTestServer(t, mgr, srv)
	mgr.probeFn = func(ctx context.Context, executable string) (chromium.ProbeResult, error) {
		return chromium.ProbeResult{Product: "HeadlessChrome/142.0.7444.59", Revision: "1522585"}, nil
	}

	versions, err := mgr.Versions(context.Background(), SourceNpmMirror)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions.Items) != 3 || versions.Items[0].Version != "142.0.7444.59" || !versions.Items[0].Recommended {
		t.Fatalf("unexpected versions: %+v", versions.Items)
	}
	wantMirrorPrefix := srv.URL + "/mirror/"
	if len(versions.Items[0].URL) < len(wantMirrorPrefix) || versions.Items[0].URL[:len(wantMirrorPrefix)] != wantMirrorPrefix {
		t.Fatalf("expected npmmirror rewritten URL, got %s", versions.Items[0].URL)
	}

	// Verify bad SHA-256 fails cleanly.
	applyTrue := true
	if _, err := mgr.StartDownload(BrowserDownloadRequest{
		Source:  SourceNpmMirror,
		Version: "142.0.7444.59",
		SHA256:  "0000000000000000000000000000000000000000000000000000000000000000",
		Apply:   &applyTrue,
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !isTaskPhaseActive(mgr.State().Task.Phase) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st := mgr.State(); st.Task.Phase != "failed" || st.Managed.Installed {
		t.Fatalf("expected failed checksum state, got %+v", st)
	}

	// Verify clean download -> probe -> auto-apply.
	if _, err := mgr.StartDownload(BrowserDownloadRequest{
		Source:  SourceNpmMirror,
		Version: "stable",
		SHA256:  zipSHA,
		Apply:   &applyTrue,
	}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !isTaskPhaseActive(mgr.State().Task.Phase) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	st := mgr.State()
	if st.Task.Phase != "ready" || !st.Managed.Installed || !st.RuntimeEnabled {
		t.Fatalf("expected ready & installed & live enabled, got %+v", st)
	}
	if st.Managed.BrowserVersion != "HeadlessChrome/142.0.7444.59" || st.ConfiguredBrowserVersion != "HeadlessChrome/142.0.7444.59" {
		t.Fatalf("unexpected versions after install: %+v", st)
	}
	resolvedExe := config.ResolvePath(dir, st.ConfiguredBrowserPath)
	if _, err := os.Stat(resolvedExe); err != nil {
		t.Fatalf("expected installed executable on disk: %v", err)
	}

	probed, err := mgr.Probe(context.Background(), "")
	if err != nil || probed.Product != "HeadlessChrome/142.0.7444.59" {
		t.Fatalf("unexpected probe result: %+v, err=%v", probed, err)
	}

	// Stale revision apply must fail cleanly with REVISION_CONFLICT.
	if _, err := mgr.Apply("", "", "deadbeef"); err == nil {
		t.Fatal("expected revision conflict")
	}

	// Uninstall cleans managed directory, renderer, and config.yaml.
	afterUninstall, err := mgr.Uninstall()
	if err != nil {
		t.Fatal(err)
	}
	if afterUninstall.Managed.Installed || afterUninstall.RuntimeEnabled || afterUninstall.ConfiguredBrowserPath != "" {
		t.Fatalf("expected clean state after uninstall, got %+v", afterUninstall)
	}
	if _, err := os.Stat(resolvedExe); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected executable removed on uninstall, err=%v", err)
	}

	mu.Lock()
	sawBrowserEvent := len(eventsSeen) > 0 && lastPhase != ""
	mu.Unlock()
	if !sawBrowserEvent {
		t.Fatal("expected rendering.browser events emitted")
	}
}

func TestBrowserManagerNpmMirrorChannelJSONWithoutDownloadsAndDirFallback(t *testing.T) {
	platform, _, supported := TargetPlatform(runtime.GOOS, runtime.GOARCH)
	if !supported {
		t.Skipf("host platform %s/%s not supported", runtime.GOOS, runtime.GOARCH)
	}

	dir := t.TempDir()
	mgr, err := NewBrowserManager(context.Background(), dir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	var lkgStatus atomic.Int64
	lkgStatus.Store(http.StatusOK)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/last-known-good-versions.json":
			if status := int(lkgStatus.Load()); status != http.StatusOK {
				http.Error(w, "not found", status)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channels": map[string]any{
					"Stable": map[string]string{"channel": "Stable", "version": "159.0.8154.59", "revision": "1739869"},
					"Beta":   map[string]string{"channel": "Beta", "version": "160.0.8195.19", "revision": "1758256"},
				},
			})
		case "/binary-index/":
			_ = json.NewEncoder(w).Encode([]map[string]string{
				{"name": "last-known-good-versions.json", "type": "file"},
				{"name": "159.0.8154.59/", "type": "dir"},
				{"name": "160.0.8195.19/", "type": "dir"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	configureTestServer(t, mgr, srv)
	mgr.endpoints.npmmirrorLastKnownGood = srv.URL + "/last-known-good-versions.json"
	mgr.endpoints.npmmirrorMilestones = ""
	mgr.endpoints.npmmirrorDirectory = srv.URL + "/binary-index/"

	versions, err := mgr.Versions(context.Background(), SourceNpmMirror)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions.Items) != 2 || versions.Items[0].Version != "159.0.8154.59" || !versions.Items[0].Recommended {
		t.Fatalf("unexpected mirror versions: %+v", versions.Items)
	}
	wantURL := srv.URL + "/mirror/159.0.8154.59/" + platform + "/chrome-headless-shell-" + platform + ".zip"
	if versions.Items[0].URL != wantURL {
		t.Fatalf("got URL %q, want %q", versions.Items[0].URL, wantURL)
	}

	lkgStatus.Store(http.StatusNotFound)
	fallbackVersions, err := mgr.Versions(context.Background(), SourceNpmMirror)
	if err != nil {
		t.Fatal(err)
	}
	if len(fallbackVersions.Items) != 2 || fallbackVersions.Items[0].Version != "160.0.8195.19" {
		t.Fatalf("unexpected fallback versions: %+v", fallbackVersions.Items)
	}
}

func TestExtractBrowserZipRejectsUnsafeEntriesAndCancel(t *testing.T) {
	badZip, _ := buildTestShellZIP(t, "win64", "chrome-headless-shell.exe", map[string]string{
		"../escape.txt": "bad",
	}, "")
	tmpZip := filepath.Join(t.TempDir(), "bad.zip")
	if err := os.WriteFile(tmpZip, badZip, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractBrowserZip(context.Background(), tmpZip, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected zip-slip rejection")
	}

	symZip, _ := buildTestShellZIP(t, "win64", "chrome-headless-shell.exe", nil, "chrome-headless-shell-win64/link")
	tmpSym := filepath.Join(t.TempDir(), "sym.zip")
	if err := os.WriteFile(tmpSym, symZip, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractBrowserZip(context.Background(), tmpSym, filepath.Join(t.TempDir(), "out2")); err == nil {
		t.Fatal("expected symlink rejection")
	}
}

func TestBrowserManagerCancelDuringDownload(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewBrowserManager(context.Background(), dir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("PK"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	configureTestServer(t, mgr, srv)

	if _, err := mgr.StartDownload(BrowserDownloadRequest{
		Source:      SourceCustom,
		Version:     "142.0.7444.59",
		DownloadURL: srv.URL + "/slow.zip",
	}); err != nil {
		t.Fatal(err)
	}
	<-started
	canceled := mgr.Cancel()
	if canceled.Task.Phase != "canceled" {
		t.Fatalf("expected canceled phase immediately, got %+v", canceled.Task)
	}
	mgr.wg.Wait()
	if st := mgr.State(); st.Task.Phase != "canceled" {
		t.Fatalf("expected final phase canceled, got %+v", st.Task)
	}
}

func TestBrowserArchiveHelpersAndSymlinkContainment(t *testing.T) {
	if !isLikelyExecutable("chrome-headless-shell") || !isLikelyExecutable("libvulkan.so.1") || !isLikelyExecutable("libEGL.dylib") {
		t.Fatal("expected Linux and macOS runtime binaries/shared libraries to be marked executable")
	}

	root := t.TempDir()
	nested := filepath.Join(root, "pkg", "Chromium.app", "Contents", "MacOS", "chrome-headless-shell")
	if err := os.MkdirAll(filepath.Dir(nested), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nested, []byte("bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	found, err := findExecutable(root, "chrome-headless-shell")
	if err != nil {
		t.Fatalf("expected depth-4 executable to be found, got %v", err)
	}
	if found != nested {
		t.Fatalf("findExecutable = %q, want %q", found, nested)
	}

	realRoot := filepath.Join(root, "real-install")
	if err := os.MkdirAll(realRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(root, "alias-install")
	if err := os.Symlink(realRoot, aliasRoot); err == nil {
		missingTarget := filepath.Join(aliasRoot, "142", "chrome-headless-shell")
		if !isPathInside(realRoot, missingTarget) {
			t.Fatalf("expected symlinked missing child %q to resolve inside %q", missingTarget, realRoot)
		}
	}
}
