package shitbot

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

func createLegacyFixture(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", sqlite.DSN(path))
	if err != nil {
		t.Fatalf("open fixture db: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC().Add(-time.Hour).UnixMilli()
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write([]byte(`{"slots":[{"slot":0,"id":"minecraft:diamond","count":16}]}`))
	_ = gz.Close()

	stmts := []string{
		`CREATE TABLE shitbot_schema (schema_key TEXT PRIMARY KEY, version INTEGER NOT NULL);`,
		`INSERT INTO shitbot_schema(schema_key, version) VALUES ('main', 7);`,
		`CREATE TABLE shitbot_bindings (id INTEGER PRIMARY KEY, player_name TEXT, player_uuid TEXT, qq_id TEXT, created_at INTEGER, updated_at INTEGER);`,
		`CREATE TABLE shitbot_player_stats (player_name TEXT PRIMARY KEY, player_uuid TEXT, total_seconds INTEGER, last_seen_at INTEGER);`,
		`CREATE TABLE shitbot_inventory_snapshots (player_name TEXT PRIMARY KEY, player_uuid TEXT, format_version INTEGER, captured_at INTEGER, payload BLOB);`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO shitbot_bindings(id, player_name, player_uuid, qq_id, created_at, updated_at) VALUES (1, 'Steve', '', '123456789', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert bound row: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shitbot_bindings(id, player_name, player_uuid, qq_id, created_at, updated_at) VALUES (2, 'Alex', '', '', ?, ?)`, now, now); err != nil {
		t.Fatalf("insert whitelist row: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shitbot_player_stats(player_name, player_uuid, total_seconds, last_seen_at) VALUES ('Steve', '', 3600, ?)`, now); err != nil {
		t.Fatalf("insert player stats: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shitbot_inventory_snapshots(player_name, player_uuid, format_version, captured_at, payload) VALUES (?, ?, ?, ?, ?)`,
		"Steve", "", 2, now, gzBuf.Bytes()); err != nil {
		t.Fatalf("insert gzip inventory: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO shitbot_inventory_snapshots(player_name, player_uuid, format_version, captured_at, payload) VALUES (?, ?, ?, ?, ?)`,
		"Broken", "", 99, now, []byte("invalid")); err != nil {
		t.Fatalf("insert corrupt inventory: %v", err)
	}
	return path
}

func TestExtendedImportPreviewCommitRestore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, sub := range []string{"imports", "backups"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "core.sqlite"))
	if err != nil {
		t.Fatalf("open core db: %v", err)
	}
	defer db.Close()

	fixtureDir := t.TempDir()
	fixturePath := createLegacyFixture(t, fixtureDir, "legacy.sqlite")

	svc := New(db, root, 3, map[string]string{"main": "offline"})
	f, err := os.Open(fixturePath)
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	upload, err := svc.Upload(ctx, f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	report, err := svc.Preview(ctx, Request{
		Sources:            []Source{{ID: upload.ID, NetworkID: "main", IdentityMode: "offline"}},
		IncludeStats:       true,
		IncludeInventories: true,
		TargetServerID:     "survival",
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !report.Ready || report.Added != 2 || report.StatsCount != 1 || report.InventoriesCount != 1 {
		t.Fatalf("unexpected preview report: %+v", report)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "Broken") {
		t.Fatalf("expected warning for unsupported Broken inventory codec, got %v", report.Warnings)
	}

	committed, err := svc.Commit(ctx, report.ID)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if committed.CommittedAt == nil || committed.StatsCount != 1 || committed.InventoriesCount != 1 {
		t.Fatalf("unexpected commit result: %+v", committed)
	}

	var totalSeconds int64
	if err := db.QueryRowContext(ctx, "SELECT total_seconds FROM player_stats WHERE network_id='main' AND player_name='Steve'").Scan(&totalSeconds); err != nil {
		t.Fatalf("query imported stats: %v", err)
	}
	if totalSeconds != 3600 {
		t.Fatalf("expected total_seconds=3600, got %d", totalSeconds)
	}

	var invPayload []byte
	if err := db.QueryRowContext(ctx, "SELECT payload FROM inventory_snapshots WHERE network_id='main' AND server_id='survival' AND player_name='Steve'").Scan(&invPayload); err != nil {
		t.Fatalf("query imported inventory: %v", err)
	}
	if !strings.Contains(string(invPayload), "minecraft:diamond") {
		t.Fatalf("unexpected decoded inventory JSON: %s", string(invPayload))
	}

	restored, err := svc.Restore(ctx, report.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.RestoredAt == nil {
		t.Fatal("expected restored timestamp")
	}

	var count int
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bindings WHERE network_id='main'").Scan(&count)
	if count != 0 {
		t.Fatalf("expected 0 bindings after restore, got %d", count)
	}
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM player_stats WHERE network_id='main'").Scan(&count)
	if count != 0 {
		t.Fatalf("expected imported player_stats removed after restore, got %d", count)
	}
}
