package mysql

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
)

func TestParseDSNAndEmptyRejected(t *testing.T) {
	if _, err := Open(context.Background(), "   ", 0, 0); err == nil {
		t.Fatal("expected empty mysql DSN to return error")
	}
	if err := TestConnection(context.Background(), ""); err == nil {
		t.Fatal("expected empty mysql test DSN to return error")
	}

	native := "sbu:secret@tcp(127.0.0.1:3306)/ultra?parseTime=true"
	got, err := ParseDSN(native)
	if err != nil || got != native {
		t.Fatalf("ParseDSN(native) = (%q, %v), want (%q, nil)", got, err, native)
	}

	converted, err := ParseDSN("mysql://sbu:secret@db.example.com/ultra")
	if err != nil {
		t.Fatalf("ParseDSN(url) failed: %v", err)
	}
	for _, want := range []string{"sbu:secret@tcp(db.example.com:3306)/ultra?", "parseTime=true", "charset=utf8mb4", "collation=utf8mb4_unicode_ci"} {
		if !strings.Contains(converted, want) {
			t.Fatalf("converted DSN %q missing %q", converted, want)
		}
	}

	custom, err := ParseDSN("mysql://sbu:p@127.0.0.1:3307/ultra?parseTime=false&charset=utf8mb4")
	if err != nil {
		t.Fatalf("ParseDSN(custom url) failed: %v", err)
	}
	if !strings.Contains(custom, "tcp(127.0.0.1:3307)/ultra?") || !strings.Contains(custom, "parseTime=false") {
		t.Fatalf("custom DSN did not preserve explicit options: %q", custom)
	}

	for _, bad := range []string{
		"mysql:///ultra",
		"mysql://127.0.0.1:3306",
		"mysql://127.0.0.1:3306/",
		"mysql://[::1",
	} {
		if _, err := ParseDSN(bad); err == nil {
			t.Fatalf("expected invalid mysql URL %q to fail", bad)
		}
	}
}

func TestSchemaMigrationsEmbedded(t *testing.T) {
	if schemaVersion != 6 {
		t.Fatalf("schemaVersion = %d, want 6", schemaVersion)
	}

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

	rawV5, err := migrations.ReadFile("migrations/005.sql")
	if err != nil {
		t.Fatalf("read migrations/005.sql: %v", err)
	}
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS player_emails",
		"CREATE TABLE IF NOT EXISTS password_reset_records",
		"require_force_change BOOLEAN NOT NULL DEFAULT 0",
		"KEY password_reset_records_created",
		"KEY password_reset_records_player_created",
	} {
		if !strings.Contains(string(rawV5), want) {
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
}
