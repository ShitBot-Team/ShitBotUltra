package packagefs

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func buildZip(t *testing.T, fn func(*zip.Writer)) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fn(zw)
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close failed: %v", err)
	}
	return buf.Bytes()
}

func writeZipZeros(t *testing.T, zw *zip.Writer, name string, size int64) {
	t.Helper()
	fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
	fh.SetMode(0o600)
	w, err := zw.CreateHeader(fh)
	if err != nil {
		t.Fatalf("CreateHeader(%q) failed: %v", name, err)
	}
	if _, err := io.CopyN(w, zeroReader{}, size); err != nil {
		t.Fatalf("writing %d bytes to %q failed: %v", size, name, err)
	}
}

func TestValidIDVersionDigestAndSafePath(t *testing.T) {
	validIDs := []string{"a", "0", "bot-1", "my_pkg.v1", strings.Repeat("a", 64), "console"}
	for _, id := range validIDs {
		if !ValidID(id) {
			t.Errorf("expected ValidID(%q) = true", id)
		}
	}
	invalidIDs := []string{
		"",
		"Bot",
		"-abc",
		".abc",
		"_abc",
		"a/b",
		"a.",
		strings.Repeat("a", 65),
		"con",
		"con.1",
		"nul",
		"prn",
		"aux",
		"com1",
		"lpt9",
	}
	for _, id := range invalidIDs {
		if ValidID(id) {
			t.Errorf("expected ValidID(%q) = false", id)
		}
	}

	validVersions := []string{"0.0.1", "1.2.3", "1.2.3-alpha.1-RC", "1.0.0-" + strings.Repeat("x", 58)}
	for _, v := range validVersions {
		if !ValidVersion(v) {
			t.Errorf("expected ValidVersion(%q) = true", v)
		}
	}
	invalidVersions := []string{
		"",
		"1.2",
		"v1.2.3",
		"1.2.3+build",
		"1.2.3-",
		"1.2.3_beta",
		"1.0.0-" + strings.Repeat("x", 59),
	}
	for _, v := range invalidVersions {
		if ValidVersion(v) {
			t.Errorf("expected ValidVersion(%q) = false", v)
		}
	}

	if !ValidDigest(strings.Repeat("a0", 32)) {
		t.Error("expected 64-char lowercase hex digest to be valid")
	}
	for _, d := range []string{"", strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if ValidDigest(d) {
			t.Errorf("expected ValidDigest(%q) = false", d)
		}
	}

	validPaths := []string{
		"manifest.json",
		"assets/main.js",
		"a/b/c.txt",
		"console.log",
		"com10.txt",
		"lpt0",
		strings.Repeat("a", 240),
	}
	for _, p := range validPaths {
		if !SafePath(p) {
			t.Errorf("expected SafePath(%q) = true", p)
		}
	}
	invalidPaths := []string{
		"",
		strings.Repeat("a", 241),
		".",
		"..",
		"a/../b",
		"/abs",
		"a//b",
		"a/",
		`a\b`,
		"C:foo",
		"a\x00b",
		" lead",
		"trail ",
		"dir/ lead",
		"file.",
		"dir./file",
		"CON",
		"con.json",
		"dir/NUL.txt",
		"PRN",
		"AUX",
		"COM1",
		"COM9.log",
		"LPT1",
		"LPT9.dat",
	}
	for _, p := range invalidPaths {
		if SafePath(p) {
			t.Errorf("expected SafePath(%q) = false", p)
		}
	}
}

