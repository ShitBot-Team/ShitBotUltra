package config

import (
	"testing"
)

func TestServerGroupsMultiGroupRoutesAndScopedCommands(t *testing.T) {
	raw := `config_version: 1
webui: false
http:
  listen: 127.0.0.1:17880
  admin_token: file:admin.token
server_groups:
  - id: survival
    name: Survival Cluster
    identity_mode: online
    binding:
      enabled: true
      code_ttl_seconds: 300
      max_attempts: 5
      attempt_window_seconds: 600
      max_players_per_identity: 2
      kick_on_unbind: true
  - id: creative
    name: Creative Standalone
    identity_mode: offline
    whitelist_enabled: false
    binding:
      enabled: false
      code_ttl_seconds: 120
      max_attempts: 3
      attempt_window_seconds: 300
      max_players_per_identity: 1
      kick_on_unbind: false
connections:
  - id: qq-main
    type: onebot.v11
    enabled: true
    endpoint: ws://127.0.0.1:3001
    token: file:qq.token
    account_id: '12345678'
nodes:
  - id: surv-lobby
    network_id: survival
    server_id: lobby
    token: file:surv-lobby.token
    identity_mode: online
    session_authority: true
    actions: [chat.send, command.execute]
  - id: cre-1
    network_id: creative
    server_id: creative
    token: file:cre-1.token
    identity_mode: offline
    session_authority: true
    actions: [chat.send, command.execute]
routes:
  - id: qq-surv
    connection_id: qq-main
    conversation:
      platform: qq.numeric
      scope: global
      kind: group
      id: '90001'
    node_ids: [surv-lobby]
    commands: true
    command_prefix: ''
  - id: qq-cre
    connection_id: qq-main
    conversation:
      platform: qq.numeric
      scope: global
      kind: group
      id: '90001'
    node_ids: [cre-1]
    commands: true
    command_prefix: '/cre'
commands:
  - name: kit
    group_id: survival
    node_id: surv-lobby
    template: 'give {player} stone 1'
    require_binding: true
    cooldown_seconds: 30
  - name: kit
    group_id: creative
    node_id: cre-1
    template: 'gamemode creative {0}'
    arguments: ['[A-Za-z0-9_]{1,16}']
    require_binding: false
    cooldown_seconds: 5
`
	cfg, err := Decode([]byte(raw))
	if err != nil {
		t.Fatalf("expected valid multi-group config with shared chat & scoped commands, got %v", err)
	}
	if len(cfg.EffectiveGroups()) != 2 {
		t.Fatalf("EffectiveGroups len = %d, want 2", len(cfg.EffectiveGroups()))
	}
	if got := cfg.BindingFor("creative"); got.MaxPlayersPerIdentity != 1 || got.Enabled {
		t.Fatalf("unexpected group creative binding policy: %+v", got)
	}
	if cfg.WhitelistEnabledFor("creative") {
		t.Fatal("expected creative whitelist_enabled=false")
	}
	if !cfg.WhitelistEnabledFor("survival") {
		t.Fatal("expected survival whitelist_enabled=true")
	}

	// Colliding command routes on the same conversation without distinct command_prefix must be rejected.
	cfg.Routes[1].CommandPrefix = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected ambiguous command routes on same conversation to fail validation")
	}
}
