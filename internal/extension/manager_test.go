package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	sdk "github.com/ShitBot-Team/ShitBotUltra/sdk/extension"
)

type hostCallRecord struct {
	PluginID string
	Method   string
	Payload  json.RawMessage
}

type hostEvent struct {
	ID    string
	State string
}

type mockHost struct {
	mu            sync.Mutex
	validateErr   error
	validateFn    func(sdk.Manifest, sdk.Grant) error
	callFn        func(context.Context, sdk.Manifest, sdk.Grant, string, json.RawMessage) (json.RawMessage, error)
	calls         []hostCallRecord
	stateChanges  []hostEvent
	stateChangeCh chan hostEvent
}

func newMockHost() *mockHost {
	return &mockHost{
		stateChangeCh: make(chan hostEvent, 64),
	}
}

func (h *mockHost) ValidateGrant(m sdk.Manifest, g sdk.Grant) error {
	h.mu.Lock()
	fn := h.validateFn
	err := h.validateErr
	h.mu.Unlock()
	if fn != nil {
		return fn(m, g)
	}
	return err
}

func (h *mockHost) Call(ctx context.Context, m sdk.Manifest, g sdk.Grant, method string, raw json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.calls = append(h.calls, hostCallRecord{
		PluginID: m.ID,
		Method:   method,
		Payload:  append(json.RawMessage(nil), raw...),
	})
	fn := h.callFn
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, m, g, method, raw)
	}
	return h.defaultCall(ctx, g, method, raw)
}

func (h *mockHost) defaultCall(_ context.Context, g sdk.Grant, method string, raw json.RawMessage) (json.RawMessage, error) {
	require := func(capName string) error {
		if !slices.Contains(g.Capabilities, capName) {
			return fault.New("FORBIDDEN", "missing capability "+capName)
		}
		return nil
	}
	switch method {
	case "bindings.list":
		if err := require("bindings.read"); err != nil {
			return nil, err
		}
		var req struct {
			NetworkID string `json:"network_id"`
		}
		if json.Unmarshal(raw, &req) != nil || !slices.Contains(g.Networks, req.NetworkID) {
			return nil, fault.New("FORBIDDEN", "network not granted")
		}
		return json.RawMessage(`[{"player":"Steve","network_id":"net-1"}]`), nil
	case "bindings.add":
		if err := require("bindings.write"); err != nil {
			return nil, err
		}
		var req struct {
			NetworkID string `json:"network_id"`
			Player    string `json:"player"`
		}
		if json.Unmarshal(raw, &req) != nil || !slices.Contains(g.Networks, req.NetworkID) {
			return nil, fault.New("FORBIDDEN", "network not granted")
		}
		return json.RawMessage(`{"added":true}`), nil
	case "bindings.remove":
		if err := require("bindings.write"); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"removed":true}`), nil
	case "players.list":
		if err := require("players.read"); err != nil {
			return nil, err
		}
		var req struct {
			NetworkID string `json:"network_id"`
		}
		if json.Unmarshal(raw, &req) != nil || !slices.Contains(g.Networks, req.NetworkID) {
			return nil, fault.New("FORBIDDEN", "network not granted")
		}
		return json.RawMessage(`[{"name":"Alex","online":true}]`), nil
	case "inventory.get":
		if err := require("inventory.read"); err != nil {
			return nil, err
		}
		var req struct {
			NetworkID  string `json:"network_id"`
			PlayerName string `json:"player_name"`
		}
		if json.Unmarshal(raw, &req) != nil || !slices.Contains(g.Networks, req.NetworkID) {
			return nil, fault.New("FORBIDDEN", "network not granted")
		}
		return json.RawMessage(`{"player":"Alex","items":[{"id":"minecraft:diamond","count":3}]}`), nil
	case "messages.send":
		if err := require("messages.send"); err != nil {
			return nil, err
		}
		var req struct {
			RouteID string `json:"route_id"`
		}
		if json.Unmarshal(raw, &req) != nil || !slices.Contains(g.Routes, req.RouteID) {
			return nil, fault.New("FORBIDDEN", "route not granted")
		}
		return json.RawMessage(`{"message_id":"msg-42"}`), nil
	case "game.request":
		var req struct {
			NodeID string `json:"node_id"`
			Type   string `json:"type"`
		}
		if json.Unmarshal(raw, &req) != nil {
			return nil, fault.New("INVALID_INPUT", "bad game.request")
		}
		if err := require("game." + req.Type); err != nil {
			return nil, err
		}
		if !slices.Contains(g.Nodes, req.NodeID) {
			return nil, fault.New("FORBIDDEN", "node not granted")
		}
		return json.RawMessage(`{"tps":20.0,"type":"` + req.Type + `"}`), nil
	case "render.request":
		if err := require("render.request"); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"resource_id":"0123456789abcdef0123456789abcdef"}`), nil
	default:
		return nil, fault.New("UNSUPPORTED_CAPABILITY", "unknown method "+method)
	}
}

func (h *mockHost) PluginChanged(id, state string) {
	ev := hostEvent{ID: id, State: state}
	h.mu.Lock()
	h.stateChanges = append(h.stateChanges, ev)
	h.mu.Unlock()
	select {
	case h.stateChangeCh <- ev:
	default:
	}
}

func (h *mockHost) snapshotCalls() []hostCallRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hostCallRecord(nil), h.calls...)
}

