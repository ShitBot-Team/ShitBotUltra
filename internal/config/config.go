package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/discord"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/qqofficial"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"gopkg.in/yaml.v3"
)

const Version = 1
const MaxBytes = 2 << 20

type Config struct {
	Version                int           `yaml:"config_version" json:"config_version"`
	HTTP                   HTTP          `yaml:"http" json:"http"`
	Database               Database      `yaml:"database,omitempty" json:"database,omitempty"`
	ServerGroups           []ServerGroup `yaml:"server_groups,omitempty" json:"server_groups,omitempty"`
	Binding                Binding       `yaml:"binding" json:"binding"`
	Connections            []Connection  `yaml:"connections" json:"connections"`
	Nodes                  []Node        `yaml:"nodes" json:"nodes"`
	Routes                 []Route       `yaml:"routes" json:"routes"`
	Commands               []Command     `yaml:"commands" json:"commands"`
	Tasks                  []Task        `yaml:"tasks" json:"tasks"`
	InventoryRetentionDays int                 `yaml:"inventory_retention_days" json:"inventory_retention_days"`
	Rendering              Rendering           `yaml:"rendering" json:"rendering"`
	PasswordReset          PasswordResetConfig `yaml:"password_reset,omitempty" json:"password_reset,omitempty"`
	WebUI                  bool                `yaml:"webui" json:"webui"`
}

// ServerGroup defines a logical cluster/network of game servers that share one
// player identity space, whitelist/blacklist, and independent binding policy.
type ServerGroup struct {
	ID               string   `yaml:"id" json:"id"`
	Name             string   `yaml:"name,omitempty" json:"name,omitempty"`
	IdentityMode     string   `yaml:"identity_mode,omitempty" json:"identity_mode,omitempty"`
	WhitelistEnabled *bool    `yaml:"whitelist_enabled,omitempty" json:"whitelist_enabled,omitempty"`
	Binding          *Binding `yaml:"binding,omitempty" json:"binding,omitempty"`
	Notes            string   `yaml:"notes,omitempty" json:"notes,omitempty"`
}

type EffectiveGroup struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	IdentityMode     string   `json:"identity_mode"`
	WhitelistEnabled bool     `json:"whitelist_enabled"`
	Binding          Binding  `json:"binding"`
	NodeIDs          []string `json:"node_ids"`
	Notes            string   `json:"notes,omitempty"`
}

type Database struct {
	Driver       string `yaml:"driver" json:"driver"`
	DSN          string `yaml:"dsn" json:"dsn"`
	MaxOpenConns int    `yaml:"max_open_conns,omitempty" json:"max_open_conns,omitempty"`
	MaxIdleConns int    `yaml:"max_idle_conns,omitempty" json:"max_idle_conns,omitempty"`
}

type Rendering struct {
	BrowserPath         string `yaml:"browser_path" json:"browser_path"`
	BrowserVersion      string `yaml:"browser_version" json:"browser_version"`
	Concurrency         int    `yaml:"concurrency" json:"concurrency"`
	QueueSize           int    `yaml:"queue_size" json:"queue_size"`
	TimeoutSeconds      int    `yaml:"timeout_seconds" json:"timeout_seconds"`
	OnlineTemplate      string `yaml:"online_template" json:"online_template"`
	ProfileTemplate     string `yaml:"profile_template" json:"profile_template"`
	InventoryTemplate   string `yaml:"inventory_template" json:"inventory_template"`
	PerformanceTemplate string `yaml:"performance_template" json:"performance_template"`
}

type HTTP struct {
	Listen              string   `yaml:"listen" json:"listen"`
	AdminToken          string   `yaml:"admin_token" json:"admin_token"`
	AllowedHosts        []string `yaml:"allowed_hosts" json:"allowed_hosts"`
	TLSCert             string   `yaml:"tls_cert,omitempty" json:"tls_cert,omitempty"`
	TLSKey              string   `yaml:"tls_key,omitempty" json:"tls_key,omitempty"`
	AllowInsecureRemote bool     `yaml:"allow_insecure_remote" json:"allow_insecure_remote"`
}

