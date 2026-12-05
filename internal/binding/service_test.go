package binding

import (
	"context"
	"crypto/subtle"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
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

func defaultBindingSettings() config.Binding {
	return config.Binding{
		Enabled:               true,
		CodeTTLSeconds:        300,
		MaxAttempts:           3,
		AttemptWindowSeconds:  600,
		MaxPlayersPerIdentity: 2,
		KickOnUnbind:          true,
	}
}

func mustRevision(t *testing.T, ctx context.Context, db *sqlite.Store) int64 {
	t.Helper()
	rev, err := db.Revision(ctx)
	if err != nil {
		t.Fatalf("db.Revision: %v", err)
	}
	return rev
}

func TestValidatePlayer(t *testing.T) {
	validUUID := "550e8400-e29b-41d4-a716-446655440000"
	upperUUID := "550E8400-E29B-41D4-A716-446655440000"

	validCases := []struct {
		name   string
		player bridge.Player
	}{
		{name: "online with lowercase uuid", player: bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"}},
		{name: "forwarded with uppercase uuid", player: bridge.Player{Name: "Alex", UUID: upperUUID, IdentityMode: "forwarded"}},
		{name: "offline without uuid and internal space", player: bridge.Player{Name: "Bedrock Player", IdentityMode: "offline"}},
		{name: "offline with uuid", player: bridge.Player{Name: "OfflineUUID", UUID: validUUID, IdentityMode: "offline"}},
		{name: "64 ascii runes", player: bridge.Player{Name: strings.Repeat("a", 64), IdentityMode: "offline"}},
		{name: "64 multibyte runes", player: bridge.Player{Name: strings.Repeat("测", 64), IdentityMode: "offline"}},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := ValidatePlayer(tc.player); err != nil {
				t.Fatalf("expected valid player %+v, got error: %v", tc.player, err)
			}
		})
	}

	invalidCases := []struct {
		name   string
		player bridge.Player
	}{
		{name: "empty name", player: bridge.Player{Name: "", IdentityMode: "offline"}},
		{name: "whitespace only", player: bridge.Player{Name: "   ", IdentityMode: "offline"}},
		{name: "leading space", player: bridge.Player{Name: " Steve", IdentityMode: "offline"}},
		{name: "trailing space", player: bridge.Player{Name: "Steve ", IdentityMode: "offline"}},
		{name: "invalid utf8", player: bridge.Player{Name: "\xff\xfe", IdentityMode: "offline"}},
		{name: "65 ascii runes", player: bridge.Player{Name: strings.Repeat("a", 65), IdentityMode: "offline"}},
		{name: "65 multibyte runes", player: bridge.Player{Name: strings.Repeat("测", 65), IdentityMode: "offline"}},
		{name: "nul control char", player: bridge.Player{Name: "Ste\x00ve", IdentityMode: "offline"}},
		{name: "tab control char", player: bridge.Player{Name: "Ste\tve", IdentityMode: "offline"}},
		{name: "newline control char", player: bridge.Player{Name: "Ste\nve", IdentityMode: "offline"}},
		{name: "del control char", player: bridge.Player{Name: "Ste\x7fve", IdentityMode: "offline"}},
		{name: "empty identity mode", player: bridge.Player{Name: "Steve", IdentityMode: ""}},
		{name: "unknown identity mode", player: bridge.Player{Name: "Steve", IdentityMode: "cracked"}},
		{name: "uppercase identity mode", player: bridge.Player{Name: "Steve", IdentityMode: "ONLINE"}},
		{name: "malformed uuid", player: bridge.Player{Name: "Steve", UUID: "not-a-uuid", IdentityMode: "online"}},
		{name: "uuid without hyphens", player: bridge.Player{Name: "Steve", UUID: "550e8400e29b41d4a716446655440000", IdentityMode: "online"}},
		{name: "uuid non hex char", player: bridge.Player{Name: "Steve", UUID: "550e8400-e29b-41d4-a716-44665544000g", IdentityMode: "online"}},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := ValidatePlayer(tc.player)
			if !fault.Is(err, "INVALID_PLAYER") {
				t.Fatalf("expected INVALID_PLAYER for %+v, got: %v", tc.player, err)
			}
		})
	}
}

