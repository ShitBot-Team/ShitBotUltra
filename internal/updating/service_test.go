package updating

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	sdk "github.com/ShitBot-Team/ShitBotUltra/sdk/update"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func injectMockHandler(svc *Service, handler http.Handler) {
	svc.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		resp := rec.Result()
		resp.Request = req
		return resp, nil
	})
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func defaultTestOptions(installer sdk.Installer) sdk.Options {
	return sdk.Options{
		Repository:     "ShitBot-Team/ShitBotUltra-CLI",
		CurrentVersion: "1.0.0",
		AssetName:      "shitbotultra-{version}-windows-amd64.zip",
		Installer:      installer,
	}
}

type eventCollector struct {
	mu     sync.Mutex
	events []sdk.State
	ch     chan sdk.State
}

func newEventCollector() *eventCollector {
	return &eventCollector{ch: make(chan sdk.State, 32)}
}

func (c *eventCollector) publish(name string, payload any) {
	if name != "update.changed" {
		return
	}
	st, ok := payload.(sdk.State)
	if !ok {
		return
	}
	c.mu.Lock()
	c.events = append(c.events, st)
	c.mu.Unlock()
	select {
	case c.ch <- st:
	default:
	}
}

func (c *eventCollector) waitTerminal(t *testing.T, svc *Service) sdk.State {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		st := svc.Status()
		if st.Phase == "handed_off" || st.Phase == "failed" {
			return st
		}
		select {
		case <-c.ch:
		case <-deadline:
			t.Fatalf("timed out waiting for terminal update phase; last status=%+v", svc.Status())
		}
	}
}

func TestDownloadAddressValidation(t *testing.T) {
	allowed := []string{
		"https://api.github.com/repos/ShitBot-Team/ShitBotUltra-CLI/releases",
		"https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.1.0/app.zip",
		"https://release-assets.githubusercontent.com/asset.zip",
		"https://objects.githubusercontent.com:443/github-production-release-asset/123",
		"https://github-releases.githubusercontent.com/abc",
	}
	for _, raw := range allowed {
		u, err := url.Parse(raw)
		if err != nil || !downloadAddress(u) {
			t.Errorf("expected downloadAddress(%q) = true (err=%v)", raw, err)
		}
	}

	rejected := []string{
		"http://api.github.com/repos/a/b/releases",
		"https://user:pass@github.com/a/b",
		"https://github.com:8443/a/b",
		"https://evil.example.com/app.zip",
		"https://localhost/app.zip",
		"https://127.0.0.1/app.zip",
		"ftp://github.com/a",
	}
	for _, raw := range rejected {
		u, err := url.Parse(raw)
		if err == nil && downloadAddress(u) {
			t.Errorf("expected downloadAddress(%q) = false", raw)
		}
	}
}

func TestNewValidation(t *testing.T) {
	nopBackup := func(context.Context, string) (string, string, error) { return "", "", nil }
	nopPublish := func(string, any) {}

	if _, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), nil, nopPublish); err == nil {
		t.Fatal("expected error with nil backup")
	}
	if _, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), nopBackup, nil); err == nil {
		t.Fatal("expected error with nil publish")
	}

	badOpts := []sdk.Options{
		{Repository: "invalid-repo", CurrentVersion: "1.0.0", AssetName: "app.zip"},
		{Repository: "-bad/repo", CurrentVersion: "1.0.0", AssetName: "app.zip"},
		{Repository: "a/b/c", CurrentVersion: "1.0.0", AssetName: "app.zip"},
		{Repository: "owner/repo", CurrentVersion: "1.0.0", AssetName: "../app.zip"},
		{Repository: "owner/repo", CurrentVersion: "not-semver", AssetName: "app.zip"},
		{Repository: "owner/repo", CurrentVersion: "1.0.0", AssetName: "app.zip", CheckInterval: 30 * time.Minute},
		{Repository: "owner/repo", CurrentVersion: "1.0.0", AssetName: "app.zip", CheckInterval: 8 * 24 * time.Hour},
		{Repository: "owner/repo", CurrentVersion: "1.0.0", AssetName: "app.zip", MaxDownloadBytes: -1},
		{Repository: "owner/repo", CurrentVersion: "1.0.0", AssetName: "app.zip", MaxDownloadBytes: (2 << 30) + 1},
	}
	for i, opt := range badOpts {
		if _, err := New(context.Background(), t.TempDir(), opt, nopBackup, nopPublish); err == nil {
			t.Errorf("case %d: expected New(%+v) to fail", i, opt)
		}
	}

	svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), nopBackup, nopPublish)
	if err != nil {
		t.Fatalf("New valid failed: %v", err)
	}
	defer svc.Close()
	if svc.options.MaxDownloadBytes != 512<<20 {
		t.Fatalf("expected default MaxDownloadBytes 512MiB, got %d", svc.options.MaxDownloadBytes)
	}
	st := svc.Status()
	if !st.Enabled || st.CanInstall || st.Phase != "idle" || st.CurrentVersion != "1.0.0" {
		t.Fatalf("unexpected initial status: %+v", st)
	}
}

