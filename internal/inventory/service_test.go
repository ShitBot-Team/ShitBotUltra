package inventory

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func openTestDB(t *testing.T) *sqlite.Store {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "core.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("db.Close: %v", err)
		}
	})
	return db
}

func TestSaveValidation(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db, 7)

	node := config.Node{
		ID:           "node-1",
		NetworkID:    "main",
		ServerID:     "survival",
		IdentityMode: "online",
	}
	validUUID := "550e8400-e29b-41d4-a716-446655440001"
	now := time.Now().UTC().Truncate(time.Millisecond)

	// Invalid player rejected with INVALID_PLAYER.
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: " Steve", UUID: validUUID, IdentityMode: "online"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{}`),
	}); !fault.Is(err, "INVALID_PLAYER") {
		t.Fatalf("expected INVALID_PLAYER, got %v", err)
	}

	invalidInputs := []struct {
		name     string
		snapshot bridge.InventorySnapshot
	}{
		{
			name: "mode mismatch",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", IdentityMode: "offline"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "online mode missing uuid",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "unsupported format_version 0",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 0,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "unsupported format_version 2",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 2,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "empty data",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          nil,
			},
		},
		{
			name: "invalid json",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`{"items":`),
			},
		},
		{
			name: "json array instead of object",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`[1,2,3]`),
			},
		},
		{
			name: "json null instead of object",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`null`),
			},
		},
		{
			name: "json primitive string instead of object",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`"hello"`),
			},
		},
		{
			name: "data exceeds 2 MiB limit",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now,
				FormatVersion: 1,
				Data:          json.RawMessage(`{"pad":"` + strings.Repeat("a", (2<<20)+1-len(`{"pad":""}`)) + `"}`),
			},
		},
		{
			name: "captured_at beyond +30s future skew",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now.Add(45 * time.Second),
				FormatVersion: 1,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "captured_at older than retention",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    now.Add(-7*24*time.Hour - time.Minute),
				FormatVersion: 1,
				Data:          json.RawMessage(`{}`),
			},
		},
		{
			name: "zero captured_at",
			snapshot: bridge.InventorySnapshot{
				Player:        bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"},
				CapturedAt:    time.Time{},
				FormatVersion: 1,
				Data:          json.RawMessage(`{}`),
			},
		},
	}

	for _, tc := range invalidInputs {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := svc.Save(ctx, node, tc.snapshot); !fault.Is(err, "INVALID_INPUT") {
				t.Fatalf("expected INVALID_INPUT, got %v", err)
			}
		})
	}

	// Exact 2 MiB payload succeeds, as does empty JSON object {} and slight (+10s) future skew.
	exact2MiB := json.RawMessage(`{"pad":"` + strings.Repeat("a", (2<<20)-len(`{"pad":""}`)) + `"}`)
	if len(exact2MiB) != 2<<20 {
		t.Fatalf("test setup error: expected exact 2MiB payload, got %d", len(exact2MiB))
	}
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "MaxSize", UUID: validUUID, IdentityMode: "online"},
		CapturedAt:    now.Add(10 * time.Second),
		FormatVersion: 1,
		Data:          exact2MiB,
	}); err != nil {
		t.Fatalf("expected exact 2MiB snapshot with +10s skew to succeed, got %v", err)
	}
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "EmptyObj", UUID: validUUID, IdentityMode: "online"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("expected empty JSON object {} to succeed, got %v", err)
	}
}

func TestSaveUpsertAndMonotonicTimestamp(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db, 7)

	survival := config.Node{ID: "n1", NetworkID: "main", ServerID: "survival", IdentityMode: "online"}
	skyblock := config.Node{ID: "n2", NetworkID: "main", ServerID: "skyblock", IdentityMode: "online"}
	otherNet := config.Node{ID: "n3", NetworkID: "creative", ServerID: "survival", IdentityMode: "offline"}

	uuidUpper := "550E8400-E29B-41D4-A716-446655440001"
	uuidLower := "550e8400-e29b-41d4-a716-446655440001"
	tBase := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)

	// Save initial snapshot at tBase + 10m.
	tInitial := tBase.Add(10 * time.Minute)
	if err := svc.Save(ctx, survival, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", UUID: uuidUpper, IdentityMode: "online"},
		CapturedAt:    tInitial,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["stone"]}`),
	}); err != nil {
		t.Fatalf("Save initial: %v", err)
	}

	// Older snapshot (tBase + 5m) must NOT overwrite tInitial.
	if err := svc.Save(ctx, survival, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", UUID: uuidLower, IdentityMode: "online"},
		CapturedAt:    tBase.Add(5 * time.Minute),
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["stale"]}`),
	}); err != nil {
		t.Fatalf("Save older: %v", err)
	}
	got, err := svc.Get(ctx, "main", "survival", "Steve", nil)
	if err != nil {
		t.Fatalf("Get after older Save: %v", err)
	}
	if string(got.Data) != `{"items":["stone"]}` || !got.CapturedAt.Equal(tInitial) || got.Player.UUID != uuidLower {
		t.Fatalf("expected initial snapshot preserved with lowercased UUID, got %+v (data=%s)", got, string(got.Data))
	}

	// Equal timestamp (tInitial) must NOT overwrite either.
	if err := svc.Save(ctx, survival, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", UUID: uuidLower, IdentityMode: "online"},
		CapturedAt:    tInitial,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["equal"]}`),
	}); err != nil {
		t.Fatalf("Save equal: %v", err)
	}
	got, err = svc.Get(ctx, "main", "survival", "Steve", nil)
	if err != nil || string(got.Data) != `{"items":["stone"]}` {
		t.Fatalf("equal timestamp should not overwrite: got data=%s err=%v", string(got.Data), err)
	}

	// Strictly newer snapshot (tBase + 20m) overwrites.
	tNewer := tBase.Add(20 * time.Minute)
	if err := svc.Save(ctx, survival, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", UUID: uuidLower, IdentityMode: "online"},
		CapturedAt:    tNewer,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["diamond"]}`),
	}); err != nil {
		t.Fatalf("Save newer: %v", err)
	}
	got, err = svc.Get(ctx, "main", "survival", "Steve", nil)
	if err != nil || string(got.Data) != `{"items":["diamond"]}` || !got.CapturedAt.Equal(tNewer) {
		t.Fatalf("expected newer snapshot stored, got %+v (data=%s, err=%v)", got, string(got.Data), err)
	}

	// Different server_id and different network_id are stored independently (including offline mode without UUID).
	if err := svc.Save(ctx, skyblock, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", UUID: uuidLower, IdentityMode: "online"},
		CapturedAt:    tInitial,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["skyblock_dirt"]}`),
	}); err != nil {
		t.Fatalf("Save skyblock: %v", err)
	}
	if err := svc.Save(ctx, otherNet, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Steve", IdentityMode: "offline"},
		CapturedAt:    tInitial,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["creative_wool"]}`),
	}); err != nil {
		t.Fatalf("Save otherNet: %v", err)
	}

	skyGot, err := svc.Get(ctx, "main", "skyblock", "Steve", nil)
	if err != nil || string(skyGot.Data) != `{"items":["skyblock_dirt"]}` {
		t.Fatalf("unexpected skyblock snapshot: %s (err=%v)", string(skyGot.Data), err)
	}
	creGot, err := svc.Get(ctx, "creative", "survival", "Steve", nil)
	if err != nil || string(creGot.Data) != `{"items":["creative_wool"]}` || creGot.Player.UUID != "" {
		t.Fatalf("unexpected creative snapshot: %+v (err=%v)", creGot, err)
	}
}

func TestGetAuthorizationAndRetention(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db, 7)
	bindSvc := binding.New(db, config.Binding{
		Enabled:               true,
		CodeTTLSeconds:        300,
		MaxAttempts:           3,
		AttemptWindowSeconds:  600,
		MaxPlayersPerIdentity: 10,
	})

	ownerA := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"}
	ownerB := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10002"}
	node := config.Node{ID: "n1", NetworkID: "main", ServerID: "survival", IdentityMode: "online"}
	offNode := config.Node{ID: "n2", NetworkID: "offnet", ServerID: "survival", IdentityMode: "offline"}

	uuid1 := "550e8400-e29b-41d4-a716-446655440011"
	uuid2 := "550e8400-e29b-41d4-a716-446655440022"
	now := time.Now().UTC().Truncate(time.Millisecond)

	// Missing snapshot returns NOT_FOUND.
	if _, err := svc.Get(ctx, "main", "survival", "Unbound", nil); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for missing snapshot, got %v", err)
	}

	// Unbound player's snapshot is readable with owner == nil, but NOT_FOUND with owner != nil.
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Unbound", UUID: uuid1, IdentityMode: "online"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["apple"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	if snap, err := svc.Get(ctx, "main", "survival", "Unbound", nil); err != nil || string(snap.Data) != `{"items":["apple"]}` {
		t.Fatalf("expected owner==nil to read unbound snapshot, got %+v (err=%v)", snap, err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "Unbound", &ownerA); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND when owner!=nil for unbound player, got %v", err)
	}

	// Whitelist-only player (Owner == nil in bindings) returns FORBIDDEN for owner != nil.
	if err := bindSvc.Add(ctx, binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "White", UUID: uuid2, IdentityMode: "online"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "White", UUID: uuid2, IdentityMode: "online"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["bread"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "White", &ownerA); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN for whitelist-only player when owner!=nil, got %v", err)
	}

	// Bound player: wrong owner -> FORBIDDEN; bound without snapshot -> NOT_FOUND; matching owner -> success.
	uuid3 := "550e8400-e29b-41d4-a716-446655440033"
	if err := bindSvc.Add(ctx, binding.Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Alice", UUID: uuid3, IdentityMode: "online"},
		Owner:     &ownerA,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "Alice", &ownerA); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND when bound player has no snapshot, got %v", err)
	}
	if err := svc.Save(ctx, node, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "Alice", UUID: uuid3, IdentityMode: "online"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["sword"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "Alice", &ownerB); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN for wrong owner, got %v", err)
	}
	snap, err := svc.Get(ctx, "main", "survival", "Alice", &ownerA)
	if err != nil {
		t.Fatalf("expected matching owner Get to succeed, got %v", err)
	}
	if snap.FormatVersion != 1 || snap.Player.Name != "Alice" || snap.Player.UUID != uuid3 || !snap.CapturedAt.Equal(now) || snap.CapturedAt.Location() != time.UTC || string(snap.Data) != `{"items":["sword"]}` {
		t.Fatalf("unexpected snapshot returned: %+v (data=%s)", snap, string(snap.Data))
	}

	// Identity conflict: snapshot UUID differs from bound UUID -> IDENTITY_CONFLICT.
	uuid4 := "550e8400-e29b-41d4-a716-446655440044"
	if _, err := db.ExecContext(ctx, "UPDATE inventory_snapshots SET player_uuid=? WHERE network_id='main' AND server_id='survival' AND player_name='Alice'", uuid4); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "Alice", &ownerA); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on UUID mismatch, got %v", err)
	}

	// Identity conflict: snapshot IdentityMode differs from bound IdentityMode -> IDENTITY_CONFLICT.
	if _, err := db.ExecContext(ctx, "UPDATE inventory_snapshots SET player_uuid=?, identity_mode='offline' WHERE network_id='main' AND server_id='survival' AND player_name='Alice'", uuid3); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "main", "survival", "Alice", &ownerA); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on IdentityMode mismatch, got %v", err)
	}

	// Bound player with empty UUID (e.g., offline binding) allows snapshot that carries a UUID as long as IdentityMode matches.
	if err := bindSvc.Add(ctx, binding.Record{
		NetworkID: "offnet",
		Player:    bridge.Player{Name: "OffAlice", IdentityMode: "offline"},
		Owner:     &ownerA,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Save(ctx, offNode, bridge.InventorySnapshot{
		Player:        bridge.Player{Name: "OffAlice", UUID: uuid4, IdentityMode: "offline"},
		CapturedAt:    now,
		FormatVersion: 1,
		Data:          json.RawMessage(`{"items":["pickaxe"]}`),
	}); err != nil {
		t.Fatal(err)
	}
	offSnap, err := svc.Get(ctx, "offnet", "survival", "OffAlice", &ownerA)
	if err != nil || string(offSnap.Data) != `{"items":["pickaxe"]}` {
		t.Fatalf("expected empty-UUID binding to read matching-mode snapshot, got %+v (err=%v)", offSnap, err)
	}

	// Retention cutoff in Get: backdating captured_at past 7 days hides snapshot for both owner==nil and owner!=nil.
	expiredAt := now.Add(-7*24*time.Hour - time.Minute).UnixMilli()
	if _, err := db.ExecContext(ctx, "UPDATE inventory_snapshots SET captured_at=? WHERE network_id='offnet' AND server_id='survival' AND player_name='OffAlice'", expiredAt); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, "offnet", "survival", "OffAlice", nil); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for expired snapshot (owner==nil), got %v", err)
	}
	if _, err := svc.Get(ctx, "offnet", "survival", "OffAlice", &ownerA); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for expired snapshot (owner!=nil), got %v", err)
	}
}
