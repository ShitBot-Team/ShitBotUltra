package storage

import (
	"context"
	"encoding/json"
	"slices"
)

// RuntimeConfigSection represents a persisted runtime configuration section row.
type RuntimeConfigSection struct {
	Key       string          `json:"section_key"`
	Payload   json.RawMessage `json:"payload_json"`
	Revision  string          `json:"revision"`
	UpdatedAt int64           `json:"updated_at"`
}

// LoadRuntimeConfigSections reads all persisted runtime configuration sections.
func LoadRuntimeConfigSections(ctx context.Context, q Querier) (map[string]RuntimeConfigSection, error) {
	rows, err := q.QueryContext(ctx, "SELECT section_key, payload_json, revision, updated_at FROM runtime_config_sections ORDER BY section_key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]RuntimeConfigSection{}
	for rows.Next() {
		var sec RuntimeConfigSection
		var payload string
		if err := rows.Scan(&sec.Key, &payload, &sec.Revision, &sec.UpdatedAt); err != nil {
			return nil, err
		}
		sec.Payload = json.RawMessage(payload)
		result[sec.Key] = sec
	}
	return result, rows.Err()
}

// SaveRuntimeConfigSections upserts the provided runtime configuration sections atomically.
func SaveRuntimeConfigSections(ctx context.Context, db Database, sections map[string]json.RawMessage, revision string, updatedAt int64) error {
	if len(sections) == 0 {
		return nil
	}
	keys := make([]string, 0, len(sections))
	for k := range sections {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	return db.Transaction(ctx, func(tx Querier) error {
		stmt := `INSERT INTO runtime_config_sections(section_key, payload_json, revision, updated_at) VALUES(?,?,?,?) ON CONFLICT(section_key) DO UPDATE SET payload_json=excluded.payload_json, revision=excluded.revision, updated_at=excluded.updated_at`
		if tx.Dialect() == DialectMySQL {
			stmt = `INSERT INTO runtime_config_sections(section_key, payload_json, revision, updated_at) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE payload_json=VALUES(payload_json), revision=VALUES(revision), updated_at=VALUES(updated_at)`
		}
		for _, k := range keys {
			if _, err := tx.ExecContext(ctx, stmt, k, string(sections[k]), revision, updatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// RestoreRuntimeConfigSections restores runtime_config_sections to the exact
// previous snapshot (preserving per-row revision and updated_at and deleting any
// newly inserted keys absent from prev).
func RestoreRuntimeConfigSections(ctx context.Context, db Database, prev map[string]RuntimeConfigSection, currentKeys []string) error {
	keys := make([]string, 0, len(prev))
	for k := range prev {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	return db.Transaction(ctx, func(tx Querier) error {
		for _, k := range currentKeys {
			if _, existed := prev[k]; !existed {
				if _, err := tx.ExecContext(ctx, "DELETE FROM runtime_config_sections WHERE section_key=?", k); err != nil {
					return err
				}
			}
		}
		if len(keys) == 0 {
			return nil
		}
		stmt := `INSERT INTO runtime_config_sections(section_key, payload_json, revision, updated_at) VALUES(?,?,?,?) ON CONFLICT(section_key) DO UPDATE SET payload_json=excluded.payload_json, revision=excluded.revision, updated_at=excluded.updated_at`
		if tx.Dialect() == DialectMySQL {
			stmt = `INSERT INTO runtime_config_sections(section_key, payload_json, revision, updated_at) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE payload_json=VALUES(payload_json), revision=VALUES(revision), updated_at=VALUES(updated_at)`
		}
		for _, k := range keys {
			row := prev[k]
			if _, err := tx.ExecContext(ctx, stmt, k, string(row.Payload), row.Revision, row.UpdatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}