func TestCheckSelectionHeadersDigestAndErrors(t *testing.T) {
	backup := func(context.Context, string) (string, string, error) { return "", "", nil }

	t.Run("selects highest stable release via SHA256SUMS and verifies API headers", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		payload := []byte("release-binary-v1.10.0")
		sumHex := sha256Hex(payload)
		var sawHeaders bool

		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Host + r.URL.Path {
			case "api.github.com/repos/ShitBot-Team/ShitBotUltra-CLI/releases":
				if r.Header.Get("Accept") == "application/vnd.github+json" &&
					r.Header.Get("X-GitHub-Api-Version") == "2022-11-28" &&
					strings.Contains(r.Header.Get("User-Agent"), "ShitBotUltra-update") {
					sawHeaders = true
				}
				releases := []remoteRelease{
					{
						Tag: "v2.0.0-rc.1", Prerelease: true,
						Assets: []remoteAsset{{Name: "shitbotultra-2.0.0-rc.1-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v2.0.0-rc.1/shitbotultra-2.0.0-rc.1-windows-amd64.zip", Size: 10, Digest: "sha256:" + sumHex}},
					},
					{
						Tag: "v3.0.0", Draft: true,
						Assets: []remoteAsset{{Name: "shitbotultra-3.0.0-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v3.0.0/shitbotultra-3.0.0-windows-amd64.zip", Size: 10, Digest: "sha256:" + sumHex}},
					},
					{
						Tag:    "not-semver",
						Assets: []remoteAsset{},
					},
					{
						Tag: "v1.2.0",
						Assets: []remoteAsset{
							{Name: "shitbotultra-1.2.0-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.2.0/shitbotultra-1.2.0-windows-amd64.zip", Size: 10, Digest: "sha256:" + sumHex},
						},
					},
					{
						Tag:  "v1.10.0",
						Body: strings.Repeat("x", 64050),
						Assets: []remoteAsset{
							{Name: "shitbotultra-1.10.0-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.10.0/shitbotultra-1.10.0-windows-amd64.zip", Size: int64(len(payload))},
							{Name: "SHA256SUMS", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.10.0/SHA256SUMS", Size: 200},
						},
					},
				}
				_ = json.NewEncoder(w).Encode(releases)
			case "github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.10.0/SHA256SUMS":
				_, _ = fmt.Fprintf(w, "%s  other-file.zip\r\n%s *shitbotultra-1.10.0-windows-amd64.zip\r\n", strings.Repeat("0", 64), strings.ToUpper(sumHex))
			default:
				http.NotFound(w, r)
			}
		}))

		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if !sawHeaders {
			t.Fatal("expected GitHub API headers on releases request")
		}
		if st.Phase != "idle" || st.Release == nil || st.Release.Version != "v1.10.0" || !st.Release.Available {
			t.Fatalf("unexpected release selected: %+v", st)
		}
		if st.Release.SHA256 != sumHex || st.Release.Size != int64(len(payload)) {
			t.Fatalf("unexpected digest/size: %+v", st.Release)
		}
		if len(st.Release.Notes) != 64000 {
			t.Fatalf("expected truncated release notes length 64000, got %d", len(st.Release.Notes))
		}
	})

	t.Run("falls back to SHA256SUMS.txt when SHA256SUMS is absent", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		payload := []byte("release-binary-v1.11.0")
		sumHex := sha256Hex(payload)

		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Host + r.URL.Path {
			case "api.github.com/repos/ShitBot-Team/ShitBotUltra-CLI/releases":
				releases := []remoteRelease{{
					Tag: "v1.11.0",
					Assets: []remoteAsset{
						{Name: "shitbotultra-1.11.0-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.11.0/shitbotultra-1.11.0-windows-amd64.zip", Size: int64(len(payload))},
						{Name: "SHA256SUMS.txt", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.11.0/SHA256SUMS.txt", Size: 128},
					},
				}}
				_ = json.NewEncoder(w).Encode(releases)
			case "github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.11.0/SHA256SUMS.txt":
				_, _ = fmt.Fprintf(w, "%s  shitbotultra-1.11.0-windows-amd64.zip\n", sumHex)
			default:
				http.NotFound(w, r)
			}
		}))

		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check with SHA256SUMS.txt failed: %v", err)
		}
		if st.Release == nil || st.Release.Version != "v1.11.0" || st.Release.SHA256 != sumHex {
			t.Fatalf("unexpected release from SHA256SUMS.txt: %+v", st.Release)
		}
	})

	t.Run("prereleases enabled and non-available when up-to-date", func(t *testing.T) {
		col := newEventCollector()
		opts := defaultTestOptions(nil)
		opts.CurrentVersion = "2.0.0"
		opts.Prereleases = true
		svc, err := New(context.Background(), t.TempDir(), opts, backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		sumHex := sha256Hex([]byte("abc"))
		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			releases := []remoteRelease{{
				Tag: "v2.0.0-rc.1", Prerelease: true,
				Assets: []remoteAsset{{
					Name:   "shitbotultra-2.0.0-rc.1-windows-amd64.zip",
					URL:    "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v2.0.0-rc.1/shitbotultra-2.0.0-rc.1-windows-amd64.zip",
					Size:   3,
					Digest: "sha256:" + sumHex,
				}},
			}}
			_ = json.NewEncoder(w).Encode(releases)
		}))
		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if st.Release == nil || st.Release.Version != "v2.0.0-rc.1" || st.Release.Available {
			t.Fatalf("expected prerelease v2.0.0-rc.1 with Available=false, got %+v", st.Release)
		}
	})

	t.Run("rate limit and invalid release responses", func(t *testing.T) {
		cases := []struct {
			name     string
			wantCode string
			handler  http.HandlerFunc
		}{
			{
				name:     "HTTP 429 rate limited",
				wantCode: "RATE_LIMITED",
				handler:  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) },
			},
			{
				name:     "HTTP 403 rate limited",
				wantCode: "RATE_LIMITED",
				handler:  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
			},
			{
				name:     "HTTP 500 unavailable",
				wantCode: "UPDATE_UNAVAILABLE",
				handler:  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
			},
			{
				name:     "malformed JSON",
				wantCode: "INVALID_RESPONSE",
				handler:  func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{bad") },
			},
			{
				name:     "untrusted asset download URL",
				wantCode: "INVALID_RESPONSE",
				handler: func(w http.ResponseWriter, _ *http.Request) {
					_ = json.NewEncoder(w).Encode([]remoteRelease{{
						Tag: "v1.1.0",
						Assets: []remoteAsset{{
							Name:   "shitbotultra-1.1.0-windows-amd64.zip",
							URL:    "https://evil.example.com/shitbotultra-1.1.0-windows-amd64.zip",
							Size:   10,
							Digest: "sha256:" + strings.Repeat("a", 64),
						}},
					}})
				},
			},
			{
				name:     "duplicate platform assets",
				wantCode: "UPDATE_UNAVAILABLE",
				handler: func(w http.ResponseWriter, _ *http.Request) {
					a := remoteAsset{
						Name:   "shitbotultra-1.1.0-windows-amd64.zip",
						URL:    "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.1.0/shitbotultra-1.1.0-windows-amd64.zip",
						Size:   10,
						Digest: "sha256:" + strings.Repeat("a", 64),
					}
					_ = json.NewEncoder(w).Encode([]remoteRelease{{Tag: "v1.1.0", Assets: []remoteAsset{a, a}}})
				},
			},
			{
				name:     "missing SHA256SUMS and no asset digest",
				wantCode: "UPDATE_UNAVAILABLE",
				handler: func(w http.ResponseWriter, _ *http.Request) {
					_ = json.NewEncoder(w).Encode([]remoteRelease{{
						Tag: "v1.1.0",
						Assets: []remoteAsset{{
							Name: "shitbotultra-1.1.0-windows-amd64.zip",
							URL:  "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.1.0/shitbotultra-1.1.0-windows-amd64.zip",
							Size: 10,
						}},
					}})
				},
			},
			{
				name:     "duplicate target entry in SHA256SUMS",
				wantCode: "INVALID_RESPONSE",
				handler: func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "SHA256SUMS") {
						line := strings.Repeat("a", 64) + "  shitbotultra-1.1.0-windows-amd64.zip\n"
						_, _ = io.WriteString(w, line+line)
						return
					}
					_ = json.NewEncoder(w).Encode([]remoteRelease{{
						Tag: "v1.1.0",
						Assets: []remoteAsset{
							{Name: "shitbotultra-1.1.0-windows-amd64.zip", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.1.0/shitbotultra-1.1.0-windows-amd64.zip", Size: 10},
							{Name: "SHA256SUMS", URL: "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.1.0/SHA256SUMS", Size: 100},
						},
					}})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				col := newEventCollector()
				svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
				if err != nil {
					t.Fatal(err)
				}
				defer svc.Close()
				injectMockHandler(svc, tc.handler)

				st, err := svc.Check(context.Background())
				if !fault.Is(err, tc.wantCode) {
					t.Fatalf("got err=%v, want %s", err, tc.wantCode)
				}
				if st.Phase != "failed" || st.LastError != tc.wantCode {
					t.Fatalf("unexpected failed state: %+v", st)
				}
			})
		}
	})

	t.Run("canceled check sets failed state cleanly", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()
		svc.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		st, err := svc.Check(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if st.Phase != "failed" || st.LastError != "CANCELED" {
			t.Fatalf("expected failed/CANCELED state, got %+v", st)
		}
	})
}

