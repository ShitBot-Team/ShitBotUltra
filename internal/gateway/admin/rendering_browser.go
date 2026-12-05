package admin

import (
	"net/http"
	"strconv"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering"
)

func (h *Handler) requireBrowserManager(w http.ResponseWriter) *rendering.BrowserManager {
	if h.engine.Browser == nil {
		writeError(w, fault.New("UNSUPPORTED_CAPABILITY", "浏览器管理未初始化"))
		return nil
	}
	return h.engine.Browser
}

func (h *Handler) browserState(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	respond(w, http.StatusOK, mgr.State())
}

func (h *Handler) browserVersions(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	list, err := mgr.Versions(r.Context(), r.URL.Query().Get("source"))
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, list)
}

func (h *Handler) downloadBrowser(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	var body rendering.BrowserDownloadRequest
	if !decode(w, r, &body) {
		return
	}
	state, err := mgr.StartDownload(body)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusAccepted, state)
}

func (h *Handler) cancelBrowserDownload(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	respond(w, http.StatusOK, mgr.Cancel())
}

func (h *Handler) probeBrowser(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	var body struct {
		BrowserPath string `json:"browser_path"`
	}
	if !decode(w, r, &body) {
		return
	}
	res, err := mgr.Probe(r.Context(), body.BrowserPath)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, res)
}

func (h *Handler) applyBrowser(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	revision, ok := requiredRevision(w, r)
	if !ok {
		return
	}
	var body struct {
		BrowserPath    string `json:"browser_path"`
		BrowserVersion string `json:"browser_version"`
	}
	if !decode(w, r, &body) {
		return
	}
	res, err := mgr.Apply(body.BrowserPath, body.BrowserVersion, revision)
	if err != nil {
		writeError(w, err)
		return
	}
	settings, err := h.settingsDocument(res.Document)
	if err != nil {
		writeError(w, err)
		return
	}
	h.engine.Events.Publish("config.saved", map[string]bool{"restart_required": settings.RestartRequired})
	w.Header().Set("ETag", strconv.Quote(res.Document.Revision))
	respond(w, http.StatusOK, map[string]any{
		"applied":         res.Applied,
		"live_enabled":    res.LiveEnabled,
		"browser_path":    res.BrowserPath,
		"browser_version": res.BrowserVersion,
		"settings":        settings,
	})
}

func (h *Handler) uninstallBrowser(w http.ResponseWriter, r *http.Request) {
	mgr := h.requireBrowserManager(w)
	if mgr == nil {
		return
	}
	state, err := mgr.Uninstall()
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, state)
}
