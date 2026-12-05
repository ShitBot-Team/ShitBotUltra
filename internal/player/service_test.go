package player

import (
	"context"
	"encoding/json"
	"fmt"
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

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func makeEnvelope(t *testing.T, typ, msgID, bootID string, payload any) bridge.Envelope {
	t.Helper()
	var raw json.RawMessage
	switch p := payload.(type) {
	case json.RawMessage:
		raw = p
	default:
		raw = mustJSON(t, p)
	}
	return bridge.Envelope{
		ProtocolVersion: bridge.Version,
		Kind:            "event",
		Type:            typ,
		MessageID:       msgID,
		BootID:          bootID,
		Payload:         raw,
	}
}

func TestApplyValidationAndAuthority(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db)

	authNode := config.Node{
		ID:               "node-auth",
		NetworkID:        "main",
		ServerID:         "survival",
		IdentityMode:     "online",
		SessionAuthority: true,
	}
	nonAuthNode := authNode
	nonAuthNode.SessionAuthority = false

	validUUID := "550e8400-e29b-41d4-a716-446655440001"
	validPlayer := bridge.Player{Name: "Steve", UUID: validUUID, IdentityMode: "online"}

	// Non-authority node rejected.
	err := svc.Apply(ctx, nonAuthNode, makeEnvelope(t, "player.joined", "m1", "boot-1", bridge.PlayerEvent{Player: validPlayer}))
	if !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN for non-authority node, got %v", err)
	}

	// Unsupported event type.
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "player.kicked", "m2", "boot-1", bridge.PlayerEvent{Player: validPlayer}))
	if !fault.Is(err, "UNSUPPORTED_EVENT") {
		t.Fatalf("expected UNSUPPORTED_EVENT, got %v", err)
	}

	// Invalid JSON payloads.
	for _, typ := range []string{"players.snapshot", "player.joined", "player.left"} {
		err = svc.Apply(ctx, authNode, makeEnvelope(t, typ, "bad-json-"+typ, "boot-1", json.RawMessage(`{invalid`)))
		if !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for invalid JSON in %s, got %v", typ, err)
		}
	}

	// Snapshot exceeding 10000 players rejected.
	tooMany := make([]bridge.Player, 10001)
	for i := range tooMany {
		tooMany[i] = bridge.Player{Name: fmt.Sprintf("P%d", i), UUID: validUUID, IdentityMode: "online"}
	}
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "players.snapshot", "m-big", "boot-1", bridge.OnlineSnapshot{Players: tooMany}))
	if !fault.Is(err, "INVALID_INPUT") {
		t.Fatalf("expected INVALID_INPUT for >10000 snapshot players, got %v", err)
	}

	// Invalid player inside payload.
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "player.joined", "m-badplayer", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: " Bad ", UUID: validUUID, IdentityMode: "online"},
	}))
	if !fault.Is(err, "INVALID_PLAYER") {
		t.Fatalf("expected INVALID_PLAYER, got %v", err)
	}

	// Identity mode mismatch with node.
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "player.joined", "m-reuse", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", IdentityMode: "offline"},
	}))
	if !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on mode mismatch, got %v", err)
	}

	// Online mode requires non-empty UUID.
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "player.joined", "m-nouuid", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", IdentityMode: "online"},
	}))
	if !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on empty UUID in online mode, got %v", err)
	}

	// Duplicate player name inside snapshot rejected.
	err = svc.Apply(ctx, authNode, makeEnvelope(t, "players.snapshot", "m-dup", "boot-1", bridge.OnlineSnapshot{
		Players: []bridge.Player{validPlayer, validPlayer},
	}))
	if !fault.Is(err, "IDENTITY_CONFLICT") {
		t.Fatalf("expected IDENTITY_CONFLICT on duplicate player in snapshot, got %v", err)
	}

	// Validation failure must NOT claim MessageID, so reusing "m-reuse" with valid payload succeeds.
	if err := svc.Apply(ctx, authNode, makeEnvelope(t, "player.joined", "m-reuse", "boot-1", bridge.PlayerEvent{Player: validPlayer})); err != nil {
		t.Fatalf("expected unconsumed MessageID after prior validation error to succeed, got %v", err)
	}
}

