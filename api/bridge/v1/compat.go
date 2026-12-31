package bridge

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Compatibility policy — single source of truth for Core ↔ MC-API / plugin version checks.
//
// How to evolve Core:
//   - Additive (non-breaking) changes (new optional fields, new events, new capabilities):
//     Keep MinProtocolVersion unchanged; optionally bump LatestMCAPIVersion and add feature names to KnownFeatures.
//   - Breaking changes that require old clients to update:
//     Bump Version and MinProtocolVersion (and/or MinCompatibleMCAPIVersion), and set
//     AllowLegacyWithoutMCAPIVersion = false if clients without mc_api_version can no longer work.
//   - Dual-version transition (e.g. supporting both v1 and v2):
//     Register a new protocolAdapter in internal/gateway/minecraft/protocol_adapter.go,
//     keep MinProtocolVersion = 1 and bump Version / MaxProtocolVersion = 2.
const (
	MinProtocolVersion = 1
	MaxProtocolVersion = 1

	LatestMCAPIVersion             = "0.2.0"
	MinCompatibleMCAPIVersion      = "0.2.0"
	AllowLegacyWithoutMCAPIVersion = true

	// Optional plugin-level policy (leave empty until host plugin versions are stabilized).
	LatestAdapterVersion        = ""
	MinCompatibleAdapterVersion = ""

	MCAPIRepositoryURL   = "https://github.com/ShitBot-Team/ShitBotUltra-MC-API/releases"
	AdapterRepositoryURL = "https://github.com/ShitBot-Team/ShitBotUltra-Minecraft/releases"

	CompatLatest       = "latest"
	CompatCompatible   = "compatible"
	CompatOutdated     = "outdated"
	CompatAhead        = "ahead"
	CompatIncompatible = "incompatible"
	CompatUnknown      = "unknown"
)

// KnownFeatures advertises additive Bridge capabilities supported by this Core build.
var KnownFeatures = []string{
	"compat.v1",
	"telemetry.push",
	"password.bridge",
	"permission.check",
	"placeholder.resolve",
}

// Compatibility describes the version compatibility verdict between Core and a Minecraft node.
type Compatibility struct {
	Status                string   `json:"status"`
	CoreVersion           string   `json:"core_version,omitempty"`
	CoreProtocolVersion   int      `json:"core_protocol_version"`
	MinProtocolVersion    int      `json:"min_protocol_version"`
	MaxProtocolVersion    int      `json:"max_protocol_version"`
	ClientProtocolVersion int      `json:"client_protocol_version,omitempty"`
	ClientMCAPIVersion    string   `json:"client_mc_api_version,omitempty"`
	ClientAdapterVersion  string   `json:"client_adapter_version,omitempty"`
	MinMCAPIVersion       string   `json:"min_mc_api_version,omitempty"`
	LatestMCAPIVersion    string   `json:"latest_mc_api_version,omitempty"`
	MinAdapterVersion     string   `json:"min_adapter_version,omitempty"`
	LatestAdapterVersion  string   `json:"latest_adapter_version,omitempty"`
	UpdateRequired        bool     `json:"update_required"`
	UpdateAvailable       bool     `json:"update_available"`
	Message               string   `json:"message,omitempty"`
	UpdateURL             string   `json:"update_url,omitempty"`
	Features              []string `json:"features,omitempty"`
}

// HandshakeRejected is sent as a control envelope payload when an authenticated node
// fails protocol or minimum version compatibility checks and must update.
type HandshakeRejected struct {
	Code                  string        `json:"code"`
	Message               string        `json:"message"`
	ClientProtocolVersion int           `json:"client_protocol_version,omitempty"`
	CoreProtocolVersion   int           `json:"core_protocol_version"`
	MinProtocolVersion    int           `json:"min_protocol_version"`
	MaxProtocolVersion    int           `json:"max_protocol_version"`
	Compatibility         Compatibility `json:"compatibility"`
}

// CompatStatusNotice is sent as an optional control envelope payload if Core updates
// a connected session's compatibility advisory.
type CompatStatusNotice struct {
	Compatibility Compatibility `json:"compatibility"`
}

