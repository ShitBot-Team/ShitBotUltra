package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/internal/task"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"gopkg.in/yaml.v3"
)

func TestLiveHotReloadAcrossSubsystemsAndSQLHydration(t *testing.T) {
	env := newAdminTestEnv(t, nil)
	if err := env.engine.Start(); err != nil {
		t.Fatalf("engine.Start: %v", err)
	}
	token := env.engine.CurrentAdminToken()

	nodeSecret := strings.Repeat("n", 32)
	botSecret := strings.Repeat("b", 32)
	nodeRef := writeTestSecret(t, env.dir, "node1.token", nodeSecret)
	botRef := writeTestSecret(t, env.dir, "bot1.token", botSecret)

	// Read initial ETag from in-memory cached config endpoint.
	getRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config/sections", token, "", nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /config/sections = %d: %s", getRec.Code, getRec.Body.String())
	}
	etag := getRec.Header().Get("ETag")

	// 1. Live PATCH creating server_groups, nodes, connections, routes, commands, tasks, binding, inventory_retention_days.
	patch := map[string]any{
		"server_groups": []config.ServerGroup{{
			ID:           "group-1",
			Name:         "Primary Cluster",
			IdentityMode: "offline",
		}},
		"nodes": []config.Node{{
			ID:               "node-1",
			NetworkID:        "group-1",
			ServerID:         "survival",
			Token:            nodeRef,
			IdentityMode:     "offline",
			SessionAuthority: true,
			LoginGate:        true,
			Actions:          []string{"chat.send", "command.execute", "player.kick"},
		}},
		"connections": []config.Connection{{
			ID:        "qq-live",
			Type:      "fake.bot",
			Enabled:   true,
			Endpoint:  "ws://127.0.0.1:3001",
			Token:     botRef,
			AccountID: "123456789",
		}},
		"routes": []config.Route{{
			ID:           "route-1",
			ConnectionID: "qq-live",
			Conversation: adapter.Conversation{
				Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "999888"},
				Kind:     "group",
			},
			NodeIDs:       []string{"node-1"},
			ToGame:        true,
			ToBot:         true,
			Commands:      true,
			Notifications: true,
		}},
		"commands": []config.Command{{
			Name:            "pingmc",
			GroupID:         "group-1",
			NodeID:          "node-1",
			RouteIDs:        []string{"route-1"},
			Template:        "say pong {0}",
			Arguments:       []string{`[a-zA-Z0-9_]+`},
			CooldownSeconds: 5,
		}},
		"tasks": []config.Task{{
			ID:      "task-live",
			Name:    "Live Broadcast",
			Enabled: true,
			Schedule: config.TaskSchedule{
				Kind:         "interval",
				EverySeconds: 300,
			},
			Action: config.TaskAction{
				Kind:    "bot.message",
				RouteID: "route-1",
				Text:    "hello live task",
			},
		}},
		"binding": config.Binding{
			Enabled:               true,
			CodeTTLSeconds:        300,
			MaxAttempts:           5,
			AttemptWindowSeconds:  600,
			MaxPlayersPerIdentity: 9,
			KickOnUnbind:          true,
		},
		"inventory_retention_days": 45,
	}

	patchRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, patch)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /config/sections live = %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patchResp struct {
		Revision        string        `json:"revision"`
		Config          config.Config `json:"config"`
		RestartRequired bool          `json:"restart_required"`
	}
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patchResp); err != nil {
		t.Fatal(err)
	}
	if patchResp.RestartRequired {
		t.Fatalf("expected restart_required=false for runtime sections patch, got true")
	}
	etag = patchRec.Header().Get("ETag")

	// Verify GET /api/v1/groups immediately lists group-1 with blacklist & diagnose working without restart.
	groupsRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/groups", token, "", nil)
	if groupsRec.Code != http.StatusOK {
		t.Fatalf("GET /groups = %d: %s", groupsRec.Code, groupsRec.Body.String())
	}
	if !strings.Contains(groupsRec.Body.String(), `"id":"group-1"`) {
		t.Fatalf("expected group-1 immediately in GET /groups, got %s", groupsRec.Body.String())
	}
	blAddRec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/groups/group-1/blacklist", token, "", map[string]any{
		"player_name": "Griefer",
		"reason":      "live test",
	})
	if blAddRec.Code != http.StatusCreated {
		t.Fatalf("POST /groups/group-1/blacklist = %d: %s", blAddRec.Code, blAddRec.Body.String())
	}
	diagRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/groups/group-1/commands/diagnose", token, "", nil)
	if diagRec.Code != http.StatusOK || !strings.Contains(diagRec.Body.String(), `"name":"pingmc"`) {
		t.Fatalf("GET /groups/group-1/commands/diagnose = %d: %s", diagRec.Code, diagRec.Body.String())
	}

	// Verify newly added fake.bot adapter started running live immediately.
	bot := env.adapters["qq-live"]
	if bot == nil {
		t.Fatal("expected fake.bot adapter qq-live to be created live")
	}
	select {
	case <-bot.runReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hot-reloaded qq-live adapter to start")
	}

	// Verify newly added node immediately connects over WS /bridge/v1.
	node := env.engine.CurrentConfig().Nodes[0]
	connectStubMCNode(t, env.engine, node, nodeSecret, []string{"chat.send", "command.execute"}, func(benv bridge.Envelope) (any, *bridge.Error) {
		return map[string]bool{"ok": true}, nil
	})
	connsRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/connections", token, "", nil)
	if connsRec.Code != http.StatusOK || !strings.Contains(connsRec.Body.String(), `"id":"node-1"`) || !strings.Contains(connsRec.Body.String(), `"connected":true`) {
		t.Fatalf("expected node-1 connected in GET /connections, got %d: %s", connsRec.Code, connsRec.Body.String())
	}

	// Verify newly added task is immediately visible in GET /api/v1/tasks and runnable via Manual.
	tasksRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/tasks", token, "", nil)
	if tasksRec.Code != http.StatusOK {
		t.Fatalf("GET /tasks = %d: %s", tasksRec.Code, tasksRec.Body.String())
	}
	var snap task.Snapshot
	if err := json.Unmarshal(tasksRec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Items) != 1 || snap.Items[0].Config.ID != "task-live" {
		t.Fatalf("expected task-live immediately in GET /tasks, got %+v", snap)
	}
	reqID := fmt.Sprintf("%013d-%s", time.Now().UnixMilli(), strings.Repeat("a", 32))
	runRec := doAdminJSON(t, env.handler, http.MethodPost, "/api/v1/tasks/task-live/run", token, "", map[string]string{
		"request_id": reqID,
		"revision":   snap.Revision,
	})
	if runRec.Code != http.StatusAccepted && runRec.Code != http.StatusOK {
		t.Fatalf("POST /tasks/task-live/run = %d: %s", runRec.Code, runRec.Body.String())
	}
	select {
	case msg := <-bot.sentCh:
		if msg.Message.PlainText() != "hello live task" {
			t.Fatalf("unexpected task message text: %q", msg.Message.PlainText())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hot-reloaded task to deliver message to qq-live")
	}

	// 2. Verify SQL persistence in runtime_config_sections and hydration on a second bootstrap.New with default config.yaml.
	rows, err := storage.LoadRuntimeConfigSections(context.Background(), env.engine.DB)
	if err != nil {
		t.Fatalf("LoadRuntimeConfigSections: %v", err)
	}
	if len(rows) != len(config.RuntimeSectionKeys()) {
		t.Fatalf("expected %d persisted runtime sections in SQL, got %d", len(config.RuntimeSectionKeys()), len(rows))
	}
	if !strings.Contains(string(rows["server_groups"].Payload), "group-1") {
		t.Fatalf("expected group-1 in SQL runtime_config_sections, got %s", rows["server_groups"].Payload)
	}

	// Copy the SQLite DB snapshot into a brand-new dir with a default config.yaml (and the node/bot secrets).
	dir2 := t.TempDir()
	cs2, cfg2, err := config.Open(dir2)
	if err != nil {
		t.Fatalf("config.Open dir2: %v", err)
	}
	writeTestSecret(t, dir2, "node1.token", nodeSecret)
	writeTestSecret(t, dir2, "bot1.token", botSecret)
	db2Path := filepath.Join(dir2, "data", "core.db")
	sqliteStore, ok := env.engine.DB.(*sqlite.Store)
	if !ok {
		t.Fatal("expected *sqlite.Store")
	}
	if err := sqliteStore.Backup(context.Background(), db2Path); err != nil {
		t.Fatalf("sqlite backup: %v", err)
	}
	db2, err := sqlite.Open(context.Background(), db2Path)
	if err != nil {
		t.Fatalf("sqlite.Open dir2: %v", err)
	}
	defer db2.Close()

	factories2 := map[string]adapter.Factory{
		"fake.bot": func(ac adapter.Config) (adapter.Adapter, error) {
			return newStubBotAdapter(ac.ID, "fake.bot"), nil
		},
	}
	engine2, err := bootstrap.New(context.Background(), dir2, cfg2, cs2, db2, slog.New(slog.NewTextHandler(io.Discard, nil)), factories2)
	if err != nil {
		t.Fatalf("bootstrap.New hydrated: %v", err)
	}
	defer engine2.Close()

	hydratedCfg := engine2.CurrentConfig()
	if _, ok := hydratedCfg.Group("group-1"); !ok {
		t.Fatalf("expected group-1 hydrated from SQL into engine2, got groups=%+v", hydratedCfg.ServerGroups)
	}
	if hydratedCfg.Binding.MaxPlayersPerIdentity != 9 {
		t.Fatalf("expected binding.max_players_per_identity=9 hydrated from SQL, got %d", hydratedCfg.Binding.MaxPlayersPerIdentity)
	}
	if hydratedCfg.InventoryRetentionDays != 45 {
		t.Fatalf("expected inventory_retention_days=45 hydrated from SQL, got %d", hydratedCfg.InventoryRetentionDays)
	}

	// Verify config.yaml in dir2 was synced with SQL hydration.
	disk2, err := os.ReadFile(filepath.Join(dir2, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(disk2), "group-1") {
		t.Fatalf("expected hydrated dir2 config.yaml to mirror SQL group-1:\n%s", string(disk2))
	}

	// 3. Changing database.max_open_conns returns restart_required=true.
	dbPatchRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, map[string]any{
		"database": config.Database{Driver: "sqlite", MaxOpenConns: 4},
	})
	if dbPatchRec.Code != http.StatusOK {
		t.Fatalf("PATCH database = %d: %s", dbPatchRec.Code, dbPatchRec.Body.String())
	}
	var dbPatchResp struct {
		RestartRequired bool `json:"restart_required"`
	}
	if err := json.Unmarshal(dbPatchRec.Body.Bytes(), &dbPatchResp); err != nil {
		t.Fatal(err)
	}
	if !dbPatchResp.RestartRequired {
		t.Fatal("expected restart_required=true when database.max_open_conns changes")
	}
	etag = dbPatchRec.Header().Get("ETag")

	// 4. Duplicate secret or invalid adapter option fails cleanly with zero mutation to cache/DB.
	prevCfg := env.engine.CurrentConfig()
	prevRows, err := storage.LoadRuntimeConfigSections(context.Background(), env.engine.DB)
	if err != nil {
		t.Fatal(err)
	}
	dupRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, map[string]any{
		"connections": []config.Connection{{
			ID:        "qq-dup",
			Type:      "fake.bot",
			Enabled:   true,
			Endpoint:  "ws://127.0.0.1:3002",
			Token:     nodeRef, // collides with node-1 secret!
			AccountID: "123456789",
		}},
		"binding": config.Binding{
			Enabled:               true,
			CodeTTLSeconds:        300,
			MaxAttempts:           5,
			AttemptWindowSeconds:  600,
			MaxPlayersPerIdentity: 99,
			KickOnUnbind:          false,
		},
	})
	if dupRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on duplicate secret in PATCH, got %d: %s", dupRec.Code, dupRec.Body.String())
	}

	// Register a failing adapter type on a dedicated test env to test pre-flight factory failure.
	badRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, map[string]any{
		"connections": []config.Connection{{
			ID:        "qq-bad",
			Type:      "nonexistent.adapter",
			Enabled:   true,
			Endpoint:  "ws://127.0.0.1:3002",
			Token:     botRef,
			AccountID: "123456789",
		}},
		"routes": []config.Route{},
		"tasks":  []config.Task{},
		"binding": config.Binding{
			Enabled:               true,
			CodeTTLSeconds:        300,
			MaxAttempts:           5,
			AttemptWindowSeconds:  600,
			MaxPlayersPerIdentity: 88,
			KickOnUnbind:          false,
		},
	})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown adapter type in PATCH, got %d: %s", badRec.Code, badRec.Body.String())
	}

	afterCfg := env.engine.CurrentConfig()
	if afterCfg.Binding.MaxPlayersPerIdentity != prevCfg.Binding.MaxPlayersPerIdentity {
		t.Fatalf("failed PATCH mutated live binding limit: got %d, want %d", afterCfg.Binding.MaxPlayersPerIdentity, prevCfg.Binding.MaxPlayersPerIdentity)
	}
	afterRows, err := storage.LoadRuntimeConfigSections(context.Background(), env.engine.DB)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRows["binding"].Payload) != string(prevRows["binding"].Payload) {
		t.Fatalf("failed PATCH mutated SQL binding row: got %s, want %s", afterRows["binding"].Payload, prevRows["binding"].Payload)
	}
}

