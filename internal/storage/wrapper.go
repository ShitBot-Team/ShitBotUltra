package storage

import (
	"context"
	"database/sql"
)

// SQLStore wraps a standard *sql.DB for a given SQL Dialect, applying automatic
// placeholder rewriting on PostgreSQL for both direct queries and transactions.
type SQLStore struct {
	Raw     *sql.DB
	dialect Dialect
}

func NewSQLStore(db *sql.DB, d Dialect) *SQLStore {
	return &SQLStore{Raw: db, dialect: d}
}

func (s *SQLStore) Dialect() Dialect { return s.dialect }

func (s *SQLStore) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return s.Raw.QueryRowContext(ctx, RewritePlaceholders(s.dialect, query), args...)
}

func (s *SQLStore) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.Raw.QueryContext(ctx, RewritePlaceholders(s.dialect, query), args...)
}

func (s *SQLStore) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.Raw.ExecContext(ctx, RewritePlaceholders(s.dialect, query), args...)
}

func (s *SQLStore) Transaction(ctx context.Context, fn func(Querier) error) error {
	tx, err := s.Raw.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&txQuerier{tx: tx, dialect: s.dialect}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLStore) Ping(ctx context.Context) error { return s.Raw.PingContext(ctx) }
func (s *SQLStore) Close() error                   { return s.Raw.Close() }

type txQuerier struct {
	tx      *sql.Tx
	dialect Dialect
}

func (q *txQuerier) Dialect() Dialect { return q.dialect }

func (q *txQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return q.tx.QueryRowContext(ctx, RewritePlaceholders(q.dialect, query), args...)
}

func (q *txQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return q.tx.QueryContext(ctx, RewritePlaceholders(q.dialect, query), args...)
}

func (q *txQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return q.tx.ExecContext(ctx, RewritePlaceholders(q.dialect, query), args...)
}
