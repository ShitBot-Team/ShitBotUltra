package admin

import (
	"net/http"
	"strings"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/passwordreset"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func (h *Handler) registerPasswordReset() {
	h.mux.HandleFunc("GET /api/v1/password-resets", h.listPasswordResets)
	h.mux.HandleFunc("POST /api/v1/password-resets", h.triggerPasswordReset)
	h.mux.HandleFunc("POST /api/v1/password-resets/test-smtp", h.testPasswordResetSMTP)
	h.mux.HandleFunc("GET /api/v1/password-resets/emails", h.listPasswordResetEmails)
	h.mux.HandleFunc("PUT /api/v1/password-resets/emails", h.setPasswordResetEmail)
}

func (h *Handler) listPasswordResets(w http.ResponseWriter, r *http.Request) {
	if h.engine.PasswordReset == nil {
		writeError(w, fault.New("UNAVAILABLE", "密码重置服务未初始化"))
		return
	}
	networkID := strings.TrimSpace(r.URL.Query().Get("network_id"))
	if networkID != "" {
		if _, err := h.network(networkID); err != nil {
			writeError(w, err)
			return
		}
	}
	playerName := strings.TrimSpace(r.URL.Query().Get("player_name"))
	limit, offset, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := h.engine.PasswordReset.ListRecords(r.Context(), networkID, playerName, limit, offset)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) triggerPasswordReset(w http.ResponseWriter, r *http.Request) {
	if h.engine.PasswordReset == nil {
		writeError(w, fault.New("UNAVAILABLE", "密码重置服务未初始化"))
		return
	}
	var body struct {
		NetworkID          string `json:"network_id"`
		NodeID             string `json:"node_id,omitempty"`
		PlayerName         string `json:"player_name"`
		NewPassword        string `json:"new_password,omitempty"`
		DeliveryMode       string `json:"delivery_mode,omitempty"`
		RequireForceChange *bool  `json:"require_force_change,omitempty"`
		Reason             string `json:"reason,omitempty"`
		ChangeOnly         bool   `json:"change_only,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	mode, err := h.network(body.NetworkID)
	if err != nil {
		writeError(w, err)
		return
	}
	playerName := strings.TrimSpace(body.PlayerName)
	player := bridge.Player{Name: playerName, IdentityMode: mode}
	var actor adapter.Identity
	if record, findErr := h.engine.Bindings.Find(r.Context(), body.NetworkID, playerName); findErr == nil {
		player = record.Player
		if record.Owner != nil {
			actor = *record.Owner
		}
	}
	if player.UUID == "" && h.engine.Players != nil {
		if profile, pErr := h.engine.Players.Get(r.Context(), body.NetworkID, playerName); pErr == nil && profile.Player.UUID != "" {
			player = profile.Player
		}
	}

	h.syncLivePasswordResetSettings()

	deliveryMode := strings.TrimSpace(body.DeliveryMode)
	if deliveryMode == "" {
		deliveryMode = "admin"
	}

	var outcome passwordreset.ResetOutcome
	if body.ChangeOnly {
		outcome, err = h.engine.PasswordReset.ChangePassword(r.Context(), passwordreset.ChangeInput{
			NetworkID:      body.NetworkID,
			NodeID:         strings.TrimSpace(body.NodeID),
			Player:         player,
			Actor:          actor,
			NewPassword:    body.NewPassword,
			DeliveryMode:   deliveryMode,
			AdminInitiated: true,
		})
	} else {
		outcome, err = h.engine.PasswordReset.ResetPassword(r.Context(), passwordreset.ResetInput{
			NetworkID:          body.NetworkID,
			NodeID:             strings.TrimSpace(body.NodeID),
			Player:             player,
			Actor:              actor,
			CustomPassword:     body.NewPassword,
			RequireForceChange: body.RequireForceChange,
			DeliveryMode:       deliveryMode,
			Reason:             body.Reason,
			AdminInitiated:     true,
		})
	}
	if err != nil {
		writeError(w, err)
		return
	}
	h.engine.Events.Publish("password.reset", map[string]any{
		"network_id":  outcome.NetworkID,
		"node_id":     outcome.NodeID,
		"player_name": outcome.PlayerName,
		"delivered":   outcome.DeliveredVia,
	})
	respond(w, http.StatusOK, outcome)
}

func (h *Handler) testPasswordResetSMTP(w http.ResponseWriter, r *http.Request) {
	if h.engine.PasswordReset == nil {
		writeError(w, fault.New("UNAVAILABLE", "密码重置服务未初始化"))
		return
	}
	var body struct {
		Host                string  `json:"host"`
		Port                int     `json:"port"`
		Security            string  `json:"security"`
		Username            string  `json:"username"`
		Password            string  `json:"password,omitempty"`
		PasswordRef         *string `json:"password_ref,omitempty"`
		FromAddress         string  `json:"from_address"`
		FromName            string  `json:"from_name"`
		RecipientDomain     string  `json:"recipient_domain"`
		AllowInsecureRemote bool    `json:"allow_insecure_remote,omitempty"`
		TestRecipient       string  `json:"test_recipient,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	secret := body.Password
	if secret == "" && body.PasswordRef != nil && strings.TrimSpace(*body.PasswordRef) != "" {
		var err error
		secret, err = config.SMTPSecret(h.engine.Dir, strings.TrimSpace(*body.PasswordRef))
		if err != nil {
			writeError(w, fault.New("INVALID_CONFIG", err.Error()))
			return
		}
	}
	if secret == "" && body.PasswordRef == nil {
		if passRef := h.engine.CurrentConfig().PasswordReset.SMTP.Password; passRef != "" {
			if val, err := config.SMTPSecret(h.engine.Dir, passRef); err == nil {
				secret = val
			}
		}
	}
	cfg := passwordreset.SMTPSettings{
		Enabled:             true,
		Host:                strings.TrimSpace(body.Host),
		Port:                body.Port,
		Security:            strings.TrimSpace(body.Security),
		Username:            strings.TrimSpace(body.Username),
		Password:            secret,
		FromAddress:         strings.TrimSpace(body.FromAddress),
		FromName:            strings.TrimSpace(body.FromName),
		RecipientDomain:     strings.TrimSpace(body.RecipientDomain),
		AllowInsecureRemote: body.AllowInsecureRemote,
	}
	if err := h.engine.PasswordReset.TestSMTP(r.Context(), cfg, body.TestRecipient); err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) listPasswordResetEmails(w http.ResponseWriter, r *http.Request) {
	if h.engine.PasswordReset == nil {
		writeError(w, fault.New("UNAVAILABLE", "密码重置服务未初始化"))
		return
	}
	networkID := strings.TrimSpace(r.URL.Query().Get("network_id"))
	if networkID != "" {
		if _, err := h.network(networkID); err != nil {
			writeError(w, err)
			return
		}
	}
	limit, offset, err := page(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := h.engine.PasswordReset.ListEmails(r.Context(), networkID, limit, offset)
	if err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) setPasswordResetEmail(w http.ResponseWriter, r *http.Request) {
	if h.engine.PasswordReset == nil {
		writeError(w, fault.New("UNAVAILABLE", "密码重置服务未初始化"))
		return
	}
	var body struct {
		NetworkID  string `json:"network_id"`
		PlayerName string `json:"player_name"`
		Email      string `json:"email"`
	}
	if !decode(w, r, &body) {
		return
	}
	if _, err := h.network(body.NetworkID); err != nil {
		writeError(w, err)
		return
	}
	if err := h.engine.PasswordReset.SetEmail(r.Context(), body.NetworkID, strings.TrimSpace(body.PlayerName), strings.TrimSpace(body.Email)); err != nil {
		writeError(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"saved": true})
}

func (h *Handler) syncLivePasswordResetSettings() {
	if h.engine.PasswordReset == nil {
		return
	}
	cfg := h.engine.CurrentConfig()
	if live, _, err := bootstrap.ResolvePasswordResetSettings(h.engine.Dir, cfg.PasswordReset); err == nil {
		h.engine.PasswordReset.UpdateSettings(live)
	}
}
