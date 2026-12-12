package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

const schemaVersion = 4

type Store struct {
	*storage.SQLStore
}

func DSN(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func Open(ctx context.Context, path string) (*Store, error) {
	if err := securefs.PrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", DSN(path)+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// A single writer serializes code redemption, quotas, revisions and import commits.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{SQLStore: storage.NewSQLStore(db, storage.DialectSQLite)}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	return s.Transaction(ctx, func(tx storage.Querier) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version > schemaVersion {
			return fmt.Errorf("database schema %d is newer than supported %d", version, schemaVersion)
		}
		if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at BIGINT NOT NULL)"); err != nil {
			return err
		}
		for applied := 1; applied <= version; applied++ {
			if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, applied_at) VALUES(?,?) ON CONFLICT DO NOTHING", applied, time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		for next := version + 1; next <= schemaVersion; next++ {
			data, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", next))
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(data)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, applied_at) VALUES(?,?) ON CONFLICT DO NOTHING", next, time.Now().UnixMilli()); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", next)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Revision(ctx context.Context) (int64, error) {
	return storage.Revision(ctx, s)
}

func BumpRevision(ctx context.Context, q storage.Querier) error {
	return storage.BumpRevision(ctx, q)
}

// Backup uses SQLite's consistent snapshot operation, never a copy of a live WAL database.
func (s *Store) Backup(ctx context.Context, path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("backup requires an absolute path")
	}
	_, err := s.ExecContext(ctx, "VACUUM INTO ?", filepath.ToSlash(path))
	return err
}

func (s *Store) Snapshot(ctx context.Context, backupDir, baseName string) (string, error) {
	if err := securefs.PrivateDir(backupDir); err != nil {
		return "", err
	}
	target := filepath.Join(backupDir, baseName+".sqlite")
	if err := s.Backup(ctx, target); err != nil {
		return "", err
	}
	return target, nil
}
