package builtin

import (
	"encoding/json"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/packagefs"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/render"
)

func TestFilesContainsExpectedBuiltinTemplates(t *testing.T) {
	root := Files()
	if root == nil {
		t.Fatal("Files() returned nil")
	}

	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		t.Fatalf("ReadDir('.') failed: %v", err)
	}

	gotIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			t.Fatalf("unexpected non-directory top-level entry %q", entry.Name())
		}
		gotIDs = append(gotIDs, entry.Name())
	}
	slices.Sort(gotIDs)

	wantIDs := []string{
		"baizhou.online",
		"baizhou.performance",
		"baizhou.profile",
		"ultra.inventory",
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("embedded templates = %v, want %v", gotIDs, wantIDs)
	}

	// Verify repeated calls yield functional independent fs.FS handles.
	second := Files()
	data1, err := fs.ReadFile(root, "ultra.inventory/template.json")
	if err != nil {
		t.Fatalf("ReadFile first handle failed: %v", err)
	}
	data2, err := fs.ReadFile(second, "ultra.inventory/template.json")
	if err != nil {
		t.Fatalf("ReadFile second handle failed: %v", err)
	}
	if string(data1) != string(data2) {
		t.Fatal("Files() returned inconsistent content across calls")
	}
}

func TestBuiltinTemplateManifestsAndAssetsAreValid(t *testing.T) {
	root := Files()
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		t.Fatalf("ReadDir('.') failed: %v", err)
	}

	for _, dir := range entries {
		id := dir.Name()
		t.Run(id, func(t *testing.T) {
			sub, err := fs.Sub(root, id)
			if err != nil {
				t.Fatalf("fs.Sub(%q) failed: %v", id, err)
			}

			rawManifest, err := fs.ReadFile(sub, "template.json")
			if err != nil {
				t.Fatalf("missing template.json: %v", err)
			}
			var manifest render.Manifest
			dec := json.NewDecoder(strings.NewReader(string(rawManifest)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&manifest); err != nil {
				t.Fatalf("invalid template.json: %v", err)
			}

			if manifest.APIVersion != render.APIVersion {
				t.Errorf("api_version = %d, want %d", manifest.APIVersion, render.APIVersion)
			}
			if manifest.ID != id {
				t.Errorf("manifest.ID = %q, want %q", manifest.ID, id)
			}
			if !packagefs.ValidID(manifest.ID) {
				t.Errorf("invalid manifest.ID %q", manifest.ID)
			}
			if !packagefs.ValidVersion(manifest.Version) {
				t.Errorf("invalid manifest.Version %q", manifest.Version)
			}
			if manifest.Name == "" || manifest.Author == "" || manifest.License == "" {
				t.Errorf("manifest metadata missing name/author/license: %+v", manifest)
			}
			u, err := url.Parse(manifest.ProjectURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
				t.Errorf("invalid project_url %q: err=%v", manifest.ProjectURL, err)
			}
			if !packagefs.SafePath(manifest.Entry) || path.Ext(manifest.Entry) != ".html" {
				t.Errorf("invalid entry %q", manifest.Entry)
			}
			if manifest.Width < 64 || manifest.Height < 64 || manifest.Scale < 0.5 || (manifest.Format != "png" && manifest.Format != "jpeg") {
				t.Errorf("invalid dimensions/format: %dx%d scale=%v format=%q", manifest.Width, manifest.Height, manifest.Scale, manifest.Format)
			}
			if _, err := packagefs.Schema(manifest.DataSchema); err != nil {
				t.Errorf("invalid data_schema: %v", err)
			}

			entryBytes, err := fs.ReadFile(sub, manifest.Entry)
			if err != nil || len(entryBytes) == 0 {
				t.Fatalf("failed reading non-empty entry %q: len=%d err=%v", manifest.Entry, len(entryBytes), err)
			}
			licenseBytes, err := fs.ReadFile(sub, "LICENSE")
			if err != nil || len(licenseBytes) == 0 {
				t.Fatalf("missing or empty LICENSE: err=%v", err)
			}

			fileCount := 0
			var totalSize int64
			err = fs.WalkDir(sub, ".", func(name string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if name == "." {
					return nil
				}
				if !packagefs.SafePath(name) {
					t.Errorf("unsafe embedded path %q", name)
				}
				if d.IsDir() {
					return nil
				}
				fileCount++
				info, err := d.Info()
				if err != nil {
					return err
				}
				if info.Size() == 0 {
					t.Errorf("empty embedded file %q", name)
				}
				if info.Size() > packagefs.MaxFileBytes {
					t.Errorf("embedded file %q exceeds MaxFileBytes: %d", name, info.Size())
				}
				totalSize += info.Size()
				return nil
			})
			if err != nil {
				t.Fatalf("WalkDir failed: %v", err)
			}
			if fileCount == 0 || fileCount > packagefs.MaxEntries {
				t.Errorf("unexpected file count: %d", fileCount)
			}
			if totalSize > packagefs.MaxArchiveBytes {
				t.Errorf("total embedded size exceeds MaxArchiveBytes: %d", totalSize)
			}

			if strings.HasPrefix(id, "baizhou.") {
				for _, required := range []string{
					"NOTICE.md",
					"THIRD_PARTY_NOTICES.md",
					"assets/app.js",
					"assets/style.css",
					"docs/ADDITIONAL_TERMS.md",
					"docs/ASSET-LICENSES.md",
				} {
					if data, err := fs.ReadFile(sub, required); err != nil || len(data) == 0 {
						t.Errorf("baizhou template missing %q: err=%v", required, err)
					}
				}
				if len(manifest.Attributions) == 0 {
					t.Error("baizhou template expected non-empty attributions")
				}
			}

			if id == "ultra.inventory" {
				if !strings.Contains(string(entryBytes), "ultra.ready()") {
					t.Error("ultra.inventory/index.html expected to call ultra.ready()")
				}
				schema, err := packagefs.Schema(manifest.DataSchema)
				if err != nil {
					t.Fatalf("compile ultra.inventory schema: %v", err)
				}
				if err := packagefs.ValidateJSON(schema, json.RawMessage(`{"player":{"name":"Steve"},"captured_at":"2026-01-01T00:00:00Z","data":{}}`)); err != nil {
					t.Errorf("valid ultra.inventory payload rejected: %v", err)
				}
				if err := packagefs.ValidateJSON(schema, json.RawMessage(`{"player":{"name":"Steve"}}`)); err == nil {
					t.Error("invalid ultra.inventory payload unexpectedly accepted")
				}
			}
		})
	}
}
