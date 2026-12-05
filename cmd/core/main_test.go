package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	core "github.com/ShitBot-Team/ShitBotUltra/runtime"
)

func TestCoreHelpVersionAndConfigValidate(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"--version"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("--version failed: %v", err)
	}
	if !strings.Contains(out.String(), core.ComponentID) {
		t.Fatalf("expected component id in version output, got %q", out.String())
	}

	out.Reset()
	if err := run([]string{"--help"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("--help failed: %v", err)
	}
	if !strings.Contains(out.String(), "config validate") {
		t.Fatalf("expected config validate in help output, got %q", out.String())
	}

	dir := t.TempDir()
	valid := "config_version: 1\nwebui: true\nhttp:\n  listen: 127.0.0.1:17880\n  admin_token: file:admin.token\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := run([]string{"config", "validate", "--config-dir", dir}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("expected valid config to pass: %v (%s)", err, out.String())
	}
	var res core.Validation
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || !res.Valid {
		t.Fatalf("unexpected validation json: %s (%v)", out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "run")); !os.IsNotExist(err) {
		t.Fatal("config validate must remain side-effect free")
	}

	out.Reset()
	err := run([]string{"config", "validate", "--file", "-"}, strings.NewReader("config_version: 99\n"), &out)
	if !errors.Is(err, errInvalidConfig) {
		t.Fatalf("expected errInvalidConfig on invalid stdin yaml, got %v", err)
	}

	if err := runServe([]string{"--webui", "--no-webui"}); err == nil {
		t.Fatal("expected conflicting webui flags to error")
	}
	out.Reset()
	if err := run([]string{"help"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("help subcommand failed: %v", err)
	}
	if !strings.Contains(out.String(), "--debug") {
		t.Fatalf("expected --debug documented in help output, got %q", out.String())
	}

	if len(shutdownSignals()) == 0 {
		t.Fatal("expected at least one shutdown signal")
	}

	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", "")
	if _, err := resolveConfigFile("", ""); err == nil {
		t.Fatal("expected resolveConfigFile to return error when user config dir is unavailable")
	}
}
