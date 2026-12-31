package bridge

import (
	"strings"
	"testing"
)

func TestEvaluateCompatibility(t *testing.T) {
	base := Hello{
		ProtocolVersion:  Version,
		AdapterVersion:   "1.0.0",
		MCAPIVersion:     LatestMCAPIVersion,
		NodeID:           "node-1",
		NetworkID:        "main",
		ServerID:         "survival",
		Platform:         "paper",
		MinecraftVersion: "1.21.4",
		BootID:           "boot-1",
	}

	t.Run("latest release matches baseline", func(t *testing.T) {
		c := EvaluateCompatibility(base, "1.2.3")
		if c.Status != CompatLatest || c.UpdateRequired || c.UpdateAvailable {
			t.Fatalf("unexpected compat: %+v", c)
		}
		if c.CoreVersion != "1.2.3" || c.CoreProtocolVersion != Version || len(c.Features) == 0 {
			t.Fatalf("missing core metadata: %+v", c)
		}
	})

	t.Run("snapshot of latest baseline counts as latest", func(t *testing.T) {
		h := base
		h.MCAPIVersion = LatestMCAPIVersion + "-SNAPSHOT"
		c := EvaluateCompatibility(h, "dev")
		if c.Status != CompatLatest || c.UpdateRequired || c.UpdateAvailable {
			t.Fatalf("expected snapshot baseline to be latest, got %+v", c)
		}
	})

	t.Run("v-prefixed latest matches baseline", func(t *testing.T) {
		h := base
		h.MCAPIVersion = "v" + LatestMCAPIVersion
		c := EvaluateCompatibility(h, "dev")
		if c.Status != CompatLatest {
			t.Fatalf("expected v-prefixed version to match latest, got %+v", c)
		}
	})

	t.Run("older mc-api below minimum is incompatible", func(t *testing.T) {
		h := base
		h.MCAPIVersion = "0.1.0"
		c := EvaluateCompatibility(h, "1.0.0")
		if c.Status != CompatIncompatible || !c.UpdateRequired || !c.UpdateAvailable || c.UpdateURL == "" || !strings.Contains(c.Message, "0.1.0") {
			t.Fatalf("expected incompatible verdict, got %+v", c)
		}
	})

	t.Run("newer mc-api is ahead but compatible", func(t *testing.T) {
		h := base
		h.MCAPIVersion = "0.9.0"
		c := EvaluateCompatibility(h, "1.0.0")
		if c.Status != CompatAhead || c.UpdateRequired {
			t.Fatalf("expected ahead verdict, got %+v", c)
		}
	})

	t.Run("legacy client without mc_api_version allowed with update hint", func(t *testing.T) {
		h := base
		h.MCAPIVersion = ""
		c := EvaluateCompatibility(h, "1.0.0")
		if AllowLegacyWithoutMCAPIVersion {
			if c.Status != CompatCompatible || c.UpdateRequired || !c.UpdateAvailable {
				t.Fatalf("expected legacy compatible verdict, got %+v", c)
			}
		} else if c.Status != CompatIncompatible || !c.UpdateRequired {
			t.Fatalf("expected legacy incompatible verdict, got %+v", c)
		}
	})

	t.Run("protocol mismatch older and newer are incompatible", func(t *testing.T) {
		oldProto := base
		oldProto.ProtocolVersion = 0
		if c := EvaluateCompatibility(oldProto, "1.0.0"); c.Status != CompatIncompatible || !c.UpdateRequired {
			t.Fatalf("old protocol verdict = %+v", c)
		}
		newProto := base
		newProto.ProtocolVersion = MaxProtocolVersion + 1
		if c := EvaluateCompatibility(newProto, "1.0.0"); c.Status != CompatIncompatible || !c.UpdateRequired {
			t.Fatalf("newer protocol verdict = %+v", c)
		}
	})

	t.Run("non-semver mc-api stays compatible with warning", func(t *testing.T) {
		h := base
		h.MCAPIVersion = "custom-build"
		c := EvaluateCompatibility(h, "1.0.0")
		if c.Status != CompatCompatible || c.UpdateRequired {
			t.Fatalf("custom semver verdict = %+v", c)
		}
	})
}
