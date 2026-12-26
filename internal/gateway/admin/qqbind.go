package admin

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/qqbind"
)

var qqBindSessionIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (h *Handler) registerQQBind() {
	h.mux.HandleFunc("POST /api/v1/qq-official/bind-tasks", h.createQQBindTask)
	h.mux.HandleFunc("POST /api/v1/qq-official/bind-tasks/{id}/poll", h.pollQQBindTask)
	h.mux.HandleFunc("GET /api/v1/qq-official/bind-tasks/{id}/qr.png", h.getQQBindQR)
	h.mux.HandleFunc("DELETE /api/v1/qq-official/bind-tasks/{id}", h.deleteQQBindTask)
}

func (h *Handler) writeQQBindError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, qqbind.ErrNotFound):
		writeError(w, fault.New("NOT_FOUND", "扫码任务不存在或已过期，请重新生成二维码"))
	case errors.Is(err, qqbind.ErrBusy):
		writeError(w, fault.New("RATE_LIMITED", "当前进行中的扫码任务过多，请稍后再试"))
	case errors.Is(err, qqbind.ErrUpstream):
		writeError(w, fault.New("INVALID_RESPONSE", "无法连接 QQ 开放平台或返回数据异常，请稍后重试或改用手动填写"))
	default:
		writeError(w, err)
	}
}

func (h *Handler) createQQBindTask(w http.ResponseWriter, r *http.Request) {
	task, err := h.qqBind.Start(r.Context())
	if err != nil {
		h.writeQQBindError(w, err)
		return
	}
	respond(w, http.StatusCreated, task)
}

func (h *Handler) pollQQBindTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !qqBindSessionIDPattern.MatchString(id) {
		writeError(w, fault.New("INVALID_INPUT", "扫码任务 ID 无效"))
		return
	}
	result, err := h.qqBind.Poll(r.Context(), id, func(appID, secret string) (string, error) {
		adminToken := h.engine.CurrentAdminToken()
		if subtle.ConstantTimeCompare([]byte(secret), []byte(adminToken)) == 1 || h.engine.TokenConflictsWithOtherSecret(secret) {
			return "", &qqbind.SecretConflictError{
				Code:    "SECRET_CONFLICT",
				Message: "该 QQ 机器人 AppSecret 已被当前管理端、节点或已启用机器人使用，请先检查已有配置",
			}
		}
		return qqbind.SaveSecretExclusive(h.engine.Dir, appID, secret)
	})
	if err != nil {
		h.writeQQBindError(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}

func (h *Handler) getQQBindQR(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !qqBindSessionIDPattern.MatchString(id) {
		writeError(w, fault.New("INVALID_INPUT", "扫码任务 ID 无效"))
		return
	}
	pngBytes, err := h.qqBind.QRCodePNG(id)
	if err != nil {
		h.writeQQBindError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

func (h *Handler) deleteQQBindTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !qqBindSessionIDPattern.MatchString(id) {
		writeError(w, fault.New("INVALID_INPUT", "扫码任务 ID 无效"))
		return
	}
	h.qqBind.Delete(id)
	w.WriteHeader(http.StatusNoContent)
}