func TestInstallLifecycleRedirectsVerificationAndFailures(t *testing.T) {
	makeReleaseHandler := func(tag string, assetBytes []byte, redirectTo string, serveBytes []byte) http.HandlerFunc {
		sumHex := sha256Hex(assetBytes)
		assetName := fmt.Sprintf("shitbotultra-%s-windows-amd64.zip", strings.TrimPrefix(tag, "v"))
		dlPath := fmt.Sprintf("/ShitBot-Team/ShitBotUltra-CLI/releases/download/%s/%s", tag, assetName)
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Host + r.URL.Path {
			case "api.github.com/repos/ShitBot-Team/ShitBotUltra-CLI/releases":
				_ = json.NewEncoder(w).Encode([]remoteRelease{{
					Tag: tag,
					Assets: []remoteAsset{{
						Name:   assetName,
						URL:    "https://github.com" + dlPath,
						Size:   int64(len(assetBytes)),
						Digest: "sha256:" + sumHex,
					}},
				}})
			case "github.com" + dlPath:
				if redirectTo != "" {
					http.Redirect(w, r, redirectTo, http.StatusFound)
					return
				}
				_, _ = w.Write(serveBytes)
			case "objects.githubusercontent.com/cdn/asset.zip":
				_, _ = w.Write(serveBytes)
			default:
				http.NotFound(w, r)
			}
		}
	}

	t.Run("successful download with GitHub redirect, backup, and installer handoff", func(t *testing.T) {
		payload := []byte("verified-update-archive-payload")
		sumHex := sha256Hex(payload)
		var staged sdk.Staged
		var stagedBytes []byte

		col := newEventCollector()
		backup := func(_ context.Context, id string) (string, string, error) {
			return filepath.Join(t.TempDir(), "db-"+id+".bak"), filepath.Join(t.TempDir(), "cfg-"+id+".yaml"), nil
		}
		installer := func(_ context.Context, s sdk.Staged) error {
			staged = s
			var err error
			stagedBytes, err = os.ReadFile(s.Path)
			return err
		}
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(installer), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		injectMockHandler(svc, makeReleaseHandler("v1.2.0", payload, "https://objects.githubusercontent.com/cdn/asset.zip", payload))

		// Pre-check Install validation.
		if _, err := svc.Install("v1.2.0", sumHex); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT before Check, got %v", err)
		}

		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Install("v1.2.0", strings.Repeat("0", 64)); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT on digest mismatch, got %v", err)
		}
		if _, err := svc.Install("v9.9.9", sumHex); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT on version mismatch, got %v", err)
		}

		installState, err := svc.Install(st.Release.Version, st.Release.SHA256)
		if err != nil {
			t.Fatalf("Install failed: %v", err)
		}
		if installState.Phase != "downloading" || installState.TaskID == "" {
			t.Fatalf("expected downloading phase, got %+v", installState)
		}

		// Concurrent Install while downloading returns BUSY.
		if _, err := svc.Install(st.Release.Version, st.Release.SHA256); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY during active install, got %v", err)
		}

		final := col.waitTerminal(t, svc)
		if final.Phase != "handed_off" || final.LastError != "" || !strings.HasPrefix(final.Backup, "db-") {
			t.Fatalf("unexpected final status: %+v", final)
		}
		if !bytes.Equal(stagedBytes, payload) || staged.Release.SHA256 != sumHex {
			t.Fatalf("installer received unexpected staged artifact: %+v len=%d", staged, len(stagedBytes))
		}
		// Subsequent Check/Install while handed_off returns BUSY.
		if _, err := svc.Check(context.Background()); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY when handed_off, got %v", err)
		}
	})

	t.Run("no installer configured returns UNSUPPORTED_CAPABILITY", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), func(context.Context, string) (string, string, error) { return "", "", nil }, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()
		if _, err := svc.Install("v1.0.0", strings.Repeat("a", 64)); !fault.Is(err, "UNSUPPORTED_CAPABILITY") {
			t.Fatalf("expected UNSUPPORTED_CAPABILITY, got %v", err)
		}
	})

	t.Run("stale Check older than 1 hour returns REVISION_CONFLICT", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(func(context.Context, sdk.Staged) error { return nil }), func(context.Context, string) (string, string, error) { return "", "", nil }, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()
		payload := []byte("abc")
		injectMockHandler(svc, makeReleaseHandler("v1.2.0", payload, "", payload))
		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		svc.mu.Lock()
		svc.state.CheckedAt = time.Now().UTC().Add(-2 * time.Hour)
		svc.mu.Unlock()
		if _, err := svc.Install(st.Release.Version, st.Release.SHA256); !fault.Is(err, "REVISION_CONFLICT") {
			t.Fatalf("expected REVISION_CONFLICT for stale Check, got %v", err)
		}
	})

	t.Run("download integrity, untrusted redirect, backup error, installer panic, and cache capacity failures clean temp file", func(t *testing.T) {
		payload := []byte("expected-payload-bytes")
		corruptedSameSize := bytes.Repeat([]byte("X"), len(payload))

		cases := []struct {
			name       string
			redirectTo string
			serveBytes []byte
			backupErr  error
			installer  sdk.Installer
			preFill    int
			wantCode   string
		}{
			{
				name:       "SHA-256 mismatch on same size",
				serveBytes: corruptedSameSize,
				installer:  func(context.Context, sdk.Staged) error { return nil },
				wantCode:   "INVALID_RESPONSE",
			},
			{
				name:       "size mismatch too large",
				serveBytes: append(append([]byte{}, payload...), 'Z'),
				installer:  func(context.Context, sdk.Staged) error { return nil },
				wantCode:   "INVALID_RESPONSE",
			},
			{
				name:       "untrusted redirect host blocked",
				redirectTo: "https://evil.example.com/asset.zip",
				serveBytes: payload,
				installer:  func(context.Context, sdk.Staged) error { return nil },
				wantCode:   "INTERNAL",
			},
			{
				name:       "backup callback error",
				serveBytes: payload,
				backupErr:  fault.New("BACKUP_FAILED", "disk full"),
				installer:  func(context.Context, sdk.Staged) error { return nil },
				wantCode:   "BACKUP_FAILED",
			},
			{
				name:       "installer panic recovered",
				serveBytes: payload,
				installer:  func(context.Context, sdk.Staged) error { panic("boom") },
				wantCode:   "INTERNAL",
			},
			{
				name:       "cache directory full (>=4 entries)",
				serveBytes: payload,
				installer:  func(context.Context, sdk.Staged) error { return nil },
				preFill:    4,
				wantCode:   "CAPACITY_EXCEEDED",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				col := newEventCollector()
				backup := func(context.Context, string) (string, string, error) {
					if tc.backupErr != nil {
						return "", "", tc.backupErr
					}
					return filepath.Join(t.TempDir(), "db.bak"), "", nil
				}
				svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(tc.installer), backup, col.publish)
				if err != nil {
					t.Fatal(err)
				}
				defer svc.Close()
				injectMockHandler(svc, makeReleaseHandler("v1.2.0", payload, tc.redirectTo, tc.serveBytes))

				st, err := svc.Check(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; i < tc.preFill; i++ {
					if err := os.WriteFile(filepath.Join(svc.dir, fmt.Sprintf("old-%d.zip", i)), []byte("x"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := svc.Install(st.Release.Version, st.Release.SHA256); err != nil {
					t.Fatalf("Install start failed: %v", err)
				}
				final := col.waitTerminal(t, svc)
				if final.Phase != "failed" || final.LastError != tc.wantCode {
					t.Fatalf("got phase=%q err=%q, want failed/%s", final.Phase, final.LastError, tc.wantCode)
				}
				entries, err := os.ReadDir(svc.dir)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != tc.preFill {
					t.Fatalf("expected failed download cleaned up (entries=%d, want %d)", len(entries), tc.preFill)
				}
			})
		}
	})
}

func TestStartAndCloseLifecycle(t *testing.T) {
	col := newEventCollector()
	opts := defaultTestOptions(nil)
	opts.CheckInterval = time.Hour
	svc, err := New(context.Background(), t.TempDir(), opts, func(context.Context, string) (string, string, error) { return "", "", nil }, col.publish)
	if err != nil {
		t.Fatal(err)
	}

	checked := make(chan struct{}, 1)
	injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case checked <- struct{}{}:
		default:
		}
		_ = json.NewEncoder(w).Encode([]remoteRelease{})
	}))

	svc.Start()
	select {
	case <-checked:
	case <-time.After(3 * time.Second):
		t.Fatal("Start() did not trigger initial background check")
	}
	svc.Close()

	if _, err := svc.Check(context.Background()); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close on Check, got %v", err)
	}
	if _, err := svc.Install("v1.0.0", strings.Repeat("a", 64)); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close on Install, got %v", err)
	}
	if _, err := svc.Changelog(context.Background(), "v1.0.0", "v1.1.0"); !fault.Is(err, "UNAVAILABLE") {
		t.Fatalf("expected UNAVAILABLE after Close on Changelog, got %v", err)
	}
}

