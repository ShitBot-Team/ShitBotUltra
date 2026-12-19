package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

// RewritePlaceholders converts unquoted '?' parameters into PostgreSQL '$1, $2, ...' placeholders.
func RewritePlaceholders(d Dialect, query string) string {
	if d != DialectPostgres || !strings.ContainsRune(query, '?') {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	param := 1
	inSingle := false
	inDouble := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' && !inDouble {
			out.WriteByte(ch)
			if inSingle && i+1 < len(query) && query[i+1] == '\'' {
				i++
				out.WriteByte(query[i])
				continue
			}
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			out.WriteByte(ch)
			if inDouble && i+1 < len(query) && query[i+1] == '"' {
				i++
				out.WriteByte(query[i])
				continue
			}
			inDouble = !inDouble
			continue
		}
		if ch == '?' && !inSingle && !inDouble {
			fmt.Fprintf(&out, "$%d", param)
			param++
			continue
		}
		out.WriteByte(ch)
	}
	return out.String()
}

// SQLInsertIgnore produces a cross-dialect INSERT statement that ignores unique-key conflicts.
func SQLInsertIgnore(d Dialect, table string, cols []string, conflictCols []string) string {
	placeholders := make([]string, len(cols))
	for i := range cols {
		placeholders[i] = "?"
	}
	colList := strings.Join(cols, ",")
	valList := strings.Join(placeholders, ",")
	if d == DialectMySQL {
		return fmt.Sprintf("INSERT IGNORE INTO %s(%s) VALUES(%s)", table, colList, valList)
	}
	if len(conflictCols) == 0 {
		return fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT DO NOTHING", table, colList, valList)
	}
	return fmt.Sprintf("INSERT INTO %s(%s) VALUES(%s) ON CONFLICT(%s) DO NOTHING", table, colList, valList, strings.Join(conflictCols, ","))
}

// IntSecondsExpr generates a dialect-safe integer seconds expression:
// truncating (endExpr - startExpr) / 1000 cleanly across SQLite, MySQL (DIV), and PostgreSQL.
func IntSecondsExpr(d Dialect, endExpr, startExpr string) string {
	diff := "(" + endExpr + "-" + startExpr + ")"
	div := diff + "/1000"
	if d == DialectMySQL {
		div = "(" + diff + " DIV 1000)"
	}
	return "CASE WHEN " + endExpr + ">" + startExpr + " THEN " + div + " ELSE 0 END"
}