func TestRemoveAndStageDiscard(t *testing.T) {
	parent := t.TempDir()
	base := filepath.Join(parent, "packages")
	target := filepath.Join(base, "pkg-1")
	outside := filepath.Join(parent, "outside")

	for _, dir := range []string{filepath.Join(target, "sub"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(target, "sub", "a.txt"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{base, parent, outside, filepath.Join(base, "..", "outside")} {
		err := Remove(base, bad)
		if err == nil || err.Error() != "refusing package removal outside its root" {
			t.Fatalf("Remove(%q, %q) = %v, want refusal error", base, bad, err)
		}
	}

	if err := Remove(base, target); err != nil {
		t.Fatalf("Remove inside base failed: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected %q to be removed, err=%v", target, err)
	}

	stageDir := filepath.Join(base, ".stage-test")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stage := &Stage{Dir: stageDir, base: base}
	stage.Discard()
	if stage.Dir != "" {
		t.Fatalf("expected Stage.Dir to be cleared, got %q", stage.Dir)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected stage dir to be removed, err=%v", err)
	}
	// Idempotent second call and zero Stage call.
	stage.Discard()
	(&Stage{}).Discard()
}

func TestExtractSuccessAndCleanup(t *testing.T) {
	base := filepath.Join(t.TempDir(), "packages")
	rawZip := buildZip(t, func(zw *zip.Writer) {
		dh := &zip.FileHeader{Name: "assets/", Method: zip.Deflate}
		dh.SetMode(fs.ModeDir | 0o755)
		if _, err := zw.CreateHeader(dh); err != nil {
			t.Fatal(err)
		}
		w, err := zw.Create("assets/app.js")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("console.log('hi');")); err != nil {
			t.Fatal(err)
		}
		mw, err := zw.Create("manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mw.Write([]byte(`{"name":"demo"}`)); err != nil {
			t.Fatal(err)
		}
		ew, err := zw.Create("empty.txt")
		if err != nil {
			t.Fatal(err)
		}
		_ = ew
	})

	stage, err := Extract(context.Background(), base, bytes.NewReader(rawZip))
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	defer stage.Discard()

	if !ValidDigest(stage.Digest) {
		t.Fatalf("expected valid digest, got %q", stage.Digest)
	}
	computed, err := Hash(stage.Dir)
	if err != nil || computed != stage.Digest {
		t.Fatalf("Hash(stage.Dir) = (%q, %v), want %q", computed, err, stage.Digest)
	}
	gotJS, err := os.ReadFile(filepath.Join(stage.Dir, "assets", "app.js"))
	if err != nil || string(gotJS) != "console.log('hi');" {
		t.Fatalf("extracted app.js = (%q, %v)", gotJS, err)
	}

	// Ensure temporary .upload-* archive was removed.
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".upload-") {
			t.Fatalf("unexpected leftover upload temp file: %s", e.Name())
		}
	}
}

