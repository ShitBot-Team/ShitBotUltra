package driver

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/mysql"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/postgres"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

func resolveDSN(dir string, db config.Database) (storage.Dialect, string, error) {
	dialect, err := storage.ParseDialect(db.Driver)
	if err != nil {
		return "", "", err
	}
	dsn := db.DSN
	if dsn != "" && config.IsSecretRef(dsn) {
		resolved, err := config.DatabaseSecret(dir, dsn)
		if err != nil {
			return "", "", fmt.Errorf("database dsn secret: %w", err)
		}
		dsn = resolved
	}
	if dialect == storage.DialectSQLite && dsn == "" {
		dsn = filepath.Join(dir, "data", "core.sqlite")
	} else if dialect == storage.DialectSQLite && !filepath.IsAbs(dsn) {
		dsn = config.ResolvePath(dir, dsn)
	}
	return dialect, dsn, nil
}

func Open(ctx context.Context, dir string, db config.Database) (storage.Database, error) {
	dialect, dsn, err := resolveDSN(dir, db)
	if err != nil {
		return nil, err
	}
	switch dialect {
	case storage.DialectSQLite:
		return sqlite.Open(ctx, dsn)
	case storage.DialectMySQL:
		return mysql.Open(ctx, dsn, db.MaxOpenConns, db.MaxIdleConns)
	case storage.DialectPostgres:
		return postgres.Open(ctx, dsn, db.MaxOpenConns, db.MaxIdleConns)
	default:
		return nil, fmt.Errorf("unsupported database driver %q", dialect)
	}
}

func Test(ctx context.Context, dir string, db config.Database) error {
	dialect, dsn, err := resolveDSN(dir, db)
	if err != nil {
		return err
	}
	switch dialect {
	case storage.DialectSQLite:
		store, err := sqlite.Open(ctx, dsn)
		if err != nil {
			return err
		}
		defer store.Close()
		return store.Ping(ctx)
	case storage.DialectMySQL:
		return mysql.TestConnection(ctx, dsn)
	case storage.DialectPostgres:
		return postgres.TestConnection(ctx, dsn)
	default:
		return fmt.Errorf("unsupported database driver %q", dialect)
	}
}