type Binding struct {
	Enabled               bool `yaml:"enabled" json:"enabled"`
	CodeTTLSeconds        int  `yaml:"code_ttl_seconds" json:"code_ttl_seconds"`
	MaxAttempts           int  `yaml:"max_attempts" json:"max_attempts"`
	AttemptWindowSeconds  int  `yaml:"attempt_window_seconds" json:"attempt_window_seconds"`
	MaxPlayersPerIdentity int  `yaml:"max_players_per_identity" json:"max_players_per_identity"`
	KickOnUnbind          bool `yaml:"kick_on_unbind" json:"kick_on_unbind"`
}

type SMTPConfig struct {
	Enabled             bool   `yaml:"enabled" json:"enabled"`
	Host                string `yaml:"host" json:"host"`
	Port                int    `yaml:"port" json:"port"`
	Security            string `yaml:"security" json:"security"`
	Username            string `yaml:"username" json:"username"`
	Password            string `yaml:"password" json:"password"`
	FromAddress         string `yaml:"from_address" json:"from_address"`
	FromName            string `yaml:"from_name" json:"from_name"`
	RecipientDomain     string `yaml:"recipient_domain" json:"recipient_domain"`
	SubjectTemplate     string `yaml:"subject_template,omitempty" json:"subject_template,omitempty"`
	BodyTemplate        string `yaml:"body_template,omitempty" json:"body_template,omitempty"`
	AllowInsecureRemote bool   `yaml:"allow_insecure_remote,omitempty" json:"allow_insecure_remote,omitempty"`
}

type PasswordResetConfig struct {
	Enabled                 bool       `yaml:"enabled" json:"enabled"`
	CooldownSeconds         int        `yaml:"cooldown_seconds" json:"cooldown_seconds"`
	TemporaryPasswordLength int        `yaml:"temporary_password_length" json:"temporary_password_length"`
	AllowCustomPassword     bool       `yaml:"allow_custom_password" json:"allow_custom_password"`
	RequireForceChange      bool       `yaml:"require_force_change" json:"require_force_change"`
	DeliveryMode            string     `yaml:"delivery_mode" json:"delivery_mode"`
	ExecutionMode           string     `yaml:"execution_mode" json:"execution_mode"`
	CommandTemplate         string     `yaml:"command_template" json:"command_template"`
	TargetNodeID            string     `yaml:"target_node_id,omitempty" json:"target_node_id,omitempty"`
	SMTP                    SMTPConfig `yaml:"smtp" json:"smtp"`
}

type Connection struct {
	ID                  string `yaml:"id" json:"id"`
	Type                string `yaml:"type" json:"type"`
	Enabled             bool   `yaml:"enabled" json:"enabled"`
	Endpoint            string `yaml:"endpoint" json:"endpoint"`
	Token               string `yaml:"token" json:"token"`
	AccountID           string `yaml:"account_id" json:"account_id"`
	AllowInsecureRemote bool   `yaml:"allow_insecure_remote" json:"allow_insecure_remote"`
	// Options contains protocol-specific, non-secret settings. Credentials must
	// remain in Token as a secret reference and are never embedded here.
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty"`
}

type Node struct {
	ID               string   `yaml:"id" json:"id"`
	NetworkID        string   `yaml:"network_id" json:"network_id"`
	ServerID         string   `yaml:"server_id" json:"server_id"`
	Token            string   `yaml:"token" json:"token"`
	IdentityMode     string   `yaml:"identity_mode" json:"identity_mode"`
	SessionAuthority bool     `yaml:"session_authority" json:"session_authority"`
	LoginGate        bool     `yaml:"login_gate" json:"login_gate"`
	Actions          []string `yaml:"actions" json:"actions"`
}

type Route struct {
	ID            string               `yaml:"id" json:"id"`
	ConnectionID  string               `yaml:"connection_id" json:"connection_id"`
	Conversation  adapter.Conversation `yaml:"conversation" json:"conversation"`
	NodeIDs       []string             `yaml:"node_ids" json:"node_ids"`
	ToGame        bool                 `yaml:"to_game" json:"to_game"`
	ToBot         bool                 `yaml:"to_bot" json:"to_bot"`
	Commands      bool                 `yaml:"commands" json:"commands"`
	CommandPrefix string               `yaml:"command_prefix,omitempty" json:"command_prefix,omitempty"`
	Notifications bool                 `yaml:"notifications" json:"notifications"`
	UnbindOnLeave bool                 `yaml:"unbind_on_leave" json:"unbind_on_leave"`
	BotPrefix     string               `yaml:"bot_prefix" json:"bot_prefix"`
	GamePrefix    string               `yaml:"game_prefix" json:"game_prefix"`
}