func TestApplyJoinLeftSnapshotAndDeduplication(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db)

	node := config.Node{
		ID:               "node-1",
		NetworkID:        "main",
		ServerID:         "survival",
		IdentityMode:     "online",
		SessionAuthority: true,
	}
	otherNetNode := config.Node{
		ID:               "node-2",
		NetworkID:        "creative",
		ServerID:         "creative",
		IdentityMode:     "offline",
		SessionAuthority: true,
	}

	steveUUID := "550e8400-e29b-41d4-a716-446655440010"
	alexUUID := "550e8400-e29b-41d4-a716-446655440020"
	carlUUID := "550e8400-e29b-41d4-a716-446655440030"

	// Join Steve with uppercase UUID -> normalized to lowercase.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.joined", "msg-1", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: strings.ToUpper(steveUUID), IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("player.joined Steve: %v", err)
	}

	// Backdate Steve's session_started_at and last_seen_at deterministically by 25 seconds.
	origStart := time.Now().UTC().Add(-25 * time.Second).UnixMilli()
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=? WHERE network_id='main' AND player_name='Steve'", origStart, origStart); err != nil {
		t.Fatalf("backdate Steve: %v", err)
	}

	// Duplicate MessageID on same (node.ID, boot-1) is ignored (session_started_at remains origStart).
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.left", "msg-1", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("duplicate msg-1: %v", err)
	}
	prof, err := svc.Get(ctx, "main", "Steve")
	if err != nil || !prof.Online || prof.Player.UUID != steveUUID {
		t.Fatalf("expected Steve still online after deduplicated msg-1, got %+v (err=%v)", prof, err)
	}

	// Repeated player.joined while already online preserves existing session_started_at.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.joined", "msg-2", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("second player.joined Steve: %v", err)
	}
	var currentStart int64
	if err := db.QueryRowContext(ctx, "SELECT session_started_at FROM player_stats WHERE network_id='main' AND player_name='Steve'").Scan(&currentStart); err != nil || currentStart != origStart {
		t.Fatalf("expected session_started_at preserved (%d), got %d (err=%v)", origStart, currentStart, err)
	}

	// player.left with mismatched boot_id or node_id does NOT close active session.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.left", "msg-wrong-boot", "boot-old", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("player.left wrong boot: %v", err)
	}
	if p, err := svc.Get(ctx, "main", "Steve"); err != nil || !p.Online {
		t.Fatalf("expected Steve still online after wrong boot_id left, got %+v (err=%v)", p, err)
	}

	// player.left with matching node and boot closes session and records exact (last_seen_at - origStart)/1000 seconds.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.left", "msg-3", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("player.left Steve: %v", err)
	}
	leftProf, err := svc.Get(ctx, "main", "Steve")
	if err != nil || leftProf.Online {
		t.Fatalf("expected Steve offline after player.left, got %+v (err=%v)", leftProf, err)
	}
	expectedSecs := (leftProf.LastSeenAt.UnixMilli() - origStart) / 1000
	if leftProf.TotalSeconds != expectedSecs || expectedSecs < 25 {
		t.Fatalf("expected TotalSeconds=%d (>=25), got %d", expectedSecs, leftProf.TotalSeconds)
	}

	// player.left for already-offline or unknown player is a safe no-op.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.left", "msg-4", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("redundant player.left Steve: %v", err)
	}
	if afterRedundant, err := svc.Get(ctx, "main", "Steve"); err != nil || afterRedundant.TotalSeconds != expectedSecs {
		t.Fatalf("redundant player.left mutated TotalSeconds: %+v (err=%v)", afterRedundant, err)
	}

	// Re-joining Steve preserves accumulated total_seconds.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.joined", "msg-5", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Steve", UUID: steveUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("rejoin Steve: %v", err)
	}
	// Also join Alex on boot-1 and an offline player on otherNetNode.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "player.joined", "msg-6", "boot-1", bridge.PlayerEvent{
		Player: bridge.Player{Name: "Alex", UUID: alexUUID, IdentityMode: "online"},
	})); err != nil {
		t.Fatalf("join Alex: %v", err)
	}
	if err := svc.Apply(ctx, otherNetNode, makeEnvelope(t, "player.joined", "msg-other", "boot-other", bridge.PlayerEvent{
		Player: bridge.Player{Name: "OfflineUser", IdentityMode: "offline"},
	})); err != nil {
		t.Fatalf("join OfflineUser: %v", err)
	}

	// Give Steve and Alex deterministic past session_started_at and last_seen_at for snapshot close check.
	t0 := time.Now().UTC().Add(-40 * time.Second).UnixMilli()
	t1 := t0 + 12500 // 12 seconds elapsed
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=? WHERE network_id='main' AND player_name='Steve'", t0, t1); err != nil {
		t.Fatalf("set Steve times: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=? WHERE network_id='main' AND player_name='Alex'", t0, t1); err != nil {
		t.Fatalf("set Alex times: %v", err)
	}

	// Snapshot on same boot-1 containing Alex & Carl:
	// - Steve (absent) is closed and accumulates +12s onto expectedSecs
	// - Alex (present, same boot-1) keeps session_started_at = t0
	// - Carl (new) starts session
	// - OfflineUser (different network) is untouched
	if err := svc.Apply(ctx, node, makeEnvelope(t, "players.snapshot", "snap-1", "boot-1", bridge.OnlineSnapshot{
		Players: []bridge.Player{
			{Name: "Alex", UUID: alexUUID, IdentityMode: "online"},
			{Name: "Carl", UUID: carlUUID, IdentityMode: "online"},
		},
	})); err != nil {
		t.Fatalf("players.snapshot snap-1: %v", err)
	}
	steveAfterSnap, err := svc.Get(ctx, "main", "Steve")
	if err != nil || steveAfterSnap.Online || steveAfterSnap.TotalSeconds != expectedSecs+12 {
		t.Fatalf("expected Steve closed with total=%d, got %+v (err=%v)", expectedSecs+12, steveAfterSnap, err)
	}
	var alexStart int64
	if err := db.QueryRowContext(ctx, "SELECT session_started_at FROM player_stats WHERE network_id='main' AND player_name='Alex'").Scan(&alexStart); err != nil || alexStart != t0 {
		t.Fatalf("expected Alex session_started_at=%d preserved, got %d (err=%v)", t0, alexStart, err)
	}

	// Snapshot with a NEW boot-2 containing Alex:
	// - Alex had boot-1 so boot != e.BootID: closes old boot-1 session using last_seen_at and starts a fresh boot-2 session!
	// - Carl had boot-1 and is absent: closed!
	// First set Alex last_seen_at to t0 + 15000 (15s) and Carl to t0 + 7000 (7s).
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET last_seen_at=? WHERE network_id='main' AND player_name='Alex'", t0+15000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=? WHERE network_id='main' AND player_name='Carl'", t0, t0+7000); err != nil {
		t.Fatal(err)
	}
	// Note: reusing MessageID "snap-1" on "boot-2" must NOT be deduplicated since source includes boot_id.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "players.snapshot", "snap-1", "boot-2", bridge.OnlineSnapshot{
		Players: []bridge.Player{
			{Name: "Alex", UUID: alexUUID, IdentityMode: "online"},
		},
	})); err != nil {
		t.Fatalf("players.snapshot boot-2: %v", err)
	}
	var alexTotal int64
	var alexBoot string
	var alexNewStart int64
	if err := db.QueryRowContext(ctx, "SELECT total_seconds, boot_id, session_started_at FROM player_stats WHERE network_id='main' AND player_name='Alex'").Scan(&alexTotal, &alexBoot, &alexNewStart); err != nil {
		t.Fatal(err)
	}
	if alexTotal != 15 || alexBoot != "boot-2" || alexNewStart <= t0 {
		t.Fatalf("expected Alex closed old boot (+15s) and started fresh boot-2 session, got total=%d boot=%q start=%d", alexTotal, alexBoot, alexNewStart)
	}
	carlAfter, err := svc.Get(ctx, "main", "Carl")
	if err != nil || carlAfter.Online || carlAfter.TotalSeconds != 7 {
		t.Fatalf("expected Carl offline with TotalSeconds=7, got %+v (err=%v)", carlAfter, err)
	}

	// Empty snapshot on boot-2 closes Alex without affecting creative/OfflineUser.
	if err := svc.Apply(ctx, node, makeEnvelope(t, "players.snapshot", "snap-empty", "boot-2", bridge.OnlineSnapshot{Players: []bridge.Player{}})); err != nil {
		t.Fatalf("empty snapshot: %v", err)
	}
	alexFinal, err := svc.Get(ctx, "main", "Alex")
	if err != nil || alexFinal.Online {
		t.Fatalf("expected Alex offline after empty snapshot, got %+v (err=%v)", alexFinal, err)
	}
	otherProf, err := svc.Get(ctx, "creative", "OfflineUser")
	if err != nil || !otherProf.Online {
		t.Fatalf("expected creative/OfflineUser unaffected by main empty snapshot, got %+v (err=%v)", otherProf, err)
	}
}

