package mysql

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	_ "github.com/go-sql-driver/mysql"
)

//go:embed migrations/*.sql
var migrations embed.FS

const schemaVersion = 4

type Store struct {
	*storage.SQLStore
}

// ParseDSN accepts either a native go-sql-driver/mysql DSN or a mysql:// URL.
func ParseDSN(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("mysql dsn is required")
	}
	if strings.HasPrefix(trimmed, "mysql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid mysql url: %w", err)
		}
		if u.Host == "" {
			return "", fmt.Errorf("mysql url must include host")
		}
		user := ""
		pass := ""
		if u.User != nil {
			user = u.User.Username()
			pass, _ = u.User.Password()
		}
		dbName := strings.TrimPrefix(u.Path, "/")
		if dbName == "" {
			return "", fmt.Errorf("mysql url must specify database name")
		}
		q := u.Query()
		if !q.Has("parseTime") {
			q.Set("parseTime", "true")
		}
		if !q.Has("charset") {
			q.Set("charset", "utf8mb4")
		}
		if !q.Has("collation") {
			q.Set("collation", "utf8mb4_unicode_ci")
		}
		auth := user
		if pass != "" {
			auth = user + ":" + pass
		}
		host := u.Host
		if !strings.Contains(host, ":") {
			host += ":3306"
		}
		return fmt.Sprintf("%s@tcp(%s)/%s?%s", auth, host, dbName, q.Encode()), nil
	}
	return trimmed, nil
}

func Open(ctx context.Context, dsn string, maxOpen, maxIdle int) (*Store, error) {
	parsed, err := ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", parsed)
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
	s := &Store{SQLStore: storage.NewSQLStore(db, storage.DialectMySQL)}
	if err := storage.MigrateSchema(ctx, s, migrations, "migrations", schemaVersion); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func TestConnection(ctx context.Context, dsn string) error {
	parsed, err := ParseDSN(dsn)
	if err != nil {
		return err
	}
	db, err := sql.Open("mysql", parsed)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.PingContext(ctx)
}

func (s *Store) Snapshot(ctx context.Context, backupDir, baseName string) (string, error) {
	return storage.ExportJSONBackup(ctx, s, backupDir, baseName)
}
