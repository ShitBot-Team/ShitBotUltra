package storage_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

type failingQuerier struct {
	failOnExec int
	calls      int
	err        error
}

func (f *failingQuerier) Dialect() storage.Dialect { return storage.DialectSQLite }

func (f *failingQuerier) QueryRowContext(context.Context, string, ...any) *sql.Row {
	return nil
}

func (f *failingQuerier) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, f.err
}

func (f *failingQuerier) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	f.calls++
	if f.calls >= f.failOnExec {
		return nil, f.err
	}
	return dummyResult{}, nil
}

type dummyResult struct{}

func (dummyResult) LastInsertId() (int64, error) { return 0, nil }
func (dummyResult) RowsAffected() (int64, error) { return 1, nil }

func openTestDB(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("sqlite.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestInterfacesAndRevision(t *testing.T) {
	store := openTestDB(t)
	var db storage.Database = store
	ctx := context.Background()

	rev, err := storage.Revision(ctx, db)
	if err != nil || rev != 0 {
		t.Fatalf("initial Revision = (%d, %v), want (0, nil)", rev, err)
	}

	if err := storage.BumpRevision(ctx, db); err != nil {
		t.Fatalf("BumpRevision via Database failed: %v", err)
	}
	if rev, err = storage.Revision(ctx, db); err != nil || rev != 1 {
		t.Fatalf("Revision after bump = (%d, %v), want (1, nil)", rev, err)
	}

	// Rollback inside Transaction leaves revision untouched.
	abort := errors.New("rollback")
	err = db.Transaction(ctx, func(tx storage.Querier) error {
		if err := storage.BumpRevision(ctx, tx); err != nil {
			return err
		}
		mid, err := storage.Revision(ctx, tx)
		if err != nil || mid != 2 {
			t.Fatalf("in-tx Revision = (%d, %v), want (2, nil)", mid, err)
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("Transaction = %v, want abort", err)
	}
	if rev, err = storage.Revision(ctx, db); err != nil || rev != 1 {
		t.Fatalf("Revision after rollback = (%d, %v), want (1, nil)", rev, err)
	}
}

func TestClaim(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	before := time.Now()
	claimed, err := storage.Claim(ctx, store, "discord", "evt-1")
	if err != nil || !claimed {
		t.Fatalf("first Claim = (%v, %v), want (true, nil)", claimed, err)
	}

	// Duplicate (source, id) returns false, nil.
	claimed, err = storage.Claim(ctx, store, "discord", "evt-1")
	if err != nil || claimed {
		t.Fatalf("duplicate Claim = (%v, %v), want (false, nil)", claimed, err)
	}

	// Different source or different id succeeds.
	if claimed, err := storage.Claim(ctx, store, "qq", "evt-1"); err != nil || !claimed {
		t.Fatalf("different source Claim = (%v, %v), want (true, nil)", claimed, err)
	}
	if claimed, err := storage.Claim(ctx, store, "discord", "evt-2"); err != nil || !claimed {
		t.Fatalf("different id Claim = (%v, %v), want (true, nil)", claimed, err)
	}

	// Verify 24h expiry window.
	var expiresAt int64
	if err := store.QueryRowContext(ctx, "SELECT expires_at FROM consumed_events WHERE source='discord' AND event_id='evt-1'").Scan(&expiresAt); err != nil {
		t.Fatal(err)
	}
	minExp := before.Add(23*time.Hour + 59*time.Minute).UnixMilli()
	maxExp := time.Now().Add(24*time.Hour + time.Minute).UnixMilli()
	if expiresAt < minExp || expiresAt > maxExp {
		t.Fatalf("expires_at=%d outside [23h59m, 24h01m] window [%d, %d]", expiresAt, minExp, maxExp)
	}

	// Claim rolled back inside transaction can be claimed again.
	abort := errors.New("rollback")
	_ = store.Transaction(ctx, func(tx storage.Querier) error {
		ok, err := storage.Claim(ctx, tx, "discord", "evt-tx")
		if err != nil || !ok {
			t.Fatalf("in-tx Claim = (%v, %v)", ok, err)
		}
		return abort
	})
	if ok, err := storage.Claim(ctx, store, "discord", "evt-tx"); err != nil || !ok {
		t.Fatalf("Claim after tx rollback = (%v, %v), want (true, nil)", ok, err)
	}

	// Error propagation.
	fq := &failingQuerier{failOnExec: 1, err: errors.New("db down")}
	if ok, err := storage.Claim(ctx, fq, "discord", "evt-err"); ok || err == nil {
		t.Fatalf("expected error from failing Querier, got (%v, %v)", ok, err)
	}
}

func TestCleanup(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	now := time.Now()

	past := now.Add(-1 * time.Hour).UnixMilli()
	future := now.Add(1 * time.Hour).UnixMilli()
	oldCursor := now.Add(-25 * time.Hour).UnixMilli()
	freshCursor := now.Add(-23 * time.Hour).UnixMilli()
	oldSnapshot := now.Add(-8 * 24 * time.Hour).UnixMilli()
	freshSnapshot := now.Add(-6 * 24 * time.Hour).UnixMilli()

	stmts := []struct {
		query string
		args  []any
	}{
		{
			"INSERT INTO consumed_events(source, event_id, expires_at) VALUES ('s', 'expired', ?), ('s', 'fresh', ?)",
			[]any{past, future},
		},
		{
			"INSERT INTO bind_codes(network_id, player_name, player_uuid, identity_mode, code_hash, salt, expires_at) VALUES ('n', 'expPlayer', 'u1', 'online', X'01', 's1', ?), ('n', 'livePlayer', 'u2', 'online', X'02', 's2', ?)",
			[]any{past, future},
		},
		{
			"INSERT INTO bind_attempts(network_id, actor_key, attempts, expires_at) VALUES ('n', 'expActor', 3, ?), ('n', 'liveActor', 1, ?)",
			[]any{past, future},
		},
		{
			"INSERT INTO bridge_cursors(node_id, boot_id, sequence, updated_at) VALUES ('node1', 'oldBoot', 10, ?), ('node1', 'newBoot', 11, ?)",
			[]any{oldCursor, freshCursor},
		},
		{
			"INSERT INTO inventory_snapshots(network_id, server_id, player_name, player_uuid, identity_mode, captured_at, format_version, payload) VALUES ('n', 'srv', 'expInv', 'u1', 'online', ?, 1, X'AA'), ('n', 'srv', 'liveInv', 'u2', 'online', ?, 1, X'BB')",
			[]any{oldSnapshot, freshSnapshot},
		},
	}
	for _, stmt := range stmts {
		if _, err := store.ExecContext(ctx, stmt.query, stmt.args...); err != nil {
			t.Fatalf("seed cleanup rows failed (%s): %v", stmt.query, err)
		}
	}

	if err := storage.Cleanup(ctx, store, 7); err != nil {
		t.Fatalf("Cleanup failed: %v", err)
	}

	assertRemaining := func(table, col, want string) {
		t.Helper()
		rows, err := store.QueryContext(ctx, "SELECT "+col+" FROM "+table)
		if err != nil {
			t.Fatalf("query %s failed: %v", table, err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			got = append(got, v)
		}
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%s.%s remaining = %v, want [%q]", table, col, got, want)
		}
	}

	assertRemaining("consumed_events", "event_id", "fresh")
	assertRemaining("bind_codes", "player_name", "livePlayer")
	assertRemaining("bind_attempts", "actor_key", "liveActor")
	assertRemaining("bridge_cursors", "boot_id", "newBoot")
	assertRemaining("inventory_snapshots", "player_name", "liveInv")

	// Error propagation mid-cleanup (fails on 3rd DELETE statement).
	sentinel := errors.New("exec boom")
	fq := &failingQuerier{failOnExec: 3, err: sentinel}
	if err := storage.Cleanup(ctx, fq, 7); !errors.Is(err, sentinel) {
		t.Fatalf("Cleanup error = %v, want sentinel", err)
	}
	if fq.calls != 3 {
		t.Fatalf("expected Cleanup to stop on 3rd failing statement, got %d calls", fq.calls)
	}
}
