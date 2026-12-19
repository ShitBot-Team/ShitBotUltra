package storage_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

func TestRuntimeConfigSectionsLoadSaveUpsertAndBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := sqlite.Open(ctx, filepath.Join(dir, "core.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	// Empty initially.
	loaded, err := storage.LoadRuntimeConfigSections(ctx, store)
	if err != nil {
		t.Fatalf("LoadRuntimeConfigSections empty: %v", err)
	}
	if len(loaded) != 0 {
		t.Fatalf("expected 0 rows initially, got %d", len(loaded))
	}

	// Save initial sections.
	initial := map[string]json.RawMessage{
		"binding":                  json.RawMessage(`{"enabled":true,"max_players_per_identity":3}`),
		"inventory_retention_days": json.RawMessage(`30`),
		"webui":                    json.RawMessage(`true`),
	}
	if err := storage.SaveRuntimeConfigSections(ctx, store, initial, "rev-1", 1000); err != nil {
		t.Fatalf("SaveRuntimeConfigSections initial: %v", err)
	}

	loaded, err = storage.LoadRuntimeConfigSections(ctx, store)
	if err != nil {
		t.Fatalf("LoadRuntimeConfigSections after insert: %v", err)
	}
	if len(loaded) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(loaded))
	}
	if loaded["binding"].Revision != "rev-1" || loaded["binding"].UpdatedAt != 1000 {
		t.Fatalf("unexpected binding metadata: %+v", loaded["binding"])
	}
	if string(loaded["webui"].Payload) != "true" {
		t.Fatalf("unexpected webui payload: %s", loaded["webui"].Payload)
	}

	// Upsert subset updates existing rows and preserves untouched rows.
	updated := map[string]json.RawMessage{
		"binding": json.RawMessage(`{"enabled":false,"max_players_per_identity":7}`),
		"webui":   json.RawMessage(`false`),
	}
	if err := storage.SaveRuntimeConfigSections(ctx, store, updated, "rev-2", 2000); err != nil {
		t.Fatalf("SaveRuntimeConfigSections upsert: %v", err)
	}

	loaded, err = storage.LoadRuntimeConfigSections(ctx, store)
	if err != nil {
		t.Fatalf("LoadRuntimeConfigSections after upsert: %v", err)
	}
	if len(loaded) != 3 {
		t.Fatalf("expected 3 rows after upsert, got %d", len(loaded))
	}
	if loaded["binding"].Revision != "rev-2" || loaded["binding"].UpdatedAt != 2000 || string(loaded["binding"].Payload) != `{"enabled":false,"max_players_per_identity":7}` {
		t.Fatalf("unexpected updated binding row: %+v", loaded["binding"])
	}
	if loaded["inventory_retention_days"].Revision != "rev-1" || string(loaded["inventory_retention_days"].Payload) != "30" {
		t.Fatalf("expected untouched retention row, got %+v", loaded["inventory_retention_days"])
	}

	// ExportJSONBackup includes runtime_config_sections.
	backupFile, err := storage.ExportJSONBackup(ctx, store, filepath.Join(dir, "backups"), "test-backup")
	if err != nil {
		t.Fatalf("ExportJSONBackup: %v", err)
	}
	raw, err := os.ReadFile(backupFile)
	if err != nil {
		t.Fatalf("ReadFile backup: %v", err)
	}
	var parsed struct {
		RuntimeConfigSections []storage.RuntimeConfigSection `json:"runtime_config_sections"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("Unmarshal backup: %v", err)
	}
	if len(parsed.RuntimeConfigSections) != 3 {
		t.Fatalf("expected 3 runtime_config_sections in backup, got %d", len(parsed.RuntimeConfigSections))
	}
}

func TestExportJSONBackupWhenOptionalTablesAbsent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "minimal.db")
	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer store.Close()

	// Drop optional tables to simulate an older/synthetic database schema.
	if _, err := store.ExecContext(ctx, "DROP TABLE blacklist"); err != nil {
		t.Fatalf("drop blacklist: %v", err)
	}
	if _, err := store.ExecContext(ctx, "DROP TABLE runtime_config_sections"); err != nil {
		t.Fatalf("drop runtime_config_sections: %v", err)
	}

	backupFile, err := storage.ExportJSONBackup(ctx, store, filepath.Join(dir, "backups"), "minimal-backup")
	if err != nil {
		t.Fatalf("ExportJSONBackup without optional tables: %v", err)
	}
	raw, err := os.ReadFile(backupFile)
	if err != nil {
		t.Fatalf("ReadFile backup: %v", err)
	}
	var parsed struct {
		Bindings              []any                          `json:"bindings"`
		Blacklist             []any                          `json:"blacklist"`
		RuntimeConfigSections []storage.RuntimeConfigSection `json:"runtime_config_sections"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("Unmarshal minimal backup: %v", err)
	}
	if len(parsed.Blacklist) != 0 || len(parsed.RuntimeConfigSections) != 0 {
		t.Fatalf("expected empty optional slices, got %+v", parsed)
	}
}