type Command struct {
	Name            string   `yaml:"name" json:"name"`
	GroupID         string   `yaml:"group_id,omitempty" json:"group_id,omitempty"`
	NodeID          string   `yaml:"node_id" json:"node_id"`
	RouteIDs        []string `yaml:"route_ids,omitempty" json:"route_ids,omitempty"`
	Template        string   `yaml:"template" json:"template"`
	Arguments       []string `yaml:"arguments" json:"arguments"`
	Roles           []string `yaml:"roles" json:"roles"`
	RequireBinding  bool     `yaml:"require_binding" json:"require_binding"`
	CooldownSeconds int      `yaml:"cooldown_seconds" json:"cooldown_seconds"`
}

func Defaults() Config {
	return Config{
		Version: Version,
		WebUI:   true,
		HTTP:    HTTP{Listen: "127.0.0.1:17880", AdminToken: "file:admin.token"},
		Database: Database{Driver: "sqlite"},
		Binding: Binding{Enabled: true, CodeTTLSeconds: 300, MaxAttempts: 5,
			AttemptWindowSeconds: 600, MaxPlayersPerIdentity: 3, KickOnUnbind: true},
		InventoryRetentionDays: 30,
		Rendering:              Rendering{Concurrency: 2, QueueSize: 8, TimeoutSeconds: 30, OnlineTemplate: "baizhou.online", ProfileTemplate: "baizhou.profile", InventoryTemplate: "ultra.inventory", PerformanceTemplate: "baizhou.performance"},
		PasswordReset: PasswordResetConfig{
			Enabled:                 false,
			CooldownSeconds:         60,
			TemporaryPasswordLength: 12,
			AllowCustomPassword:     true,
			RequireForceChange:      true,
			DeliveryMode:            "auto",
			ExecutionMode:           "bridge",
			CommandTemplate:         "authme password {player} {password}",
			SMTP: SMTPConfig{
				Port:            465,
				Security:        "ssl",
				FromName:        "ShitBotUltra",
				RecipientDomain: "qq.com",
			},
		},
		Connections: []Connection{}, ServerGroups: []ServerGroup{}, Nodes: []Node{}, Routes: []Route{}, Commands: []Command{}, Tasks: []Task{},
	}
}

func Decode(data []byte) (Config, error) {
	c := Defaults()
	if len(data) == 0 || len(data) > MaxBytes {
		return c, errors.New("configuration must be 1 byte to 2 MiB")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return c, errors.New("configuration must contain exactly one YAML document")
	}
	return c, c.Validate()
}

var localID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
var placeholder = regexp.MustCompile(`\{([^{}]+)\}`)
var sbuClientTag = regexp.MustCompile(`^sbu([-/][a-zA-Z0-9_.-]{1,32})?$`)

// IsSecretRef reports whether ref uses the supported env:NAME or file:NAME secret reference format.
func IsSecretRef(ref string) bool { return validRef(ref) }

func validRef(ref string) bool {
	if strings.HasPrefix(ref, "env:") {
		return localID.MatchString(strings.TrimPrefix(ref, "env:"))
	}
	if strings.HasPrefix(ref, "file:") {
		n := strings.TrimPrefix(ref, "file:")
		return localID.MatchString(n) && n != "." && n != ".."
	}
	return false
}

func loopback(host string) bool { ip := net.ParseIP(host); return ip != nil && ip.IsLoopback() }

func IsLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	return err == nil && (loopback(host) || strings.EqualFold(host, "localhost"))
}

// ValidSBUClient reports whether value matches the required sbu client identification tag.
func ValidSBUClient(value string) bool {
	if len(value) < 3 || len(value) > 40 {
		return false
	}
	if strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	return sbuClientTag.MatchString(value)
}

// HasCustomAdminToken reports whether token is non-empty and distinct from DefaultAdminToken.
func HasCustomAdminToken(token string) bool {
	trimmed := strings.TrimSpace(token)
	return trimmed != "" && trimmed != DefaultAdminToken
}

