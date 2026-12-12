package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func TestMultiGroupCommandIsolationAndSimulate(t *testing.T) {
	var sent []struct {
		route string
		text  string
	}
	h := newTestEngineHarness(t, func(dir string, cfg *config.Config) {
		for name, val := range map[string]string{
			"surv.token": "survival-node-secret-token-value-1234567890",
			"cre.token":  "creative-node-secret-token-value-1234567890",
			"bot.token":  "onebot-connection-secret-token-1234567890",
		} {
			if err := os.WriteFile(filepath.Join(dir, "secrets", name), []byte(val), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		cfg.ServerGroups = []config.ServerGroup{
			{ID: "grp-a", Name: "Survival", IdentityMode: "offline"},
			{ID: "grp-b", Name: "Creative", IdentityMode: "offline"},
		}
		cfg.Connections = []config.Connection{
			{ID: "qq", Type: "fake.bot", Enabled: true, Endpoint: "ws://127.0.0.1:3001", Token: "file:bot.token", AccountID: "123456"},
		}
		cfg.Nodes = []config.Node{
			{ID: "node-a", NetworkID: "grp-a", ServerID: "srv-a", Token: "file:surv.token", IdentityMode: "offline", SessionAuthority: true, Actions: []string{"command.execute"}},
			{ID: "node-b", NetworkID: "grp-b", ServerID: "srv-b", Token: "file:cre.token", IdentityMode: "offline", SessionAuthority: true, Actions: []string{"command.execute"}},
		}
		conv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "88888"}, Kind: "group"}
		cfg.Routes = []config.Route{
			{ID: "route-a", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"node-a"}, Commands: true, CommandPrefix: ""},
			{ID: "route-b", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"node-b"}, Commands: true, CommandPrefix: "/cre"},
		}
		cfg.Commands = []config.Command{
			{Name: "sayhi", GroupID: "grp-a", NodeID: "node-a", RouteIDs: []string{"route-a"}, Template: "say hello-a {0}", Arguments: []string{"[a-z]+"}, CooldownSeconds: 1},
			{Name: "sayhi", GroupID: "grp-b", NodeID: "node-b", RouteIDs: []string{"route-b"}, Template: "say hello-b {0}", Arguments: []string{"[a-z]+"}, CooldownSeconds: 1},
		}
	})
	_ = sent

	simA, err := h.engine.SimulateCommand(context.Background(), "grp-a", CommandSimulationRequest{
		CommandName: "sayhi",
		Args:        []string{"steve"},
	})
	if err != nil || !simA.Allowed || simA.RenderedCommand != "say hello-a steve" {
		t.Fatalf("SimulateCommand grp-a = %+v, %v", simA, err)
	}
	simB, err := h.engine.SimulateCommand(context.Background(), "grp-b", CommandSimulationRequest{
		CommandName: "sayhi",
		Args:        []string{"alex"},
	})
	if err != nil || !simB.Allowed || simB.RenderedCommand != "say hello-b alex" {
		t.Fatalf("SimulateCommand grp-b = %+v, %v", simB, err)
	}
	// Group A route cannot trigger a Group B-only command when SimulateCommand checks RouteID.
	simMismatch, err := h.engine.SimulateCommand(context.Background(), "grp-a", CommandSimulationRequest{
		CommandName: "sayhi",
		RouteID:     "route-b",
		Args:        []string{"steve"},
	})
	if err != nil || simMismatch.Allowed || simMismatch.ErrorCode != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN on mismatched route_id, got %+v, %v", simMismatch, err)
	}

	diagA, err := h.engine.DiagnoseGroupCommands("grp-a")
	if err != nil || len(diagA) != 1 || diagA[0].Ready {
		// Node is offline so Ready=false with disconnected issue.
		t.Fatalf("DiagnoseGroupCommands grp-a = %+v, %v", diagA, err)
	}

	// Verify command prefix router matches '/cre sayhi alex' to route-b cleanly.
	r, cmd, ok := matchCommandRoute(h.engine.Config.Routes, "/cre sayhi alex")
	if !ok || r.ID != "route-b" || cmd != "/sayhi alex" {
		t.Fatalf("matchCommandRoute(/cre sayhi alex) = (%q, %q, %v), want route-b, /sayhi alex, true", r.ID, cmd, ok)
	}
	rDef, cmdDef, okDef := matchCommandRoute(h.engine.Config.Routes, "/sayhi steve")
	if !okDef || rDef.ID != "route-a" || cmdDef != "/sayhi steve" {
		t.Fatalf("matchCommandRoute(/sayhi steve) = (%q, %q, %v), want route-a", rDef.ID, cmdDef, okDef)
	}
	_ = time.Second
}
