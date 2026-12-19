package admin

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Pages applies the same Host/Origin policy as the management API. Only the
// login shell is public; every operation continues to require a Bearer token.
func (h *Handler) Pages() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.checkOrigin(w, r) {
			h.engine.WebUI.ServeHTTP(w, r)
		}
	})
}

func (h *Handler) registerWebUI() {
	h.mux.HandleFunc("GET /api/v1/webui", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, h.engine.WebUI.Status())
	})
	h.mux.HandleFunc("PUT /api/v1/webui", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Enabled == nil {
			respond(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "INVALID_INPUT", "message": "需要 enabled 布尔字段"}})
			return
		}
		if h.engine.ConfigStore != nil {
			raw, err := json.Marshal(*body.Enabled)
			if err != nil {
				writeError(w, err)
				return
			}
			doc, _, rr, err := h.engine.PatchConfigSections(r.Context(), map[string]json.RawMessage{"webui": raw}, "")
			if err != nil {
				writeError(w, err)
				return
			}
			w.Header().Set("ETag", strconv.Quote(doc.Revision))
			h.engine.Events.Publish("config.saved", map[string]bool{"restart_required": rr})
		} else {
			h.engine.WebUI.SetEnabled(*body.Enabled)
		}
		h.engine.Events.Publish("webui.changed", h.engine.WebUI.Status())
		respond(w, http.StatusOK, h.engine.WebUI.Status())
	})
	h.mux.HandleFunc("GET /api/v1/networks", h.networks)
}

func (h *Handler) networks(w http.ResponseWriter, r *http.Request) {
	type node struct {
		ID       string `json:"id"`
		ServerID string `json:"server_id"`
	}
	type network struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		IdentityMode     string   `json:"identity_mode"`
		WhitelistEnabled bool     `json:"whitelist_enabled"`
		Nodes            []node   `json:"nodes"`
		Routes           []string `json:"routes"`
	}
	cfg := h.engine.CurrentConfig()
	groups := cfg.EffectiveGroups()
	items := make([]network, 0, len(groups))
	for _, g := range groups {
		item := network{
			ID:               g.ID,
			Name:             g.Name,
			IdentityMode:     g.IdentityMode,
			WhitelistEnabled: g.WhitelistEnabled,
			Nodes:            []node{},
			Routes:           []string{},
		}
		for _, nid := range g.NodeIDs {
			if n, ok := cfg.Node(nid); ok {
				item.Nodes = append(item.Nodes, node{ID: n.ID, ServerID: n.ServerID})
			}
		}
		items = append(items, item)
	}
	for _, route := range cfg.Routes {
		if len(route.NodeIDs) == 0 {
			continue
		}
		n, _ := cfg.Node(route.NodeIDs[0])
		for i := range items {
			if items[i].ID == n.NetworkID {
				items[i].Routes = append(items[i].Routes, route.ID)
			}
		}
	}
	slices.SortFunc(items, func(a, b network) int { return strings.Compare(a.ID, b.ID) })
	respond(w, http.StatusOK, map[string]any{"items": items})
}
