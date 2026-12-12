package binding_test

import (
	"context"
	"path/filepath"
	"testing"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func TestPerGroupPolicyWhitelistAndBlacklistIsolation(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "groups.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := config.Defaults()
	wlOn := true
	wlOff := false
	cfg.ServerGroups = []config.ServerGroup{
		{
			ID:               "group-a",
			Name:             "Strict Group A",
			IdentityMode:     "offline",
			WhitelistEnabled: &wlOn,
			Binding:          &config.Binding{Enabled: true, CodeTTLSeconds: 300, MaxAttempts: 5, AttemptWindowSeconds: 600, MaxPlayersPerIdentity: 1, KickOnUnbind: true},
		},
		{
			ID:               "group-b",
			Name:             "Open Group B",
			IdentityMode:     "offline",
			WhitelistEnabled: &wlOff,
			Binding:          &config.Binding{Enabled: true, CodeTTLSeconds: 300, MaxAttempts: 5, AttemptWindowSeconds: 600, MaxPlayersPerIdentity: 3, KickOnUnbind: false},
		},
	}
	svc := binding.NewWithResolver(db, cfg.Binding, cfg.ResolveBindingPolicy)
	owner := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"}

	// Group A has MaxPlayersPerIdentity=1; Group B has MaxPlayersPerIdentity=3.
	if err := svc.Add(ctx, binding.Record{NetworkID: "group-a", Player: bridge.Player{Name: "Alice", IdentityMode: "offline"}, Owner: &owner}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(ctx, binding.Record{NetworkID: "group-a", Player: bridge.Player{Name: "Alice2", IdentityMode: "offline"}, Owner: &owner}); !fault.Is(err, "BINDING_LIMIT") {
		t.Fatalf("expected BINDING_LIMIT on group-a, got %v", err)
	}
	if err := svc.Add(ctx, binding.Record{NetworkID: "group-b", Player: bridge.Player{Name: "Bob1", IdentityMode: "offline"}, Owner: &owner}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(ctx, binding.Record{NetworkID: "group-b", Player: bridge.Player{Name: "Bob2", IdentityMode: "offline"}, Owner: &owner}); err != nil {
		t.Fatal(err)
	}

	nodeA := config.Node{ID: "srv-a", NetworkID: "group-a", ServerID: "srv-a", IdentityMode: "offline", LoginGate: true}
	nodeB := config.Node{ID: "srv-b", NetworkID: "group-b", ServerID: "srv-b", IdentityMode: "offline", LoginGate: true}

	// Whitelist disabled on group-b -> unlisted stranger allowed; enabled on group-a -> stranger issued bind code.
	decB, err := svc.Authorize(ctx, nodeB, bridge.Player{Name: "Stranger", IdentityMode: "offline"})
	if err != nil || !decB.Allowed {
		t.Fatalf("expected Stranger allowed on group-b (whitelist disabled), got %+v, %v", decB, err)
	}
	decA, err := svc.Authorize(ctx, nodeA, bridge.Player{Name: "Stranger", IdentityMode: "offline"})
	if err != nil || decA.Allowed || decA.Code == "" {
		t.Fatalf("expected Stranger denied with code on group-a, got %+v, %v", decA, err)
	}

	// Blacklist Alice ONLY in group-a -> denied in group-a even if already whitelisted, allowed in group-b.
	if _, err := svc.AddBlacklist(ctx, binding.BlacklistEntry{NetworkID: "group-a", PlayerName: "Alice", Reason: "griefing"}); err != nil {
		t.Fatal(err)
	}
	decBlackA, err := svc.Authorize(ctx, nodeA, bridge.Player{Name: "Alice", IdentityMode: "offline"})
	if err != nil || decBlackA.Allowed || decBlackA.Code != "" {
		t.Fatalf("expected blacklisted Alice denied without bind code in group-a, got %+v, %v", decBlackA, err)
	}
	decBlackB, err := svc.Authorize(ctx, nodeB, bridge.Player{Name: "Alice", IdentityMode: "offline"})
	if err != nil || !decBlackB.Allowed {
		t.Fatalf("expected Alice still allowed on isolated group-b, got %+v, %v", decBlackB, err)
	}
}