func TestHotReloadAuditRegressions(t *testing.T) {
	t.Run("simultaneous_remote_listen_and_custom_admin_token_save", func(t *testing.T) {
		env := newAdminTestEnv(t, nil)
		curToken := env.engine.CurrentAdminToken()
		customSecret := strings.Repeat("c", 32)
		customRef := writeTestSecret(t, env.dir, "custom-admin.token", customSecret)

		getRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config", curToken, "", nil)
		if getRec.Code != http.StatusOK {
			t.Fatalf("GET /config = %d", getRec.Code)
		}
		etag := getRec.Header().Get("ETag")

		nextCfg := env.engine.CurrentConfig()
		nextCfg.HTTP.Listen = "0.0.0.0:17880"
		nextCfg.HTTP.AdminToken = customRef
		nextCfg.HTTP.AllowInsecureRemote = true
		nextCfg.HTTP.AllowedHosts = []string{"panel.example.com:17880"}
		raw, err := yaml.Marshal(nextCfg)
		if err != nil {
			t.Fatal(err)
		}
		saveRec := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/config", curToken, etag, map[string]string{"text": string(raw)})
		if saveRec.Code != http.StatusOK {
			t.Fatalf("PUT /config simultaneous remote+custom token = %d: %s", saveRec.Code, saveRec.Body.String())
		}
		var resp struct {
			RestartRequired bool `json:"restart_required"`
		}
		if err := json.Unmarshal(saveRec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if !resp.RestartRequired {
			t.Fatal("expected restart_required=true on listener change")
		}
		if env.engine.CurrentAdminToken() != customSecret {
			t.Fatalf("expected live admin token rotated to customSecret")
		}
	})

	t.Run("offline_reset_to_defaults_does_not_revert_to_stale_sql", func(t *testing.T) {
		dir := t.TempDir()
		cs, cfg, err := config.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		db, err := sqlite.Open(context.Background(), filepath.Join(dir, "data", "core.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// Seed SQL with non-default binding limit & group via first engine.
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		e1, err := bootstrap.New(context.Background(), dir, cfg, cs, db, logger, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := e1.PatchConfigSections(context.Background(), map[string]json.RawMessage{
			"server_groups": json.RawMessage(`[{"id":"old-group","identity_mode":"offline"}]`),
			"binding":       json.RawMessage(`{"enabled":true,"code_ttl_seconds":300,"max_attempts":5,"attempt_window_seconds":600,"max_players_per_identity":12,"kick_on_unbind":true}`),
		}, ""); err != nil {
			t.Fatal(err)
		}
		e1.Close()

		// Admin intentionally resets existing config.yaml back to defaults offline with a newer mtime.
		defaults := config.Defaults()
		rawDef, err := yaml.Marshal(defaults)
		if err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(cfgPath, rawDef, 0o600); err != nil {
			t.Fatal(err)
		}
		future := time.Now().Add(5 * time.Second)
		if err := os.Chtimes(cfgPath, future, future); err != nil {
			t.Fatal(err)
		}

		// Re-open existing config.yaml (cs2.Created() == false) against same SQL DB.
		cs2, cfg2, err := config.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cs2.Created() {
			t.Fatal("expected cs2.Created() == false for existing config.yaml")
		}
		e2, err := bootstrap.New(context.Background(), dir, cfg2, cs2, db, logger, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer e2.Close()

		if _, ok := e2.CurrentConfig().Group("old-group"); ok {
			t.Fatal("expected intentional offline reset to defaults NOT to resurrect old-group from SQL")
		}
		if e2.CurrentConfig().Binding.MaxPlayersPerIdentity != defaults.Binding.MaxPlayersPerIdentity {
			t.Fatalf("expected default binding limit %d, got %d", defaults.Binding.MaxPlayersPerIdentity, e2.CurrentConfig().Binding.MaxPlayersPerIdentity)
		}
	})

	t.Run("rendering_concurrency_requires_restart_and_webui_persists_with_etag", func(t *testing.T) {
		env := newAdminTestEnv(t, nil)
		evCh := subscribeEvents(t, env.engine.Events)
		token := env.engine.CurrentAdminToken()

		secRec := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config/sections", token, "", nil)
		etag := secRec.Header().Get("ETag")

		rCfg := env.engine.CurrentConfig().Rendering
		rCfg.Concurrency = 3
		patchRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, map[string]any{
			"rendering": rCfg,
		})
		if patchRec.Code != http.StatusOK {
			t.Fatalf("PATCH rendering.concurrency = %d: %s", patchRec.Code, patchRec.Body.String())
		}
		var patchResp struct {
			RestartRequired bool `json:"restart_required"`
		}
		if err := json.Unmarshal(patchRec.Body.Bytes(), &patchResp); err != nil {
			t.Fatal(err)
		}
		if !patchResp.RestartRequired {
			t.Fatal("expected restart_required=true when rendering.concurrency changes")
		}
		etag = patchRec.Header().Get("ETag")
		waitForEvent(t, evCh, "config.saved")

		// PUT /api/v1/webui persists, returns updated ETag, and emits config.saved.
		wRec := doAdminJSON(t, env.handler, http.MethodPut, "/api/v1/webui", token, "", map[string]bool{"enabled": false})
		if wRec.Code != http.StatusOK {
			t.Fatalf("PUT /webui = %d: %s", wRec.Code, wRec.Body.String())
		}
		newETag := wRec.Header().Get("ETag")
		if newETag == "" || newETag == etag {
			t.Fatalf("expected updated ETag from PUT /webui, old=%q new=%q", etag, newETag)
		}
		waitForEvent(t, evCh, "config.saved")
		waitForEvent(t, evCh, "webui.changed")
		if env.engine.CurrentConfig().WebUI {
			t.Fatal("expected cached config WebUI=false after PUT /webui")
		}
	})

	t.Run("unrelated_binding_patch_preserves_task_revision", func(t *testing.T) {
		env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
			ref := writeTestSecret(t, dir, "n1.token", strings.Repeat("n", 32))
			cfg.Nodes = []config.Node{{
				ID: "node-1", NetworkID: "main", ServerID: "s1", Token: ref, IdentityMode: "offline", SessionAuthority: true,
				Actions: []string{"chat.send"},
			}}
			cfg.Tasks = []config.Task{{
				ID: "t1", Name: "Say", Enabled: true,
				Schedule: config.TaskSchedule{Kind: "interval", EverySeconds: 300},
				Action:   config.TaskAction{Kind: "chat.send", NodeID: "node-1", Text: "hi"},
			}}
		})
		token := env.engine.CurrentAdminToken()

		beforeRev := env.engine.Tasks.Snapshot().Revision
		etag := doAdminJSON(t, env.handler, http.MethodGet, "/api/v1/config/sections", token, "", nil).Header().Get("ETag")
		b := env.engine.CurrentConfig().Binding
		b.MaxPlayersPerIdentity = 8
		patchRec := doAdminJSON(t, env.handler, http.MethodPatch, "/api/v1/config/sections", token, etag, map[string]any{"binding": b})
		if patchRec.Code != http.StatusOK {
			t.Fatalf("PATCH binding = %d: %s", patchRec.Code, patchRec.Body.String())
		}
		afterRev := env.engine.Tasks.Snapshot().Revision
		if afterRev != beforeRev {
			t.Fatalf("unrelated binding PATCH changed task revision: before=%s after=%s", beforeRev, afterRev)
		}
	})
}