func TestChangelogAggregationAndCache(t *testing.T) {
	backup := func(context.Context, string) (string, string, error) { return "", "", nil }

	t.Run("Check aggregates multi-version changelog descending and Status copies slice", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		payload := []byte("release-v1.3.0")
		sumHex := sha256Hex(payload)
		pub110 := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
		pub120 := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
		pub130 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

		// Include valid multi-byte UTF-8 boundary truncation test on v1.2.0 notes.
		longNotes := strings.Repeat("a", 63999) + "中"

		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Host+r.URL.Path != "api.github.com/repos/ShitBot-Team/ShitBotUltra-CLI/releases" {
				http.NotFound(w, r)
				return
			}
			releases := []remoteRelease{
				{Tag: "v0.9.0", Name: "0.9", Body: "older", PublishedAt: pub110.Add(-24 * time.Hour)},
				{Tag: "v1.0.0", Name: "1.0", Body: "current", PublishedAt: pub110.Add(-12 * time.Hour)},
				{Tag: "v1.2.0", Name: "1.2", Body: longNotes, PublishedAt: pub120},
				{Tag: "v1.1.0", Name: "1.1", Body: "fixes", PublishedAt: pub110},
				{Tag: "v1.4.0", Name: "1.4 draft", Draft: true, Body: "draft"},
				{Tag: "v1.5.0-rc.1", Name: "1.5 rc", Prerelease: true, Body: "rc"},
				{Tag: "bad-tag", Name: "invalid", Body: "invalid"},
				{
					Tag:         "v1.3.0",
					Name:        "1.3.0 Release",
					Body:        "newest",
					PublishedAt: pub130,
					Assets: []remoteAsset{{
						Name:   "shitbotultra-1.3.0-windows-amd64.zip",
						URL:    "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.3.0/shitbotultra-1.3.0-windows-amd64.zip",
						Size:   int64(len(payload)),
						Digest: "sha256:" + sumHex,
					}},
				},
			}
			_ = json.NewEncoder(w).Encode(releases)
		}))

		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if st.Release == nil || st.Release.Version != "v1.3.0" {
			t.Fatalf("unexpected selected release: %+v", st.Release)
		}
		if len(st.Release.Changelog) != 3 {
			t.Fatalf("expected 3 changelog entries (v1.3.0, v1.2.0, v1.1.0), got %d: %+v", len(st.Release.Changelog), st.Release.Changelog)
		}
		wantVersions := []string{"v1.3.0", "v1.2.0", "v1.1.0"}
		for i, want := range wantVersions {
			if st.Release.Changelog[i].Version != want {
				t.Fatalf("entry[%d].Version = %q, want %q", i, st.Release.Changelog[i].Version, want)
			}
		}
		if st.Release.Changelog[0].Name != "1.3.0 Release" || !st.Release.Changelog[0].PublishedAt.Equal(pub130) {
			t.Fatalf("unexpected metadata on v1.3.0 entry: %+v", st.Release.Changelog[0])
		}
		if st.Release.Changelog[0].URL != "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/tag/v1.3.0" {
			t.Fatalf("unexpected URL on v1.3.0 entry: %q", st.Release.Changelog[0].URL)
		}
		if len(st.Release.Changelog[1].Notes) != 63999 {
			t.Fatalf("expected UTF-8 safe truncation to 63999 bytes, got %d", len(st.Release.Changelog[1].Notes))
		}

		// Mutating returned Status().Release.Changelog must not mutate internal state.
		st2 := svc.Status()
		st2.Release.Changelog[0].Version = "mutated"
		st3 := svc.Status()
		if st3.Release.Changelog[0].Version != "v1.3.0" {
			t.Fatalf("Status() did not clone Changelog slice; got %q", st3.Release.Changelog[0].Version)
		}
	})

	t.Run("prereleases enabled includes prereleases and up-to-date yields empty changelog", func(t *testing.T) {
		col := newEventCollector()
		opts := defaultTestOptions(nil)
		opts.Prereleases = true
		svc, err := New(context.Background(), t.TempDir(), opts, backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		sumHex := sha256Hex([]byte("x"))
		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode([]remoteRelease{
				{Tag: "v1.0.0", Body: "base"},
				{Tag: "v1.1.0", Body: "stable"},
				{
					Tag: "v1.2.0-rc.1", Prerelease: true, Body: "rc",
					Assets: []remoteAsset{{
						Name:   "shitbotultra-1.2.0-rc.1-windows-amd64.zip",
						URL:    "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.2.0-rc.1/shitbotultra-1.2.0-rc.1-windows-amd64.zip",
						Size:   1,
						Digest: "sha256:" + sumHex,
					}},
				},
			})
		}))

		st, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if len(st.Release.Changelog) != 2 || st.Release.Changelog[0].Version != "v1.2.0-rc.1" || st.Release.Changelog[1].Version != "v1.1.0" {
			t.Fatalf("unexpected prerelease changelog: %+v", st.Release.Changelog)
		}

		// Up-to-date service should have empty Release.Changelog.
		opts2 := defaultTestOptions(nil)
		opts2.CurrentVersion = "2.0.0"
		svc2, err := New(context.Background(), t.TempDir(), opts2, backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc2.Close()
		injectMockHandler(svc2, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode([]remoteRelease{{
				Tag: "v1.5.0",
				Assets: []remoteAsset{{
					Name:   "shitbotultra-1.5.0-windows-amd64.zip",
					URL:    "https://github.com/ShitBot-Team/ShitBotUltra-CLI/releases/download/v1.5.0/shitbotultra-1.5.0-windows-amd64.zip",
					Size:   1,
					Digest: "sha256:" + sumHex,
				}},
			}})
		}))
		st2, err := svc2.Check(context.Background())
		if err != nil {
			t.Fatalf("Check up-to-date failed: %v", err)
		}
		if st2.Release.Available || len(st2.Release.Changelog) != 0 {
			t.Fatalf("expected non-available release with empty changelog, got %+v", st2.Release)
		}
	})

	t.Run("Changelog live fetch, 15m cache, defaults, empty from cap=20, and validation", func(t *testing.T) {
		col := newEventCollector()
		svc, err := New(context.Background(), t.TempDir(), defaultTestOptions(nil), backup, col.publish)
		if err != nil {
			t.Fatal(err)
		}
		defer svc.Close()

		var fetchCount int
		var allReleases []remoteRelease
		for minor := 1; minor <= 25; minor++ {
			allReleases = append(allReleases, remoteRelease{
				Tag:  fmt.Sprintf("v1.%d.0", minor),
				Name: fmt.Sprintf("Release 1.%d.0", minor),
				Body: fmt.Sprintf("Notes for 1.%d.0", minor),
			})
		}
		allReleases = append(allReleases,
			remoteRelease{Tag: "v1.26.0", Draft: true, Body: "draft"},
			remoteRelease{Tag: "v1.27.0-rc.1", Prerelease: true, Body: "rc"},
			remoteRelease{Tag: "v0.9.0", Body: "old"},
			remoteRelease{Tag: "v1.0.0", Body: "base"},
		)

		injectMockHandler(svc, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fetchCount++
			_ = json.NewEncoder(w).Encode(allReleases)
		}))

		// Invalid fromVersion / toVersion rejected before network call.
		if _, err := svc.Changelog(context.Background(), "not-semver", "v1.3.0"); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for bad fromVersion, got %v", err)
		}
		if _, err := svc.Changelog(context.Background(), "v1.0.0", "bad-to"); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for bad toVersion, got %v", err)
		}
		if fetchCount != 0 {
			t.Fatalf("expected 0 fetches on invalid input, got %d", fetchCount)
		}

		// Live fetch when cache is cold.
		resp, err := svc.Changelog(context.Background(), "1.0.0", "v1.3.0")
		if err != nil {
			t.Fatalf("Changelog failed: %v", err)
		}
		if fetchCount != 1 {
			t.Fatalf("expected 1 fetch, got %d", fetchCount)
		}
		if resp.Repository != "ShitBot-Team/ShitBotUltra-CLI" || resp.FromVersion != "1.0.0" || resp.ToVersion != "v1.3.0" {
			t.Fatalf("unexpected ChangelogResponse metadata: %+v", resp)
		}
		if len(resp.Items) != 3 || resp.Items[0].Version != "v1.3.0" || resp.Items[1].Version != "v1.2.0" || resp.Items[2].Version != "v1.1.0" {
			t.Fatalf("unexpected ChangelogResponse items: %+v", resp.Items)
		}

		// Subsequent call within 15 minutes uses cache (no HTTP fetch).
		resp2, err := svc.Changelog(context.Background(), "", "v1.25.0")
		if err != nil {
			t.Fatalf("Changelog empty from failed: %v", err)
		}
		if fetchCount != 1 {
			t.Fatalf("expected cache hit (fetchCount=1), got %d", fetchCount)
		}
		if len(resp2.Items) != 20 || resp2.Items[0].Version != "v1.25.0" || resp2.Items[19].Version != "v1.6.0" {
			t.Fatalf("expected 20 capped items from v1.25.0 down to v1.6.0, got len=%d first=%+v", len(resp2.Items), resp2.Items[0])
		}

		// Default toVersion falls back to CurrentVersion when state.Release is nil.
		respDefaultCur, err := svc.Changelog(context.Background(), "v0.8.0", "")
		if err != nil {
			t.Fatalf("Changelog default to CurrentVersion failed: %v", err)
		}
		if respDefaultCur.ToVersion != "1.0.0" || len(respDefaultCur.Items) != 2 || respDefaultCur.Items[0].Version != "v1.0.0" || respDefaultCur.Items[1].Version != "v0.9.0" {
			t.Fatalf("unexpected default CurrentVersion changelog: %+v", respDefaultCur)
		}

		// Default toVersion uses state.Release.Version when available.
		svc.mu.Lock()
		svc.state.Release = &sdk.Release{Version: "v1.4.0", Available: true}
		svc.cachedReleasesAt = time.Now().UTC().Add(-16 * time.Minute) // expire cache
		svc.mu.Unlock()

		respExpired, err := svc.Changelog(context.Background(), "v1.1.0", "")
		if err != nil {
			t.Fatalf("Changelog after cache expiry failed: %v", err)
		}
		if fetchCount != 2 {
			t.Fatalf("expected refetch after 15m cache expiry (fetchCount=2), got %d", fetchCount)
		}
		if respExpired.ToVersion != "v1.4.0" || len(respExpired.Items) != 3 || respExpired.Items[0].Version != "v1.4.0" || respExpired.Items[2].Version != "v1.2.0" {
			t.Fatalf("unexpected expired-cache changelog: %+v", respExpired)
		}

		// from >= to returns empty non-nil Items slice.
		respSame, err := svc.Changelog(context.Background(), "v1.4.0", "v1.4.0")
		if err != nil {
			t.Fatalf("Changelog from==to failed: %v", err)
		}
		if respSame.Items == nil || len(respSame.Items) != 0 {
			t.Fatalf("expected non-nil empty Items for from==to, got %#v", respSame.Items)
		}
	})
}
