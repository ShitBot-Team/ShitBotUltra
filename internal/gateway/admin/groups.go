package admin

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/gateway/minecraft"
	"github.com/ShitBot-Team/ShitBotUltra/internal/player"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/driver"
)

type groupDetailResponse struct {
	ID               string                   `json:"id"`
	Name             string                   `json:"name"`
	IdentityMode     string                   `json:"identity_mode"`
	WhitelistEnabled bool                     `json:"whitelist_enabled"`
	Binding          config.Binding           `json:"binding"`
	Notes            string                   `json:"notes,omitempty"`
	Counts           player.Counts            `json:"counts"`
	Nodes            []minecraft.NodeStatus   `json:"nodes"`
	Routes           []config.Route           `json:"routes"`
	Commands         []config.Command         `json:"commands"`
	BlacklistCount   int                      `json:"blacklist_count"`
}

func (h *Handler) registerGroups() {
	h.mux.HandleFunc("GET /api/v1/groups", h.listGroups)
	h.mux.HandleFunc("GET /api/v1/groups/{id}", h.getGroup)
	h.mux.HandleFunc("GET /api/v1/groups/{id}/blacklist", h.listBlacklist)
	h.mux.HandleFunc("POST /api/v1/groups/{id}/blacklist", h.addBlacklist)
	h.mux.HandleFunc("DELETE /api/v1/groups/{id}/blacklist/{name}", h.removeBlacklist)
	h.mux.HandleFunc("POST /api/v1/groups/{id}/commands/simulate", h.simulateGroupCommand)
	h.mux.HandleFunc("GET /api/v1/groups/{id}/commands/diagnose", h.diagnoseGroupCommands)
	h.mux.HandleFunc("GET /api/v1/database", h.getDatabaseStatus)
	h.mux.HandleFunc("POST /api/v1/database/test", h.testDatabaseConnection)
}

func (h *Handler) buildGroupDetail(ctx context.Context, cfg config.Config, g config.EffectiveGroup, counts map[string]player.Counts, nodeMap map[string]minecraft.NodeStatus) (groupDetailResponse, error) {
	detail := groupDetailResponse{
		ID:               g.ID,
		Name:             g.Name,
		IdentityMode:     g.IdentityMode,
		WhitelistEnabled: g.WhitelistEnabled,
		Binding:          g.Binding,
		Notes:            g.Notes,
		Counts:           counts[g.ID],
		Nodes:            []minecraft.NodeStatus{},
		Routes:           []config.Route{},
		Commands:         []config.Command{},
	}
	for _, nid := range g.NodeIDs {
		if st, ok := nodeMap[nid]; ok {
			detail.Nodes = append(detail.Nodes, st)
		}
	}
	for _, route := range cfg.Routes {
		if len(route.NodeIDs) == 0 {
			continue
		}
		if n, ok := cfg.Node(route.NodeIDs[0]); ok && n.NetworkID == g.ID {
			detail.Routes = append(detail.Routes, route)
		}
	}
	for _, cmd := range cfg.Commands {
		if n, ok := cfg.Node(cmd.NodeID); ok && n.NetworkID == g.ID {
			detail.Commands = append(detail.Commands, cmd)
		}
	}
	var blCount int
	_ = h.engine.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM blacklist WHERE network_id=?", g.ID).Scan(&blCount)
	detail.BlacklistCount = blCount
	return detail, nil
}

func (h *Handler) listGroups(w http.ResponseWriter, r *http.Request) {
	cfg := h.engine.CurrentConfig()
	counts, err := h.engine.Players.Summary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	statuses := h.engine.Hub.Status()
	nodeMap := make(map[string]minecraft.NodeStatus, len(statuses))
	for _, st := range statuses {
		nodeMap[st.ID] = st
	}
	groups := cfg.EffectiveGroups()
	items := make([]groupDetailResponse, 0, len(groups))
	for _, g := range groups {
		detail, err := h.buildGroupDetail(r.Context(), cfg, g, counts, nodeMap)
		if err != nil {
			writeError(w, err)
			return
		}
		items = append(items, detail)
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) getGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cfg := h.engine.CurrentConfig()
	g, ok := cfg.Group(id)
	if !ok {
		writeError(w, fault.New("NOT_FOUND", "服务器群组不存在"))
		return
	}
	counts, err := h.engine.Players.Summary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	statuses := h.engine.Hub.Status()
	nodeMap := make(map[string]minecraft.NodeStatus, len(statuses))
	for _, st := range statuses {
		nodeMap[st.ID] = st
	}
	detail, err := h.buildGroupDetail(r.Context(), cfg, g, counts, nodeMap)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, detail)
}

