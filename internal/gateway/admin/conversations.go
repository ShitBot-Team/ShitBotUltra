package admin

import "net/http"

func (h *Handler) conversations(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, map[string]any{"items": h.engine.Conversations()})
}