func TestAddFindListAndRemove(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db, defaultBindingSettings())

	ownerA := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"}
	ownerB := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10002"}
	ownerADiscord := adapter.Identity{Platform: "discord", Scope: "guild1", ID: "10001"}

	ts := time.Date(2026, 5, 1, 12, 30, 45, 123000000, time.UTC)
	upperUUID := "550E8400-E29B-41D4-A716-446655440001"
	lowerUUID := "550e8400-e29b-41d4-a716-446655440001"

	// Add bound player with explicit timestamps and uppercase UUID.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", UUID: upperUUID, IdentityMode: "online"},
		Owner:     &ownerA,
		CreatedAt: ts,
		UpdatedAt: ts,
	}); err != nil {
		t.Fatalf("Add Steve: %v", err)
	}
	if rev := mustRevision(t, ctx, db); rev != 1 {
		t.Fatalf("expected revision 1 after first Add, got %d", rev)
	}

	got, err := svc.Find(ctx, "main", "Steve")
	if err != nil {
		t.Fatalf("Find Steve: %v", err)
	}
	if got.NetworkID != "main" || got.Player.Name != "Steve" || got.Player.UUID != lowerUUID || got.Player.IdentityMode != "online" {
		t.Fatalf("unexpected Find player: %+v", got)
	}
	if got.Owner == nil || *got.Owner != ownerA {
		t.Fatalf("expected owner %+v, got %+v", ownerA, got.Owner)
	}
	if !got.CreatedAt.Equal(ts) || !got.UpdatedAt.Equal(ts) {
		t.Fatalf("expected timestamps %v, got created=%v updated=%v", ts, got.CreatedAt, got.UpdatedAt)
	}

	// player_name is case-sensitive (COLLATE BINARY).
	if _, err := svc.Find(ctx, "main", "steve"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND for lowercase steve, got %v", err)
	}

	// Add whitelist-only player (Owner == nil, zero timestamps).
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Alex", UUID: "550e8400-e29b-41d4-a716-446655440002", IdentityMode: "online"},
	}); err != nil {
		t.Fatalf("Add Alex: %v", err)
	}
	alex, err := svc.Find(ctx, "main", "Alex")
	if err != nil {
		t.Fatalf("Find Alex: %v", err)
	}
	if alex.Owner != nil {
		t.Fatalf("expected nil owner for whitelist-only player, got %+v", alex.Owner)
	}
	if alex.CreatedAt.IsZero() || alex.UpdatedAt.IsZero() || alex.CreatedAt.Location() != time.UTC {
		t.Fatalf("expected auto-populated UTC timestamps, got created=%v updated=%v", alex.CreatedAt, alex.UpdatedAt)
	}

	// Add second player for ownerA, one for ownerADiscord (same ID, different platform/scope), and one in another network.
	for _, rec := range []Record{
		{NetworkID: "main", Player: bridge.Player{Name: "Zed", UUID: "550e8400-e29b-41d4-a716-446655440003", IdentityMode: "online"}, Owner: &ownerA},
		{NetworkID: "main", Player: bridge.Player{Name: "Bob", UUID: "550e8400-e29b-41d4-a716-446655440004", IdentityMode: "online"}, Owner: &ownerADiscord},
		{NetworkID: "other", Player: bridge.Player{Name: "Steve", UUID: lowerUUID, IdentityMode: "online"}, Owner: &ownerA},
	} {
		if err := svc.Add(ctx, rec); err != nil {
			t.Fatalf("Add %s/%s: %v", rec.NetworkID, rec.Player.Name, err)
		}
	}

	// List pagination validation.
	for _, bad := range []struct {
		limit, offset int
	}{
		{0, 0},
		{-1, 0},
		{1001, 0},
		{10, -1},
	} {
		if _, err := svc.List(ctx, "main", nil, bad.limit, bad.offset); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for limit=%d offset=%d, got %v", bad.limit, bad.offset, err)
		}
	}

	// List invalid owner validation.
	if _, err := svc.List(ctx, "main", &adapter.Identity{Platform: "qq", Scope: "", ID: "1"}, 10, 0); err == nil {
		t.Fatal("expected error for invalid owner filter in List")
	}

	// List all in "main": alphabetical order Alex, Bob, Steve, Zed.
	page1, err := svc.List(ctx, "main", nil, 2, 0)
	if err != nil {
		t.Fatalf("List page1: %v", err)
	}
	if len(page1) != 2 || page1[0].Player.Name != "Alex" || page1[1].Player.Name != "Bob" {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	page2, err := svc.List(ctx, "main", nil, 2, 2)
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if len(page2) != 2 || page2[0].Player.Name != "Steve" || page2[1].Player.Name != "Zed" {
		t.Fatalf("unexpected page2: %+v", page2)
	}
	emptyPage, err := svc.List(ctx, "main", nil, 10, 10)
	if err != nil || emptyPage == nil || len(emptyPage) != 0 {
		t.Fatalf("expected non-nil empty slice past end, got %#v (err=%v)", emptyPage, err)
	}

	// List filtered by ownerA: only Steve and Zed (not Alex, not Bob, not other/Steve).
	ownerAList, err := svc.List(ctx, "main", &ownerA, 10, 0)
	if err != nil {
		t.Fatalf("List ownerA: %v", err)
	}
	if len(ownerAList) != 2 || ownerAList[0].Player.Name != "Steve" || ownerAList[1].Player.Name != "Zed" {
		t.Fatalf("unexpected ownerA list: %+v", ownerAList)
	}

	// Remove error cases.
	revBefore := mustRevision(t, ctx, db)
	if _, err := svc.Remove(ctx, "main", "Missing", nil); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND on Remove missing, got %v", err)
	}
	if _, err := svc.Remove(ctx, "main", "Steve", &ownerB); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN when ownerB removes Steve, got %v", err)
	}
	if _, err := svc.Remove(ctx, "main", "Steve", &ownerADiscord); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN when cross-platform identity removes Steve, got %v", err)
	}
	if _, err := svc.Remove(ctx, "main", "Alex", &ownerA); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN when non-nil owner removes whitelist-only Alex, got %v", err)
	}
	if mustRevision(t, ctx, db) != revBefore {
		t.Fatal("failed Remove must not bump revision")
	}

	// Remove by matching owner succeeds and removes bind_codes too.
	if _, err := db.ExecContext(ctx, `INSERT INTO bind_codes(network_id,player_name,player_uuid,identity_mode,code_hash,salt,expires_at,attempts) VALUES('main','Steve',?,?,?,'salt',?,0)`,
		lowerUUID, "online", []byte("h"), time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatalf("seed bind_code: %v", err)
	}
	removed, err := svc.Remove(ctx, "main", "Steve", &ownerA)
	if err != nil {
		t.Fatalf("Remove Steve by ownerA: %v", err)
	}
	if removed.Player.Name != "Steve" || removed.Owner == nil || *removed.Owner != ownerA {
		t.Fatalf("unexpected removed record: %+v", removed)
	}
	if _, err := svc.Find(ctx, "main", "Steve"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected Steve deleted after Remove, got %v", err)
	}
	var codeCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bind_codes WHERE network_id='main' AND player_name='Steve'").Scan(&codeCount); err != nil || codeCount != 0 {
		t.Fatalf("expected bind_codes deleted on Remove, count=%d err=%v", codeCount, err)
	}
	if mustRevision(t, ctx, db) != revBefore+1 {
		t.Fatalf("expected revision %d after Remove, got %d", revBefore+1, mustRevision(t, ctx, db))
	}

	// Admin (owner == nil) can remove both whitelist-only and bound players.
	if _, err := svc.Remove(ctx, "main", "Alex", nil); err != nil {
		t.Fatalf("admin Remove Alex: %v", err)
	}
	if _, err := svc.Remove(ctx, "main", "Zed", nil); err != nil {
		t.Fatalf("admin Remove Zed: %v", err)
	}
}