func (h *Handler) listBlacklist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.network(id); err != nil {
		writeError(w, err)
		return
	}
	limit, offset, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := h.engine.Bindings.ListBlacklist(r.Context(), id, limit, offset)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) addBlacklist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mode, err := h.network(id)
	if err != nil {
		writeError(w, err)
		return
	}
	var body struct {
		PlayerName string `json:"player_name"`
		PlayerUUID string `json:"player_uuid,omitempty"`
		Reason     string `json:"reason,omitempty"`
		Kick       bool   `json:"kick,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	entry, err := h.engine.Bindings.AddBlacklist(r.Context(), binding.BlacklistEntry{
		NetworkID:  id,
		PlayerName: strings.TrimSpace(body.PlayerName),
		PlayerUUID: body.PlayerUUID,
		Reason:     strings.TrimSpace(body.Reason),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if body.Kick {
		kickReason := "你已被加入服务器群组黑名单"
		if entry.Reason != "" {
			kickReason += "：" + entry.Reason
		}
		for _, node := range h.engine.CurrentConfig().Nodes {
			if node.NetworkID == id && slices.Contains(node.Actions, "player.kick") {
				_, _ = h.engine.Hub.Request(r.Context(), node.ID, "player.kick", bridge.Kick{
					Player: bridge.Player{Name: entry.PlayerName, UUID: entry.PlayerUUID, IdentityMode: mode},
					Reason: kickReason,
				})
			}
		}
	}
	h.engine.Events.Publish("blacklist.changed", map[string]string{"network_id": id})
	respond(w, http.StatusCreated, entry)
}

func (h *Handler) removeBlacklist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.network(id); err != nil {
		writeError(w, err)
		return
	}
	if err := h.engine.Bindings.RemoveBlacklist(r.Context(), id, r.PathValue("name")); err != nil {
		writeError(w, err)
		return
	}
	h.engine.Events.Publish("blacklist.changed", map[string]string{"network_id": id})
	respond(w, http.StatusOK, map[string]bool{"removed": true})
}

func (h *Handler) simulateGroupCommand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req bootstrap.CommandSimulationRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.engine.SimulateCommand(r.Context(), id, req)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, res)
}

func (h *Handler) diagnoseGroupCommands(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	items, err := h.engine.DiagnoseGroupCommands(id)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) getDatabaseStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err := h.engine.DB.Ping(ctx)
	latency := time.Since(start).Milliseconds()
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	cfg := h.engine.CurrentConfig()
	respond(w, http.StatusOK, map[string]any{
		"driver":     string(h.engine.DB.Dialect()),
		"connected":  err == nil,
		"latency_ms": latency,
		"max_open":   cfg.Database.MaxOpenConns,
		"max_idle":   cfg.Database.MaxIdleConns,
		"has_secret": config.IsSecretRef(cfg.Database.DSN),
		"error":      errMsg,
	})
}

func (h *Handler) testDatabaseConnection(w http.ResponseWriter, r *http.Request) {
	var body config.Database
	if !decode(w, r, &body) {
		return
	}
	tmpCfg := config.Defaults()
	tmpCfg.Database = body
	if err := tmpCfg.Validate(); err != nil {
		writeError(w, fault.New("INVALID_INPUT", err.Error()))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	start := time.Now()
	if err := driver.Test(ctx, h.engine.Dir, body); err != nil {
		writeError(w, fault.New("UNAVAILABLE", "数据库连接测试失败："+err.Error()))
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"ok":         true,
		"driver":     strings.ToLower(strings.TrimSpace(body.Driver)),
		"latency_ms": time.Since(start).Milliseconds(),
	})
}
