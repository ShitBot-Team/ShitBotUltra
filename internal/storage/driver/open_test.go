package driver_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/driver"
)

func TestOpenAndTestSQLiteWithSecretRef(t *testing.T) {
	dir := t.TempDir()
	if err := securefs.PrivateDir(filepath.Join(dir, "secrets")); err != nil {
		t.Fatal(err)
	}
	if err := securefs.PrivateDir(filepath.Join(dir, "data")); err != nil {
		t.Fatal(err)
	}
	db, err := driver.Open(context.Background(), dir, config.Database{Driver: "sqlite"})
	if err != nil {
		t.Fatalf("driver.Open default sqlite failed: %v", err)
	}
	if db.Dialect() != storage.DialectSQLite {
		t.Fatalf("Dialect = %q, want sqlite", db.Dialect())
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
	_ = db.Close()

	if err := driver.Test(context.Background(), dir, config.Database{Driver: "sqlite", DSN: "data/custom.sqlite"}); err != nil {
		t.Fatalf("driver.Test custom relative sqlite path failed: %v", err)
	}
}