func validManifest(id, version string) sdk.Manifest {
	return sdk.Manifest{
		APIVersion:   sdk.APIVersion,
		ID:           id,
		Name:         "Test Plugin",
		Version:      version,
		Author:       "Tester",
		ProjectURL:   "https://example.com/plugins/" + id,
		License:      "MIT",
		Entry:        "index.js",
		Capabilities: []string{},
	}
}

func buildPluginZIP(t *testing.T, manifest *sdk.Manifest, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if manifest != nil {
		raw, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("marshal manifest: %v", err)
		}
		w, err := zw.Create("plugin.json")
		if err != nil {
			t.Fatalf("create plugin.json: %v", err)
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatalf("write plugin.json: %v", err)
		}
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func mustNewManager(t *testing.T, host Host) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	mgr, err := New(context.Background(), dir, host)
	if err != nil {
		t.Fatalf("New manager failed: %v", err)
	}
	t.Cleanup(mgr.Close)
	return mgr, dir
}

func TestImportManifestValidationAndDirectory(t *testing.T) {
	host := newMockHost()
	mgr, _ := mustNewManager(t, host)
	ctx := context.Background()

	// Valid ZIP import.
	m1 := validManifest("alpha.plugin", "1.0.0")
	z1 := buildPluginZIP(t, &m1, map[string]string{"index.js": `exports.init = function() {};`})
	p1, err := mgr.Import(ctx, bytes.NewReader(z1))
	if err != nil {
		t.Fatalf("Import valid failed: %v", err)
	}
	if p1.ID != "alpha.plugin" || p1.ActiveRevision == "" || p1.Enabled || len(p1.Versions) != 1 {
		t.Fatalf("unexpected imported plugin: %+v", p1)
	}

	// Re-importing exact same ZIP is idempotent.
	p1Dup, err := mgr.Import(ctx, bytes.NewReader(z1))
	if err != nil {
		t.Fatalf("re-import identical ZIP failed: %v", err)
	}
	if p1Dup.Revision != p1.Revision || len(p1Dup.Versions) != 1 {
		t.Fatalf("re-import mutated state: before=%+v after=%+v", p1, p1Dup)
	}

	// Same version string with different JS content -> REVISION_CONFLICT.
	z1Modified := buildPluginZIP(t, &m1, map[string]string{"index.js": `exports.init = function() { return 1; };`})
	if _, err := mgr.Import(ctx, bytes.NewReader(z1Modified)); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT for modified content at same version, got %v", err)
	}

	// ImportDirectory skips sibling files and adds second version.
	dirRoot := t.TempDir()
	srcDir := filepath.Join(dirRoot, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirRoot, "secret.txt"), []byte("ignore-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := validManifest("alpha.plugin", "1.0.1")
	rawM2, _ := json.Marshal(m2)
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), rawM2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "index.js"), []byte(`exports.init = function() {};`), 0o600); err != nil {
		t.Fatal(err)
	}
	p2, err := mgr.ImportDirectory(ctx, srcDir)
	if err != nil {
		t.Fatalf("ImportDirectory failed: %v", err)
	}
	if len(p2.Versions) != 2 || p2.ActiveRevision != p1.ActiveRevision {
		t.Fatalf("unexpected ImportDirectory state: %+v", p2)
	}

	// List & Get checks.
	listed, err := mgr.List()
	if err != nil || len(listed) != 1 || listed[0].State != "disabled" {
		t.Fatalf("List() = (%+v, %v)", listed, err)
	}
	got, err := mgr.Get("alpha.plugin")
	if err != nil || got.ID != "alpha.plugin" || got.State != "disabled" {
		t.Fatalf("Get() = (%+v, %v)", got, err)
	}
	if _, err := mgr.Get("nonexistent"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND on unknown Get, got %v", err)
	}

	// Manifest validation rejections.
	badCases := []struct {
		name  string
		build func() []byte
	}{
		{
			name:  "invalid zip",
			build: func() []byte { return []byte("not-zip") },
		},
		{
			name:  "missing plugin.json",
			build: func() []byte { return buildPluginZIP(t, nil, map[string]string{"index.js": ""}) },
		},
		{
			name: "wrong api_version",
			build: func() []byte {
				m := validManifest("bad.api", "1.0.0")
				m.APIVersion = 2
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "invalid id",
			build: func() []byte {
				m := validManifest("BadID", "1.0.0")
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "invalid version",
			build: func() []byte {
				m := validManifest("bad.ver", "1.0")
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "non-js entry",
			build: func() []byte {
				m := validManifest("bad.entry", "1.0.0")
				m.Entry = "index.ts"
				return buildPluginZIP(t, &m, map[string]string{"index.ts": ""})
			},
		},
		{
			name: "missing entry file",
			build: func() []byte {
				m := validManifest("bad.missing", "1.0.0")
				return buildPluginZIP(t, &m, map[string]string{"other.js": ""})
			},
		},
		{
			name: "entry exceeds 2 MiB",
			build: func() []byte {
				m := validManifest("bad.bigentry", "1.0.0")
				return buildPluginZIP(t, &m, map[string]string{"index.js": strings.Repeat("a", (2<<20)+1)})
			},
		},
		{
			name: "http project_url rejected",
			build: func() []byte {
				m := validManifest("bad.url", "1.0.0")
				m.ProjectURL = "http://example.com"
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "unknown capability",
			build: func() []byte {
				m := validManifest("bad.cap", "1.0.0")
				m.Capabilities = []string{"root.shell"}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "events require events capability",
			build: func() []byte {
				m := validManifest("bad.events", "1.0.0")
				m.Events = []string{"player.joined"}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "commands require commands capability",
			build: func() []byte {
				m := validManifest("bad.cmds", "1.0.0")
				m.Commands = []sdk.Command{{Name: "ping", CooldownSeconds: 1}}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "providers require render.provider capability",
			build: func() []byte {
				m := validManifest("bad.providers", "1.0.0")
				m.Providers = []string{"status"}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "tick_seconds requires timers capability",
			build: func() []byte {
				m := validManifest("bad.timers", "1.0.0")
				m.TickSeconds = 10
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "reserved command name rejected",
			build: func() []byte {
				m := validManifest("bad.reservedcmd", "1.0.0")
				m.Capabilities = []string{"commands"}
				m.Commands = []sdk.Command{{Name: "bind", CooldownSeconds: 1}}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "invalid command cooldown",
			build: func() []byte {
				m := validManifest("bad.cooldown", "1.0.0")
				m.Capabilities = []string{"commands"}
				m.Commands = []sdk.Command{{Name: "ping", CooldownSeconds: 0}}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "invalid command argument regex",
			build: func() []byte {
				m := validManifest("bad.regex", "1.0.0")
				m.Capabilities = []string{"commands"}
				m.Commands = []sdk.Command{{Name: "ping", CooldownSeconds: 1, Arguments: []string{"[unclosed"}}}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "duplicate provider name",
			build: func() []byte {
				m := validManifest("bad.dupprov", "1.0.0")
				m.Capabilities = []string{"render.provider"}
				m.Providers = []string{"card", "card"}
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
		{
			name: "invalid config_schema",
			build: func() []byte {
				m := validManifest("bad.schema", "1.0.0")
				m.ConfigSchema = json.RawMessage(`{"$ref":"https://example.com/s.json"}`)
				return buildPluginZIP(t, &m, map[string]string{"index.js": ""})
			},
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mgr.Import(ctx, bytes.NewReader(tc.build())); !fault.Is(err, "INVALID_PACKAGE") {
				t.Fatalf("%s: got %v, want INVALID_PACKAGE", tc.name, err)
			}
		})
	}
}

func TestVersionLimitAndEnableGrantEnforcement(t *testing.T) {
	host := newMockHost()
	mgr, dir := mustNewManager(t, host)
	ctx := context.Background()

	// 32 retained versions max per plugin.
	var last Plugin
	for i := 0; i < 32; i++ {
		m := validManifest("cap.plugin", fmt.Sprintf("1.0.%d", i))
		z := buildPluginZIP(t, &m, map[string]string{"index.js": fmt.Sprintf("exports.init = function() { return %d; };", i)})
		var err error
		last, err = mgr.Import(ctx, bytes.NewReader(z))
		if err != nil {
			t.Fatalf("import %d failed: %v", i, err)
		}
	}
	m33 := validManifest("cap.plugin", "1.0.32")
	z33 := buildPluginZIP(t, &m33, map[string]string{"index.js": "exports.init = function() { return 32; };"})
	if _, err := mgr.Import(ctx, bytes.NewReader(z33)); !fault.Is(err, "CAPACITY_EXCEEDED") {
		t.Fatalf("expected CAPACITY_EXCEEDED on 33rd version, got %v", err)
	}

	// Revision / version / grant / schema checks on Enable.
	if _, err := mgr.Enable(ctx, "cap.plugin", last.ActiveRevision, "", sdk.Grant{}, nil); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on empty revision, got %v", err)
	}
	if _, err := mgr.Enable(ctx, "cap.plugin", "missing-version", last.Revision, sdk.Grant{}, nil); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND on unknown version, got %v", err)
	}
	// Granting capability not in manifest.Capabilities -> FORBIDDEN.
	if _, err := mgr.Enable(ctx, "cap.plugin", last.ActiveRevision, last.Revision, sdk.Grant{Capabilities: []string{"storage"}}, nil); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN for undeclared capability, got %v", err)
	}
	// Host ValidateGrant rejection propagates.
	host.validateErr = fault.New("INVALID_INPUT", "unknown network")
	if _, err := mgr.Enable(ctx, "cap.plugin", last.ActiveRevision, last.Revision, sdk.Grant{}, nil); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected host ValidateGrant error, got %v", err)
	}
	host.validateErr = nil

	// Schema-validated config enforcement + command conflict enforcement.
	mCmd1 := validManifest("cmd.one", "1.0.0")
	mCmd1.Capabilities = []string{"commands"}
	mCmd1.Commands = []sdk.Command{{Name: "status", CooldownSeconds: 5}}
	mCmd1.ConfigSchema = json.RawMessage(`{"type":"object","properties":{"prefix":{"type":"string"}},"required":["prefix"]}`)
	pCmd1, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mCmd1, map[string]string{"index.js": `exports.onCommand = function() { return "ok"; };`})))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.Enable(ctx, "cmd.one", pCmd1.ActiveRevision, pCmd1.Revision, sdk.Grant{Capabilities: []string{"commands"}}, json.RawMessage(`{}`)); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT on config failing schema, got %v", err)
	}

	grant1 := sdk.Grant{Capabilities: []string{"commands"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
	enabled1, err := mgr.Enable(ctx, "cmd.one", pCmd1.ActiveRevision, pCmd1.Revision, grant1, json.RawMessage(`{"prefix":"!"}`))
	if err != nil {
		t.Fatalf("Enable cmd.one failed: %v", err)
	}
	// Re-enabling while running returns REVISION_CONFLICT.
	if _, err := mgr.Enable(ctx, "cmd.one", enabled1.ActiveRevision, enabled1.Revision, grant1, json.RawMessage(`{"prefix":"!"}`)); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT enabling already running plugin, got %v", err)
	}

	// Second plugin with same command name fails when both have commands capability.
	mCmd2 := validManifest("cmd.two", "1.0.0")
	mCmd2.Capabilities = []string{"commands"}
	mCmd2.Commands = []sdk.Command{{Name: "status", CooldownSeconds: 5}}
	pCmd2, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mCmd2, map[string]string{"index.js": `exports.onCommand = function() { return "two"; };`})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Enable(ctx, "cmd.two", pCmd2.ActiveRevision, pCmd2.Revision, sdk.Grant{Capabilities: []string{"commands"}}, nil); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on conflicting command name, got %v", err)
	}

	// Command scope enforcement: must match route and network in Grant.
	if _, ok := mgr.Command("status", "route-other", "net-1"); ok {
		t.Fatal("expected Command to reject ungranted route")
	}
	if _, ok := mgr.Command("status", "route-1", "net-other"); ok {
		t.Fatal("expected Command to reject ungranted network")
	}
	if _, ok := mgr.Command("status", "route-1", "net-1"); !ok {
		t.Fatal("expected Command to succeed for granted route and network")
	}

	// Tampering on disk causes Enable digest check to fail with REVISION_CONFLICT.
	mTamper := validManifest("tamper.plugin", "1.0.0")
	pTamper, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mTamper, map[string]string{"index.js": `exports.init = function() {};`})))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "tamper.plugin", pTamper.ActiveRevision, "index.js"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Enable(ctx, "tamper.plugin", pTamper.ActiveRevision, pTamper.Revision, sdk.Grant{}, nil); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT on tampered plugin file, got %v", err)
	}
}

