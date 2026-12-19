package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
)

func TestDSN(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "posix path",
			path: "/var/lib/sbu/core.db",
			want: "file:///var/lib/sbu/core.db",
		},
		{
			name: "windows style path",
			path: `C:\Users\bot\data\core.db`,
			want: "file:///C:/Users/bot/data/core.db",
		},
		{
			name: "special characters escaped",
			path: "/tmp/my dir/db#1?v=2.sqlite",
			want: "file:///tmp/my%20dir/db%231%3Fv=2.sqlite",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if filepath.Separator == '/' && strings.Contains(tc.path, `\`) {
				// On non-Windows, filepath.ToSlash leaves backslashes untouched.
				return
			}
			got := DSN(tc.path)
			if got != tc.want {
				t.Fatalf("DSN(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestOpenPragmasTablesAndIdempotentReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "core.db")

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	var userVersion int
	if err := store.QueryRowContext(ctx, "PRAGMA user_version").Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if userVersion != schemaVersion {
		t.Fatalf("user_version = %d, want %d", userVersion, schemaVersion)
	}

	var journalMode string
	if err := store.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := store.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	rev, err := store.Revision(ctx)
	if err != nil || rev != 0 {
		t.Fatalf("initial Revision = (%d, %v), want (0, nil)", rev, err)
	}

	requiredTables := []string{
		"metadata", "bindings", "bind_codes", "bind_attempts",
		"bridge_cursors", "consumed_events", "player_stats",
		"inventory_snapshots", "import_jobs", "task_cursors", "task_runs", "blacklist",
		"player_emails", "password_reset_records", "runtime_config_sections",
	}
	for _, tbl := range requiredTables {
		var name string
		err := store.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name=?", tbl).Scan(&name)
		if err != nil {
			t.Fatalf("expected table %q to exist: %v", tbl, err)
		}
	}

	// Persist data and verify reopening preserves it idempotently.
	if err := store.Transaction(ctx, func(tx storage.Querier) error {
		return BumpRevision(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer reopened.Close()

	rev, err = reopened.Revision(ctx)
	if err != nil || rev != 1 {
		t.Fatalf("Revision after reopen = (%d, %v), want (1, nil)", rev, err)
	}
}

func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "future.db")

	db, err := sql.Open("sqlite", DSN(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Open(ctx, dbPath)
	if err == nil || err.Error() != "database schema 99 is newer than supported 6" {
		t.Fatalf("Open future schema = %v, want schema-newer error", err)
	}
}

func TestMigrateV2ToV3RecoversManualCooldown(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v2.db")

	db, err := sql.Open("sqlite", DSN(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"migrations/001.sql", "migrations/002.sql"} {
		sqlBytes, err := migrations.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("exec %s failed: %v", file, err)
		}
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version = 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO task_cursors(task_id, last_due_at, last_slot) VALUES
			('manual:restart-lobby', 1000, 's1'),
			('manual:no-runs', 2000, 's2'),
			('sched:backup', 3000, 's3');
		INSERT INTO task_runs(id, task_id, task_name, revision, action_kind, target_id, trigger, request_key, scheduled_at, created_at, status) VALUES
			('r1', 'restart-lobby', 'Restart', 'rev1', 'command', 'lobby', 'manual', 'k1', 1000, 5555, 'succeeded'),
			('r2', 'restart-lobby', 'Restart', 'rev1', 'command', 'lobby', 'manual', 'k2', 2000, 6666, 'failed'),
			('r3', 'restart-lobby', 'Restart', 'rev1', 'command', 'lobby', 'scheduled', 'k3', 3000, 9999, 'succeeded');
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open v2 upgrade failed: %v", err)
	}
	defer store.Close()

	var version int
	if err := store.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 6 {
		t.Fatalf("upgraded user_version = %d, want 6", version)
	}

	checkManualAt := func(taskID string, want int64) {
		t.Helper()
		var got int64
		if err := store.QueryRowContext(ctx, "SELECT last_manual_at FROM task_cursors WHERE task_id=?", taskID).Scan(&got); err != nil {
			t.Fatalf("query %q failed: %v", taskID, err)
		}
		if got != want {
			t.Fatalf("last_manual_at for %q = %d, want %d", taskID, got, want)
		}
	}
	checkManualAt("manual:restart-lobby", 6666)
	checkManualAt("manual:no-runs", 0)
	checkManualAt("sched:backup", 0)
}

func TestSchemaConstraints(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "constraints.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// bindings CHECK: platform/scope/user_id must be all empty or all non-empty.
	if _, err := store.ExecContext(ctx, `
		INSERT INTO bindings(network_id, player_name, player_uuid, identity_mode, platform, scope, user_id, created_at, updated_at)
		VALUES ('net1', 'Alice', 'uuid-1', 'online', 'discord', '', '', 1, 1)
	`); err == nil {
		t.Fatal("expected bindings partial owner CHECK constraint failure")
	}

	// COLLATE BINARY distinguishes 'Alice' and 'alice'; binding_uuid allows duplicate empty/offline UUIDs
	// while rejecting duplicate non-empty online UUIDs.
	if _, err := store.ExecContext(ctx, `
		INSERT INTO bindings(network_id, player_name, player_uuid, identity_mode, platform, scope, user_id, created_at, updated_at) VALUES
			('net1', 'Alice', 'uuid-1', 'online', 'discord', 'guild', 'u1', 1, 1),
			('net1', 'alice', 'uuid-2', 'online', 'discord', 'guild', 'u1', 1, 1),
			('net1', 'Off1', 'same-off-uuid', 'offline', '', '', '', 1, 1),
			('net1', 'Off2', 'same-off-uuid', 'offline', '', '', '', 1, 1)
	`); err != nil {
		t.Fatalf("expected valid bindings inserts to succeed: %v", err)
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO bindings(network_id, player_name, player_uuid, identity_mode, platform, scope, user_id, created_at, updated_at)
		VALUES ('net1', 'Bob', 'uuid-1', 'online', '', '', '', 1, 1)
	`); err == nil {
		t.Fatal("expected duplicate online player_uuid to fail unique index")
	}

	// task_runs CHECK constraints on trigger & status, and UNIQUE(task_id, request_key).
	if _, err := store.ExecContext(ctx, `
		INSERT INTO task_runs(id, task_id, task_name, revision, action_kind, target_id, trigger, request_key, scheduled_at, created_at, status)
		VALUES ('id1', 't1', 'T1', 'r1', 'cmd', 'srv1', 'manual', 'req1', 10, 10, 'queued')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO task_runs(id, task_id, task_name, revision, action_kind, target_id, trigger, request_key, scheduled_at, created_at, status)
		VALUES ('id2', 't1', 'T1', 'r1', 'cmd', 'srv1', 'manual', 'req1', 10, 10, 'queued')
	`); err == nil {
		t.Fatal("expected UNIQUE(task_id, request_key) failure")
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO task_runs(id, task_id, task_name, revision, action_kind, target_id, trigger, request_key, scheduled_at, created_at, status)
		VALUES ('id3', 't1', 'T1', 'r1', 'cmd', 'srv1', 'invalid_trigger', 'req3', 10, 10, 'queued')
	`); err == nil {
		t.Fatal("expected trigger CHECK failure")
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO task_runs(id, task_id, task_name, revision, action_kind, target_id, trigger, request_key, scheduled_at, created_at, status)
		VALUES ('id4', 't1', 'T1', 'r1', 'cmd', 'srv1', 'scheduled', 'req4', 10, 10, 'bogus_status')
	`); err == nil {
		t.Fatal("expected status CHECK failure")
	}

	// Schema v5: player_emails COLLATE BINARY and password_reset_records constraints & indexes.
	if _, err := store.ExecContext(ctx, `
		INSERT INTO player_emails(network_id, player_name, email, updated_at) VALUES
			('net1', 'Alice', 'Alice@example.com', 100),
			('net1', 'alice', 'alice@example.com', 200)
	`); err != nil {
		t.Fatalf("expected case-distinct player_emails inserts to succeed: %v", err)
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO password_reset_records(id, network_id, node_id, player_name, status, created_at, completed_at)
		VALUES ('pr1', 'net1', 'node1', 'Alice', 'success', 100, 101)
	`); err != nil {
		t.Fatalf("expected valid password_reset_records insert to succeed: %v", err)
	}
	if _, err := store.ExecContext(ctx, `
		INSERT INTO password_reset_records(id, network_id, node_id, player_name, status, created_at, completed_at)
		VALUES ('pr2', 'net1', 'node1', 'Alice', 'pending', 100, 101)
	`); err == nil {
		t.Fatal("expected password_reset_records status CHECK failure")
	}
	for _, idx := range []string{"password_reset_records_created", "password_reset_records_player_created"} {
		var name string
		if err := store.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type='index' AND name=?", idx).Scan(&name); err != nil {
			t.Fatalf("expected index %q to exist: %v", idx, err)
		}
	}
}

func TestTransactionRollbackAndBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sentinel := errors.New("abort transaction")
	err = store.Transaction(ctx, func(tx storage.Querier) error {
		if err := BumpRevision(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO consumed_events(source, event_id, expires_at) VALUES ('s', 'e1', 999)"); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Transaction error = %v, want sentinel", err)
	}
	if rev, err := store.Revision(ctx); err != nil || rev != 0 {
		t.Fatalf("Revision after rollback = (%d, %v), want (0, nil)", rev, err)
	}
	var count int
	if err := store.QueryRowContext(ctx, "SELECT COUNT(*) FROM consumed_events").Scan(&count); err != nil || count != 0 {
		t.Fatalf("consumed_events count after rollback = (%d, %v), want 0", count, err)
	}

	// Commit data and bump revision.
	if err := store.Transaction(ctx, func(tx storage.Querier) error {
		if err := BumpRevision(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO consumed_events(source, event_id, expires_at) VALUES ('s', 'committed', 999)")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Relative path rejected.
	if err := store.Backup(ctx, "relative-backup.db"); err == nil || err.Error() != "backup requires an absolute path" {
		t.Fatalf("Backup relative path = %v, want absolute-path error", err)
	}

	// Absolute backup captures committed WAL data into standalone DB.
	backupPath := filepath.Join(dir, "backup.db")
	if err := store.Backup(ctx, backupPath); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}

	restored, err := Open(ctx, backupPath)
	if err != nil {
		t.Fatalf("Open backup DB failed: %v", err)
	}
	defer restored.Close()

	if rev, err := restored.Revision(ctx); err != nil || rev != 1 {
		t.Fatalf("backup Revision = (%d, %v), want (1, nil)", rev, err)
	}
	if err := restored.QueryRowContext(ctx, "SELECT COUNT(*) FROM consumed_events WHERE event_id='committed'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("backup consumed_events count = (%d, %v), want 1", count, err)
	}
}