func (c Config) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("unsupported config_version %d", c.Version)
	}
	host, port, err := net.SplitHostPort(c.HTTP.Listen)
	if err != nil || port == "" {
		return errors.New("http.listen must be an IP address and port")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 0 || portNumber > 65535 {
		return errors.New("http.listen port must be between 0 and 65535")
	}
	if net.ParseIP(host) == nil {
		return errors.New("http.listen requires a literal IP address")
	}
	if !validRef(c.HTTP.AdminToken) {
		return errors.New("http.admin_token must reference env:NAME or file:NAME")
	}
	if (c.HTTP.TLSCert == "") != (c.HTTP.TLSKey == "") {
		return errors.New("TLS certificate and key must be set together")
	}
	if !loopback(host) && c.HTTP.TLSCert == "" && !c.HTTP.AllowInsecureRemote {
		return errors.New("remote listeners require TLS or explicit allow_insecure_remote")
	}
	if !loopback(host) && len(c.HTTP.AllowedHosts) == 0 {
		return errors.New("remote listeners require explicit allowed_hosts")
	}
	for _, h := range c.HTTP.AllowedHosts {
		if !adapter.ValidID(h) || strings.ContainsAny(h, "/\\@?#*") {
			return errors.New("allowed_hosts contains an invalid host")
		}
	}
	b := c.Binding
	if b.CodeTTLSeconds < 30 || b.CodeTTLSeconds > 3600 || b.AttemptWindowSeconds < 30 || b.AttemptWindowSeconds > 86400 || b.MaxAttempts < 1 || b.MaxAttempts > 100 || b.MaxPlayersPerIdentity < 1 || b.MaxPlayersPerIdentity > 100 {
		return errors.New("binding limits are out of range")
	}
	if err := c.validateDatabase(); err != nil {
		return err
	}
	if c.InventoryRetentionDays < 1 || c.InventoryRetentionDays > 3650 {
		return errors.New("inventory retention must be between 1 and 3650 days")
	}
	if c.Rendering.Concurrency < 1 || c.Rendering.Concurrency > 4 || c.Rendering.QueueSize < 1 || c.Rendering.QueueSize > 64 || c.Rendering.TimeoutSeconds < 1 || c.Rendering.TimeoutSeconds > 120 {
		return errors.New("rendering limits are out of range")
	}
	if (c.Rendering.BrowserPath == "") != (c.Rendering.BrowserVersion == "") {
		return errors.New("rendering browser_path and exact browser_version must be configured together")
	}
	for _, id := range []string{c.Rendering.OnlineTemplate, c.Rendering.ProfileTemplate, c.Rendering.InventoryTemplate, c.Rendering.PerformanceTemplate} {
		if !localID.MatchString(id) {
			return errors.New("invalid built-in image template ID")
		}
	}
	if len(c.ServerGroups) > 128 || len(c.Nodes) > 256 || len(c.Connections) > 64 || len(c.Routes) > 1024 || len(c.Commands) > 512 {
		return errors.New("too many configured groups, connections, nodes, routes or commands")
	}
	declaredGroups := map[string]ServerGroup{}
	for _, g := range c.ServerGroups {
		if !localID.MatchString(g.ID) {
			return fmt.Errorf("invalid server group ID %q", g.ID)
		}
		if _, exists := declaredGroups[g.ID]; exists {
			return fmt.Errorf("duplicate server group %s", g.ID)
		}
		if g.IdentityMode != "" && g.IdentityMode != "online" && g.IdentityMode != "forwarded" && g.IdentityMode != "offline" {
			return fmt.Errorf("invalid identity mode for group %s", g.ID)
		}
		if g.Binding != nil {
			gb := *g.Binding
			if gb.CodeTTLSeconds < 30 || gb.CodeTTLSeconds > 3600 || gb.AttemptWindowSeconds < 30 || gb.AttemptWindowSeconds > 86400 || gb.MaxAttempts < 1 || gb.MaxAttempts > 100 || gb.MaxPlayersPerIdentity < 1 || gb.MaxPlayersPerIdentity > 100 {
				return fmt.Errorf("binding limits for group %s are out of range", g.ID)
			}
		}
		if len(g.Notes) > 512 || strings.ContainsAny(g.Notes, "\r\n\x00") {
			return fmt.Errorf("invalid notes for group %s", g.ID)
		}
		declaredGroups[g.ID] = g
	}
	connections := map[string]Connection{}
	for _, conn := range c.Connections {
		if !localID.MatchString(conn.ID) || !localID.MatchString(conn.Type) {
			return errors.New("invalid connection ID or type")
		}
		if _, exists := connections[conn.ID]; exists {
			return fmt.Errorf("duplicate connection %s", conn.ID)
		}
		connections[conn.ID] = conn
		options, err := json.Marshal(conn.Options)
		if err != nil || len(options) > 16<<10 {
			return fmt.Errorf("connection %s options must be a JSON-compatible object of at most 16 KiB", conn.ID)
		}
		if !conn.Enabled {
			continue
		}
		if !validRef(conn.Token) {
			return fmt.Errorf("connection %s requires a secret reference", conn.ID)
		}
		if conn.Type == "onebot.v11" {
			u, err := url.Parse(conn.Endpoint)
			if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "ws" && u.Scheme != "wss") {
				return fmt.Errorf("invalid OneBot endpoint for %s", conn.ID)
			}
			if u.Scheme == "ws" && !loopback(u.Hostname()) && u.Hostname() != "localhost" && !conn.AllowInsecureRemote {
				return fmt.Errorf("connection %s requires wss or explicit allow_insecure_remote", conn.ID)
			}
			if !regexp.MustCompile(`^[1-9][0-9]{4,19}$`).MatchString(conn.AccountID) {
				return fmt.Errorf("connection %s requires its numeric bot account_id", conn.ID)
			}
		}
		if conn.Type == "qq.official" {
			if err := qqofficial.ValidateConfig(adapter.Config{ID: conn.ID, AccountID: conn.AccountID, Endpoint: conn.Endpoint, Options: options}); err != nil {
				return fmt.Errorf("connection %s: %w", conn.ID, err)
			}
		}
		if conn.Type == "discord" {
			if err := discord.ValidateConfig(adapter.Config{ID: conn.ID, AccountID: conn.AccountID, Endpoint: conn.Endpoint, Options: options}); err != nil {
				return fmt.Errorf("connection %s: %w", conn.ID, err)
			}
		}
	}
	nodes := map[string]Node{}
	authorities := map[string]int{}
	networkModes := map[string]string{}
	refs := map[string]bool{c.HTTP.AdminToken: true}
	for _, n := range c.Nodes {
		if !localID.MatchString(n.ID) || !localID.MatchString(n.NetworkID) || !localID.MatchString(n.ServerID) {
			return errors.New("invalid node, network or server ID")
		}
		if _, exists := nodes[n.ID]; exists {
			return fmt.Errorf("duplicate node %s", n.ID)
		}
		if !validRef(n.Token) || refs[n.Token] {
			return errors.New("every node requires an independent secret reference")
		}
		refs[n.Token] = true
		if n.IdentityMode != "online" && n.IdentityMode != "forwarded" && n.IdentityMode != "offline" {
			return fmt.Errorf("invalid identity mode for %s", n.ID)
		}
		if len(declaredGroups) > 0 {
			grp, ok := declaredGroups[n.NetworkID]
			if !ok {
				return fmt.Errorf("node %s references unknown server group %s", n.ID, n.NetworkID)
			}
			if grp.IdentityMode != "" && grp.IdentityMode != n.IdentityMode {
				return fmt.Errorf("node %s identity mode %s conflicts with group %s identity mode %s", n.ID, n.IdentityMode, grp.ID, grp.IdentityMode)
			}
		}
		if mode, exists := networkModes[n.NetworkID]; exists && mode != n.IdentityMode {
			return errors.New("nodes in a network must use the same identity mode")
		}
		networkModes[n.NetworkID] = n.IdentityMode
		nodes[n.ID] = n
		if n.SessionAuthority {
			authorities[n.NetworkID]++
		}
		for _, action := range n.Actions {
			switch action {
			case "chat.send", "player.kick", "command.execute", "inventory.read", "tps.read", "permission.check", "placeholder.resolve", "password.reset", "password.change":
			default:
				return fmt.Errorf("unknown action %s", action)
			}
		}
	}
	for network := range networkModes {
		if authorities[network] != 1 {
			return fmt.Errorf("network %s requires exactly one session_authority node", network)
		}
	}
	routeIDs := map[string]bool{}
	commandPrefixes := map[string]map[string]bool{}
	for _, r := range c.Routes {
		if !localID.MatchString(r.ID) || routeIDs[r.ID] {
			return errors.New("invalid or duplicate route ID")
		}
		routeIDs[r.ID] = true
		conn, exists := connections[r.ConnectionID]
		if !exists {
			return fmt.Errorf("route %s references unknown connection", r.ID)
		}
		if err := r.Conversation.Validate(); err != nil {
			return err
		}
		if conn.Type == "onebot.v11" && (r.Conversation.Platform != "qq.numeric" || r.Conversation.Scope != "global" || (r.Conversation.Kind != "group" && r.Conversation.Kind != "private")) {
			return fmt.Errorf("route %s has an unsupported OneBot conversation", r.ID)
		}
		if conn.Type == "qq.official" {
			allowed := r.Conversation.Scope == conn.AccountID && ((r.Conversation.Platform == "qq.official" && (r.Conversation.Kind == "group" || r.Conversation.Kind == "private")) ||
				(r.Conversation.Platform == "qq.channel" && (r.Conversation.Kind == "channel" || r.Conversation.Kind == "private")))
			if !allowed {
				return fmt.Errorf("route %s must use its QQ official application scope and a supported conversation kind", r.ID)
			}
			if r.UnbindOnLeave {
				return fmt.Errorf("route %s cannot unbind on leave: QQ official does not expose member departures for a specific conversation", r.ID)
			}
		}
		if conn.Type == "discord" {
			if r.Conversation.Platform != "discord" || r.Conversation.Scope != conn.AccountID || (r.Conversation.Kind != "channel" && r.Conversation.Kind != "thread" && r.Conversation.Kind != "private") {
				return fmt.Errorf("route %s must use its Discord application scope and a supported conversation kind", r.ID)
			}
			if r.UnbindOnLeave {
				return fmt.Errorf("route %s cannot unbind on leave: Discord does not expose channel-scoped member departures", r.ID)
			}
		}
		if len(r.NodeIDs) == 0 {
			return fmt.Errorf("route %s needs at least one node", r.ID)
		}
		seenNodes := map[string]bool{}
		network := ""
		for _, id := range r.NodeIDs {
			n, exists := nodes[id]
			if !exists || seenNodes[id] {
				return fmt.Errorf("route %s references unknown or duplicate node", r.ID)
			}
			seenNodes[id] = true
			if network != "" && network != n.NetworkID {
				return errors.New("a route cannot span identity networks")
			}
			network = n.NetworkID
		}
		conversationKey := r.ConnectionID + "\x1f" + r.Conversation.Key()
		if len(r.CommandPrefix) > 64 || strings.ContainsAny(r.CommandPrefix, "\r\n\x00") {
			return errors.New("route command_prefix is invalid")
		}
		if r.Commands {
			prefixes := commandPrefixes[conversationKey]
			if prefixes == nil {
				prefixes = map[string]bool{}
				commandPrefixes[conversationKey] = prefixes
			}
			normPrefix := strings.TrimSpace(r.CommandPrefix)
			if prefixes[normPrefix] {
				return errors.New("command routes sharing a conversation require distinct command_prefix values")
			}
			prefixes[normPrefix] = true
		}
		if len(r.BotPrefix) > 256 || len(r.GamePrefix) > 256 {
			return errors.New("route prefix is too long")
		}
	}
	commandIDs := map[string]bool{}
	for _, command := range c.Commands {
		n, exists := nodes[command.NodeID]
		if !exists {
			return errors.New("command references unknown node")
		}
		if command.GroupID != "" && command.GroupID != n.NetworkID {
			return errors.New("command group_id does not match node network_id")
		}
		cmdKey := n.ID + "\x1f" + command.Name
		if !localID.MatchString(command.Name) || commandIDs[cmdKey] {
			return errors.New("invalid or duplicate command name")
		}
		commandIDs[cmdKey] = true
		for _, rid := range command.RouteIDs {
			if !routeIDs[rid] {
				return fmt.Errorf("command %s references unknown route %s", command.Name, rid)
			}
		}
		switch command.Name {
		case "bind", "unbind", "bindings", "online", "help", "profile", "inventory", "tps", "resetpassword", "changepassword", "setemail":
			return errors.New("command name is reserved")
		}
		allowed := false
		for _, a := range n.Actions {
			if a == "command.execute" {
				allowed = true
			}
		}
		if !allowed {
			return errors.New("command node must allow command.execute")
		}
		if strings.TrimSpace(command.Template) == "" || len(command.Template) > 2048 || strings.ContainsAny(command.Template, "\r\n\x00") || command.CooldownSeconds < 1 || command.CooldownSeconds > 86400 || len(command.Arguments) > 16 {
			return errors.New("invalid command template, arguments or cooldown")
		}
		for _, pattern := range command.Arguments {
			if len(pattern) > 512 {
				return errors.New("command argument pattern too long")
			}
			if _, err := regexp.Compile("^(?:" + pattern + ")$"); err != nil {
				return err
			}
		}
		for _, match := range placeholder.FindAllStringSubmatch(command.Template, -1) {
			if match[1] == "player" && command.RequireBinding {
				continue
			}
			valid := false
			for i := range command.Arguments {
				if match[1] == fmt.Sprint(i) {
					valid = true
				}
			}
			if !valid {
				return fmt.Errorf("unknown or unsafe command placeholder %s", match[0])
			}
		}
	}
	if err := c.validatePasswordReset(nodes); err != nil {
		return err
	}
	return c.validateTasks()
}