// SplitSQLStatements splits a multi-statement migration script on top-level semicolons,
// ignoring semicolons inside single quotes, double quotes, backticks, or `--` line comments.
func SplitSQLStatements(script string) []string {
	var stmts []string
	var cur strings.Builder
	inSingle, inDouble, inBacktick, inComment := false, false, false, false

	for i := 0; i < len(script); i++ {
		ch := script[i]
		if inComment {
			if ch == '\n' {
				inComment = false
				cur.WriteByte(ch)
			}
			continue
		}
		if !inSingle && !inDouble && !inBacktick && ch == '-' && i+1 < len(script) && script[i+1] == '-' {
			inComment = true
			i++
			continue
		}
		if ch == '\'' && !inDouble && !inBacktick {
			cur.WriteByte(ch)
			if inSingle && i+1 < len(script) && script[i+1] == '\'' {
				i++
				cur.WriteByte(script[i])
				continue
			}
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle && !inBacktick {
			cur.WriteByte(ch)
			inDouble = !inDouble
			continue
		}
		if ch == '`' && !inSingle && !inDouble {
			cur.WriteByte(ch)
			inBacktick = !inBacktick
			continue
		}
		if ch == ';' && !inSingle && !inDouble && !inBacktick {
			if s := strings.TrimSpace(cur.String()); s != "" {
				stmts = append(stmts, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		stmts = append(stmts, s)
	}
	return stmts
}

// MigrateSchema runs numbered NNN.sql migrations embedded in fs under prefix using schema_migrations.
func MigrateSchema(ctx context.Context, db Database, files fs.FS, prefix string, targetVersion int) error {
	createTable := `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at BIGINT NOT NULL)`
	if _, err := db.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var current int
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&current); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	if current > targetVersion {
		return fmt.Errorf("database schema %d is newer than supported %d", current, targetVersion)
	}
	for next := current + 1; next <= targetVersion; next++ {
		name := fmt.Sprintf("%s/%03d.sql", prefix, next)
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if err := db.Transaction(ctx, func(tx Querier) error {
			for _, stmt := range SplitSQLStatements(string(raw)) {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("execute %s: %w", name, err)
				}
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, applied_at) VALUES(?,?)", next, time.Now().UnixMilli()); err != nil {
				return fmt.Errorf("record migration %d: %w", next, err)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func tableExists(ctx context.Context, q Querier, name string) (bool, error) {
	var query string
	switch q.Dialect() {
	case DialectMySQL:
		query = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?"
	case DialectPostgres:
		query = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=?"
	default:
		query = "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?"
	}
	var count int
	if err := q.QueryRowContext(ctx, query, name).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// ExportJSONBackup writes a portable logical backup of core domain tables on non-SQLite databases.
func ExportJSONBackup(ctx context.Context, db Database, backupDir, baseName string) (string, error) {
	if err := securefs.PrivateDir(backupDir); err != nil {
		return "", err
	}
	type bindingBackup struct {
		NetworkID    string `json:"network_id"`
		PlayerName   string `json:"player_name"`
		PlayerUUID   string `json:"player_uuid"`
		IdentityMode string `json:"identity_mode"`
		Platform     string `json:"platform"`
		Scope        string `json:"scope"`
		UserID       string `json:"user_id"`
		CreatedAt    int64  `json:"created_at"`
		UpdatedAt    int64  `json:"updated_at"`
	}
	type blacklistBackup struct {
		NetworkID  string `json:"network_id"`
		PlayerName string `json:"player_name"`
		PlayerUUID string `json:"player_uuid"`
		Reason     string `json:"reason"`
		Platform   string `json:"platform"`
		Scope      string `json:"scope"`
		UserID     string `json:"user_id"`
		CreatedAt  int64  `json:"created_at"`
	}
	payload := struct {
		ExportedAt            time.Time              `json:"exported_at"`
		Dialect               Dialect                `json:"dialect"`
		Revision              int64                  `json:"revision"`
		Bindings              []bindingBackup        `json:"bindings"`
		Blacklist             []blacklistBackup      `json:"blacklist"`
		RuntimeConfigSections []RuntimeConfigSection `json:"runtime_config_sections"`
	}{
		ExportedAt:            time.Now().UTC(),
		Dialect:               db.Dialect(),
		Bindings:              []bindingBackup{},
		Blacklist:             []blacklistBackup{},
		RuntimeConfigSections: []RuntimeConfigSection{},
	}

	err := db.Transaction(ctx, func(tx Querier) error {
		rev, err := Revision(ctx, tx)
		if err != nil {
			return err
		}
		payload.Revision = rev

		rows, err := tx.QueryContext(ctx, "SELECT network_id,player_name,player_uuid,identity_mode,platform,scope,user_id,created_at,updated_at FROM bindings ORDER BY network_id,player_name")
		if err != nil {
			return err
		}
		for rows.Next() {
			var b bindingBackup
			if err := rows.Scan(&b.NetworkID, &b.PlayerName, &b.PlayerUUID, &b.IdentityMode, &b.Platform, &b.Scope, &b.UserID, &b.CreatedAt, &b.UpdatedAt); err != nil {
				rows.Close()
				return err
			}
			payload.Bindings = append(payload.Bindings, b)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}

		hasBlacklist, err := tableExists(ctx, tx, "blacklist")
		if err != nil {
			return err
		}
		if hasBlacklist {
			blRows, err := tx.QueryContext(ctx, "SELECT network_id,player_name,player_uuid,reason,platform,scope,user_id,created_at FROM blacklist ORDER BY network_id,player_name")
			if err != nil {
				return err
			}
			for blRows.Next() {
				var b blacklistBackup
				if err := blRows.Scan(&b.NetworkID, &b.PlayerName, &b.PlayerUUID, &b.Reason, &b.Platform, &b.Scope, &b.UserID, &b.CreatedAt); err != nil {
					blRows.Close()
					return err
				}
				payload.Blacklist = append(payload.Blacklist, b)
			}
			if err := blRows.Close(); err != nil {
				return err
			}
			if err := blRows.Err(); err != nil {
				return err
			}
		}

		hasRC, err := tableExists(ctx, tx, "runtime_config_sections")
		if err != nil {
			return err
		}
		if hasRC {
			rcRows, err := tx.QueryContext(ctx, "SELECT section_key,payload_json,revision,updated_at FROM runtime_config_sections ORDER BY section_key")
			if err != nil {
				return err
			}
			for rcRows.Next() {
				var sec RuntimeConfigSection
				var rawPayload string
				if err := rcRows.Scan(&sec.Key, &rawPayload, &sec.Revision, &sec.UpdatedAt); err != nil {
					rcRows.Close()
					return err
				}
				sec.Payload = json.RawMessage(rawPayload)
				payload.RuntimeConfigSections = append(payload.RuntimeConfigSections, sec)
			}
			if err := rcRows.Close(); err != nil {
				return err
			}
			if err := rcRows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	target := filepath.Join(backupDir, baseName+".json")
	if err := securefs.AtomicWrite(target, data); err != nil {
		return "", err
	}
	return target, nil
}
