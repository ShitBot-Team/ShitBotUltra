package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func doAdminJSONReq(t *testing.T, h http.Handler, method, path string, body any) (int, []byte) {
	t.Helper()
	var payload []byte
	var ct string
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		ct = "application/json"
	}
	rec := doAdminRaw(t, h, method, path, "127.0.0.1:8080", "http://127.0.0.1:8080", config.DefaultAdminToken, ct, "", payload)
	return rec.Code, rec.Body.Bytes()
}

func TestGroupEndpointsBlacklistSimulateDiagnoseAndDatabaseStatus(t *testing.T) {
	env := newAdminTestEnv(t, func(dir string, cfg *config.Config) {
		nodeTok := writeTestSecret(t, dir, "node-a.token", "node-a-secret-token-value-1234567890")
		botTok := writeTestSecret(t, dir, "bot.token", "onebot-secret-token-value-1234567890")

		cfg.ServerGroups = []config.ServerGroup{
			{ID: "grp-1", Name: "Survival 1", IdentityMode: "offline"},
			{ID: "grp-2", Name: "Creative Empty", IdentityMode: "online"},
		}
		cfg.Connections = []config.Connection{
			{ID: "qq", Type: "fake.bot", Enabled: true, Endpoint: "ws://127.0.0.1:3001", Token: botTok, AccountID: "123456"},
		}
		cfg.Nodes = []config.Node{
			{ID: "srv-a", NetworkID: "grp-1", ServerID: "srv-a", Token: nodeTok, IdentityMode: "offline", SessionAuthority: true, Actions: []string{"command.execute", "player.kick"}},
		}
		conv := adapter.Conversation{Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "7777"}, Kind: "group"}
		cfg.Routes = []config.Route{
			{ID: "r1", ConnectionID: "qq", Conversation: conv, NodeIDs: []string{"srv-a"}, Commands: true},
		}
		cfg.Commands = []config.Command{
			{Name: "broadcast", GroupID: "grp-1", NodeID: "srv-a", Template: "say {0}", Arguments: []string{".{1,32}"}, CooldownSeconds: 10},
		}
	})

	// Missing X-SBU-Client fails with 400 INVALID_REQUEST on loopback.
	noSBURec := httptest.NewRecorder()
	noSBUReq := httptest.NewRequest(http.MethodGet, "/api/v1/groups", nil)
	noSBUReq.Host = "127.0.0.1:8080"
	noSBUReq.RemoteAddr = "127.0.0.1:54321"
	env.handler.ServeHTTP(noSBURec, noSBUReq)
	if noSBURec.Code != http.StatusBadRequest || decodeAPIErrorCode(t, noSBURec.Body.Bytes()) != "INVALID_REQUEST" {
		t.Fatalf("expected 400 INVALID_REQUEST without X-SBU-Client, got %d: %s", noSBURec.Code, noSBURec.Body.String())
	}

	// GET /api/v1/groups lists both declared groups (even empty grp-2).
	statusCode, body := doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("GET /groups status=%d body=%s", statusCode, body)
	}
	var listResp struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil || len(listResp.Items) != 2 {
		t.Fatalf("GET /groups items=%+v err=%v", listResp.Items, err)
	}

	// Blacklist add, list, and delete scoped to grp-1.
	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/grp-1/blacklist", map[string]any{
		"player_name": "Griefer",
		"reason":      "grief",
	})
	if statusCode != http.StatusCreated {
		t.Fatalf("POST /groups/grp-1/blacklist = %d: %s", statusCode, body)
	}
	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/grp-1/blacklist", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("GET /groups/grp-1/blacklist = %d: %s", statusCode, body)
	}
	statusCode, _ = doAdminJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/grp-1/blacklist/Griefer", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("DELETE blacklist = %d", statusCode)
	}

	// Simulate & diagnose commands.
	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/grp-1/commands/simulate", map[string]any{
		"command_name": "broadcast",
		"args":         []string{"hello"},
	})
	if statusCode != http.StatusOK {
		t.Fatalf("POST simulate = %d: %s", statusCode, body)
	}
	var simResp struct {
		Allowed         bool   `json:"allowed"`
		RenderedCommand string `json:"rendered_command"`
	}
	if err := json.Unmarshal(body, &simResp); err != nil || !simResp.Allowed || simResp.RenderedCommand != "say hello" {
		t.Fatalf("unexpected simulate resp: %+v (%s)", simResp, body)
	}

	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/grp-1/commands/diagnose", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("GET diagnose = %d: %s", statusCode, body)
	}

	// Database status & SQLite connection test.
	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodGet, "/api/v1/database", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("GET /database = %d: %s", statusCode, body)
	}
	statusCode, body = doAdminJSONReq(t, env.handler, http.MethodPost, "/api/v1/database/test", map[string]any{
		"driver": "sqlite",
		"dsn":    "data/test-probe.sqlite",
	})
	if statusCode != http.StatusOK {
		t.Fatalf("POST /database/test = %d: %s", statusCode, body)
	}
}