// SupportedProtocolVersion reports whether v is accepted by this Core build.
func SupportedProtocolVersion(v int) bool {
	return v >= MinProtocolVersion && v <= MaxProtocolVersion
}

// EvaluateCompatibility computes the compatibility status for a node's hello handshake.
// It is pure and deterministic (no network calls) and never exposes secret material.
func EvaluateCompatibility(hello Hello, coreVersion string) Compatibility {
	c := Compatibility{
		Status:                CompatCompatible,
		CoreVersion:           strings.TrimSpace(coreVersion),
		CoreProtocolVersion:   Version,
		MinProtocolVersion:    MinProtocolVersion,
		MaxProtocolVersion:    MaxProtocolVersion,
		ClientProtocolVersion: hello.ProtocolVersion,
		ClientMCAPIVersion:    strings.TrimSpace(hello.MCAPIVersion),
		ClientAdapterVersion:  strings.TrimSpace(hello.AdapterVersion),
		MinMCAPIVersion:       MinCompatibleMCAPIVersion,
		LatestMCAPIVersion:    LatestMCAPIVersion,
		MinAdapterVersion:     MinCompatibleAdapterVersion,
		LatestAdapterVersion:  LatestAdapterVersion,
		Features:              slices.Clone(KnownFeatures),
	}

	if hello.ProtocolVersion < MinProtocolVersion {
		c.Status = CompatIncompatible
		c.UpdateRequired = true
		c.UpdateAvailable = true
		c.UpdateURL = MCAPIRepositoryURL
		c.Message = fmt.Sprintf("Bridge 协议版本过旧（客户端 v%d，Core 要求 v%d–v%d），请更新 MC API 与游戏端插件", hello.ProtocolVersion, MinProtocolVersion, MaxProtocolVersion)
		return c
	}
	if hello.ProtocolVersion > MaxProtocolVersion {
		c.Status = CompatIncompatible
		c.UpdateRequired = true
		c.UpdateAvailable = true
		c.UpdateURL = MCAPIRepositoryURL
		c.Message = fmt.Sprintf("游戏端 Bridge 协议版本（v%d）高于当前 Core（v%d–v%d），请更新 Core 或使用匹配的游戏端插件", hello.ProtocolVersion, MinProtocolVersion, MaxProtocolVersion)
		return c
	}

	if c.ClientMCAPIVersion == "" {
		if !AllowLegacyWithoutMCAPIVersion {
			c.Status = CompatIncompatible
			c.UpdateRequired = true
			c.UpdateAvailable = true
			c.UpdateURL = MCAPIRepositoryURL
			c.Message = fmt.Sprintf("游戏端未上报 MC API 版本，当前 Core 最低要求 %s，请更新 MC API 与游戏端插件", MinCompatibleMCAPIVersion)
			return c
		}
		c.Status = CompatCompatible
		c.UpdateAvailable = LatestMCAPIVersion != ""
		c.UpdateURL = MCAPIRepositoryURL
		if LatestMCAPIVersion != "" {
			c.Message = fmt.Sprintf("旧版客户端未上报 MC API 版本，当前协议兼容，建议升级至 %s", LatestMCAPIVersion)
		} else {
			c.Message = "旧版客户端未上报 MC API 版本，当前协议兼容"
		}
		return c
	}

	clientVer, clientSnapshot, clientValid := parseSemver(c.ClientMCAPIVersion)
	if !clientValid {
		c.Status = CompatCompatible
		c.Message = fmt.Sprintf("MC API 版本标识（%s）非标准语义化版本，已按协议 v%d 兼容连接", c.ClientMCAPIVersion, hello.ProtocolVersion)
		return checkAdapterCompatibility(c)
	}

	if MinCompatibleMCAPIVersion != "" {
		if minVer, _, ok := parseSemver(MinCompatibleMCAPIVersion); ok {
			cmp := compareWithSnapshot(clientVer, clientSnapshot, minVer)
			if cmp < 0 {
				c.Status = CompatIncompatible
				c.UpdateRequired = true
				c.UpdateAvailable = true
				c.UpdateURL = MCAPIRepositoryURL
				c.Message = fmt.Sprintf("MC API 版本过旧（当前 %s，Core 最低要求 %s），存在破坏性更新，请更新至 %s", c.ClientMCAPIVersion, MinCompatibleMCAPIVersion, fallbackLatest(LatestMCAPIVersion, MinCompatibleMCAPIVersion))
				return c
			}
		}
	}

	if LatestMCAPIVersion != "" {
		if latestVer, _, ok := parseSemver(LatestMCAPIVersion); ok {
			cmp := compareWithSnapshot(clientVer, clientSnapshot, latestVer)
			switch {
			case cmp < 0:
				c.Status = CompatOutdated
				c.UpdateAvailable = true
				c.UpdateURL = MCAPIRepositoryURL
				c.Message = fmt.Sprintf("MC API 有新版本可用（当前 %s，最新 %s），当前仍可正常运行", c.ClientMCAPIVersion, LatestMCAPIVersion)
			case cmp == 0:
				c.Status = CompatLatest
				if clientSnapshot {
					c.Message = fmt.Sprintf("当前连接开发快照版 MC API（%s），与 Core 基线 %s 兼容", c.ClientMCAPIVersion, LatestMCAPIVersion)
				} else {
					c.Message = fmt.Sprintf("MC API %s 已是最新且完全兼容", c.ClientMCAPIVersion)
				}
			default:
				c.Status = CompatAhead
				c.Message = fmt.Sprintf("MC API 版本（%s）高于当前 Core 基线（%s），当前协议兼容，如遇异常建议更新 Core", c.ClientMCAPIVersion, LatestMCAPIVersion)
			}
		}
	}

	return checkAdapterCompatibility(c)
}

