package postgres

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	_ "github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/*.sql
var migrations embed.FS

const schemaVersion = 4

type Store struct {
	*storage.SQLStore
}

func Open(ctx context.Context, dsn string, maxOpen, maxIdle int) (*Store, error) {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return nil, fmt.Errorf("postgres dsn is required")
	}
	db, err := sql.Open("pgx", trimmed)
	if err != nil {
		return nil, err
	}
	if maxOpen <= 0 {
		maxOpen = 16
	}
	if maxIdle <= 0 {
		maxIdle = 4
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{SQLStore: storage.NewSQLStore(db, storage.DialectPostgres)}
	if err := storage.MigrateSchema(ctx, s, migrations, "migrations", schemaVersion); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func TestConnection(ctx context.Context, dsn string) error {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return fmt.Errorf("postgres dsn is required")
	}
	db, err := sql.Open("pgx", trimmed)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.PingContext(ctx)
}

func (s *Store) Snapshot(ctx context.Context, backupDir, baseName string) (string, error) {
	return storage.ExportJSONBackup(ctx, s, backupDir, baseName)
}
