package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
)

type settingsDocument struct {
	Revision        string        `json:"revision"`
	Config          config.Config `json:"config"`
	RestartRequired bool          `json:"restart_required"`
}

func (h *Handler) settingsDocument(doc config.Document) (settingsDocument, error) {
	cfg, err := config.Decode([]byte(doc.Text))
	if err != nil {
		return settingsDocument{}, err
	}
	cfg = normalizedSettings(cfg)
	return settingsDocument{Revision: doc.Revision, Config: cfg, RestartRequired: h.engine.RequiresRestart(cfg)}, nil
}

// JSON forms represent empty collections as []; YAML may load them as nil.
// Normalize copies, including nested slices, so a round trip does not invent a
// restart requirement or mutate the immutable running configuration.
func normalizedSettings(cfg config.Config) config.Config {
	cfg.HTTP.AllowedHosts = append([]string{}, cfg.HTTP.AllowedHosts...)
	cfg.Connections = append([]config.Connection{}, cfg.Connections...)
	for i := range cfg.Connections {
		// JSON form submissions and YAML use different concrete number types.
		// Compare a canonical JSON representation without mutating the running
		// connection's protocol settings.
		if len(cfg.Connections[i].Options) == 0 {
			cfg.Connections[i].Options = nil
			continue
		}
		data, err := json.Marshal(cfg.Connections[i].Options)
		if err == nil {
			var normalized map[string]any
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			if decoder.Decode(&normalized) == nil {
				cfg.Connections[i].Options = normalized
			}
		}
	}
	cfg.Nodes = append([]config.Node{}, cfg.Nodes...)
	cfg.ServerGroups = append([]config.ServerGroup{}, cfg.ServerGroups...)
	for i := range cfg.Nodes {
		cfg.Nodes[i].Actions = append([]string{}, cfg.Nodes[i].Actions...)
	}
	cfg.Routes = append([]config.Route{}, cfg.Routes...)
	for i := range cfg.Routes {
		cfg.Routes[i].NodeIDs = append([]string{}, cfg.Routes[i].NodeIDs...)
	}
	cfg.Commands = append([]config.Command{}, cfg.Commands...)
	cfg.Tasks = append([]config.Task{}, cfg.Tasks...)
	for i := range cfg.Commands {
		cfg.Commands[i].Arguments = append([]string{}, cfg.Commands[i].Arguments...)
		cfg.Commands[i].Roles = append([]string{}, cfg.Commands[i].Roles...)
	}
	return cfg
}

func (h *Handler) registerSettings() {
	h.mux.HandleFunc("GET /api/v1/config/sections", h.getSettings)
	h.mux.HandleFunc("PATCH /api/v1/config/sections", h.saveSettings)
}

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	doc := h.engine.CurrentDocument()
	cfg := normalizedSettings(h.engine.CurrentConfig())
	result := settingsDocument{
		Revision:        doc.Revision,
		Config:          cfg,
		RestartRequired: h.engine.RequiresRestart(cfg),
	}
	w.Header().Set("ETag", strconv.Quote(doc.Revision))
	respond(w, http.StatusOK, result)
}

func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	var sections map[string]json.RawMessage
	if !decode(w, r, &sections) {
		return
	}
	revision, err := strconv.Unquote(r.Header.Get("If-Match"))
	if err != nil || revision == "" {
		respond(w, http.StatusPreconditionRequired, map[string]any{"error": map[string]string{"code": "REVISION_REQUIRED", "message": "请提供读取配置时的 ETag"}})
		return
	}
	doc, cfg, restartRequired, err := h.engine.PatchConfigSections(r.Context(), sections, revision)
	if err != nil {
		writeError(w, err)
		return
	}
	result := settingsDocument{
		Revision:        doc.Revision,
		Config:          normalizedSettings(cfg),
		RestartRequired: restartRequired,
	}
	h.engine.Events.Publish("config.saved", map[string]bool{"restart_required": result.RestartRequired})
	w.Header().Set("ETag", strconv.Quote(doc.Revision))
	respond(w, http.StatusOK, result)
}
