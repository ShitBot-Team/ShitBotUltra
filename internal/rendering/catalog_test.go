package rendering

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
)

func strPtr(s string) *string { return &s }

func validTemplateManifest(id, version string) render.Manifest {
	return render.Manifest{
		APIVersion: render.APIVersion,
		ID:         id,
		Name:       "Test Template",
		Version:    version,
		Author:     "Tester",
		ProjectURL: "https://example.com/templates/" + id,
		License:    "MIT",
		Entry:      "index.html",
		Width:      800,
		Height:     600,
		Scale:      1,
		Format:     "png",
		DataSchema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`),
	}
}

func buildTemplateZIP(t *testing.T, manifest *render.Manifest, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if manifest != nil {
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		w, err := zw.Create("template.json")
		if err != nil {
			t.Fatalf("create template.json: %v", err)
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatalf("write template.json: %v", err)
		}
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func mustNewCatalog(t *testing.T) *Catalog {
	t.Helper()
	cat, err := NewCatalog(filepath.Join(t.TempDir(), "templates"))
	if err != nil {
		t.Fatalf("NewCatalog failed: %v", err)
	}
	return cat
}

func TestCatalogSeedBuiltinsAndIdempotency(t *testing.T) {
	cat := mustNewCatalog(t)
	ctx := context.Background()

	if err := cat.SeedBuiltins(ctx); err != nil {
		t.Fatalf("SeedBuiltins failed: %v", err)
	}

	items, err := cat.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	wantIDs := []string{"baizhou.online", "baizhou.performance", "baizhou.profile", "ultra.inventory"}
	gotIDs := make([]string, 0, len(items))
	for _, tpl := range items {
		gotIDs = append(gotIDs, tpl.ID)
		if tpl.Published == "" || tpl.Draft == "" || tpl.Published != tpl.Draft {
			t.Errorf("template %q expected Published==Draft!=empty, got pub=%q draft=%q", tpl.ID, tpl.Published, tpl.Draft)
		}
		if len(tpl.Versions) != 1 || !tpl.Versions[0].Builtin {
			t.Errorf("template %q expected 1 builtin version, got %+v", tpl.ID, tpl.Versions)
		}
		dir, ver, err := cat.Resolve(tpl.ID, "")
		if err != nil {
			t.Errorf("Resolve(%q, '') failed: %v", tpl.ID, err)
		}
		if ver.Revision != tpl.Published || !ver.Builtin {
			t.Errorf("Resolve(%q) version = %+v, want rev=%q builtin=true", tpl.ID, ver, tpl.Published)
		}
		if _, err := os.Stat(filepath.Join(dir, ver.Manifest.Entry)); err != nil {
			t.Errorf("resolved entry missing for %q: %v", tpl.ID, err)
		}
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("seeded templates = %v, want %v", gotIDs, wantIDs)
	}

	// Re-seeding is idempotent and preserves revisions, custom versions, and defaults.
	before, err := cat.Get("ultra.inventory")
	if err != nil {
		t.Fatal(err)
	}
	configured, err := cat.Configure("ultra.inventory", before.Revision, render.Style{Locale: "en-US", CSS: "body{color:#fff}"})
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.SeedBuiltins(ctx); err != nil {
		t.Fatalf("second SeedBuiltins failed: %v", err)
	}
	after, err := cat.Get("ultra.inventory")
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != configured.Revision || after.Published != before.Published || len(after.Versions) != 1 || after.Defaults.Locale != "en-US" {
		t.Fatalf("second SeedBuiltins mutated template state: before=%+v after=%+v", configured, after)
	}

	// Canceled context fails cleanly.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := mustNewCatalog(t).SeedBuiltins(canceledCtx); err == nil {
		t.Fatal("expected SeedBuiltins to fail on canceled context")
	}
}

func TestCatalogImportZIPAndDirectoryAndValidation(t *testing.T) {
	cat := mustNewCatalog(t)
	ctx := context.Background()

	// Valid ZIP import (including binary file to test File non-UTF8 guard).
	m1 := validTemplateManifest("custom.card", "1.0.0")
	z1 := buildTemplateZIP(t, &m1, map[string]string{
		"index.html":     "<html><body>v1</body></html>",
		"assets/app.js":  "ultra.ready();",
		"assets/raw.bin": string([]byte{0xff, 0xfe, 0x00, 0x01}),
	})
	tpl, err := cat.Import(ctx, bytes.NewReader(z1))
	if err != nil {
		t.Fatalf("Import v1.0.0 failed: %v", err)
	}
	if tpl.ID != "custom.card" || tpl.Published != "" || tpl.Draft == "" || len(tpl.Versions) != 1 || tpl.Versions[0].Builtin {
		t.Fatalf("unexpected imported template: %+v", tpl)
	}
	if _, err := cat.File("custom.card", tpl.Draft, "assets/raw.bin"); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT reading non-UTF8 file, got %v", err)
	}

	// Resolving unpublished template without explicit revision fails with NOT_FOUND.
	if _, _, err := cat.Resolve("custom.card", ""); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND resolving unpublished template, got %v", err)
	}
	// Resolving explicit draft revision succeeds.
	if _, ver, err := cat.Resolve("custom.card", tpl.Draft); err != nil || ver.Revision != tpl.Draft {
		t.Fatalf("Resolve explicit draft failed: ver=%+v err=%v", ver, err)
	}

	// Re-importing identical ZIP is idempotent.
	tplDup, err := cat.Import(ctx, bytes.NewReader(z1))
	if err != nil {
		t.Fatalf("re-import identical ZIP failed: %v", err)
	}
	if tplDup.Revision != tpl.Revision || len(tplDup.Versions) != 1 {
		t.Fatalf("re-import mutated state: before=%+v after=%+v", tpl, tplDup)
	}

	// Same version with different content fails with REVISION_CONFLICT.
	z1Modified := buildTemplateZIP(t, &m1, map[string]string{
		"index.html": "<html><body>modified v1</body></html>",
	})
	if _, err := cat.Import(ctx, bytes.NewReader(z1Modified)); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on same version different content, got %v", err)
	}

	// Publish v1.0.0, then import v1.0.1 via ImportDirectory.
	published, err := cat.Publish("custom.card", tpl.Draft, tpl.Revision)
	if err != nil {
		t.Fatalf("Publish v1.0.0 failed: %v", err)
	}
	if published.Published != tpl.Draft {
		t.Fatalf("Published = %q, want %q", published.Published, tpl.Draft)
	}

	dirRoot := t.TempDir()
	pkgDir := filepath.Join(dirRoot, "pkg")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirRoot, "sibling.txt"), []byte("should-not-be-copied"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := validTemplateManifest("custom.card", "1.0.1")
	rawM2, _ := json.Marshal(m2)
	if err := os.WriteFile(filepath.Join(pkgDir, "template.json"), rawM2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "index.html"), []byte("<html><body>v1.0.1</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	tpl2, err := cat.ImportDirectory(ctx, pkgDir)
	if err != nil {
		t.Fatalf("ImportDirectory failed: %v", err)
	}
	if len(tpl2.Versions) != 2 || tpl2.Draft == tpl.Draft || tpl2.Published != tpl.Draft {
		t.Fatalf("expected Draft updated and Published preserved: %+v", tpl2)
	}
	files2, err := cat.Files("custom.card", tpl2.Draft)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(files2, "sibling.txt") || !slices.Equal(files2, []string{"index.html", "template.json"}) {
		t.Fatalf("unexpected files in directory import: %v", files2)
	}

	// Manifest validation failure cases.
	badCases := []struct {
		name  string
		build func() []byte
	}{
		{
			name: "invalid zip bytes",
			build: func() []byte {
				return []byte("not-a-zip")
			},
		},
		{
			name: "missing template.json",
			build: func() []byte {
				return buildTemplateZIP(t, nil, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "wrong api_version",
			build: func() []byte {
				m := validTemplateManifest("bad.api", "1.0.0")
				m.APIVersion = 99
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "invalid id",
			build: func() []byte {
				m := validTemplateManifest("BadID", "1.0.0")
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "invalid version",
			build: func() []byte {
				m := validTemplateManifest("bad.ver", "v1.0.0")
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "missing author",
			build: func() []byte {
				m := validTemplateManifest("bad.author", "1.0.0")
				m.Author = ""
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "http project_url rejected",
			build: func() []byte {
				m := validTemplateManifest("bad.url", "1.0.0")
				m.ProjectURL = "http://example.com"
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "userinfo project_url rejected",
			build: func() []byte {
				m := validTemplateManifest("bad.urluser", "1.0.0")
				m.ProjectURL = "https://user:pass@example.com"
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "non-html entry rejected",
			build: func() []byte {
				m := validTemplateManifest("bad.entryext", "1.0.0")
				m.Entry = "index.js"
				return buildTemplateZIP(t, &m, map[string]string{"index.js": "alert(1)"})
			},
		},
		{
			name: "missing entry file rejected",
			build: func() []byte {
				m := validTemplateManifest("bad.missingentry", "1.0.0")
				return buildTemplateZIP(t, &m, map[string]string{"other.html": "<html></html>"})
			},
		},
		{
			name: "pixel count exceeds 32M",
			build: func() []byte {
				m := validTemplateManifest("bad.pixels", "1.0.0")
				m.Width = 4096
				m.Height = 4096
				m.Scale = 2
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "bad format",
			build: func() []byte {
				m := validTemplateManifest("bad.format", "1.0.0")
				m.Format = "webp"
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "too many attributions",
			build: func() []byte {
				m := validTemplateManifest("bad.attr", "1.0.0")
				m.Attributions = make([]render.Attribution, 33)
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
		{
			name: "invalid data_schema",
			build: func() []byte {
				m := validTemplateManifest("bad.schema", "1.0.0")
				m.DataSchema = json.RawMessage(`{"$ref":"https://example.com/s.json"}`)
				return buildTemplateZIP(t, &m, map[string]string{"index.html": "<html></html>"})
			},
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cat.Import(ctx, bytes.NewReader(tc.build())); !fault.Is(err, "INVALID_PACKAGE") {
				t.Fatalf("%s: got %v, want INVALID_PACKAGE", tc.name, err)
			}
		})
	}
}

func TestCatalogVersionLimit(t *testing.T) {
	cat := mustNewCatalog(t)
	ctx := context.Background()

	for i := 0; i < 64; i++ {
		m := validTemplateManifest("cap.test", fmt.Sprintf("1.0.%d", i))
		z := buildTemplateZIP(t, &m, map[string]string{"index.html": fmt.Sprintf("<html>%d</html>", i)})
		if _, err := cat.Import(ctx, bytes.NewReader(z)); err != nil {
			t.Fatalf("import %d failed: %v", i, err)
		}
	}

	m65 := validTemplateManifest("cap.test", "1.0.64")
	z65 := buildTemplateZIP(t, &m65, map[string]string{"index.html": "<html>64</html>"})
	if _, err := cat.Import(ctx, bytes.NewReader(z65)); !fault.Is(err, "CAPACITY_EXCEEDED") {
		t.Fatalf("expected CAPACITY_EXCEEDED on 65th version, got %v", err)
	}
}

func TestCatalogDraftEditDefaultsPublishRestoreAndConflicts(t *testing.T) {
	cat := mustNewCatalog(t)
	ctx := context.Background()
	if err := cat.SeedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}

	orig, err := cat.Get("ultra.inventory")
	if err != nil {
		t.Fatal(err)
	}
	builtinRev := orig.Published

	// Edit validation failures.
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for empty DraftRequest, got %v", err)
	}
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"template.json": strPtr(`{}`)},
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT editing template.json, got %v", err)
	}
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"LICENSE": strPtr("tamper")},
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT editing LICENSE, got %v", err)
	}
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"../escape.html": strPtr("<p>x</p>")},
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for path traversal, got %v", err)
	}
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"bad.html": strPtr(string([]byte{0xff, 0xfe}))},
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for invalid UTF-8, got %v", err)
	}
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"huge.css": strPtr(strings.Repeat("a", (1<<20)+1))},
	}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for >1MiB file, got %v", err)
	}
	// Deleting the required entry HTML file fails install with INVALID_PACKAGE.
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: orig.Published,
		Files:        map[string]*string{"index.html": nil},
	}); !fault.Is(err, "INVALID_PACKAGE") {
		t.Fatalf("expected INVALID_PACKAGE deleting entry index.html, got %v", err)
	}
	// Stale revision ETag conflict.
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     "stale-etag",
		BaseRevision: orig.Published,
		Files:        map[string]*string{"extra.css": strPtr("body{margin:0}")},
	}); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT for stale revision, got %v", err)
	}
	// Missing base revision.
	if _, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: strings.Repeat("a", 64),
		Files:        map[string]*string{"extra.css": strPtr("body{margin:0}")},
	}); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for missing base revision, got %v", err)
	}

	// Valid draft edit: update index.html and add assets/custom.css + data.json.
	edited1, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     orig.Revision,
		BaseRevision: builtinRev,
		Files: map[string]*string{
			"index.html":        strPtr("<!doctype html><script>ultra.ready();</script>"),
			"assets/custom.css": strPtr("body{background:#000}"),
			"data.json":         strPtr(`{"preview":true}`),
		},
	})
	if err != nil {
		t.Fatalf("Edit failed: %v", err)
	}
	if edited1.Revision == orig.Revision || edited1.Draft == builtinRev || edited1.Published != builtinRev || len(edited1.Versions) != 2 {
		t.Fatalf("unexpected edited1 state: %+v", edited1)
	}
	if edited1.Versions[1].Builtin {
		t.Fatal("edited draft version must not be marked Builtin")
	}

	// Verify Files and File read on new draft, plus invalid File inputs.
	gotFiles, err := cat.Files("ultra.inventory", edited1.Draft)
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []string{"LICENSE", "assets/custom.css", "data.json", "index.html", "template.json"}
	if !slices.Equal(gotFiles, wantFiles) {
		t.Fatalf("Files(draft) = %v, want %v", gotFiles, wantFiles)
	}
	content, err := cat.File("ultra.inventory", edited1.Draft, "assets/custom.css")
	if err != nil || content != "body{background:#000}" {
		t.Fatalf("File(custom.css) = (%q, %v)", content, err)
	}
	if _, err := cat.File("ultra.inventory", edited1.Draft, "../secret"); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for unsafe file path, got %v", err)
	}
	if _, err := cat.File("ultra.inventory", edited1.Draft, "missing.css"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for missing file, got %v", err)
	}

	// Delete an optional file via nil pointer in a second edit.
	edited2, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     edited1.Revision,
		BaseRevision: edited1.Draft,
		Files: map[string]*string{
			"data.json": nil,
		},
	})
	if err != nil {
		t.Fatalf("Edit delete file failed: %v", err)
	}
	if _, err := cat.File("ultra.inventory", edited2.Draft, "data.json"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for deleted file in new draft, got %v", err)
	}
	// Earlier draft still retains data.json.
	if _, err := cat.File("ultra.inventory", edited1.Draft, "data.json"); err != nil {
		t.Fatalf("expected earlier draft to remain immutable: %v", err)
	}

	// Editing back to exact builtin content reuses existing digest and updates Draft.
	editedBack, err := cat.Edit(ctx, "ultra.inventory", DraftRequest{
		Revision:     edited2.Revision,
		BaseRevision: builtinRev,
		Files: map[string]*string{
			"nonexistent.css": nil,
		},
	})
	if err != nil {
		t.Fatalf("Edit matching existing digest failed: %v", err)
	}
	if editedBack.Draft != builtinRev || len(editedBack.Versions) != 3 {
		t.Fatalf("expected Draft to switch back to %q without adding duplicate version, got %+v", builtinRev, editedBack)
	}

	// Configure Defaults + ETag conflicts.
	if _, err := cat.Configure("ultra.inventory", "", render.Style{Locale: "en-US"}); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on empty revision, got %v", err)
	}
	if _, err := cat.Configure("ultra.inventory", "stale", render.Style{Locale: "en-US"}); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on stale revision, got %v", err)
	}
	if _, err := cat.Configure("ultra.inventory", editedBack.Revision, render.Style{Theme: json.RawMessage(`{bad`)}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT on bad theme JSON, got %v", err)
	}
	if _, err := cat.Configure("ultra.inventory", editedBack.Revision, render.Style{CSS: strings.Repeat("x", (64<<10)+1)}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT on oversized CSS, got %v", err)
	}
	if _, err := cat.Configure("ultra.inventory", editedBack.Revision, render.Style{Locale: strings.Repeat("x", 33)}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT on oversized Locale, got %v", err)
	}

	style := render.Style{
		Theme:  json.RawMessage(`{"accent":"#0af"}`),
		CSS:    "body{padding:12px}",
		Locale: "ja-JP",
	}
	styled, err := cat.Configure("ultra.inventory", editedBack.Revision, style)
	if err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	gotDefaults, err := cat.Defaults("ultra.inventory")
	if err != nil || string(gotDefaults.Theme) != `{"accent":"#0af"}` || gotDefaults.CSS != style.CSS || gotDefaults.Locale != "ja-JP" {
		t.Fatalf("Defaults = (%+v, %v), want %+v", gotDefaults, err, style)
	}

	// Publish edited1 + ETag conflict checks.
	if _, err := cat.Publish("ultra.inventory", edited1.Draft, editedBack.Revision); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT using old revision, got %v", err)
	}
	if _, err := cat.Publish("ultra.inventory", strings.Repeat("b", 64), styled.Revision); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND publishing unknown digest, got %v", err)
	}
	pubEdited, err := cat.Publish("ultra.inventory", edited1.Draft, styled.Revision)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if pubEdited.Published != edited1.Draft {
		t.Fatalf("Published = %q, want %q", pubEdited.Published, edited1.Draft)
	}

	// RestoreBuiltin with stale revision fails, then succeeds with current revision.
	if _, err := cat.RestoreBuiltin("ultra.inventory", styled.Revision); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on RestoreBuiltin with stale revision, got %v", err)
	}
	restored, err := cat.RestoreBuiltin("ultra.inventory", pubEdited.Revision)
	if err != nil {
		t.Fatalf("RestoreBuiltin failed: %v", err)
	}
	if restored.Published != builtinRev {
		t.Fatalf("RestoreBuiltin Published = %q, want %q", restored.Published, builtinRev)
	}

	// RestoreBuiltin on custom-only template returns NOT_FOUND.
	mCustom := validTemplateManifest("only.custom", "1.0.0")
	customTpl, err := cat.Import(ctx, bytes.NewReader(buildTemplateZIP(t, &mCustom, map[string]string{"index.html": "<html></html>"})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cat.RestoreBuiltin("only.custom", customTpl.Revision); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND on RestoreBuiltin for non-builtin template, got %v", err)
	}

	// External tampering on disk triggers REVISION_CONFLICT on Resolve and Publish.
	tamperDir, _, err := cat.Resolve("ultra.inventory", edited1.Draft)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tamperDir, "index.html"), []byte("tampered!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cat.Resolve("ultra.inventory", edited1.Draft); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT after disk tampering on Resolve, got %v", err)
	}
	if _, err := cat.Publish("ultra.inventory", edited1.Draft, restored.Revision); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT after disk tampering on Publish, got %v", err)
	}
}

func TestDimensionsValidation(t *testing.T) {
	if err := Dimensions(900, 1200, 1.5, "jpeg"); err != nil {
		t.Fatalf("valid Dimensions returned error: %v", err)
	}
	cases := []struct {
		w, h   int
		scale  float64
		format string
	}{
		{63, 100, 1, "png"},
		{4097, 100, 1, "png"},
		{100, 63, 1, "png"},
		{100, 8193, 1, "png"},
		{100, 100, 0.49, "png"},
		{100, 100, 3.01, "png"},
		{100, 100, math.NaN(), "png"},
		{100, 100, math.Inf(1), "png"},
		{4096, 4096, 2, "png"}, // > 32e6 pixels
		{100, 100, 1, "gif"},
	}
	for _, tc := range cases {
		if err := Dimensions(tc.w, tc.h, tc.scale, tc.format); err == nil {
			t.Errorf("Dimensions(%d, %d, %v, %q) expected error", tc.w, tc.h, tc.scale, tc.format)
		}
	}
}
