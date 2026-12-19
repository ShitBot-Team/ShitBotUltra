package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsLoopbackListen(t *testing.T) {
	loopbacks := []string{"127.0.0.1:17880", "127.0.0.1:0", "[::1]:17880", "localhost:8080", "LOCALHOST:17880"}
	for _, addr := range loopbacks {
		if !IsLoopbackListen(addr) {
			t.Fatalf("expected %q to be loopback", addr)
		}
	}
	nonLoopbacks := []string{"0.0.0.0:17880", ":17880", "192.168.1.10:17880", "[::]:17880", "bad-listen", ""}
	for _, addr := range nonLoopbacks {
		if IsLoopbackListen(addr) {
			t.Fatalf("expected %q not to be loopback", addr)
		}
	}
}

func TestDefaultAdminTokenAndWriteAdminSecret(t *testing.T) {
	dir := t.TempDir()
	_, cfg, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if cfg.HTTP.AdminToken != "file:admin.token" {
		t.Fatalf("unexpected default admin_token ref: %q", cfg.HTTP.AdminToken)
	}

	got, err := AdminSecret(dir, cfg.HTTP.AdminToken)
	if err != nil {
		t.Fatalf("AdminSecret failed: %v", err)
	}
	if got != DefaultAdminToken {
		t.Fatalf("expected initial admin secret %q, got %q", DefaultAdminToken, got)
	}

	if err := WriteAdminSecret(dir, cfg.HTTP.AdminToken, DefaultAdminToken); err == nil {
		t.Fatal("expected WriteAdminSecret to reject keeping default admin123")
	}
	if err := WriteAdminSecret(dir, cfg.HTTP.AdminToken, "short"); err == nil {
		t.Fatal("expected WriteAdminSecret to reject <8 byte token")
	}

	const nextToken = "custom-admin-token-2026"
	if err := WriteAdminSecret(dir, cfg.HTTP.AdminToken, nextToken); err != nil {
		t.Fatalf("WriteAdminSecret failed: %v", err)
	}
	updated, err := AdminSecret(dir, cfg.HTTP.AdminToken)
	if err != nil || updated != nextToken {
		t.Fatalf("expected %q after update, got %q (err=%v)", nextToken, updated, err)
	}

	// Node/adapter secrets must still enforce the 32-byte floor.
	if err := os.WriteFile(filepath.Join(dir, "secrets", "node.token"), []byte("too-short-for-node\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Secret(dir, "file:node.token"); err == nil {
		t.Fatal("expected Secret() to enforce 32-byte minimum for node tokens")
	}
}

func TestValidateDiscordAndQQOfficialRoutes(t *testing.T) {
	base := `config_version: 1
webui: false
http:
  listen: 127.0.0.1:17880
  admin_token: file:admin.token
connections:
  - id: dc-bot
    type: discord
    enabled: true
    token: file:discord.token
    account_id: '111222333444555666'
nodes:
  - id: survival
    network_id: main
    server_id: survival
    token: file:survival.token
    identity_mode: offline
    session_authority: true
routes:
  - id: dc-chat
    connection_id: dc-bot
    conversation:
      platform: discord
      scope: '111222333444555666'
      kind: channel
      id: '999888777666555'
    node_ids: [survival]
    to_game: true
    to_bot: true
    commands: true
    notifications: true
    unbind_on_leave: false
`
	if _, err := Decode([]byte(base)); err != nil {
		t.Fatalf("expected valid discord config, got %v", err)
	}

	badScope := strings.Replace(base, "scope: '111222333444555666'", "scope: 'global'", 1)
	if _, err := Decode([]byte(badScope)); err == nil {
		t.Fatal("expected mismatched Discord route scope to fail")
	}

	badUnbind := strings.Replace(base, "unbind_on_leave: false", "unbind_on_leave: true", 1)
	if _, err := Decode([]byte(badUnbind)); err == nil {
		t.Fatal("expected Discord route with unbind_on_leave: true to fail")
	}
}

func TestDatabaseValidation(t *testing.T) {
	cfg := Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default sqlite config invalid: %v", err)
	}
	cfg.Database = Database{Driver: "mysql", DSN: "file:db.dsn", MaxOpenConns: 16, MaxIdleConns: 4}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid mysql config failed: %v", err)
	}
	cfg.Database = Database{Driver: "postgres", DSN: "postgres://user:pass@localhost:5432/sbu"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid postgres config failed: %v", err)
	}
	cfg.Database = Database{Driver: "mysql", DSN: ""}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected mysql without dsn to fail")
	}
	cfg.Database = Database{Driver: "oracle", DSN: "x"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected unsupported database driver to fail")
	}
}