func (c Config) validatePasswordReset(nodes map[string]Node) error {
	pr := c.PasswordReset
	if pr.CooldownSeconds < 0 || pr.CooldownSeconds > 86400 {
		return errors.New("password_reset.cooldown_seconds must be between 0 and 86400")
	}
	if pr.TemporaryPasswordLength != 0 && (pr.TemporaryPasswordLength < 8 || pr.TemporaryPasswordLength > 32) {
		return errors.New("password_reset.temporary_password_length must be between 8 and 32")
	}
	switch strings.ToLower(strings.TrimSpace(pr.DeliveryMode)) {
	case "", "auto", "private_message", "email", "both", "reply", "admin":
	default:
		return errors.New("password_reset.delivery_mode is invalid")
	}
	switch strings.ToLower(strings.TrimSpace(pr.ExecutionMode)) {
	case "", "auto", "bridge", "command":
	default:
		return errors.New("password_reset.execution_mode is invalid")
	}
	if pr.TargetNodeID != "" {
		if _, ok := nodes[pr.TargetNodeID]; !ok {
			return fmt.Errorf("password_reset.target_node_id references unknown node %s", pr.TargetNodeID)
		}
	}
	if tmpl := strings.TrimSpace(pr.CommandTemplate); tmpl != "" {
		if len(tmpl) > 256 || strings.ContainsAny(tmpl, "\r\n\x00;") {
			return errors.New("password_reset.command_template is invalid")
		}
		if pr.Enabled && strings.EqualFold(strings.TrimSpace(pr.ExecutionMode), "command") {
			if !strings.Contains(tmpl, "{player}") || !strings.Contains(tmpl, "{password}") {
				return errors.New("password_reset.command_template must include {player} and {password}")
			}
		}
	} else if pr.Enabled && strings.EqualFold(strings.TrimSpace(pr.ExecutionMode), "command") {
		return errors.New("password_reset.command_template is required when execution_mode is command")
	}
	s := pr.SMTP
	if s.Password != "" && !validRef(s.Password) {
		return errors.New("password_reset.smtp.password must reference env:NAME or file:NAME")
	}
	if s.Port < 0 || s.Port > 65535 {
		return errors.New("password_reset.smtp.port must be between 1 and 65535")
	}
	if strings.ContainsAny(s.Host, "\r\n\x00/@?#* ") || strings.ContainsAny(s.FromName, "\r\n\x00") || strings.ContainsAny(s.SubjectTemplate, "\r\n\x00") {
		return errors.New("password_reset.smtp contains invalid control or host characters")
	}
	if s.RecipientDomain != "" && (strings.ContainsAny(s.RecipientDomain, " @\r\n\x00") || strings.HasPrefix(s.RecipientDomain, ".") || strings.HasSuffix(s.RecipientDomain, ".")) {
		return errors.New("password_reset.smtp.recipient_domain is invalid")
	}
	if s.FromAddress != "" {
		addr, err := mail.ParseAddress(strings.TrimSpace(s.FromAddress))
		if err != nil || addr.Name != "" || addr.Address != strings.TrimSpace(s.FromAddress) {
			return errors.New("password_reset.smtp.from_address must be a plain email address")
		}
	}
	sec := strings.ToLower(strings.TrimSpace(s.Security))
	switch sec {
	case "", "ssl", "starttls", "none":
	default:
		return errors.New("password_reset.smtp.security must be ssl, starttls or none")
	}
	if s.Enabled {
		if strings.TrimSpace(s.Host) == "" || s.Port < 1 {
			return errors.New("password_reset.smtp requires host and port when enabled")
		}
		if sec == "none" && !strings.EqualFold(s.Host, "localhost") && !loopback(s.Host) && !s.AllowInsecureRemote {
			return errors.New("password_reset.smtp with security=none on non-loopback hosts requires allow_insecure_remote")
		}
		if strings.TrimSpace(s.FromAddress) == "" {
			return errors.New("password_reset.smtp.from_address is required when enabled")
		}
	}
	return nil
}

