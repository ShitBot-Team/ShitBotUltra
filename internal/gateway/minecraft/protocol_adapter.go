package minecraft

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

// protocolAdapter isolates wire decoding/encoding differences across Bridge protocol versions.
//
// When adding a new protocol major version (for example v2) while keeping v1 clients working:
//  1. Add a v2ProtocolAdapter implementing protocolAdapter (translating v2 envelopes/payloads
//     to Core's canonical bridge.Envelope / bridge.Hello / bridge.Welcome types).
//  2. Register it in protocolAdapters below.
//  3. Set bridge.MinProtocolVersion = 1, bridge.Version = 2, bridge.MaxProtocolVersion = 2.
//
// When introducing a breaking update that older clients must not connect to:
//
//	Bump bridge.MinProtocolVersion (and/or bridge.MinCompatibleMCAPIVersion) in api/bridge/v1/compat.go.
//	Core will reject incompatible authenticated nodes with control/handshake.rejected + HTTP/WS 1008
//	and show an "incompatible / update required" status in WebUI.
type protocolAdapter interface {
	version() int
	decodeEnvelope(data []byte) (bridge.Envelope, error)
	encodeEnvelope(e bridge.Envelope) ([]byte, error)
	decodeHello(env bridge.Envelope) (bridge.Hello, error)
	buildWelcome(w bridge.Welcome) bridge.Welcome
}

var protocolAdapters = map[int]protocolAdapter{
	bridge.Version: v1ProtocolAdapter{},
}

func selectProtocolAdapter(protocolVersion int) (protocolAdapter, bool) {
	if !bridge.SupportedProtocolVersion(protocolVersion) {
		return nil, false
	}
	pa, ok := protocolAdapters[protocolVersion]
	return pa, ok
}

type v1ProtocolAdapter struct{}

func (v1ProtocolAdapter) version() int { return 1 }

func (v1ProtocolAdapter) decodeEnvelope(data []byte) (bridge.Envelope, error) {
	var e bridge.Envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return bridge.Envelope{}, err
	}
	return e, nil
}

func (v1ProtocolAdapter) encodeEnvelope(e bridge.Envelope) ([]byte, error) {
	return json.Marshal(e)
}

func (v1ProtocolAdapter) decodeHello(env bridge.Envelope) (bridge.Hello, error) {
	var hello bridge.Hello
	if err := json.Unmarshal(env.Payload, &hello); err != nil {
		return bridge.Hello{}, err
	}
	return hello, nil
}

func (v1ProtocolAdapter) buildWelcome(w bridge.Welcome) bridge.Welcome {
	return w
}

func validateOptionalHelloMetadata(hello bridge.Hello) error {
	if hello.MCAPIVersion != "" && (len(hello.MCAPIVersion) > 64 || !adapter.ValidID(hello.MCAPIVersion)) {
		return fmt.Errorf("invalid mc_api_version")
	}
	if len(hello.ProtocolVersions) > 16 {
		return fmt.Errorf("too many protocol_versions")
	}
	for _, pv := range hello.ProtocolVersions {
		if pv < 1 || pv > 9999 {
			return fmt.Errorf("invalid protocol version entry")
		}
	}
	if hello.MinProtocolVersion != 0 && (hello.MinProtocolVersion < 1 || hello.MinProtocolVersion > 9999) {
		return fmt.Errorf("invalid min_protocol_version")
	}
	if hello.MaxProtocolVersion != 0 && (hello.MaxProtocolVersion < 1 || hello.MaxProtocolVersion > 9999) {
		return fmt.Errorf("invalid max_protocol_version")
	}
	if hello.MinProtocolVersion != 0 && hello.MaxProtocolVersion != 0 && hello.MinProtocolVersion > hello.MaxProtocolVersion {
		return fmt.Errorf("invalid protocol version range")
	}
	if len(hello.Features) > 64 {
		return fmt.Errorf("too many features")
	}
	for _, feature := range hello.Features {
		if !adapter.ValidID(feature) {
			return fmt.Errorf("invalid feature id")
		}
	}
	return nil
}

// CompatEvent describes an authenticated version compatibility event emitted by Hub.
type CompatEvent struct {
	NodeID           string               `json:"node_id"`
	NetworkID        string               `json:"network_id"`
	ServerID         string               `json:"server_id"`
	ProtocolVersion  int                  `json:"protocol_version"`
	MCAPIVersion     string               `json:"mc_api_version,omitempty"`
	AdapterVersion   string               `json:"adapter_version,omitempty"`
	MinecraftVersion string               `json:"minecraft_version,omitempty"`
	Compatibility    bridge.Compatibility `json:"compatibility"`
}

type rejectedNodeSnapshot struct {
	ProtocolVersion  int
	MCAPIVersion     string
	AdapterVersion   string
	MinecraftVersion string
	Platform         string
	Compatibility    bridge.Compatibility
	ErrorCode        string
	ErrorMessage     string
	AttemptedAt      time.Time
}

func cloneCompatibility(c *bridge.Compatibility) *bridge.Compatibility {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Features != nil {
		cp.Features = slices.Clone(c.Features)
	}
	return &cp
}

func compatNoticeKey(nodeID string, compat bridge.Compatibility) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s", nodeID, compat.Status, compat.ClientProtocolVersion, compat.ClientMCAPIVersion, compat.ClientAdapterVersion)
}
