package admin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/bootstrap"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/qqbind"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

type wsTicket struct {
	token        string
	loopbackOnly bool
	bindDesktop  bool
	expiresAt    time.Time
}

type Handler struct {
	engine     *bootstrap.Engine
	status     func() any
	hosts      []string
	mux        *http.ServeMux
	qqBind     *qqbind.Service
	wsTicketMu sync.Mutex
	wsTickets  map[string]wsTicket
}

func New(engine *bootstrap.Engine, status func() any, listenAddress string) *Handler {
	h := &Handler{engine: engine, status: status, mux: http.NewServeMux(), qqBind: qqbind.NewService(), hosts: append([]string{}, engine.CurrentConfig().HTTP.AllowedHosts...), wsTickets: map[string]wsTicket{}}
	host, port, err := net.SplitHostPort(listenAddress)
	if err == nil {
		if portNum, portErr := strconv.Atoi(port); portErr == nil && portNum > 0 {
			if strings.EqualFold(host, "localhost") {
				h.hosts = append(h.hosts, net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("localhost", port))
			} else if ip := net.ParseIP(host); ip != nil {
				if ip.IsLoopback() {
					h.hosts = append(h.hosts, net.JoinHostPort(host, port), net.JoinHostPort("localhost", port))
					if ip.To4() != nil && host != "127.0.0.1" {
						h.hosts = append(h.hosts, net.JoinHostPort("127.0.0.1", port))
					}
				} else if ip.IsUnspecified() {
					h.hosts = append(h.hosts, net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("localhost", port))
					if ip.To4() == nil {
						h.hosts = append(h.hosts, net.JoinHostPort("::1", port))
					}
				}
			}
		}
	}
	h.mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) { respond(w, http.StatusOK, h.status()) })
	h.mux.HandleFunc("GET /api/v1/dashboard", h.dashboard)
	h.mux.HandleFunc("GET /api/v1/conversations", h.conversations)
	h.mux.HandleFunc("GET /api/v1/connections", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, map[string]any{"nodes": engine.Hub.Status(), "adapters": engine.AdapterStatus()})
	})
	h.mux.HandleFunc("GET /api/v1/events", h.stream)
	h.mux.HandleFunc("POST /api/v1/ws/ticket", h.issueWSTicket)
	h.mux.HandleFunc("GET /api/v1/ws", h.streamWebSocket)
	h.mux.HandleFunc("GET /api/v1/config", h.getConfig)
	h.mux.HandleFunc("PUT /api/v1/config", h.saveConfig)
	h.mux.HandleFunc("POST /api/v1/config/validate", h.validateConfig)
	h.mux.HandleFunc("PUT /api/v1/admin-token", h.changeAdminToken)
	h.mux.HandleFunc("POST /api/v1/secrets", h.createSecret)
	h.mux.HandleFunc("GET /api/v1/bindings", h.listBindings)
	h.mux.HandleFunc("POST /api/v1/bindings", h.addBinding)
	h.mux.HandleFunc("DELETE /api/v1/bindings/{network}/{name}", h.removeBinding)
	h.mux.HandleFunc("GET /api/v1/players", h.players)
	h.mux.HandleFunc("GET /api/v1/inventory", h.inventory)
	h.mux.HandleFunc("POST /api/v1/nodes/{id}/actions", h.action)
	h.mux.HandleFunc("GET /api/v1/imports/sources", h.sources)
	h.mux.HandleFunc("POST /api/v1/imports/sources", h.upload)
	h.mux.HandleFunc("DELETE /api/v1/imports/sources/{id}", h.deleteSource)
	h.mux.HandleFunc("POST /api/v1/imports/previews", h.preview)
	h.mux.HandleFunc("GET /api/v1/imports/{id}", h.report)
	h.mux.HandleFunc("POST /api/v1/imports/{id}/commit", h.commit)
	h.mux.HandleFunc("POST /api/v1/imports/{id}/restore", h.restore)
	h.registerRendering()
	h.registerPlugins()
	h.registerUpdates()
	h.registerWebUI()
	h.registerSettings()
	h.registerTasks()
	h.registerGroups()
	h.registerNetwork()
	h.registerPasswordReset()
	h.registerQQBind()
	return h
}

