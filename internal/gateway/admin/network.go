package admin

import (
	"bytes"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"gopkg.in/yaml.v3"
)

type networkAccessResponse struct {
	Listen              string   `json:"listen"`
	Mode                string   `json:"mode"`
	AllowedHosts        []string `json:"allowed_hosts"`
	AllowInsecureRemote bool     `json:"allow_insecure_remote"`
	TLSConfigured       bool     `json:"tls_configured"`
	HasCustomAdminToken bool     `json:"has_custom_admin_token"`
	RestartRequired     bool     `json:"restart_required"`
}

func (h *Handler) registerNetwork() {
	h.mux.HandleFunc("GET /api/v1/http/network-access", h.getNetworkAccess)
	h.mux.HandleFunc("PUT /api/v1/http/network-access", h.updateNetworkAccess)
}

func (h *Handler) getNetworkAccess(w http.ResponseWriter, r *http.Request) {
	doc, err := h.engine.ConfigStore.Read()
	if err != nil {
		writeError(w, err)
		return
	}
	settings, err := h.settingsDocument(doc)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("ETag", strconv.Quote(doc.Revision))
	respond(w, http.StatusOK, h.buildNetworkAccessResponse(settings.Config.HTTP, settings.RestartRequired))
}

func (h *Handler) updateNetworkAccess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode                string   `json:"mode"`
		Listen              *string  `json:"listen,omitempty"`
		AllowedHosts        []string `json:"allowed_hosts,omitempty"`
		AllowInsecureRemote *bool    `json:"allow_insecure_remote,omitempty"`
		NewToken            string   `json:"new_token,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode != "loopback" && mode != "lan" && mode != "public" {
		writeError(w, fault.New("INVALID_INPUT", "mode 必须为 loopback、lan 或 public"))
		return
	}

	doc, err := h.engine.ConfigStore.Read()
	if err != nil {
		writeError(w, err)
		return
	}
	expectedRevision := doc.Revision
	if rawIfMatch := strings.TrimSpace(r.Header.Get("If-Match")); rawIfMatch != "" {
		rev, unquoteErr := strconv.Unquote(rawIfMatch)
		if unquoteErr != nil || rev == "" {
			writeError(w, fault.New("INVALID_INPUT", "If-Match 请求头格式无效"))
			return
		}
		if rev != doc.Revision {
			writeError(w, fault.New("REVISION_CONFLICT", "配置已被其他编辑者修改，请重新读取"))
			return
		}
		expectedRevision = rev
	}

	cfg, err := config.Decode([]byte(doc.Text))
	if err != nil {
		writeError(w, fault.New("INVALID_CONFIG", err.Error()))
		return
	}

	nextHTTP := cfg.HTTP
	_, currentPort, splitErr := net.SplitHostPort(cfg.HTTP.Listen)
	if splitErr != nil || currentPort == "" {
		currentPort = "17880"
	}

	if body.Listen != nil && strings.TrimSpace(*body.Listen) != "" {
		listen := strings.TrimSpace(*body.Listen)
		host, port, err := net.SplitHostPort(listen)
		if err != nil || net.ParseIP(host) == nil {
			writeError(w, fault.New("INVALID_INPUT", "listen 必须为合法的 IP:端口 地址"))
			return
		}
		portNum, portErr := strconv.Atoi(port)
		if portErr != nil || portNum < 0 || portNum > 65535 {
			writeError(w, fault.New("INVALID_INPUT", "listen 端口无效"))
			return
		}
		if mode == "loopback" && !config.IsLoopbackListen(listen) {
			writeError(w, fault.New("INVALID_INPUT", "loopback 模式仅允许本机回环监听地址"))
			return
		}
		if (mode == "lan" || mode == "public") && config.IsLoopbackListen(listen) {
			writeError(w, fault.New("INVALID_INPUT", "lan/public 模式需要非本机监听地址"))
			return
		}
		nextHTTP.Listen = listen
	} else if mode == "loopback" {
		if !config.IsLoopbackListen(cfg.HTTP.Listen) {
			nextHTTP.Listen = net.JoinHostPort("127.0.0.1", currentPort)
		}
	} else {
		if config.IsLoopbackListen(cfg.HTTP.Listen) {
			nextHTTP.Listen = net.JoinHostPort("0.0.0.0", currentPort)
		}
	}

	isRemote := mode == "lan" || mode == "public" || !config.IsLoopbackListen(nextHTTP.Listen)
	rawNewToken := strings.TrimSpace(body.NewToken)
	if isRemote && !h.engine.HasCustomAdminToken() && rawNewToken == "" {
		writeError(w, fault.New("INSECURE_DEFAULT_TOKEN", "开启局域网或公网开放必须先设置管理员 Token"))
		return
	}

	var validatedToken string
	if rawNewToken != "" {
		validatedToken, err = config.ValidateAdminTokenValue(rawNewToken)
		if err != nil {
			writeError(w, err)
			return
		}
		if validatedToken == config.DefaultAdminToken {
			if isRemote {
				writeError(w, fault.New("INSECURE_DEFAULT_TOKEN", "开启局域网或公网开放必须设置非默认的自定义管理员 Token"))
			} else {
				writeError(w, fault.New("INVALID_INPUT", "新管理 Token 不能继续使用默认值 admin123"))
			}
			return
		}
		if h.engine.TokenConflictsWithOtherSecret(validatedToken) {
			writeError(w, fault.New("INVALID_INPUT", "新管理 Token 不能与节点或适配器凭据相同"))
			return
		}
		if !strings.HasPrefix(cfg.HTTP.AdminToken, "file:") || !config.IsSecretRef(cfg.HTTP.AdminToken) {
			writeError(w, fault.New("INVALID_CONFIG", "当前 http.admin_token 使用环境变量引用，无法在线写回文件"))
			return
		}
	}

	if body.AllowedHosts != nil {
		cleaned, err := normalizeAllowedHosts(body.AllowedHosts)
		if err != nil {
			writeError(w, err)
			return
		}
		nextHTTP.AllowedHosts = cleaned
	} else {
		nextHTTP.AllowedHosts = append([]string{}, cfg.HTTP.AllowedHosts...)
	}

	if mode == "loopback" && body.AllowedHosts == nil {
		nextHTTP.AllowedHosts = []string{}
	}

	if !config.IsLoopbackListen(nextHTTP.Listen) && len(nextHTTP.AllowedHosts) == 0 {
		if body.AllowedHosts != nil && mode != "lan" {
			writeError(w, fault.New("INVALID_INPUT", "开启局域网或公网开放需要至少一个 allowed_hosts 条目"))
			return
		}
		listenHost, listenPort, _ := net.SplitHostPort(nextHTTP.Listen)
		if ip := net.ParseIP(listenHost); ip != nil && !ip.IsUnspecified() {
			nextHTTP.AllowedHosts = []string{net.JoinHostPort(ip.String(), listenPort)}
		} else if mode == "lan" {
			nextHTTP.AllowedHosts = discoverLANAllowedHosts(listenPort)
		}
		if len(nextHTTP.AllowedHosts) == 0 && r.Host != "" && !isLoopbackHost(r.Host) {
			if candidate, err := normalizeAllowedHosts([]string{r.Host}); err == nil {
				nextHTTP.AllowedHosts = candidate
			}
		}
		if len(nextHTTP.AllowedHosts) == 0 {
			writeError(w, fault.New("INVALID_INPUT", "开启局域网或公网开放请提供至少一个有效的 allowed_hosts 条目"))
			return
		}
	}
	if nextHTTP.AllowedHosts == nil {
		nextHTTP.AllowedHosts = []string{}
	}

	tlsConfigured := nextHTTP.TLSCert != "" && nextHTTP.TLSKey != ""
	if body.AllowInsecureRemote != nil {
		nextHTTP.AllowInsecureRemote = *body.AllowInsecureRemote
	} else if mode == "loopback" {
		nextHTTP.AllowInsecureRemote = false
	} else if mode == "lan" && !tlsConfigured {
		nextHTTP.AllowInsecureRemote = true
	}

	if !config.IsLoopbackListen(nextHTTP.Listen) && !tlsConfigured && !nextHTTP.AllowInsecureRemote {
		writeError(w, fault.New("INVALID_CONFIG", "远程监听未配置 TLS 时必须显式启用 allow_insecure_remote"))
		return
	}

	updatedText, err := replaceHTTPSectionYAML(doc.Text, nextHTTP)
	if err != nil {
		writeError(w, err)
		return
	}
	if _, err := config.Decode([]byte(updatedText)); err != nil {
		writeError(w, fault.New("INVALID_CONFIG", err.Error()))
		return
	}

	prevToken := h.engine.CurrentAdminToken()
	if validatedToken != "" {
		if err := config.WriteAdminSecret(h.engine.Dir, cfg.HTTP.AdminToken, validatedToken); err != nil {
			writeError(w, err)
			return
		}
	}

	savedDoc, err := h.engine.ConfigStore.Save(updatedText, expectedRevision)
	if err != nil {
		if validatedToken != "" {
			_ = restoreAdminSecret(h.engine.Dir, cfg.HTTP.AdminToken, prevToken)
		}
		writeError(w, err)
		return
	}

	if validatedToken != "" {
		h.engine.SetAdminToken(validatedToken)
		h.engine.Events.Publish("admin_token.changed", map[string]any{
			"default_admin_token":    false,
			"has_custom_admin_token": true,
		})
	}

	settings, err := h.settingsDocument(savedDoc)
	if err != nil {
		writeError(w, err)
		return
	}
	h.engine.Events.Publish("config.saved", map[string]bool{"restart_required": settings.RestartRequired})
	w.Header().Set("ETag", strconv.Quote(savedDoc.Revision))
	respond(w, http.StatusOK, h.buildNetworkAccessResponse(settings.Config.HTTP, settings.RestartRequired))
}

func (h *Handler) buildNetworkAccessResponse(hcfg config.HTTP, restartRequired bool) networkAccessResponse {
	hosts := append([]string{}, hcfg.AllowedHosts...)
	if hosts == nil {
		hosts = []string{}
	}
	return networkAccessResponse{
		Listen:              hcfg.Listen,
		Mode:                inferNetworkMode(hcfg),
		AllowedHosts:        hosts,
		AllowInsecureRemote: hcfg.AllowInsecureRemote,
		TLSConfigured:       hcfg.TLSCert != "" && hcfg.TLSKey != "",
		HasCustomAdminToken: h.engine.HasCustomAdminToken(),
		RestartRequired:     restartRequired,
	}
}

func inferNetworkMode(hcfg config.HTTP) string {
	if config.IsLoopbackListen(hcfg.Listen) {
		return "loopback"
	}
	host, _, _ := net.SplitHostPort(hcfg.Listen)
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		if isLANIP(ip) {
			return "lan"
		}
		return "public"
	}
	if len(hcfg.AllowedHosts) > 0 && allHostsLAN(hcfg.AllowedHosts) {
		return "lan"
	}
	return "public"
}

func isLANIP(ip net.IP) bool {
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func allHostsLAN(hosts []string) bool {
	for _, entry := range hosts {
		host := entry
		if h, _, err := net.SplitHostPort(entry); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if ip := net.ParseIP(host); ip != nil {
			if !isLANIP(ip) {
				return false
			}
			continue
		}
		lower := strings.ToLower(host)
		if lower == "localhost" || !strings.Contains(lower, ".") ||
			strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".lan") ||
			strings.HasSuffix(lower, ".home") || strings.HasSuffix(lower, ".internal") {
			continue
		}
		return false
	}
	return true
}

func normalizeAllowedHosts(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if !adapter.ValidID(trimmed) || strings.ContainsAny(trimmed, "/\\@?#*") {
			return nil, fault.New("INVALID_INPUT", "allowed_hosts 包含无效主机条目: "+item)
		}
		key := strings.ToLower(trimmed)
		if !seen[key] {
			seen[key] = true
			out = append(out, trimmed)
		}
	}
	return out, nil
}

func discoverLANAllowedHosts(port string) []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || (!ip4.IsPrivate() && !ip4.IsLinkLocalUnicast()) {
			continue
		}
		hostPort := net.JoinHostPort(ip4.String(), port)
		if !seen[hostPort] {
			seen[hostPort] = true
			out = append(out, hostPort)
		}
	}
	return out
}

func replaceHTTPSectionYAML(docText string, nextHTTP config.HTTP) (string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(docText), &document); err != nil {
		return "", fault.New("INVALID_CONFIG", err.Error())
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode || hasLinkedYAMLNode(&document) {
		return "", fault.New("INVALID_CONFIG", "配置包含锚点、别名或合并键，无法安全更新 http 分区")
	}
	var replacement yaml.Node
	if err := replacement.Encode(nextHTTP); err != nil {
		return "", err
	}
	root := document.Content[0]
	found := false
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "http" {
			old := root.Content[i+1]
			replacement.HeadComment, replacement.LineComment, replacement.FootComment = old.HeadComment, old.LineComment, old.FootComment
			root.Content[i+1] = &replacement
			found = true
			break
		}
	}
	if !found {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "http"}, &replacement)
	}
	var result bytes.Buffer
	encoder := yaml.NewEncoder(&result)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return result.String(), nil
}

func hasLinkedYAMLNode(node *yaml.Node) bool {
	if node.Anchor != "" || node.Kind == yaml.AliasNode || node.Tag == "!!merge" {
		return true
	}
	for _, child := range node.Content {
		if hasLinkedYAMLNode(child) {
			return true
		}
	}
	return false
}

func restoreAdminSecret(dir, ref, prevToken string) error {
	if !strings.HasPrefix(ref, "file:") || !config.IsSecretRef(ref) || prevToken == "" {
		return nil
	}
	path := filepath.Join(dir, "secrets", strings.TrimPrefix(ref, "file:"))
	return securefs.AtomicWrite(path, []byte(prevToken+"\n"))
}