func TestInsertConstraintsAndLimits(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	settings := defaultBindingSettings()
	settings.MaxPlayersPerIdentity = 2
	svc := New(db, settings)

	owner := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "20001"}
	sharedUUID := "550e8400-e29b-41d4-a716-4466554400aa"

	// Invalid NetworkID.
	for _, badNet := range []string{"", " main", "bad\x00net", strings.Repeat("n", 257)} {
		err := svc.Add(ctx, Record{
			NetworkID: badNet,
			Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		})
		if !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for network %q, got %v", badNet, err)
		}
	}

	// Invalid Owner.
	err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Owner:     &adapter.Identity{Platform: "qq.numeric", Scope: " global", ID: "123"},
	})
	if !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for invalid owner, got %v", err)
	}

	// Insert whitelist-only player, then reject duplicate name even with Owner set.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "WhitelistOne", UUID: sharedUUID, IdentityMode: "online"},
	}); err != nil {
		t.Fatalf("Add WhitelistOne: %v", err)
	}
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "WhitelistOne", UUID: sharedUUID, IdentityMode: "online"},
		Owner:     &owner,
	}); !fault.Is(err, "ALREADY_BOUND") {
		t.Fatalf("expected ALREADY_BOUND for duplicate player name, got %v", err)
	}

	// UUID conflict across different player names in online/forwarded mode within same network.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Imposter", UUID: strings.ToUpper(sharedUUID), IdentityMode: "online"},
		Owner:     &owner,
	}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT for duplicate non-offline UUID, got %v", err)
	}

	// Same UUID in offline mode for two distinct player names is permitted.
	for _, name := range []string{"Off1", "Off2"} {
		if err := svc.Add(ctx, Record{
			NetworkID: "offline_net",
			Player:    bridge.Player{Name: name, UUID: sharedUUID, IdentityMode: "offline"},
			Owner:     &owner,
		}); err != nil {
			t.Fatalf("expected offline shared UUID allowed for %s: %v", name, err)
		}
	}

	// MaxPlayersPerIdentity cap (2) reached in offline_net for owner; 3rd fails with BINDING_LIMIT.
	if err := svc.Add(ctx, Record{
		NetworkID: "offline_net",
		Player:    bridge.Player{Name: "Off3", IdentityMode: "offline"},
		Owner:     &owner,
	}); !fault.Is(err, "BINDING_LIMIT") {
		t.Fatalf("expected BINDING_LIMIT on 3rd player for same owner, got %v", err)
	}

	// Same owner can still bind in a different network; whitelist-only is not capped.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "Main1", UUID: "550e8400-e29b-41d4-a716-4466554400bb", IdentityMode: "online"},
		Owner:     &owner,
	}); err != nil {
		t.Fatalf("expected independent quota in main network, got %v", err)
	}
	if err := svc.Add(ctx, Record{
		NetworkID: "offline_net",
		Player:    bridge.Player{Name: "OffWhitelist", IdentityMode: "offline"},
	}); err != nil {
		t.Fatalf("expected whitelist-only exempt from owner quota, got %v", err)
	}

	// maxPlayers <= 0 via direct Insert rejects bound records immediately.
	if err := Insert(ctx, db, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "ZeroCap", IdentityMode: "offline"},
		Owner:     &owner,
	}, 0); !fault.Is(err, "BINDING_LIMIT") {
		t.Fatalf("expected BINDING_LIMIT when maxPlayers=0, got %v", err)
	}
}