func (h *Handler) checkOrigin(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	host := strings.ToLower(r.Host)
	allowed := false
	for _, entry := range h.hosts {
		if strings.EqualFold(entry, host) {
			allowed = true
			break
		}
	}
	if !allowed {
		writeError(w, fault.New("FORBIDDEN", "Host 不在允许列表中"))
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if err != nil || u.User != nil || !strings.EqualFold(u.Host, r.Host) || u.Scheme != scheme || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			writeError(w, fault.New("FORBIDDEN", "跨源管理请求被拒绝"))
			return false
		}
	}
	return true
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.checkOrigin(w, r) {
		return
	}
	if !h.validateSBURequest(w, r) {
		return
	}
	if !h.authorize(w, r) {
		return
	}
	if r.URL.Path != "/api/v1/events" && r.URL.Path != "/api/v1/ws" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		r = r.WithContext(ctx)
	}
	h.mux.ServeHTTP(w, r)
}

func extractAdminSBUClient(r *http.Request) string {
	if vals := r.Header.Values("X-SBU-Client"); len(vals) > 0 {
		if len(vals) != 1 {
			return ""
		}
		return vals[0]
	}
	if vals := r.Header.Values("sbu"); len(vals) > 0 {
		if len(vals) != 1 {
			return ""
		}
		return vals[0]
	}
	if r.URL.Path == "/api/v1/ws" {
		if vals := r.URL.Query()["sbu"]; len(vals) == 1 {
			return vals[0]
		}
	}
	return ""
}

func (h *Handler) validateSBURequest(w http.ResponseWriter, r *http.Request) bool {
	if !config.ValidSBUClient(extractAdminSBUClient(r)) {
		writeError(w, fault.New("INVALID_REQUEST", "请求缺少合法的 sbu 标识校验字段"))
		return false
	}
	return true
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) bool {
	isLocal := isLoopbackRemoteAddr(r.RemoteAddr) && isLoopbackHost(r.Host)
	auth := r.Header.Get("Authorization")
	if auth != "" {
		if !h.isAuthorized(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "需要管理凭据"}})
			return false
		}
		if !isLocal && !h.engine.HasCustomAdminToken() {
			respond(w, http.StatusForbidden, map[string]any{"error": fault.New("INSECURE_DEFAULT_TOKEN", "远程访问前必须先在本机设置自定义管理员 Token")})
			return false
		}
		return true
	}
	if r.URL.Path == "/api/v1/ws" {
		if vals, hasTicket := r.URL.Query()["ticket"]; hasTicket {
			if len(vals) != 1 || vals[0] == "" || !h.validateAndConsumeWSTicket(vals[0], isLocal) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "WebSocket 票据无效、已过期或已被使用"}})
				return false
			}
			if !isLocal && !h.engine.HasCustomAdminToken() {
				respond(w, http.StatusForbidden, map[string]any{"error": fault.New("INSECURE_DEFAULT_TOKEN", "远程访问前必须先在本机设置自定义管理员 Token")})
				return false
			}
			return true
		}
	}
	if isLocal {
		return true
	}
	if !h.engine.HasCustomAdminToken() {
		respond(w, http.StatusForbidden, map[string]any{"error": fault.New("INSECURE_DEFAULT_TOKEN", "远程访问前必须先在本机设置自定义管理员 Token")})
		return false
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	respond(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": "需要管理凭据"}})
	return false
}

func (h *Handler) isAuthorized(r *http.Request) bool {
	isLocal := isLoopbackRemoteAddr(r.RemoteAddr) && isLoopbackHost(r.Host)
	auth := r.Header.Get("Authorization")
	if auth != "" {
		if !strings.HasPrefix(auth, "Bearer ") {
			return false
		}
		supplied := strings.TrimPrefix(auth, "Bearer ")
		if adminTok := h.engine.CurrentAdminToken(); adminTok != "" && subtle.ConstantTimeCompare([]byte(supplied), []byte(adminTok)) == 1 {
			return true
		}
		if desktopTok := h.engine.DesktopToken(); desktopTok != "" && isLocal {
			return subtle.ConstantTimeCompare([]byte(supplied), []byte(desktopTok)) == 1
		}
		return false
	}
	return isLocal
}

func isLoopbackHost(hostport string) bool {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return false
	}
	host := hostport
	if h, port, err := net.SplitHostPort(hostport); err == nil {
		if port == "" {
			return false
		}
		if _, portErr := strconv.Atoi(port); portErr != nil {
			return false
		}
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, err error) {
	e := fault.Public(err)
	status := http.StatusInternalServerError
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		e = &fault.Error{Code: "INVALID_INPUT", Message: "请求体超过允许大小"}
	}
	switch e.Code {
	case "INVALID_REQUEST", "INVALID_INPUT", "INVALID_PLAYER", "INVALID_CONFIG", "INVALID_SOURCE", "INVALID_PACKAGE", "INVALID_CODE", "INSECURE_DEFAULT_TOKEN":
		status = http.StatusBadRequest
	case "FORBIDDEN":
		status = http.StatusForbidden
	case "NOT_FOUND":
		status = http.StatusNotFound
	case "REVISION_CONFLICT", "ALREADY_BOUND", "IDENTITY_CONFLICT", "BINDING_LIMIT", "IMPORT_CONFLICT", "PREVIEW_EXPIRED":
		status = http.StatusConflict
	case "RATE_LIMITED", "BUSY", "CAPACITY_EXCEEDED":
		status = http.StatusTooManyRequests
	case "NODE_OFFLINE", "UNAVAILABLE", "RENDERER_UNAVAILABLE", "PLUGIN_DISABLED", "UPDATE_UNAVAILABLE", "DISABLED", "DELIVERY_UNAVAILABLE", "NO_TARGET_NODE":
		status = http.StatusServiceUnavailable
	case "UNSUPPORTED_CAPABILITY":
		status = http.StatusUnprocessableEntity
	case "RESULT_UNKNOWN", "DEADLINE_EXCEEDED":
		status = http.StatusGatewayTimeout
	case "RENDER_FAILED", "PLUGIN_FAILED", "INVALID_RESPONSE", "BRIDGE_REJECTED", "DELIVERY_FAILED":
		status = http.StatusBadGateway
	case "CANCELED":
		status = http.StatusRequestTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
		e = &fault.Error{Code: "DEADLINE_EXCEEDED", Message: "操作超时"}
	}
	respond(w, status, map[string]any{"error": e})
}

