package storage_test

import (
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/mysql"
)

func TestRewritePlaceholders(t *testing.T) {
	q := `SELECT * FROM bindings WHERE network_id=? AND player_name='who?''s' AND scope="a?b" AND user_id=?`
	if got := storage.RewritePlaceholders(storage.DialectSQLite, q); got != q {
		t.Fatalf("SQLite query changed unexpectedly: %s", got)
	}
	if got := storage.RewritePlaceholders(storage.DialectMySQL, q); got != q {
		t.Fatalf("MySQL query changed unexpectedly: %s", got)
	}
	wantPG := `SELECT * FROM bindings WHERE network_id=$1 AND player_name='who?''s' AND scope="a?b" AND user_id=$2`
	if got := storage.RewritePlaceholders(storage.DialectPostgres, q); got != wantPG {
		t.Fatalf("Postgres rewrite = %q, want %q", got, wantPG)
	}
}

func TestSplitSQLStatementsAndHelpers(t *testing.T) {
	script := `
-- comment with ; ignored
CREATE TABLE foo (a TEXT DEFAULT 'x;y');
INSERT INTO foo(a) VALUES('a''b;c');
`
	stmts := storage.SplitSQLStatements(script)
	if len(stmts) != 2 {
		t.Fatalf("SplitSQLStatements got %d statements: %#v", len(stmts), stmts)
	}
	if got := storage.SQLInsertIgnore(storage.DialectMySQL, "consumed_events", []string{"source", "event_id"}, nil); got != "INSERT IGNORE INTO consumed_events(source,event_id) VALUES(?,?)" {
		t.Fatalf("MySQL insert ignore = %q", got)
	}
	if got := storage.SQLInsertIgnore(storage.DialectPostgres, "player_stats", []string{"network_id", "player_name"}, []string{"network_id", "player_name"}); got != "INSERT INTO player_stats(network_id,player_name) VALUES(?,?) ON CONFLICT(network_id,player_name) DO NOTHING" {
		t.Fatalf("Postgres insert ignore = %q", got)
	}
	if got := storage.IntSecondsExpr(storage.DialectMySQL, "last_seen", "started"); got != "CASE WHEN last_seen>started THEN ((last_seen-started) DIV 1000) ELSE 0 END" {
		t.Fatalf("MySQL IntSecondsExpr = %q", got)
	}
}

func TestMySQLParseDSN(t *testing.T) {
	dsn, err := mysql.ParseDSN("mysql://user:s3cr3t@db.example.com/sbu_core")
	if err != nil {
		t.Fatalf("ParseDSN url: %v", err)
	}
	wantSub := "user:s3cr3t@tcp(db.example.com:3306)/sbu_core?"
	if len(dsn) < len(wantSub) || dsn[:len(wantSub)] != wantSub {
		t.Fatalf("ParseDSN = %q, want prefix %q", dsn, wantSub)
	}
}
