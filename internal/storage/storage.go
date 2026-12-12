package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectMySQL    Dialect = "mysql"
	DialectPostgres Dialect = "postgres"
)

func ParseDialect(raw string) (Dialect, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "sqlite", "sqlite3":
		return DialectSQLite, nil
	case "mysql":
		return DialectMySQL, nil
	case "postgres", "postgresql":
		return DialectPostgres, nil
	default:
		return "", fmt.Errorf("unsupported database driver %q", raw)
	}
}

type Querier interface {
	Dialect() Dialect
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Database interface {
	Querier
	Transaction(context.Context, func(Querier) error) error
	// Snapshot creates a consistent snapshot under backupDir using baseName
	// and returns the created file path (or empty string if unsupported).
	Snapshot(ctx context.Context, backupDir, baseName string) (string, error)
	Ping(context.Context) error
	Close() error
}

// Ident quotes an SQL identifier so words like `key` or `trigger` remain safe across dialects.
func Ident(d Dialect, name string) string {
	if d == DialectMySQL {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func Revision(ctx context.Context, q Querier) (int64, error) {
	var revision int64
	query := "SELECT value FROM metadata WHERE " + Ident(q.Dialect(), "key") + "='bindings_revision'"
	err := q.QueryRowContext(ctx, query).Scan(&revision)
	return revision, err
}

// LockRevision acquires a row lock on the bindings revision inside a transaction
// on multi-writer engines (MySQL/PostgreSQL) to serialize binding/import mutations.
func LockRevision(ctx context.Context, q Querier) (int64, error) {
	var revision int64
	query := "SELECT value FROM metadata WHERE " + Ident(q.Dialect(), "key") + "='bindings_revision'"
	if q.Dialect() != DialectSQLite {
		query += " FOR UPDATE"
	}
	err := q.QueryRowContext(ctx, query).Scan(&revision)
	return revision, err
}

func BumpRevision(ctx context.Context, q Querier) error {
	query := "UPDATE metadata SET value=value+1 WHERE " + Ident(q.Dialect(), "key") + "='bindings_revision'"
	_, err := q.ExecContext(ctx, query)
	return err
}