func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	if content := r.Header.Get("Content-Type"); !strings.HasPrefix(content, "application/json") {
		writeError(w, fault.New("INVALID_INPUT", "请求体必须为 application/json"))
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		writeError(w, fault.New("INVALID_INPUT", "JSON 请求体无效、过大或含未知字段"))
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		writeError(w, fault.New("INVALID_INPUT", "请求体必须只有一个 JSON 对象"))
		return false
	}
	return true
}

func (h *Handler) network(id string) (string, error) {
	if grp, ok := h.engine.CurrentConfig().Group(id); ok {
		return grp.IdentityMode, nil
	}
	return "", fault.New("INVALID_INPUT", "未知目标网络")
}
func page(r *http.Request) (int, int, error) {
	limit := 100
	offset := 0
	var err error
	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil {
			return 0, 0, fault.New("INVALID_INPUT", "limit 无效")
		}
	}
	if value := r.URL.Query().Get("offset"); value != "" {
		offset, err = strconv.Atoi(value)
		if err != nil {
			return 0, 0, fault.New("INVALID_INPUT", "offset 无效")
		}
	}
	if limit < 1 || limit > 1000 || offset < 0 {
		return 0, 0, fault.New("INVALID_INPUT", "分页参数无效")
	}
	return limit, offset, nil
}

func (h *Handler) changeAdminToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NewToken string `json:"new_token"`
		Generate bool   `json:"generate"`
	}
	if !decode(w, r, &body) {
		return
	}
	next := strings.TrimSpace(body.NewToken)
	if body.Generate {
		next = securefs.ID() + securefs.ID()
	}
	validated, err := config.ValidateAdminTokenValue(next)
	if err != nil {
		writeError(w, err)
		return
	}
	if validated == config.DefaultAdminToken {
		writeError(w, fault.New("INVALID_INPUT", "新管理 Token 不能继续使用默认值 admin123"))
		return
	}
	if err := h.engine.RotateAdminToken(validated); err != nil {
		writeError(w, err)
		return
	}
	h.engine.Events.Publish("admin_token.changed", map[string]any{"default_admin_token": false, "has_custom_admin_token": true})
	respond(w, http.StatusOK, map[string]any{
		"updated":                true,
		"token":                  validated,
		"default_admin_token":    false,
		"has_custom_admin_token": true,
	})
}