func TestExtractRejections(t *testing.T) {
	assertCleanBase := func(t *testing.T, base string) {
		t.Helper()
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected base dir to have no leftover temp files/stages, got %d entries", len(entries))
		}
	}

	t.Run("invalid zip", func(t *testing.T) {
		base := t.TempDir()
		_, err := Extract(context.Background(), base, strings.NewReader("not a zip"))
		if err == nil || err.Error() != "invalid ZIP package" {
			t.Fatalf("got %v, want 'invalid ZIP package'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("empty zip", func(t *testing.T) {
		base := t.TempDir()
		raw := buildZip(t, func(zw *zip.Writer) {})
		_, err := Extract(context.Background(), base, bytes.NewReader(raw))
		if err == nil || err.Error() != "invalid package entry count" {
			t.Fatalf("got %v, want 'invalid package entry count'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("too many entries", func(t *testing.T) {
		base := t.TempDir()
		raw := buildZip(t, func(zw *zip.Writer) {
			for i := 0; i <= MaxEntries; i++ {
				if _, err := zw.Create(fmt.Sprintf("f%04d.txt", i)); err != nil {
					t.Fatal(err)
				}
			}
		})
		_, err := Extract(context.Background(), base, bytes.NewReader(raw))
		if err == nil || err.Error() != "invalid package entry count" {
			t.Fatalf("got %v, want 'invalid package entry count'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("unsafe and duplicate paths", func(t *testing.T) {
		cases := []struct {
			name string
			zip  []byte
		}{
			{
				name: "traversal",
				zip: buildZip(t, func(zw *zip.Writer) {
					_, _ = zw.Create("../evil.txt")
				}),
			},
			{
				name: "reserved windows name",
				zip: buildZip(t, func(zw *zip.Writer) {
					_, _ = zw.Create("CON.txt")
				}),
			},
			{
				name: "case-insensitive duplicate",
				zip: buildZip(t, func(zw *zip.Writer) {
					_, _ = zw.Create("Readme.md")
					_, _ = zw.Create("readme.md")
				}),
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				base := t.TempDir()
				_, err := Extract(context.Background(), base, bytes.NewReader(tc.zip))
				if err == nil || err.Error() != "unsafe or duplicate package path" {
					t.Fatalf("got %v, want 'unsafe or duplicate package path'", err)
				}
				assertCleanBase(t, base)
			})
		}
	})

	t.Run("symlink and special file rejected", func(t *testing.T) {
		for _, mode := range []fs.FileMode{fs.ModeSymlink | 0o777, fs.ModeNamedPipe | 0o600} {
			base := t.TempDir()
			raw := buildZip(t, func(zw *zip.Writer) {
				fh := &zip.FileHeader{Name: "special", Method: zip.Store}
				fh.SetMode(mode)
				w, err := zw.CreateHeader(fh)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = w.Write([]byte("target"))
			})
			_, err := Extract(context.Background(), base, bytes.NewReader(raw))
			if err == nil || err.Error() != "package links and special files are not supported" {
				t.Fatalf("got %v, want 'package links and special files are not supported'", err)
			}
			assertCleanBase(t, base)
		}
	})

	t.Run("single file exceeds 16 MiB", func(t *testing.T) {
		base := t.TempDir()
		raw := buildZip(t, func(zw *zip.Writer) {
			writeZipZeros(t, zw, "big.bin", MaxFileBytes+1)
		})
		_, err := Extract(context.Background(), base, bytes.NewReader(raw))
		if err == nil || err.Error() != "package file exceeds 16 MiB" {
			t.Fatalf("got %v, want 'package file exceeds 16 MiB'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("unpacked total exceeds 64 MiB", func(t *testing.T) {
		base := t.TempDir()
		raw := buildZip(t, func(zw *zip.Writer) {
			// 5 entries * 16 MiB = 80 MiB uncompressed (> 64 MiB), ~80 KiB compressed.
			for i := 0; i < 5; i++ {
				writeZipZeros(t, zw, fmt.Sprintf("part-%d.bin", i), MaxFileBytes)
			}
		})
		_, err := Extract(context.Background(), base, bytes.NewReader(raw))
		if err == nil || err.Error() != "unpacked package exceeds size limit" {
			t.Fatalf("got %v, want 'unpacked package exceeds size limit'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("archive upload exceeds 64 MiB", func(t *testing.T) {
		base := t.TempDir()
		_, err := Extract(context.Background(), base, io.LimitReader(zeroReader{}, MaxArchiveBytes+1))
		if err == nil || err.Error() != "package archive exceeds 64 MiB" {
			t.Fatalf("got %v, want 'package archive exceeds 64 MiB'", err)
		}
		assertCleanBase(t, base)
	})

	t.Run("canceled context", func(t *testing.T) {
		base := t.TempDir()
		raw := buildZip(t, func(zw *zip.Writer) {
			w, _ := zw.Create("a.txt")
			_, _ = w.Write([]byte("hello"))
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := Extract(ctx, base, bytes.NewReader(raw))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
		assertCleanBase(t, base)
	})
}

func TestCopyDirectory(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	source := filepath.Join(root, "source")
	sibling := filepath.Join(root, "sibling.txt")

	if err := os.MkdirAll(filepath.Join(source, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "manifest.json"), []byte(`{"id":"ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "sub", "data.bin"), []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibling, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	stage, err := CopyDirectory(context.Background(), base, source)
	if err != nil {
		t.Fatalf("CopyDirectory failed: %v", err)
	}
	defer stage.Discard()

	expectedHash, err := Hash(source)
	if err != nil {
		t.Fatal(err)
	}
	if stage.Digest != expectedHash {
		t.Fatalf("stage.Digest = %q, want %q", stage.Digest, expectedHash)
	}
	if _, err := os.Stat(filepath.Join(stage.Dir, "sibling.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected sibling file not to be copied, err=%v", err)
	}

	// Missing source directory.
	if _, err := CopyDirectory(context.Background(), base, filepath.Join(root, "missing")); err == nil {
		t.Fatal("expected error for missing source directory")
	}

	// Unsafe filename (leading space fails SafePath).
	unsafeSrc := filepath.Join(root, "unsafe-src")
	if err := os.MkdirAll(unsafeSrc, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unsafeSrc, " bad.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyDirectory(context.Background(), base, unsafeSrc); err == nil || err.Error() != "invalid package paths or file count" {
		t.Fatalf("got %v, want 'invalid package paths or file count'", err)
	}

	// Canceled context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CopyDirectory(ctx, base, source); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}

	// Symlink inside source is rejected (skip only if host OS restricts symlink creation).
	t.Run("symlink rejected", func(t *testing.T) {
		symSrc := filepath.Join(root, "sym-src")
		if err := os.MkdirAll(symSrc, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(sibling, filepath.Join(symSrc, "link.txt")); err != nil {
			t.Skipf("os.Symlink unavailable in this environment: %v", err)
		}
		if _, err := CopyDirectory(context.Background(), base, symSrc); err == nil || err.Error() != "package symlinks are not supported" {
			t.Fatalf("got %v, want 'package symlinks are not supported'", err)
		}
	})
}

func TestHashAndMatchesDigest(t *testing.T) {
	root := t.TempDir()
	dir1 := filepath.Join(root, "tree1")
	dir2 := filepath.Join(root, "tree2")
	if err := os.MkdirAll(dir1, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir2, 0o700); err != nil {
		t.Fatal(err)
	}

	// Construct trees that collide under legacy delimiter-only framing:
	// tree1: "a" = "x\x00b\x00y" -> legacy hashes "a\x00x\x00b\x00y\x00"
	// tree2: "a" = "x", "b" = "y" -> legacy hashes "a\x00x\x00b\x00y\x00"
	if err := os.WriteFile(filepath.Join(dir1, "a"), []byte("x\x00b\x00y"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "b"), []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}

	legacy1, err := hashPackage(dir1, true)
	if err != nil {
		t.Fatal(err)
	}
	legacy2, err := hashPackage(dir2, true)
	if err != nil {
		t.Fatal(err)
	}
	if legacy1 != legacy2 {
		t.Fatalf("expected legacy framing collision, got %q != %q", legacy1, legacy2)
	}

	v2_1, err := Hash(dir1)
	if err != nil {
		t.Fatal(err)
	}
	v2_2, err := Hash(dir2)
	if err != nil {
		t.Fatal(err)
	}
	if v2_1 == v2_2 {
		t.Fatalf("expected v2 length-framed Hash to distinguish trees, both got %q", v2_1)
	}

	// MatchesDigest accepts both v2 and legacy hashes, rejects mismatches and invalid formats.
	for _, wantMatch := range []string{v2_1, legacy1} {
		ok, err := MatchesDigest(dir1, wantMatch)
		if err != nil || !ok {
			t.Fatalf("MatchesDigest(dir1, %q) = (%v, %v), want (true, nil)", wantMatch, ok, err)
		}
	}

	ok, err := MatchesDigest(dir1, v2_2)
	if err != nil || ok {
		t.Fatalf("MatchesDigest(dir1, v2_2) = (%v, %v), want (false, nil)", ok, err)
	}

	ok, err = MatchesDigest(dir1, "not-a-valid-digest")
	if ok || err == nil || err.Error() != "invalid package digest" {
		t.Fatalf("MatchesDigest invalid digest = (%v, %v), want (false, 'invalid package digest')", ok, err)
	}

	if _, err := Hash(filepath.Join(root, "does-not-exist")); err == nil {
		t.Fatal("expected Hash on missing dir to fail")
	}
}

func TestReadJSONReadStateAndEntry(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}

	type manifest struct {
		ID string `json:"id"`
	}

	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"id":"bot-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := ReadJSON(dir, "manifest.json", &m); err != nil || m.ID != "bot-1" {
		t.Fatalf("ReadJSON valid = (%+v, %v)", m, err)
	}

	// Rejects unknown fields.
	if err := os.WriteFile(filepath.Join(dir, "unknown.json"), []byte(`{"id":"bot-1","extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(dir, "unknown.json", &m); err == nil {
		t.Fatal("expected ReadJSON to reject unknown fields")
	}

	// Rejects trailing data.
	if err := os.WriteFile(filepath.Join(dir, "trailing.json"), []byte(`{"id":"bot-1"}{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(dir, "trailing.json", &m); err == nil || err.Error() != "manifest contains trailing data" {
		t.Fatalf("ReadJSON trailing = %v, want 'manifest contains trailing data'", err)
	}

	// Rejects unsafe path.
	if err := ReadJSON(dir, "../escape.json", &m); err == nil || err.Error() != "invalid manifest path" {
		t.Fatalf("ReadJSON unsafe = %v, want 'invalid manifest path'", err)
	}

	// Rejects manifest over 256 KiB.
	bigManifest := fmt.Sprintf(`{"id":%q}`, strings.Repeat("a", 256<<10))
	if err := os.WriteFile(filepath.Join(dir, "big.json"), []byte(bigManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(dir, "big.json", &m); err == nil || err.Error() != "file exceeds size limit" {
		t.Fatalf("ReadJSON >256KiB = %v, want 'file exceeds size limit'", err)
	}

	// ReadState allows >256 KiB (e.g. 300 KiB) up to 8 MiB.
	bigState := fmt.Sprintf(`{"id":%q}`, strings.Repeat("b", 300<<10))
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(bigState), 0o600); err != nil {
		t.Fatal(err)
	}
	var st manifest
	if err := ReadState(dir, &st); err != nil || len(st.ID) != 300<<10 {
		t.Fatalf("ReadState 300KiB failed: len=%d err=%v", len(st.ID), err)
	}

	// ReadState rejects > 8 MiB.
	tooBigState := fmt.Sprintf(`{"id":%q}`, strings.Repeat("c", 8<<20))
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(tooBigState), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadState(dir, &st); err == nil || err.Error() != "file exceeds size limit" {
		t.Fatalf("ReadState >8MiB = %v, want 'file exceeds size limit'", err)
	}

	// Entry tests.
	gotPath, err := Entry(dir, "manifest.json")
	if err != nil || gotPath != filepath.Join(dir, "manifest.json") {
		t.Fatalf("Entry valid = (%q, %v)", gotPath, err)
	}
	if _, err := Entry(dir, "../manifest.json"); err == nil || err.Error() != "invalid package entry" {
		t.Fatalf("Entry unsafe = %v, want 'invalid package entry'", err)
	}
	if _, err := Entry(dir, "missing.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Entry missing = %v, want os.ErrNotExist", err)
	}
	if _, err := Entry(dir, "sub"); err == nil || err.Error() != "package entry is not a regular file" {
		t.Fatalf("Entry dir = %v, want 'package entry is not a regular file'", err)
	}
}

func TestSchemaAndValidateJSON(t *testing.T) {
	s, err := Schema(nil)
	if err != nil || s != nil {
		t.Fatalf("Schema(nil) = (%v, %v), want (nil, nil)", s, err)
	}
	s, err = Schema([]byte{})
	if err != nil || s != nil {
		t.Fatalf("Schema(empty) = (%v, %v), want (nil, nil)", s, err)
	}

	oversizedSchema := make([]byte, (64<<10)+1)
	if _, err := Schema(oversizedSchema); err == nil || err.Error() != "schema exceeds size limit" {
		t.Fatalf("oversized Schema = %v, want 'schema exceeds size limit'", err)
	}

	externalRefSchema := json.RawMessage(`{"$ref":"https://example.com/schema.json"}`)
	if _, err := Schema(externalRefSchema); err == nil || !strings.Contains(err.Error(), "external schema references are disabled") {
		t.Fatalf("external ref Schema = %v, want disabled-refs error", err)
	}

	if _, err := Schema(json.RawMessage(`{invalid`)); err == nil {
		t.Fatal("expected malformed schema JSON to fail")
	}

	compiled, err := Schema(json.RawMessage(`{
		"type": "object",
		"properties": {
			"count": {"type": "integer", "minimum": 1},
			"name": {"type": "string"}
		},
		"required": ["count"],
		"additionalProperties": false
	}`))
	if err != nil {
		t.Fatalf("valid Schema failed: %v", err)
	}

	// Nil schema still checks JSON bounds and trailing data.
	if err := ValidateJSON(nil, nil); err == nil || err.Error() != "JSON data must be 1 byte to 2 MiB" {
		t.Fatalf("ValidateJSON empty = %v", err)
	}
	if err := ValidateJSON(nil, make([]byte, (2<<20)+1)); err == nil || err.Error() != "JSON data must be 1 byte to 2 MiB" {
		t.Fatalf("ValidateJSON >2MiB = %v", err)
	}
	if err := ValidateJSON(nil, json.RawMessage(`{"a":1} {"b":2}`)); err == nil || err.Error() != "trailing JSON data" {
		t.Fatalf("ValidateJSON trailing = %v, want 'trailing JSON data'", err)
	}
	if err := ValidateJSON(nil, json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected invalid JSON to fail")
	}
	if err := ValidateJSON(nil, json.RawMessage(`{"free":true}`)); err != nil {
		t.Fatalf("ValidateJSON(nil, valid) failed: %v", err)
	}

	// Compiled schema validation.
	if err := ValidateJSON(compiled, json.RawMessage(`{"count":5,"name":"ok"}`)); err != nil {
		t.Fatalf("valid payload rejected: %v", err)
	}
	for _, invalidPayload := range []string{
		`{"name":"missing-count"}`,
		`{"count":"5"}`,
		`{"count":0}`,
		`{"count":2,"extra":true}`,
	} {
		if err := ValidateJSON(compiled, json.RawMessage(invalidPayload)); err == nil {
			t.Errorf("expected payload %s to fail schema validation", invalidPayload)
		}
	}
}