func (c Config) Node(id string) (Node, bool) {
	for _, n := range c.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

// EffectiveGroups returns explicit server_groups merged with any implicit groups
// derived from configured nodes, preserving deterministic order.
func (c Config) EffectiveGroups() []EffectiveGroup {
	order := []string{}
	byID := map[string]*EffectiveGroup{}
	for _, g := range c.ServerGroups {
		whitelist := true
		if g.WhitelistEnabled != nil {
			whitelist = *g.WhitelistEnabled
		}
		b := c.Binding
		if g.Binding != nil {
			b = *g.Binding
		}
		mode := g.IdentityMode
		if mode == "" {
			mode = "online"
		}
		name := g.Name
		if name == "" {
			name = g.ID
		}
		byID[g.ID] = &EffectiveGroup{
			ID:               g.ID,
			Name:             name,
			IdentityMode:     mode,
			WhitelistEnabled: whitelist,
			Binding:          b,
			NodeIDs:          []string{},
			Notes:            g.Notes,
		}
		order = append(order, g.ID)
	}
	for _, n := range c.Nodes {
		eg, exists := byID[n.NetworkID]
		if !exists {
			eg = &EffectiveGroup{
				ID:               n.NetworkID,
				Name:             n.NetworkID,
				IdentityMode:     n.IdentityMode,
				WhitelistEnabled: true,
				Binding:          c.Binding,
				NodeIDs:          []string{},
			}
			byID[n.NetworkID] = eg
			order = append(order, n.NetworkID)
		} else if eg.IdentityMode == "" || (n.IdentityMode != "" && len(eg.NodeIDs) == 0) {
			// Check explicit declared IdentityMode vs inferred
			for _, sg := range c.ServerGroups {
				if sg.ID == n.NetworkID && sg.IdentityMode == "" {
					eg.IdentityMode = n.IdentityMode
				}
			}
		}
		eg.NodeIDs = append(eg.NodeIDs, n.ID)
	}
	out := make([]EffectiveGroup, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

func (c Config) Group(id string) (EffectiveGroup, bool) {
	for _, g := range c.EffectiveGroups() {
		if g.ID == id {
			return g, true
		}
	}
	return EffectiveGroup{}, false
}

func (c Config) BindingFor(networkID string) Binding {
	if g, ok := c.Group(networkID); ok {
		return g.Binding
	}
	return c.Binding
}

func (c Config) WhitelistEnabledFor(networkID string) bool {
	if g, ok := c.Group(networkID); ok {
		return g.WhitelistEnabled
	}
	return true
}

func (c Config) ResolveBindingPolicy(networkID string) (Binding, bool) {
	if g, ok := c.Group(networkID); ok {
		return g.Binding, g.WhitelistEnabled
	}
	return c.Binding, true
}

func (c Config) validateDatabase() error {
	driver := strings.ToLower(strings.TrimSpace(c.Database.Driver))
	if driver == "" {
		driver = "sqlite"
	}
	switch driver {
	case "sqlite", "sqlite3":
		if strings.ContainsAny(c.Database.DSN, "\r\n\x00") || len(c.Database.DSN) > 1024 {
			return errors.New("database.dsn is invalid")
		}
	case "mysql", "postgres", "postgresql":
		dsn := strings.TrimSpace(c.Database.DSN)
		if dsn == "" || len(dsn) > 2048 || strings.ContainsAny(dsn, "\r\n\x00") {
			return errors.New("database.dsn must be configured for mysql or postgres")
		}
	default:
		return fmt.Errorf("unsupported database driver %q", c.Database.Driver)
	}
	if c.Database.MaxOpenConns < 0 || c.Database.MaxOpenConns > 256 || c.Database.MaxIdleConns < 0 || c.Database.MaxIdleConns > 256 {
		return errors.New("database connection pool limits must be between 0 and 256")
	}
	return nil
}

func ResolvePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