func TestHeartbeatDisconnectAndRecover(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db)

	node1 := config.Node{ID: "n1", NetworkID: "main", ServerID: "s1", IdentityMode: "offline", SessionAuthority: true}
	node2 := config.Node{ID: "n2", NetworkID: "other", ServerID: "s2", IdentityMode: "offline", SessionAuthority: true}

	if err := svc.Apply(ctx, node1, makeEnvelope(t, "player.joined", "j1", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "P1", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, node1, makeEnvelope(t, "player.joined", "j2", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "P2", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, node2, makeEnvelope(t, "player.joined", "j3", "b2", bridge.PlayerEvent{Player: bridge.Player{Name: "P3", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}

	// Make P2 offline and seed fixed timestamps for P1, P2, P3.
	start := time.Now().UTC().Add(-30 * time.Second).UnixMilli()
	oldSeen := start + 5000
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=? WHERE player_name='P1'", start, oldSeen); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=NULL, last_seen_at=?, total_seconds=9 WHERE player_name='P2'", oldSeen); err != nil {
		t.Fatal(err)
	}
	// Give P3 last_seen_at < session_started_at to verify MAX(0, ...) clamping on Disconnect/Recover.
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET session_started_at=?, last_seen_at=?, total_seconds=4 WHERE player_name='P3'", start+10000, start+5000); err != nil {
		t.Fatal(err)
	}

	// Heartbeat on (n1, b1) updates only online P1, leaving offline P2 and (n2, b2) P3 untouched.
	if err := svc.Heartbeat(ctx, "n1", "b1"); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	var p1Seen, p2Seen, p3Seen int64
	_ = db.QueryRowContext(ctx, "SELECT last_seen_at FROM player_stats WHERE player_name='P1'").Scan(&p1Seen)
	_ = db.QueryRowContext(ctx, "SELECT last_seen_at FROM player_stats WHERE player_name='P2'").Scan(&p2Seen)
	_ = db.QueryRowContext(ctx, "SELECT last_seen_at FROM player_stats WHERE player_name='P3'").Scan(&p3Seen)
	if p1Seen <= oldSeen {
		t.Fatalf("expected P1 last_seen_at updated past %d, got %d", oldSeen, p1Seen)
	}
	if p2Seen != oldSeen {
		t.Fatalf("expected offline P2 last_seen_at unchanged (%d), got %d", oldSeen, p2Seen)
	}
	if p3Seen != start+5000 {
		t.Fatalf("expected other node P3 last_seen_at unchanged (%d), got %d", start+5000, p3Seen)
	}

	// Set P1 last_seen_at to exact start+20500 (20s elapsed) and Disconnect (n1, b1).
	if _, err := db.ExecContext(ctx, "UPDATE player_stats SET last_seen_at=? WHERE player_name='P1'", start+20500); err != nil {
		t.Fatal(err)
	}
	if err := svc.Disconnect(ctx, "n1", "b1"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	p1, err := svc.Get(ctx, "main", "P1")
	if err != nil || p1.Online || p1.TotalSeconds != 20 {
		t.Fatalf("expected P1 offline with TotalSeconds=20, got %+v (err=%v)", p1, err)
	}
	p3, err := svc.Get(ctx, "other", "P3")
	if err != nil || !p3.Online {
		t.Fatalf("expected P3 still online on n2, got %+v (err=%v)", p3, err)
	}

	// Recover closes remaining open sessions (P3) and clamps negative duration to 0 (keeping total_seconds=4).
	if err := svc.Recover(ctx); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p3After, err := svc.Get(ctx, "other", "P3")
	if err != nil || p3After.Online || p3After.TotalSeconds != 4 {
		t.Fatalf("expected P3 closed by Recover with clamped TotalSeconds=4, got %+v (err=%v)", p3After, err)
	}
	p2After, err := svc.Get(ctx, "main", "P2")
	if err != nil || p2After.Online || p2After.TotalSeconds != 9 {
		t.Fatalf("expected offline P2 unchanged by Recover, got %+v (err=%v)", p2After, err)
	}
}

func TestGetAndList(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db)

	// Missing player.
	if _, err := svc.Get(ctx, "main", "Nobody"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("expected NOT_FOUND, got %v", err)
	}

	// Pagination validation.
	for _, bad := range []struct{ limit, offset int }{
		{0, 0},
		{-5, 0},
		{1001, 0},
		{10, -1},
	} {
		if _, err := svc.List(ctx, "main", false, bad.limit, bad.offset); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for limit=%d offset=%d, got %v", bad.limit, bad.offset, err)
		}
	}

	// Empty network returns non-nil empty slice.
	empty, err := svc.List(ctx, "main", false, 10, 0)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty non-nil slice, got %#v (err=%v)", empty, err)
	}

	// Seed rows directly for deterministic timestamps.
	now := time.Now().UTC()
	seenMillis := now.Add(-5 * time.Second).Truncate(time.Millisecond).UnixMilli()
	startedMillis := now.Add(-15 * time.Second).UnixMilli()
	rows := []struct {
		net, name, uuid, mode, node, boot string
		total                             int64
		started                           any
	}{
		{"main", "Beta", "u2", "online", "n1", "b1", 100, nil},
		{"main", "Alpha", "u1", "online", "n1", "b1", 50, startedMillis},
		{"main", "Gamma", "u3", "online", "n1", "b1", 10, startedMillis},
		{"other", "Delta", "u4", "offline", "n2", "b2", 25, startedMillis},
	}
	for _, r := range rows {
		if _, err := db.ExecContext(ctx, `INSERT INTO player_stats(network_id,player_name,player_uuid,identity_mode,total_seconds,session_started_at,last_seen_at,node_id,boot_id) VALUES(?,?,?,?,?,?,?,?,?)`,
			r.net, r.name, r.uuid, r.mode, r.total, r.started, seenMillis, r.node, r.boot); err != nil {
			t.Fatalf("seed %s: %v", r.name, err)
		}
	}

	// Get offline player checks exact TotalSeconds & UTC LastSeenAt.
	beta, err := svc.Get(ctx, "main", "Beta")
	if err != nil {
		t.Fatalf("Get Beta: %v", err)
	}
	if beta.Online || beta.TotalSeconds != 100 || beta.NodeID != "n1" || beta.LastSeenAt.UnixMilli() != seenMillis || beta.LastSeenAt.Location() != time.UTC {
		t.Fatalf("unexpected Beta profile: %+v", beta)
	}

	// Get online player includes live elapsed time (~15s).
	alpha, err := svc.Get(ctx, "main", "Alpha")
	if err != nil {
		t.Fatalf("Get Alpha: %v", err)
	}
	if !alpha.Online || alpha.TotalSeconds < 65 || alpha.TotalSeconds > 68 {
		t.Fatalf("expected Alpha online with TotalSeconds in [65,68], got %+v", alpha)
	}

	// List all in main ordered by player_name: Alpha, Beta, Gamma.
	p1, err := svc.List(ctx, "main", false, 2, 0)
	if err != nil || len(p1) != 2 || p1[0].Player.Name != "Alpha" || p1[1].Player.Name != "Beta" {
		t.Fatalf("unexpected page1: %+v (err=%v)", p1, err)
	}
	p2, err := svc.List(ctx, "main", false, 2, 2)
	if err != nil || len(p2) != 1 || p2[0].Player.Name != "Gamma" {
		t.Fatalf("unexpected page2: %+v (err=%v)", p2, err)
	}

	// List onlineOnly=true excludes Beta and isolates other/Delta.
	online, err := svc.List(ctx, "main", true, 10, 0)
	if err != nil || len(online) != 2 || online[0].Player.Name != "Alpha" || online[1].Player.Name != "Gamma" {
		t.Fatalf("unexpected online list: %+v (err=%v)", online, err)
	}
	if !online[0].Online || online[0].TotalSeconds < 65 {
		t.Fatalf("expected live TotalSeconds computed in List for Alpha, got %+v", online[0])
	}
}