func checkAdapterCompatibility(c Compatibility) Compatibility {
	if c.ClientAdapterVersion == "" || strings.EqualFold(c.ClientAdapterVersion, "unknown") {
		return c
	}
	clientVer, clientSnapshot, ok := parseSemver(c.ClientAdapterVersion)
	if !ok {
		return c
	}
	if MinCompatibleAdapterVersion != "" {
		if minVer, _, ok := parseSemver(MinCompatibleAdapterVersion); ok && compareWithSnapshot(clientVer, clientSnapshot, minVer) < 0 {
			c.Status = CompatIncompatible
			c.UpdateRequired = true
			c.UpdateAvailable = true
			c.UpdateURL = AdapterRepositoryURL
			c.Message = fmt.Sprintf("游戏端插件版本过旧（当前 %s，Core 最低要求 %s），存在破坏性更新，请更新插件", c.ClientAdapterVersion, MinCompatibleAdapterVersion)
			return c
		}
	}
	if LatestAdapterVersion != "" && c.Status == CompatLatest {
		if latestVer, _, ok := parseSemver(LatestAdapterVersion); ok && compareWithSnapshot(clientVer, clientSnapshot, latestVer) < 0 {
			c.Status = CompatOutdated
			c.UpdateAvailable = true
			c.UpdateURL = AdapterRepositoryURL
			c.Message = fmt.Sprintf("游戏端插件有新版本可用（当前 %s，最新 %s），当前仍可正常运行", c.ClientAdapterVersion, LatestAdapterVersion)
		}
	}
	return c
}

func parseSemver(raw string) (canonical string, isSnapshot bool, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false, false
	}
	if strings.HasPrefix(s, "V") {
		s = "v" + s[1:]
	} else if !strings.HasPrefix(s, "v") {
		s = "v" + s
	}
	if !semver.IsValid(s) {
		return "", false, false
	}
	pre := semver.Prerelease(s)
	isSnapshot = strings.EqualFold(pre, "-SNAPSHOT")
	return s, isSnapshot, true
}

// compareWithSnapshot treats Maven development builds (e.g. 0.2.0-SNAPSHOT) as
// matching their Major.Minor.Patch baseline when comparing against a release version
// so local development builds of the current target line are not flagged outdated.
func compareWithSnapshot(clientVer string, clientSnapshot bool, targetVer string) int {
	if clientSnapshot && semver.Prerelease(targetVer) == "" {
		return semver.Compare(strings.TrimSuffix(clientVer, semver.Prerelease(clientVer)), targetVer)
	}
	return semver.Compare(clientVer, targetVer)
}

func fallbackLatest(latest, minVer string) string {
	if latest != "" {
		return latest
	}
	return minVer
}