func TestAuthorizeFlows(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	settings := defaultBindingSettings()
	svc := New(db, settings)

	onlineNode := config.Node{
		ID:           "node-online",
		NetworkID:    "main",
		ServerID:     "survival",
		IdentityMode: "online",
		LoginGate:    true,
	}
	offlineNode := config.Node{
		ID:           "node-offline",
		NetworkID:    "offnet",
		ServerID:     "creative",
		IdentityMode: "offline",
		LoginGate:    true,
	}
	openGateNode := config.Node{
		ID:           "node-open",
		NetworkID:    "main",
		ServerID:     "lobby",
		IdentityMode: "online",
		LoginGate:    false,
	}

	uuid1 := "550e8400-e29b-41d4-a716-446655440010"
	uuid2 := "550e8400-e29b-41d4-a716-446655440020"

	// Invalid player rejected before gate bypass.
	if _, err := svc.Authorize(ctx, openGateNode, bridge.Player{Name: "", IdentityMode: "online", UUID: uuid1}); !fault.Is(err, "INVALID_PLAYER") {
		t.Fatalf("expected INVALID_PLAYER, got %v", err)
	}

	// Mode mismatch and missing UUID for online mode rejected even when LoginGate=false or Enabled=false.
	disabledSvc := New(db, config.Binding{Enabled: false, CodeTTLSeconds: 300, MaxAttempts: 3, AttemptWindowSeconds: 600, MaxPlayersPerIdentity: 3})
	if _, err := disabledSvc.Authorize(ctx, openGateNode, bridge.Player{Name: "Steve", IdentityMode: "offline"}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT for mode mismatch, got %v", err)
	}
	if _, err := disabledSvc.Authorize(ctx, openGateNode, bridge.Player{Name: "Steve", IdentityMode: "online"}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT for online player missing UUID, got %v", err)
	}

	// Bypass when Enabled=false or LoginGate=false.
	dec, err := disabledSvc.Authorize(ctx, onlineNode, bridge.Player{Name: "Unbound", UUID: uuid1, IdentityMode: "online"})
	if err != nil || !dec.Allowed || dec.Code != "" {
		t.Fatalf("expected Allowed=true when binding disabled, got %+v (err=%v)", dec, err)
	}
	dec, err = svc.Authorize(ctx, openGateNode, bridge.Player{Name: "Unbound", UUID: uuid1, IdentityMode: "online"})
	if err != nil || !dec.Allowed || dec.Code != "" {
		t.Fatalf("expected Allowed=true when LoginGate=false, got %+v (err=%v)", dec, err)
	}

	// Whitelisted player with matching UUID (uppercase in request) is allowed.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "BoundPlayer", UUID: uuid1, IdentityMode: "online"},
	}); err != nil {
		t.Fatalf("Add BoundPlayer: %v", err)
	}
	dec, err = svc.Authorize(ctx, onlineNode, bridge.Player{Name: "BoundPlayer", UUID: strings.ToUpper(uuid1), IdentityMode: "online"})
	if err != nil || !dec.Allowed {
		t.Fatalf("expected BoundPlayer allowed, got %+v (err=%v)", dec, err)
	}

	// Stored UUID mismatch rejected.
	if _, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "BoundPlayer", UUID: uuid2, IdentityMode: "online"}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on UUID mismatch, got %v", err)
	}

	// Stored binding with mismatched IdentityMode rejected.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "LegacyOffline", IdentityMode: "offline"},
	}); err != nil {
		t.Fatalf("Add LegacyOffline: %v", err)
	}
	if _, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "LegacyOffline", UUID: uuid2, IdentityMode: "online"}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT when stored IdentityMode differs from node, got %v", err)
	}

	// Backfill empty UUID on login when allowed and UUID is unique.
	if err := svc.Add(ctx, Record{
		NetworkID: "main",
		Player:    bridge.Player{Name: "NoUUIDYet", IdentityMode: "online"},
	}); err != nil {
		t.Fatalf("Add NoUUIDYet: %v", err)
	}
	revBefore := mustRevision(t, ctx, db)
	// First verify conflict check: trying to backfill uuid1 (already owned by BoundPlayer) fails.
	if _, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "NoUUIDYet", UUID: uuid1, IdentityMode: "online"}); !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT backfilling already-bound UUID, got %v", err)
	}
	if mustRevision(t, ctx, db) != revBefore {
		t.Fatal("failed backfill must not bump revision")
	}
	// Backfill unique uuid2 succeeds, persists lowercased UUID, and bumps revision.
	dec, err = svc.Authorize(ctx, onlineNode, bridge.Player{Name: "NoUUIDYet", UUID: strings.ToUpper(uuid2), IdentityMode: "online"})
	if err != nil || !dec.Allowed {
		t.Fatalf("expected backfill Authorize to allow, got %+v (err=%v)", dec, err)
	}
	if mustRevision(t, ctx, db) != revBefore+1 {
		t.Fatalf("expected revision bumped after backfill, got %d", mustRevision(t, ctx, db))
	}
	updated, err := svc.Find(ctx, "main", "NoUUIDYet")
	if err != nil || updated.Player.UUID != uuid2 {
		t.Fatalf("expected lowercased UUID %s persisted, got %+v (err=%v)", uuid2, updated, err)
	}

	// Offline mode allows login without UUID and also allows shared UUID backfill.
	if err := svc.Add(ctx, Record{
		NetworkID: "offnet",
		Player:    bridge.Player{Name: "OffA", UUID: uuid1, IdentityMode: "offline"},
	}); err != nil {
		t.Fatalf("Add OffA: %v", err)
	}
	if err := svc.Add(ctx, Record{
		NetworkID: "offnet",
		Player:    bridge.Player{Name: "OffB", IdentityMode: "offline"},
	}); err != nil {
		t.Fatalf("Add OffB: %v", err)
	}
	if dec, err := svc.Authorize(ctx, offlineNode, bridge.Player{Name: "OffB", UUID: uuid1, IdentityMode: "offline"}); err != nil || !dec.Allowed {
		t.Fatalf("expected offline shared UUID backfill allowed, got %+v (err=%v)", dec, err)
	}

	// Unbound player triggers code issuance and caching.
	uuidNew := "550e8400-e29b-41d4-a716-446655440099"
	first, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("Authorize Newcomer: %v", err)
	}
	if first.Allowed || len(first.Code) != 8 || first.ExpiresAt == nil || first.Reason == "" {
		t.Fatalf("unexpected code issuance decision: %+v", first)
	}
	for i := 0; i < len(first.Code); i++ {
		if first.Code[i] < '0' || first.Code[i] > '9' {
			t.Fatalf("expected 8-digit numeric code, got %q", first.Code)
		}
	}

	// Verify DB stores salted SHA-256 digest rather than plaintext code.
	var storedHash []byte
	var storedSalt string
	if err := db.QueryRowContext(ctx, "SELECT code_hash, salt FROM bind_codes WHERE network_id='main' AND player_name='Newcomer'").Scan(&storedHash, &storedSalt); err != nil {
		t.Fatalf("query bind_codes: %v", err)
	}
	if string(storedHash) == first.Code || subtle.ConstantTimeCompare(storedHash, digest(storedSalt, first.Code)) != 1 {
		t.Fatal("stored bind_codes hash did not match salted SHA-256 digest")
	}

	// Repeating Authorize before expiry returns the cached code.
	second, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("second Authorize Newcomer: %v", err)
	}
	if second.Code != first.Code || !second.ExpiresAt.Equal(*first.ExpiresAt) {
		t.Fatalf("expected cached code %q (%v), got %q (%v)", first.Code, first.ExpiresAt, second.Code, second.ExpiresAt)
	}

	// Add then Remove invalidates bind_codes so next Authorize issues a fresh code (cache must not serve deleted DB row).
	if err := svc.Add(ctx, Record{NetworkID: "main", Player: bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"}}); err != nil {
		t.Fatalf("Add Newcomer: %v", err)
	}
	if _, err := svc.Remove(ctx, "main", "Newcomer", nil); err != nil {
		t.Fatalf("Remove Newcomer: %v", err)
	}
	// Put an unrelated expired entry in svc.codes to exercise expired-cache pruning too.
	svc.mu.Lock()
	svc.codes["main\x1fExpiredDummy"] = cachedCode{expires: time.Now().UTC().Add(-time.Second)}
	svc.mu.Unlock()

	third, err := svc.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("third Authorize Newcomer: %v", err)
	}
	if third.Allowed || len(third.Code) != 8 {
		t.Fatalf("expected fresh code after Remove, got %+v", third)
	}
	svc.mu.Lock()
	_, dummyStillPresent := svc.codes["main\x1fExpiredDummy"]
	svc.mu.Unlock()
	if dummyStillPresent {
		t.Fatal("expected expired entry pruned from s.codes")
	}

	// Fresh Service instance without cache preserves existing attempts and refreshes code when attempts < MaxAttempts.
	if _, err := db.ExecContext(ctx, "UPDATE bind_codes SET attempts=2 WHERE network_id='main' AND player_name='Newcomer'"); err != nil {
		t.Fatalf("set attempts=2: %v", err)
	}
	svc2 := New(db, settings)
	refreshed, err := svc2.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("svc2 Authorize Newcomer: %v", err)
	}
	var attemptsAfter int
	if err := db.QueryRowContext(ctx, "SELECT attempts FROM bind_codes WHERE network_id='main' AND player_name='Newcomer'").Scan(&attemptsAfter); err != nil {
		t.Fatalf("query attempts: %v", err)
	}
	if attemptsAfter != 2 {
		t.Fatalf("expected unexpired attempts=2 preserved, got %d", attemptsAfter)
	}

	// When attempts >= MaxAttempts and unexpired, Authorize returns RATE_LIMITED.
	if _, err := db.ExecContext(ctx, "UPDATE bind_codes SET attempts=? WHERE network_id='main' AND player_name='Newcomer'", settings.MaxAttempts); err != nil {
		t.Fatalf("set attempts=MaxAttempts: %v", err)
	}
	if _, err := svc2.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"}); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected RATE_LIMITED when bind_codes attempts >= MaxAttempts, got %v", err)
	}

	// Once expired, attempts reset to 0 and Authorize issues a new code.
	if _, err := db.ExecContext(ctx, "UPDATE bind_codes SET expires_at=? WHERE network_id='main' AND player_name='Newcomer'", time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatalf("backdate bind_codes: %v", err)
	}
	afterExpiry, err := svc2.Authorize(ctx, onlineNode, bridge.Player{Name: "Newcomer", UUID: uuidNew, IdentityMode: "online"})
	if err != nil || len(afterExpiry.Code) != 8 {
		t.Fatalf("expected new code after expiry, got %+v (err=%v)", afterExpiry, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT attempts FROM bind_codes WHERE network_id='main' AND player_name='Newcomer'").Scan(&attemptsAfter); err != nil || attemptsAfter != 0 {
		t.Fatalf("expected attempts reset to 0 after expiry, got %d (err=%v)", attemptsAfter, err)
	}
	_ = refreshed

	// Concurrent bind inserted before issue() returns RETRY_LOGIN.
	if _, err := svc2.issue(ctx, "main", bridge.Player{Name: "BoundPlayer", UUID: uuid1, IdentityMode: "online"}); !fault.Is(err, "RETRY_LOGIN") {
		t.Fatalf("expected RETRY_LOGIN when binding already exists in issue(), got %v", err)
	}

	// Cache capacity limit (10000) triggers BUSY.
	svcBusy := New(db, settings)
	future := time.Now().UTC().Add(time.Hour)
	svcBusy.mu.Lock()
	for i := 0; i < 10000; i++ {
		svcBusy.codes[fmt.Sprintf("main\x1fp%d", i)] = cachedCode{expires: future}
	}
	svcBusy.mu.Unlock()
	if _, err := svcBusy.Authorize(ctx, onlineNode, bridge.Player{Name: "BusyPlayer", UUID: "550e8400-e29b-41d4-a716-4466554400aa", IdentityMode: "online"}); !fault.Is(err, "BUSY") {
		t.Fatalf("expected BUSY when s.codes reaches 10000, got %v", err)
	}
}