func TestSummary(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	svc := New(db)
	bindSvc := binding.New(db, config.Binding{
		Enabled:               true,
		CodeTTLSeconds:        300,
		MaxAttempts:           3,
		AttemptWindowSeconds:  600,
		MaxPlayersPerIdentity: 10,
	})

	// Empty DB returns empty non-nil map.
	empty, err := svc.Summary(ctx)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty non-nil summary map, got %#v (err=%v)", empty, err)
	}

	owner := adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "50001"}
	mainNode := config.Node{ID: "n-main", NetworkID: "main", ServerID: "s1", IdentityMode: "offline", SessionAuthority: true}
	sideNode := config.Node{ID: "n-side", NetworkID: "side", ServerID: "s2", IdentityMode: "offline", SessionAuthority: true}

	// Network "main":
	// 1. BoundOnly (bound, never joined)
	// 2. BoundOffline (bound, joined & left)
	// 3. BoundOnline (bound, currently online)
	// 4. WhiteOnlyNever (whitelist-only, never joined)
	// 5. WhiteOnlyOnline (whitelist-only, currently online)
	// 6. UnlistedOnline (no binding, currently online)
	// 7. UnlistedOffline (no binding, joined & left)
	for _, rec := range []binding.Record{
		{NetworkID: "main", Player: bridge.Player{Name: "BoundOnly", IdentityMode: "offline"}, Owner: &owner},
		{NetworkID: "main", Player: bridge.Player{Name: "BoundOffline", IdentityMode: "offline"}, Owner: &owner},
		{NetworkID: "main", Player: bridge.Player{Name: "BoundOnline", IdentityMode: "offline"}, Owner: &owner},
		{NetworkID: "main", Player: bridge.Player{Name: "WhiteOnlyNever", IdentityMode: "offline"}},
		{NetworkID: "main", Player: bridge.Player{Name: "WhiteOnlyOnline", IdentityMode: "offline"}},
		// Separate network "side" reuses name "BoundOnly" as whitelist-only!
		{NetworkID: "side", Player: bridge.Player{Name: "BoundOnly", IdentityMode: "offline"}},
	} {
		if err := bindSvc.Add(ctx, rec); err != nil {
			t.Fatalf("bindSvc.Add %s/%s: %v", rec.NetworkID, rec.Player.Name, err)
		}
	}

	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.joined", "s1", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "BoundOffline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.left", "s2", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "BoundOffline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.joined", "s3", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "BoundOnline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.joined", "s4", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "WhiteOnlyOnline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.joined", "s5", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "UnlistedOnline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.joined", "s6", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "UnlistedOffline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, mainNode, makeEnvelope(t, "player.left", "s7", "b1", bridge.PlayerEvent{Player: bridge.Player{Name: "UnlistedOffline", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}
	if err := svc.Apply(ctx, sideNode, makeEnvelope(t, "player.joined", "s8", "b2", bridge.PlayerEvent{Player: bridge.Player{Name: "SideUnlisted", IdentityMode: "offline"}})); err != nil {
		t.Fatal(err)
	}

	summary, err := svc.Summary(ctx)
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if len(summary) != 2 {
		t.Fatalf("expected 2 networks in summary, got %+v", summary)
	}

	wantMain := Counts{
		Players:       7,
		Online:        3,
		Bound:         3,
		WhitelistOnly: 2,
		Unlisted:      2,
	}
	if summary["main"] != wantMain {
		t.Fatalf("main summary mismatch: want %+v, got %+v", wantMain, summary["main"])
	}

	wantSide := Counts{
		Players:       2,
		Online:        1,
		Bound:         0,
		WhitelistOnly: 1,
		Unlisted:      1,
	}
	if summary["side"] != wantSide {
		t.Fatalf("side summary mismatch: want %+v, got %+v", wantSide, summary["side"])
	}
}
