// Package runtime embeds the ShitBotUltra Core in a CLI, service or other Go host.
// It does not parse flags, install signal handlers, exit the process or start a UI.
package runtime

import (
	"log/slog"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/update"
)

const ComponentID = "shitbotteam.ultra.core"
const AdminAPIVersion = 1

type Options struct {
	// ConfigDir defaults to the user's application configuration directory.
	// New is side-effect free; Run takes exclusive ownership of this directory.
	ConfigDir string
	Logger    *slog.Logger
	Version   string
	// AdapterFactories adds compiled-in protocols without importing internals.
	// Built-in protocol names cannot be replaced.
	AdapterFactories map[string]adapter.Factory
	// Updates belongs to the host executable, not to the Core Go module.
	// Nil disables network checks and installation APIs.
	Updates *update.Options
	// WebUI overrides the initial page switch; the authenticated API can change
	// it later. Nil uses the persisted configuration.
	WebUI *bool
	// Port overrides the HTTP/WebSocket listener port in cfg.HTTP.Listen when
	// set between 1 and 65535 without modifying config.yaml on disk.
	Port int
	// DesktopToken is an optional ephemeral token supplied by a co-located
	// Desktop host; accepted only on loopback connections so WebUI admin token
	// rotation does not disconnect the local Desktop process.
	DesktopToken string
}

type NodeStatus struct {
	ID               string                    `json:"id"`
	NetworkID        string                    `json:"network_id"`
	ServerID         string                    `json:"server_id"`
	Connected        bool                      `json:"connected"`
	BootID           string                    `json:"boot_id,omitempty"`
	Platform         string                    `json:"platform,omitempty"`
	ProtocolVersion  int                       `json:"protocol_version,omitempty"`
	MCAPIVersion     string                    `json:"mc_api_version,omitempty"`
	AdapterVersion   string                    `json:"adapter_version,omitempty"`
	MinecraftVersion string                    `json:"minecraft_version,omitempty"`
	Features         []string                  `json:"features,omitempty"`
	Compatibility    *bridge.Compatibility     `json:"compatibility,omitempty"`
	LastErrorCode    string                    `json:"last_error_code,omitempty"`
	LastErrorMessage string                    `json:"last_error_message,omitempty"`
	LastAttemptAt    time.Time                 `json:"last_attempt_at,omitempty"`
	Capabilities     []string                  `json:"capabilities"`
	AllowedActions   []string                  `json:"allowed_actions"`
	Since            time.Time                 `json:"since,omitempty"`
	Telemetry        *bridge.ServerPerformance `json:"telemetry,omitempty"`
}

type HostMetrics struct {
	MeasuredAt     time.Time `json:"measured_at"`
	UptimeSeconds  int64     `json:"uptime_seconds"`
	OS             string    `json:"os"`
	Arch           string    `json:"arch"`
	NumCPU         int       `json:"num_cpu"`
	CPUPercent     *float64  `json:"cpu_percent,omitempty"`
	MemoryRSSBytes uint64    `json:"memory_rss_bytes,omitempty"`
	HeapAllocBytes uint64    `json:"heap_alloc_bytes"`
	HeapSysBytes   uint64    `json:"heap_sys_bytes"`
	SysBytes       uint64    `json:"sys_bytes"`
	Goroutines     int       `json:"goroutines"`
	DatabaseDriver string    `json:"database_driver,omitempty"`
}

type Status struct {
	Component             string           `json:"component"`
	Version               string           `json:"version"`
	AdminAPIVersion       int              `json:"admin_api_version"`
	BridgeProtocolVersion int              `json:"bridge_protocol_version"`
	InstanceID            string           `json:"instance_id"`
	State                 string           `json:"state"`
	URL                   string           `json:"url,omitempty"`
	StartedAt             time.Time        `json:"started_at,omitempty"`
	Nodes                 []NodeStatus     `json:"nodes"`
	Adapters              []adapter.Status `json:"adapters"`
	HostMetrics           *HostMetrics     `json:"host_metrics,omitempty"`
	LastError             string           `json:"last_error,omitempty"`
	WebUIEnabled          bool             `json:"webui_enabled"`
	DefaultAdminToken     bool             `json:"default_admin_token"`
	HasCustomAdminToken   bool             `json:"has_custom_admin_token"`
	PublicListener        bool             `json:"public_listener"`
}

type Validation struct {
	Valid  bool     `json:"valid"`
	Errors []string `json:"errors"`
}
