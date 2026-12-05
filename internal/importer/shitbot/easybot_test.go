package shitbot

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

func buildEasyBotSourceFile(t *testing.T, multiAdapter bool, fn func(db *sql.DB)) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "easybot.db")
	db, err := sql.Open("sqlite", sqlite.DSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stmts := []string{
		`CREATE TABLE SocialAccount (
			Id INTEGER PRIMARY KEY AUTOINCREMENT,
			Platform TEXT NOT NULL,
			Uuid TEXT NOT NULL,
			Name TEXT NULL,
			AvatarUrl TEXT NULL,
			CreatedTime TEXT NOT NULL,
			LastUpdatedTime TEXT NOT NULL
		)`,
	}
	if multiAdapter {
		stmts = append(stmts,
			`CREATE TABLE Player (
				Id INTEGER PRIMARY KEY AUTOINCREMENT,
				Name TEXT NOT NULL,
				Uuid TEXT NULL,
				LastUpdatedTime TEXT NOT NULL,
				CreatedTime TEXT NOT NULL,
				Ip TEXT NULL,
				IpString TEXT NULL
			)`,
			`CREATE TABLE PlayerSocialAccount (
				SocialAccountsId INTEGER NOT NULL,
				UsersId INTEGER NOT NULL,
				PRIMARY KEY (SocialAccountsId, UsersId)
			)`,
		)
	} else {
		stmts = append(stmts,
			`CREATE TABLE Player (
				Id INTEGER PRIMARY KEY AUTOINCREMENT,
				Name TEXT NOT NULL,
				Uuid TEXT NULL,
				LastUpdatedTime TEXT NOT NULL,
				CreatedTime TEXT NOT NULL,
				SocialAccountId INTEGER NULL
			)`,
		)
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	fn(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEasyBotMultiAdapterAndLegacyImportCommitRestore(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(context.Background(), filepath.Join(dir, "core.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = os.MkdirAll(filepath.Join(dir, "imports"), 0o700)
	_ = os.MkdirAll(filepath.Join(dir, "backups"), 0o700)

	svc := New(db, dir, 5, map[string]string{"main": "offline"})
	ctx := context.Background()

	ebMulti := buildEasyBotSourceFile(t, true, func(src *sql.DB) {
		_, err := src.Exec(`INSERT INTO SocialAccount (Id, Platform, Uuid, Name, AvatarUrl, CreatedTime, LastUpdatedTime) VALUES
			(1, 'OneBot', '123456789', 'AliceQQ', '', '2025-10-01 08:00:00', '2025-10-02 09:00:00.123456'),
			(2, 'Discord', '999888777666', 'BobDC', '', '2025-10-01 08:00:00', '2025-10-02 09:00:00')`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = src.Exec(`INSERT INTO Player (Id, Name, Uuid, CreatedTime, LastUpdatedTime) VALUES
			(10, 'Alice', '', '2025-10-01 08:00:00', '2025-10-02 09:00:00'),
			(11, 'WhitelistOnly', '', '2025-10-01 08:00:00', '2025-10-02 09:00:00'),
			(12, 'DiscordPlayer', '', '2025-10-01 08:00:00', '2025-10-02 09:00:00')`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = src.Exec(`INSERT INTO PlayerSocialAccount (SocialAccountsId, UsersId) VALUES (1, 10), (2, 12)`)
		if err != nil {
			t.Fatal(err)
		}
	})

	up, err := svc.Upload(ctx, bytes.NewReader(ebMulti))
	if err != nil {
		t.Fatal(err)
	}

	report, err := svc.Preview(ctx, Request{
		Sources:            []Source{{ID: up.ID, NetworkID: "main", IdentityMode: "offline"}},
		IncludeStats:       true,
		IncludeInventories: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected extended warnings when EasyBot source lacks shitbot extended tables")
	}
	if report.Added != 2 || report.Conflicts != 1 || report.Ready {
		t.Fatalf("expected 2 add + 1 discord conflict before exclude, got added=%d conflicts=%d ready=%v", report.Added, report.Conflicts, report.Ready)
	}

	var discordRowID string
	for _, r := range report.Rows {
		if r.Status == "conflict" {
			discordRowID = r.ID
		}
	}
	if discordRowID == "" {
		t.Fatal("expected conflict row id for Discord identity")
	}

	cleanReport, err := svc.Preview(ctx, Request{
		Sources: []Source{{ID: up.ID, NetworkID: "main", IdentityMode: "offline"}},
		Exclude: []string{discordRowID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cleanReport.Ready || cleanReport.Added != 2 || cleanReport.Excluded != 1 {
		t.Fatalf("expected clean ready report, got %+v", cleanReport)
	}

	committed, err := svc.Commit(ctx, cleanReport.ID)
	if err != nil {
		t.Fatal(err)
	}
	if committed.CommittedAt == nil {
		t.Fatal("expected committed timestamp")
	}

	bindings := binding.New(db, config.Binding{CodeTTLSeconds: 60, MaxAttempts: 5, AttemptWindowSeconds: 60, MaxPlayersPerIdentity: 5})
	recAlice, err := bindings.Find(ctx, "main", "Alice")
	if err != nil || recAlice.Owner == nil || recAlice.Owner.Platform != "qq.numeric" || recAlice.Owner.ID != "123456789" {
		t.Fatalf("unexpected imported Alice binding: %+v, err=%v", recAlice, err)
	}
	recWL, err := bindings.Find(ctx, "main", "WhitelistOnly")
	if err != nil || recWL.Owner != nil {
		t.Fatalf("unexpected imported WhitelistOnly record: %+v, err=%v", recWL, err)
	}

	if _, err := svc.Restore(ctx, committed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := bindings.Find(ctx, "main", "Alice"); err == nil {
		t.Fatal("expected Alice removed after restore")
	}

	// Legacy FK Player.SocialAccountId schema test
	ebLegacy := buildEasyBotSourceFile(t, false, func(src *sql.DB) {
		_, _ = src.Exec(`INSERT INTO SocialAccount (Id, Platform, Uuid, Name, AvatarUrl, CreatedTime, LastUpdatedTime) VALUES
			(5, 'qq', '555666777', 'LegacyUser', '', '2025-11-01T10:00:00Z', '2025-11-01T10:05:00Z')`)
		_, _ = src.Exec(`INSERT INTO Player (Id, Name, Uuid, CreatedTime, LastUpdatedTime, SocialAccountId) VALUES
			(20, 'LegacyPlayer', '', '2025-11-01T10:00:00Z', '2025-11-01T10:05:00Z', 5)`)
	})
	up2, err := svc.Upload(ctx, bytes.NewReader(ebLegacy))
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := svc.Preview(ctx, Request{Sources: []Source{{ID: up2.ID, NetworkID: "main", IdentityMode: "offline"}}})
	if err != nil || !rep2.Ready || rep2.Added != 1 || rep2.Rows[0].Record.Owner.ID != "555666777" {
		t.Fatalf("unexpected legacy EasyBot preview: %+v, err=%v", rep2, err)
	}
}
