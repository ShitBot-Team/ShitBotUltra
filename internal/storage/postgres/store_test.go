package postgres

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
)

func TestEmptyDSNRejected(t *testing.T) {
	if _, err := Open(context.Background(), "   ", 0, 0); err == nil {
		t.Fatal("expected empty postgres DSN to return error")
	}
	if err := TestConnection(context.Background(), ""); err == nil {
		t.Fatal("expected empty postgres test DSN to return error")
	}
}

func TestSchemaV5MigrationsEmbedded(t *testing.T) {
	if schemaVersion != 6 {
		t.Fatalf("schemaVersion = %d, want 6", schemaVersion)
	}

	raw, err := migrations.ReadFile("migrations/005.sql")
	if err != nil {
		t.Fatalf("read migrations/005.sql: %v", err)
	}
	stmts := storage.SplitSQLStatements(string(raw))
	if len(stmts) < 4 {
		t.Fatalf("expected at least 4 SQL statements in 005.sql, got %d", len(stmts))
	}

	joined := strings.Join(stmts, "\n")
	required := []string{
		"CREATE TABLE IF NOT EXISTS player_emails",
		"PRIMARY KEY(network_id, player_name)",
		"CREATE TABLE IF NOT EXISTS password_reset_records",
		"require_force_change BOOLEAN NOT NULL DEFAULT FALSE",
		"password_reset_records_created ON password_reset_records(network_id, created_at)",
		"password_reset_records_player_created ON password_reset_records(network_id, player_name, created_at)",
	}
	for _, want := range required {
		if !strings.Contains(joined, want) {
			t.Fatalf("migrations/005.sql missing %q", want)
		}
	}

	rawV6, err := migrations.ReadFile("migrations/006.sql")
	if err != nil {
		t.Fatalf("read migrations/006.sql: %v", err)
	}
	if !strings.Contains(string(rawV6), "CREATE TABLE IF NOT EXISTS runtime_config_sections") {
		t.Fatalf("migrations/006.sql missing runtime_config_sections table")
	}

	// Ensure all migrations 001..006 exist and split cleanly without empty scripts.
	for v := 1; v <= schemaVersion; v++ {
		name := fmt.Sprintf("migrations/%03d.sql", v)
		data, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatalf("missing embedded migration %s: %v", name, err)
		}
		if len(storage.SplitSQLStatements(string(data))) == 0 {
			t.Fatalf("migration %s produced zero statements", name)
		}
	}
}