func TestRedeemFlowsAndThrottling(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	settings := defaultBindingSettings()
	settings.MaxAttempts = 2
	settings.MaxPlayersPerIdentity = 1
	svc := New(db, settings)

	owner1 := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30001"}
	owner2 := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30002"}
	node := config.Node{
		ID:           "node-1",
		NetworkID:    "main",
		ServerID:     "survival",
		IdentityMode: "online",
		LoginGate:    true,
	}

	// Input validation rejects before touching bind_attempts.
	if _, err := svc.Redeem(ctx, "main", "Steve", "12345678", adapter.Identity{Platform: "qq"}); !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for invalid owner, got %v", err)
	}
	for _, tc := range []struct {
		name, code string
	}{
		{"", "12345678"},
		{strings.Repeat("a", 257), "12345678"},
		{"Steve", strings.Repeat("1", 65)},
	} {
		if _, err := svc.Redeem(ctx, "main", tc.name, tc.code, owner1); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for name=%q codeLen=%d, got %v", tc.name, len(tc.code), err)
		}
	}

	// Missing code returns INVALID_CODE.
	if _, err := svc.Redeem(ctx, "main", "Ghost", "00000000", owner1); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE for missing code, got %v", err)
	}

	// Issue a code for Alice.
	aliceUUID := "550e8400-e29b-41d4-a716-446655440101"
	dec, err := svc.Authorize(ctx, node, bridge.Player{Name: "Alice", UUID: strings.ToUpper(aliceUUID), IdentityMode: "online"})
	if err != nil {
		t.Fatalf("Authorize Alice: %v", err)
	}

	// One wrong attempt by owner1 (total attempts for owner1 = 2 <= MaxAttempts=2, bind_codes.attempts = 1).
	if _, err := svc.Redeem(ctx, "main", "Alice", "99999999", owner1); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE for wrong code, got %v", err)
	}
	// Now owner1 has 2 attempts; a 3rd attempt even with the valid code is RATE_LIMITED.
	if _, err := svc.Redeem(ctx, "main", "Alice", dec.Code, owner1); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected RATE_LIMITED for owner1 on 3rd attempt, got %v", err)
	}

	// Reset owner1 throttle window by expiring bind_attempts row in DB.
	if _, err := db.ExecContext(ctx, "UPDATE bind_attempts SET expires_at=? WHERE network_id='main' AND actor_key=?", time.Now().Add(-time.Second).UnixMilli(), owner1.Key()); err != nil {
		t.Fatalf("expire bind_attempts: %v", err)
	}

	// owner1 now succeeds with Alice's valid code; both bind_codes and bind_attempts are cleared and revision bumped.
	revBefore := mustRevision(t, ctx, db)
	rec, err := svc.Redeem(ctx, "main", "Alice", dec.Code, owner1)
	if err != nil {
		t.Fatalf("Redeem Alice: %v", err)
	}
	if rec.Player.Name != "Alice" || rec.Player.UUID != aliceUUID || rec.Owner == nil || *rec.Owner != owner1 {
		t.Fatalf("unexpected redeemed record: %+v", rec)
	}
	if mustRevision(t, ctx, db) != revBefore+1 {
		t.Fatalf("expected revision bumped on Redeem, got %d", mustRevision(t, ctx, db))
	}
	var cnt int
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bind_codes WHERE network_id='main' AND player_name='Alice'").Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected bind_codes cleared on Redeem, got %d", cnt)
	}
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bind_attempts WHERE network_id='main' AND actor_key=?", owner1.Key()).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected bind_attempts cleared on Redeem, got %d", cnt)
	}
	svc.mu.Lock()
	_, stillCached := svc.codes["main\x1fAlice"]
	svc.mu.Unlock()
	if stillCached {
		t.Fatal("expected s.codes entry deleted on Redeem")
	}
	if after, err := svc.Authorize(ctx, node, bridge.Player{Name: "Alice", UUID: aliceUUID, IdentityMode: "online"}); err != nil || !after.Allowed {
		t.Fatalf("expected Alice allowed after Redeem, got %+v (err=%v)", after, err)
	}

	// BINDING_LIMIT inside Redeem commits bind_attempts and preserves bind_codes.
	bobUUID := "550e8400-e29b-41d4-a716-446655440102"
	bobDec, err := svc.Authorize(ctx, node, bridge.Player{Name: "Bob", UUID: bobUUID, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("Authorize Bob: %v", err)
	}
	if _, err := svc.Redeem(ctx, "main", "Bob", bobDec.Code, owner1); !fault.Is(err, "BINDING_LIMIT") {
		t.Fatalf("expected BINDING_LIMIT when owner1 exceeds MaxPlayersPerIdentity, got %v", err)
	}
	var bobAttempts, bobCodes int
	_ = db.QueryRowContext(ctx, "SELECT attempts FROM bind_attempts WHERE network_id='main' AND actor_key=?", owner1.Key()).Scan(&bobAttempts)
	_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bind_codes WHERE network_id='main' AND player_name='Bob'").Scan(&bobCodes)
	if bobAttempts != 1 || bobCodes != 1 {
		t.Fatalf("expected bind_attempts=1 and bind_codes preserved on non-INTERNAL Insert failure, got attempts=%d codes=%d", bobAttempts, bobCodes)
	}

	// Exhausting bind_codes.attempts (2 wrong attempts by different actors) invalidates code even for a fresh actor.
	if _, err := svc.Redeem(ctx, "main", "Bob", "11111111", owner2); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE on 1st wrong Bob code, got %v", err)
	}
	if _, err := svc.Redeem(ctx, "main", "Bob", "22222222", owner2); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE on 2nd wrong Bob code, got %v", err)
	}
	owner3 := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "30003"}
	if _, err := svc.Redeem(ctx, "main", "Bob", bobDec.Code, owner3); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE for owner3 once bind_codes.attempts reached MaxAttempts, got %v", err)
	}

	// Expired bind_codes entry fails with INVALID_CODE even if code matches.
	carlUUID := "550e8400-e29b-41d4-a716-446655440103"
	carlDec, err := svc.Authorize(ctx, node, bridge.Player{Name: "Carl", UUID: carlUUID, IdentityMode: "online"})
	if err != nil {
		t.Fatalf("Authorize Carl: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE bind_codes SET expires_at=? WHERE network_id='main' AND player_name='Carl'", time.Now().Add(-time.Second).UnixMilli()); err != nil {
		t.Fatalf("expire Carl code: %v", err)
	}
	if _, err := svc.Redeem(ctx, "main", "Carl", carlDec.Code, owner3); !fault.Is(err, "INVALID_CODE") {
		t.Fatalf("expected INVALID_CODE for expired code, got %v", err)
	}

	// Check storage.Revision helper matches store Revision.
	rev, err := storage.Revision(ctx, db)
	if err != nil || rev != mustRevision(t, ctx, db) {
		t.Fatalf("storage.Revision mismatch: %d vs %d (err=%v)", rev, mustRevision(t, ctx, db), err)
	}
}