func TestGojaLifecycleAndAllUltraCalls(t *testing.T) {
	host := newMockHost()
	mgr, dir := mustNewManager(t, host)
	ctx := context.Background()

	pluginJS := `
let cfgPrefix = "";
let lifecycle = [];

exports.init = function(config) {
	if (typeof require !== "undefined" || typeof process !== "undefined") {
		throw new Error("unexpected node globals");
	}
	cfgPrefix = config.prefix;
	lifecycle.push("init");
};

exports.enable = function() {
	lifecycle.push("enable");
};

exports.disable = function() {
	lifecycle.push("disable");
	// Host calls during shutdown must fail cleanly without panicking the worker.
	try {
		ultra.call("storage.set", { key: "post_disable", value: 1 });
		throw new Error("storage should be rejected after cancel");
	} catch (e) {}
};

exports.dispose = function() {
	if (lifecycle.join(",") !== "init,enable,disable") {
		// Force timeout if disable did not run before dispose.
		while (true) {}
	}
	lifecycle.push("dispose");
};

exports.onEvent = function(ev) {
	const cur = ultra.call("storage.get", { key: "events" }) || [];
	cur.push(ev.type);
	ultra.call("storage.set", { key: "events", value: cur });
	ultra.call("messages.send", { route_id: "route-1", message: { text: cfgPrefix + ev.type } });
};

exports.tick = function() {
	ultra.call("messages.send", { route_id: "route-1", message: { text: "ticked" } });
};

exports.onCommand = function(input) {
	if (input.name === "allcalls") {
		const missing = ultra.call("storage.get", { key: "missing_key" });
		const saved = ultra.call("storage.set", { key: "counter", value: { n: 7 } });
		const loaded = ultra.call("storage.get", { key: "counter" });
		const bList = ultra.call("bindings.list", { network_id: "net-1" });
		const bAdd = ultra.call("bindings.add", { network_id: "net-1", player: "Steve" });
		const bDel = ultra.call("bindings.remove", { network_id: "net-1", name: "Steve" });
		const players = ultra.call("players.list", { network_id: "net-1", online: true });
		const inv = ultra.call("inventory.get", { network_id: "net-1", server_id: "srv-1", player_name: "Alex" });
		const msg = ultra.call("messages.send", { route_id: "route-1", message: { text: "hello" } });
		const game = ultra.call("game.request", { node_id: "node-1", type: "tps.read", payload: {} });
		const rendered = ultra.call("render.request", { template_id: "ultra.inventory", data: {} });
		let denied = "";
		try {
			ultra.call("game.request", { node_id: "node-denied", type: "tps.read", payload: {} });
		} catch (e) {
			denied = String(e);
		}
		return {
			apiVersion: ultra.apiVersion,
			lifecycle: lifecycle,
			missing: missing,
			saved: saved,
			loaded: loaded,
			bindingsCount: bList.length,
			bAdd: bAdd.added,
			bDel: bDel.removed,
			playerName: players[0].name,
			invCount: inv.items[0].count,
			msgID: msg.message_id,
			tps: game.tps,
			resourceID: rendered.resource_id,
			denied: denied
		};
	}
	return null;
};

exports.providers = {
	summary: function(req) {
		return {
			prefix: cfgPrefix,
			stored: ultra.call("storage.get", { key: "counter" }),
			query: req.q
		};
	}
};
`

	manifest := sdk.Manifest{
		APIVersion: sdk.APIVersion,
		ID:         "full.lifecycle",
		Name:       "Full Lifecycle",
		Version:    "1.0.0",
		Author:     "Tester",
		ProjectURL: "https://example.com/full",
		License:    "MIT",
		Entry:      "index.js",
		Capabilities: []string{
			"events", "commands", "timers", "storage",
			"bindings.read", "bindings.write", "players.read", "inventory.read",
			"messages.send", "render.request", "render.provider", "game.tps.read",
		},
		Events:      []string{"player.joined"},
		Commands:    []sdk.Command{{Name: "allcalls", CooldownSeconds: 1}},
		Providers:   []string{"summary"},
		TickSeconds: 1,
	}
	grant := sdk.Grant{
		Capabilities: manifest.Capabilities,
		Networks:     []string{"net-1"},
		Routes:       []string{"route-1"},
		Nodes:        []string{"node-1"},
	}

	imported, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &manifest, map[string]string{"index.js": pluginJS})))
	if err != nil {
		t.Fatal(err)
	}
	enabled, err := mgr.Enable(ctx, "full.lifecycle", imported.ActiveRevision, imported.Revision, grant, json.RawMessage(`{"prefix":"[P] "}`))
	if err != nil {
		t.Fatalf("Enable failed: %v", err)
	}
	if !enabled.Enabled {
		t.Fatalf("unexpected enabled state: %+v", enabled)
	}
	if live, err := mgr.Get("full.lifecycle"); err != nil || live.State != "running" {
		t.Fatalf("expected State=running via Get, got %+v err=%v", live, err)
	}

	// Execute CommandInvocation exercising all ultra.call APIs.
	inv, ok := mgr.Command("allcalls", "route-1", "net-1")
	if !ok {
		t.Fatal("Command allcalls not found")
	}
	var cmdResult map[string]any
	err = inv.Run(ctx, json.RawMessage(`{"name":"allcalls"}`), func(_ context.Context, g sdk.Grant, raw json.RawMessage) error {
		if !slices.Equal(g.Networks, grant.Networks) {
			t.Fatalf("unexpected grant in reply: %+v", g)
		}
		return json.Unmarshal(raw, &cmdResult)
	})
	if err != nil {
		t.Fatalf("CommandInvocation.Run failed: %v", err)
	}
	if cmdResult["apiVersion"] != float64(sdk.APIVersion) ||
		cmdResult["missing"] != nil ||
		cmdResult["bindingsCount"] != float64(1) ||
		cmdResult["bAdd"] != true ||
		cmdResult["bDel"] != true ||
		cmdResult["playerName"] != "Alex" ||
		cmdResult["invCount"] != float64(3) ||
		cmdResult["msgID"] != "msg-42" ||
		cmdResult["tps"] != float64(20) ||
		cmdResult["resourceID"] != "0123456789abcdef0123456789abcdef" ||
		!strings.Contains(fmt.Sprint(cmdResult["denied"]), "FORBIDDEN") {
		t.Fatalf("unexpected allcalls result: %+v", cmdResult)
	}

	// Execute Provider.
	provRaw, err := mgr.Provider(ctx, "full.lifecycle", "summary", json.RawMessage(`{"q":"hello"}`))
	if err != nil {
		t.Fatalf("Provider failed: %v", err)
	}
	var provOut struct {
		Prefix string `json:"prefix"`
		Stored struct {
			N int `json:"n"`
		} `json:"stored"`
		Query string `json:"query"`
	}
	if err := json.Unmarshal(provRaw, &provOut); err != nil || provOut.Prefix != "[P] " || provOut.Stored.N != 7 || provOut.Query != "hello" {
		t.Fatalf("unexpected provider output: %s err=%v", provRaw, err)
	}
	if _, err := mgr.Provider(ctx, "full.lifecycle", "unknown", json.RawMessage(`{}`)); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for undeclared provider, got %v", err)
	}

	// Emit filtered and matching events; verify tick also fires cleanly.
	mgr.Emit(sdk.Event{Type: "player.left", NetworkID: "net-1"})                    // unsubscribed event type
	mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-other"})              // ungranted network
	mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-1", RouteID: "r-no"}) // ungranted route
	mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-1", NodeID: "n-no"})  // ungranted node
	mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-1", RouteID: "route-1", NodeID: "node-1"})

	// Wait deterministically for both onEvent and tick messages.
	deadline := time.Now().Add(4 * time.Second)
	var sawEventMsg, sawTickMsg bool
	for time.Now().Before(deadline) {
		for _, rec := range host.snapshotCalls() {
			if rec.Method != "messages.send" {
				continue
			}
			var msg struct {
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			}
			if json.Unmarshal(rec.Payload, &msg) == nil {
				if msg.Message.Text == "[P] player.joined" {
					sawEventMsg = true
				}
				if msg.Message.Text == "ticked" {
					sawTickMsg = true
				}
			}
		}
		if sawEventMsg && sawTickMsg {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawEventMsg || !sawTickMsg {
		t.Fatalf("missing event or tick execution: sawEventMsg=%v sawTickMsg=%v calls=%+v", sawEventMsg, sawTickMsg, host.snapshotCalls())
	}

	// Verify storage persisted on disk and survives Disable -> Start -> Provider.
	disabled, err := mgr.Disable("full.lifecycle", enabled.Revision)
	if err != nil {
		t.Fatalf("Disable failed: %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("unexpected disabled state: %+v", disabled)
	}
	if disLive, err := mgr.Get("full.lifecycle"); err != nil || disLive.State != "disabled" {
		t.Fatalf("expected State=disabled via Get, got %+v err=%v", disLive, err)
	}
	storedFile, err := os.ReadFile(filepath.Join(dir, "plugin-data", "full.lifecycle", "events.json"))
	if err != nil || string(storedFile) != `["player.joined"]` {
		t.Fatalf("expected persisted events.json ['player.joined'], got %q err=%v", storedFile, err)
	}

	// Re-enable and run Start() on a fresh Manager sharing dir to test Start auto-start + storage persistence.
	reEnabled, err := mgr.Enable(ctx, "full.lifecycle", disabled.ActiveRevision, disabled.Revision, grant, json.RawMessage(`{"prefix":"[R] "}`))
	if err != nil {
		t.Fatalf("re-Enable failed: %v", err)
	}
	mgr.Close()

	mgr2, err := New(context.Background(), dir, host)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr2.Close()
	mgr2.Start()

	reloaded, err := mgr2.Get("full.lifecycle")
	if err != nil || reloaded.State != "running" || !reloaded.Enabled || reloaded.ActiveRevision != reEnabled.ActiveRevision {
		t.Fatalf("Start() did not restore running plugin: %+v err=%v", reloaded, err)
	}
	provRaw2, err := mgr2.Provider(ctx, "full.lifecycle", "summary", json.RawMessage(`{"q":"again"}`))
	if err != nil || !strings.Contains(string(provRaw2), `"n":7`) {
		t.Fatalf("expected persisted storage after Start(): %s err=%v", provRaw2, err)
	}

	// Uninstall rules: cannot remove while enabled; Disable then Remove preserves last-configuration.json.
	if err := mgr2.Remove("full.lifecycle", reloaded.Revision); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT removing enabled plugin, got %v", err)
	}
	dis2, err := mgr2.Disable("full.lifecycle", reloaded.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr2.Remove("full.lifecycle", "wrong-revision"); !fault.Is(err, "REVISION_CONFLICT") {
		t.Fatalf("expected REVISION_CONFLICT removing with wrong revision, got %v", err)
	}
	if err := mgr2.Remove("full.lifecycle", dis2.Revision); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, err := mgr2.Get("full.lifecycle"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND after uninstall, got %v", err)
	}
	lastCfg, err := os.ReadFile(filepath.Join(dir, "plugin-data", "full.lifecycle", "last-configuration.json"))
	if err != nil || string(lastCfg) != `{"prefix":"[R] "}` {
		t.Fatalf("expected last-configuration.json preserved on uninstall, got %q err=%v", lastCfg, err)
	}
}

func TestGojaFailuresTimeoutsDroppedAndCommandSwapGuard(t *testing.T) {
	t.Run("init failure, async promise rejection, and stack overflow", func(t *testing.T) {
		host := newMockHost()
		mgr, _ := mustNewManager(t, host)
		ctx := context.Background()

		// Throwing init fails Enable and emits PLUGIN_INIT_FAILED.
		mBadInit := validManifest("bad.init", "1.0.0")
		pBadInit, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mBadInit, map[string]string{
			"index.js": `exports.init = function() { throw new Error("boom"); };`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Enable(ctx, "bad.init", pBadInit.ActiveRevision, pBadInit.Revision, sdk.Grant{}, nil); !fault.Is(err, "PLUGIN_FAILED") {
			t.Fatalf("expected PLUGIN_FAILED on init error, got %v", err)
		}

		// Returning a Promise from onCommand fails cleanly with PLUGIN_FAILED.
		mPromise := validManifest("promise.cmd", "1.0.0")
		mPromise.Capabilities = []string{"commands"}
		mPromise.Commands = []sdk.Command{{Name: "async_cmd", CooldownSeconds: 1}}
		pPromise, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mPromise, map[string]string{
			"index.js": `exports.onCommand = function() { return Promise.resolve("async"); };`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grant := sdk.Grant{Capabilities: []string{"commands"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
		if _, err := mgr.Enable(ctx, "promise.cmd", pPromise.ActiveRevision, pPromise.Revision, grant, nil); err != nil {
			t.Fatal(err)
		}
		inv, ok := mgr.Command("async_cmd", "route-1", "net-1")
		if !ok {
			t.Fatal("command not found")
		}
		if err := inv.Run(ctx, json.RawMessage(`{}`), func(context.Context, sdk.Grant, json.RawMessage) error {
			t.Fatal("reply must not be called on failed command")
			return nil
		}); !fault.Is(err, "PLUGIN_FAILED") {
			t.Fatalf("expected PLUGIN_FAILED for Promise return, got %v", err)
		}

		// Stack overflow in command does not crash Go runtime and leaves worker usable.
		mStack := validManifest("stack.cmd", "1.0.0")
		mStack.Capabilities = []string{"commands"}
		mStack.Commands = []sdk.Command{{Name: "recurse", CooldownSeconds: 1}}
		pStack, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mStack, map[string]string{
			"index.js": `function rec(){ return rec(); } exports.onCommand = function(inData) { if (inData.boom) return rec(); return "ok"; };`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Enable(ctx, "stack.cmd", pStack.ActiveRevision, pStack.Revision, grant, nil); err != nil {
			t.Fatal(err)
		}
		invStack, _ := mgr.Command("recurse", "route-1", "net-1")
		if err := invStack.Run(ctx, json.RawMessage(`{"boom":true}`), func(context.Context, sdk.Grant, json.RawMessage) error { return nil }); !fault.Is(err, "PLUGIN_FAILED") {
			t.Fatalf("expected PLUGIN_FAILED on stack overflow, got %v", err)
		}
		var replyText string
		if err := invStack.Run(ctx, json.RawMessage(`{"boom":false}`), func(_ context.Context, _ sdk.Grant, raw json.RawMessage) error {
			return json.Unmarshal(raw, &replyText)
		}); err != nil || replyText != "ok" {
			t.Fatalf("expected worker healthy after stack overflow, got %q err=%v", replyText, err)
		}
	})

	t.Run("call timeout interrupts JS infinite loop and recovers for next call", func(t *testing.T) {
		host := newMockHost()
		mgr, _ := mustNewManager(t, host)
		ctx := context.Background()

		mSpin := validManifest("spin.plugin", "1.0.0")
		mSpin.Capabilities = []string{"commands"}
		mSpin.Commands = []sdk.Command{{Name: "spin", CooldownSeconds: 1}}
		pSpin, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mSpin, map[string]string{
			"index.js": `
				exports.onCommand = function(req) {
					if (req.spin) { while (true) {} }
					return "recovered";
				};
				exports.dispose = function() {
					// Shutdown interrupt must cancel infinite loop in <=1s.
					while (true) {}
				};
			`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grant := sdk.Grant{Capabilities: []string{"commands"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
		en, err := mgr.Enable(ctx, "spin.plugin", pSpin.ActiveRevision, pSpin.Revision, grant, nil)
		if err != nil {
			t.Fatal(err)
		}

		// Shorten worker timeout directly in white-box test so worker-level deadline triggers quickly.
		mgr.mu.Lock()
		mgr.workers["spin.plugin"].timeout = 150 * time.Millisecond
		mgr.mu.Unlock()

		inv, ok := mgr.Command("spin", "route-1", "net-1")
		if !ok {
			t.Fatal("spin command missing")
		}
		err = inv.Run(context.Background(), json.RawMessage(`{"spin":true}`), func(context.Context, sdk.Grant, json.RawMessage) error {
			t.Fatal("reply must not be called on timeout")
			return nil
		})
		if err == nil {
			t.Fatal("expected timeout error from infinite JS loop")
		}
		// submit() may observe ctx.Done() microseconds before worker.run() finishes unwinding and records LastError.
		var st Plugin
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			st, err = mgr.Get("spin.plugin")
			if err == nil && st.LastError == "PLUGIN_CALLBACK_FAILED" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err != nil || st.LastError != "PLUGIN_CALLBACK_FAILED" {
			t.Fatalf("expected LastError=PLUGIN_CALLBACK_FAILED, got %+v err=%v", st, err)
		}
		var out string
		if err := inv.Run(context.Background(), json.RawMessage(`{"spin":false}`), func(_ context.Context, _ sdk.Grant, raw json.RawMessage) error {
			return json.Unmarshal(raw, &out)
		}); err != nil || out != "recovered" {
			t.Fatalf("expected worker recovered after interrupt, got %q err=%v", out, err)
		}

		// Caller context deadline also cancels an in-flight call cleanly.
		shortCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		if err := inv.Run(shortCtx, json.RawMessage(`{"spin":true}`), func(context.Context, sdk.Grant, json.RawMessage) error {
			t.Fatal("reply must not be called on caller timeout")
			return nil
		}); !errors.Is(err, context.DeadlineExceeded) && !fault.Is(err, "PLUGIN_FAILED") {
			t.Fatalf("expected DeadlineExceeded or PLUGIN_FAILED on caller timeout, got %v", err)
		}

		// Disable must bound infinite loop inside dispose via 1s shutdown timeout.
		if _, err := mgr.Disable("spin.plugin", en.Revision); err != nil {
			t.Fatalf("Disable failed: %v", err)
		}

		// Manager.Close rejects subsequent Import/Enable with UNAVAILABLE.
		mgr.Close()
		if _, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mSpin, map[string]string{"index.js": ""}))); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE importing after Close, got %v", err)
		}
		if _, err := mgr.Enable(ctx, "spin.plugin", pSpin.ActiveRevision, en.Revision, grant, nil); !fault.Is(err, "UNAVAILABLE") {
			t.Fatalf("expected UNAVAILABLE enabling after Close, got %v", err)
		}
	})

	t.Run("dropped event counter and BUSY on full worker queue", func(t *testing.T) {
		host := newMockHost()
		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		var processed int
		var pMu sync.Mutex
		host.callFn = func(ctx context.Context, _ sdk.Manifest, _ sdk.Grant, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method == "game.request" {
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				pMu.Lock()
				processed++
				pMu.Unlock()
				return json.RawMessage(`{"ok":true}`), nil
			}
			return json.RawMessage(`{}`), nil
		}

		mgr, _ := mustNewManager(t, host)
		ctx := context.Background()

		mDrop := validManifest("drop.plugin", "1.0.0")
		mDrop.Capabilities = []string{"events", "render.provider", "game.tps.read"}
		mDrop.Events = []string{"player.joined"}
		mDrop.Providers = []string{"p"}
		pDrop, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mDrop, map[string]string{
			"index.js": `
				exports.onEvent = function() {
					ultra.call("game.request", { node_id: "node-1", type: "tps.read", payload: {} });
				};
				exports.providers = { p: function() { return {"ok":true}; } };
			`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grant := sdk.Grant{Capabilities: mDrop.Capabilities, Networks: []string{"net-1"}, Nodes: []string{"node-1"}}
		if _, err := mgr.Enable(ctx, "drop.plugin", pDrop.ActiveRevision, pDrop.Revision, grant, nil); err != nil {
			t.Fatal(err)
		}

		// First event enters onEvent and blocks inside host.Call.
		mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-1"})
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for first event to block in host.Call")
		}

		// Next 64 events fill queue buffer; subsequent 5 must be dropped.
		for i := 0; i < 69; i++ {
			mgr.Emit(sdk.Event{Type: "player.joined", NetworkID: "net-1"})
		}

		// Provider call while queue is full must immediately return BUSY.
		if _, err := mgr.Provider(ctx, "drop.plugin", "p", json.RawMessage(`{}`)); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY when worker queue is full, got %v", err)
		}

		st, err := mgr.Get("drop.plugin")
		if err != nil {
			t.Fatal(err)
		}
		if st.Dropped != 5 {
			t.Fatalf("Dropped = %d, want 5", st.Dropped)
		}

		close(release)
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			pMu.Lock()
			got := processed
			pMu.Unlock()
			if got == 65 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		pMu.Lock()
		gotProcessed := processed
		pMu.Unlock()
		if gotProcessed != 65 {
			t.Fatalf("processed events = %d, want 65", gotProcessed)
		}
	})

	t.Run("CommandInvocation rejects stale worker after Disable and re-Enable", func(t *testing.T) {
		host := newMockHost()
		mgr, _ := mustNewManager(t, host)
		ctx := context.Background()

		m := validManifest("swap.plugin", "1.0.0")
		m.Capabilities = []string{"commands"}
		m.Commands = []sdk.Command{{Name: "hello", CooldownSeconds: 1}}
		p, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &m, map[string]string{
			"index.js": `exports.onCommand = function() { return "hi"; };`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grant := sdk.Grant{Capabilities: []string{"commands"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
		en, err := mgr.Enable(ctx, "swap.plugin", p.ActiveRevision, p.Revision, grant, nil)
		if err != nil {
			t.Fatal(err)
		}
		inv, ok := mgr.Command("hello", "route-1", "net-1")
		if !ok {
			t.Fatal("expected command found")
		}
		dis, err := mgr.Disable("swap.plugin", en.Revision)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Enable(ctx, "swap.plugin", dis.ActiveRevision, dis.Revision, grant, nil); err != nil {
			t.Fatal(err)
		}
		err = inv.Run(ctx, json.RawMessage(`{}`), func(context.Context, sdk.Grant, json.RawMessage) error {
			t.Fatal("stale CommandInvocation must not execute reply")
			return nil
		})
		if !fault.Is(err, "PLUGIN_DISABLED") {
			t.Fatalf("expected PLUGIN_DISABLED on stale invocation, got %v", err)
		}
	})

	t.Run("storage capability, validation, and quota enforcement", func(t *testing.T) {
		host := newMockHost()
		mgr, _ := mustNewManager(t, host)
		ctx := context.Background()

		// Without storage capability -> FORBIDDEN.
		mNoStore := validManifest("nostore.plugin", "1.0.0")
		mNoStore.Capabilities = []string{"commands"}
		mNoStore.Commands = []sdk.Command{{Name: "try_store", CooldownSeconds: 1}}
		pNo, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mNoStore, map[string]string{
			"index.js": `exports.onCommand = function() { return ultra.call("storage.get", { key: "k" }); };`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grantNo := sdk.Grant{Capabilities: []string{"commands"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
		if _, err := mgr.Enable(ctx, "nostore.plugin", pNo.ActiveRevision, pNo.Revision, grantNo, nil); err != nil {
			t.Fatal(err)
		}
		invNo, _ := mgr.Command("try_store", "route-1", "net-1")
		if err := invNo.Run(ctx, json.RawMessage(`{}`), func(context.Context, sdk.Grant, json.RawMessage) error { return nil }); !fault.Is(err, "PLUGIN_FAILED") {
			t.Fatalf("expected PLUGIN_FAILED when storage call lacks capability, got %v", err)
		}

		// With storage capability -> invalid keys, >64KiB values, and >64 keys / >256KiB quota rejected.
		mStore := validManifest("store.plugin", "1.0.0")
		mStore.Capabilities = []string{"commands", "storage"}
		mStore.Commands = []sdk.Command{{Name: "store_test", CooldownSeconds: 1}}
		pStore, err := mgr.Import(ctx, bytes.NewReader(buildPluginZIP(t, &mStore, map[string]string{
			"index.js": `
				exports.onCommand = function() {
					const results = {};
					try { ultra.call("storage.set", { key: "../bad", value: 1 }); } catch (e) { results.badKey = String(e); }
					try { ultra.call("storage.set", { key: "big", value: "a".repeat(70000) }); } catch (e) { results.tooBig = String(e); }
					for (let i = 0; i < 64; i++) {
						ultra.call("storage.set", { key: "k" + i, value: i });
					}
					try { ultra.call("storage.set", { key: "k64", value: 64 }); } catch (e) { results.keyQuota = String(e); }
					return results;
				};
			`,
		})))
		if err != nil {
			t.Fatal(err)
		}
		grantStore := sdk.Grant{Capabilities: []string{"commands", "storage"}, Networks: []string{"net-1"}, Routes: []string{"route-1"}}
		if _, err := mgr.Enable(ctx, "store.plugin", pStore.ActiveRevision, pStore.Revision, grantStore, nil); err != nil {
			t.Fatal(err)
		}
		invStore, _ := mgr.Command("store_test", "route-1", "net-1")
		var res map[string]string
		if err := invStore.Run(ctx, json.RawMessage(`{}`), func(_ context.Context, _ sdk.Grant, raw json.RawMessage) error {
			return json.Unmarshal(raw, &res)
		}); err != nil {
			t.Fatalf("store_test failed: %v", err)
		}
		if !strings.Contains(res["badKey"], "INVALID_INPUT") ||
			!strings.Contains(res["tooBig"], "INVALID_INPUT") ||
			!strings.Contains(res["keyQuota"], "CAPACITY_EXCEEDED") {
			t.Fatalf("unexpected storage error checks: %+v", res)
		}
	})
}