func TestPasswordResetValidationAndSMTPSecret(t *testing.T) {
	cfg := Defaults()
	if cfg.PasswordReset.ExecutionMode != "bridge" {
		t.Fatalf("expected default password_reset.execution_mode to be bridge, got %q", cfg.PasswordReset.ExecutionMode)
	}
	cfg.Nodes = []Node{{ID: "survival", NetworkID: "main", ServerID: "survival", Token: "file:survival.token", IdentityMode: "offline", SessionAuthority: true}}
	cfg.PasswordReset = PasswordResetConfig{
		Enabled:                 true,
		CooldownSeconds:         60,
		TemporaryPasswordLength: 14,
		AllowCustomPassword:     true,
		RequireForceChange:      true,
		DeliveryMode:            "email",
		ExecutionMode:           "auto",
		CommandTemplate:         "authme password {player} {password}",
		TargetNodeID:            "survival",
		SMTP: SMTPConfig{
			Enabled:         true,
			Host:            "smtp.qq.com",
			Port:            465,
			Security:        "ssl",
			Username:        "123456@qq.com",
			Password:        "file:smtp.pass",
			FromAddress:     "123456@qq.com",
			FromName:        "Server",
			RecipientDomain: "qq.com",
		},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid password_reset config, got %v", err)
	}

	// Non-loopback plaintext SMTP without allow_insecure_remote must fail.
	badSMTP := cfg
	badSMTP.PasswordReset.SMTP.Security = "none"
	if err := badSMTP.Validate(); err == nil {
		t.Fatal("expected plaintext SMTP on remote host without allow_insecure_remote to fail")
	}

	// Plaintext password instead of file:/env: secret ref must fail.
	badRef := cfg
	badRef.PasswordReset.SMTP.Password = "plain-qq-auth-code"
	if err := badRef.Validate(); err == nil {
		t.Fatal("expected plaintext smtp.password to fail")
	}

	// SMTPSecret allows 16-char QQ SMTP authorization codes.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets", "smtp.pass"), []byte("abcdefghijklmnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := SMTPSecret(dir, "file:smtp.pass")
	if err != nil || got != "abcdefghijklmnop" {
		t.Fatalf("expected SMTPSecret to read 16-char auth code, got %q err=%v", got, err)
	}
}

func TestHasCustomAdminTokenValidSBUClientAndPublicListenGuard(t *testing.T) {
	if HasCustomAdminToken("") || HasCustomAdminToken("   ") || HasCustomAdminToken(DefaultAdminToken) || HasCustomAdminToken(" admin123 ") {
		t.Fatal("expected empty/whitespace/default admin123 tokens to return false")
	}
	if !HasCustomAdminToken("my-custom-admin-token-99") {
		t.Fatal("expected custom token to return true")
	}

	validTags := []string{"sbu", "sbu-test", "sbu-webui", "sbu-desktop", "sbu-cli", "sbu/1.0_a-b.c", "sbu-" + strings.Repeat("a", 32)}
	for _, tag := range validTags {
		if !ValidSBUClient(tag) {
			t.Fatalf("expected ValidSBUClient(%q) == true", tag)
		}
	}
	invalidTags := []string{"", "sb", "sbu-", "sbu/", "sbu_test", " sbu", "sbu ", "sbu\n", "sbu\x00", "sbu-" + strings.Repeat("a", 33), "sbu-bad space", "sbu@1", "other-sbu"}
	for _, tag := range invalidTags {
		if ValidSBUClient(tag) {
			t.Fatalf("expected ValidSBUClient(%q) == false", tag)
		}
	}

	// Non-loopback listener requires allowed_hosts and TLS or allow_insecure_remote.
	cfg := Defaults()
	cfg.HTTP.Listen = "0.0.0.0:17880"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected remote listener without TLS/allow_insecure_remote to fail")
	}
	cfg.HTTP.AllowInsecureRemote = true
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected remote listener without allowed_hosts to fail")
	}
	cfg.HTTP.AllowedHosts = []string{"bad/host"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid allowed_hosts entry to fail")
	}
	cfg.HTTP.AllowedHosts = []string{"192.168.1.10:17880"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid LAN/public HTTP config, got %v", err)
	}

	// Password reset/change actions are accepted on nodes.
	cfg.Nodes = []Node{{
		ID: "surv", NetworkID: "main", ServerID: "surv", Token: "file:surv.token",
		IdentityMode: "offline", SessionAuthority: true,
		Actions: []string{"password.reset", "password.change", "permission.check", "placeholder.resolve"},
	}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected password/permission/placeholder node actions to validate, got %v", err)
	}
}
