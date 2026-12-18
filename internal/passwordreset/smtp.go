package passwordreset

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

const (
	smtpDialTimeout  = 10 * time.Second
	smtpTotalTimeout = 15 * time.Second

	defaultSubjectTemplate = "[ShitBotUltra] 玩家 {player} 的密码重置通知 / Password Reset"
	defaultBodyTemplate    = "你好，{player}：\n\n你的游戏账号密码已重置，新临时密码为：\n{password}\n\n{expire_hint_line}请勿将密码泄露给他人，如非本人操作请及时联系管理员。\n\nHello {player},\nYour account password has been reset. Temporary password: {password}{expire_hint_en}"
)

// SMTPSettings configures outbound SMTP delivery for temporary passwords.
type SMTPSettings struct {
	Enabled             bool   `yaml:"enabled" json:"enabled"`
	Host                string `yaml:"host" json:"host"`
	Port                int    `yaml:"port" json:"port"`
	Security            string `yaml:"security" json:"security"` // "ssl" | "starttls" | "none"
	Username            string `yaml:"username" json:"username"`
	Password            string `yaml:"-" json:"-"` // already resolved secret
	FromAddress         string `yaml:"from_address" json:"from_address"`
	FromName            string `yaml:"from_name" json:"from_name"`
	RecipientDomain     string `yaml:"recipient_domain" json:"recipient_domain"` // default "qq.com"
	SubjectTemplate     string `yaml:"subject_template" json:"subject_template"`
	BodyTemplate        string `yaml:"body_template" json:"body_template"`
	AllowInsecureRemote bool   `yaml:"allow_insecure_remote,omitempty" json:"allow_insecure_remote,omitempty"`
}

// Mailer sends UTF-8 MIME password reset and diagnostic emails over Go stdlib net/smtp.
type Mailer struct {
	rootCAs *x509.CertPool
	now     func() time.Time
}

// NewMailer creates a production Mailer enforcing TLS 1.2+ and strict timeouts.
func NewMailer() *Mailer {
	return &Mailer{now: time.Now}
}

// ValidateEmail verifies raw is a single plain email address (no display name, angle brackets, whitespace, or newlines).
func ValidateEmail(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n\x00") || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", fault.New("INVALID_INPUT", "邮箱地址包含非法控制字符")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 254 || strings.ContainsFunc(trimmed, unicode.IsSpace) {
		return "", fault.New("INVALID_INPUT", "邮箱地址为空、过长或包含空白字符")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Name != "" || addr.Address != trimmed {
		return "", fault.New("INVALID_INPUT", "邮箱地址格式无效，仅允许纯邮箱地址")
	}
	local, domain, ok := strings.Cut(addr.Address, "@")
	if !ok || local == "" || domain == "" || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", fault.New("INVALID_INPUT", "邮箱地址域名部分无效")
	}
	return addr.Address, nil
}

// TestConnection dials and authenticates against the configured SMTP server,
// optionally sending a test message when testRecipient is non-empty.
func (m *Mailer) TestConnection(ctx context.Context, cfg SMTPSettings, testRecipient string) error {
	recipient := strings.TrimSpace(testRecipient)
	requireFrom := recipient != ""
	resolved, err := validateSMTPConfig(cfg, requireFrom)
	if err != nil {
		return err
	}
	var toAddr string
	if recipient != "" {
		toAddr, err = ValidateEmail(recipient)
		if err != nil {
			return err
		}
	}

	ctx, cancel := clampTimeout(ctx, smtpTotalTimeout)
	defer cancel()

	client, cleanup, err := m.dialAndAuth(ctx, resolved, cfg)
	if err != nil {
		return err
	}
	defer cleanup()

	if toAddr == "" {
		if err := client.Noop(); err != nil {
			return fmt.Errorf("smtp noop: %w", err)
		}
		return quitClient(client)
	}

	subject := "[ShitBotUltra] SMTP 邮件配置测试 / SMTP Test"
	body := "这是一封来自 ShitBotUltra 的 SMTP 连通性测试邮件。\nThis is an SMTP connectivity test email from ShitBotUltra."
	return m.sendOverClient(client, resolved.fromAddr, resolved.fromName, toAddr, subject, body)
}

// SendPasswordEmail renders and delivers a password reset notification via SMTP.
func (m *Mailer) SendPasswordEmail(ctx context.Context, cfg SMTPSettings, to, playerName, tempPassword, expireHint string) error {
	resolved, err := validateSMTPConfig(cfg, true)
	if err != nil {
		return err
	}
	toAddr, err := ValidateEmail(to)
	if err != nil {
		return err
	}
	if _, err := validateHeaderText("玩家名", playerName, 64); err != nil {
		return err
	}
	if strings.ContainsAny(tempPassword, "\r\n\x00") || strings.ContainsFunc(tempPassword, unicode.IsControl) || tempPassword == "" {
		return fault.New("INVALID_INPUT", "邮件密码内容包含非法字符")
	}
	cleanHint := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(expireHint, "\r", ""), "\n", " "))
	if strings.ContainsFunc(cleanHint, unicode.IsControl) {
		return fault.New("INVALID_INPUT", "过期提示包含控制字符")
	}

	qqPart, _, _ := strings.Cut(toAddr, "@")
	hintLineCN := ""
	hintLineEN := ""
	if cleanHint != "" {
		hintLineCN = "安全提示：" + cleanHint + "\n"
		hintLineEN = "\nNote: " + cleanHint
	}

	subjTmpl := strings.TrimSpace(cfg.SubjectTemplate)
	if subjTmpl == "" {
		subjTmpl = defaultSubjectTemplate
	}
	bodyTmpl := strings.TrimSpace(cfg.BodyTemplate)
	if bodyTmpl == "" {
		bodyTmpl = defaultBodyTemplate
	}

	replacer := strings.NewReplacer(
		"{player}", playerName,
		"{password}", tempPassword,
		"{qq}", qqPart,
		"{email}", toAddr,
		"{expire_hint}", cleanHint,
		"{expire_hint_line}", hintLineCN,
		"{expire_hint_en}", hintLineEN,
	)
	subject, err := validateHeaderText("邮件主题", replacer.Replace(subjTmpl), 256)
	if err != nil {
		return err
	}
	if subject == "" {
		subject = "Password Reset"
	}
	body := replacer.Replace(bodyTmpl)

	ctx, cancel := clampTimeout(ctx, smtpTotalTimeout)
	defer cancel()

	client, cleanup, err := m.dialAndAuth(ctx, resolved, cfg)
	if err != nil {
		return err
	}
	defer cleanup()

	return m.sendOverClient(client, resolved.fromAddr, resolved.fromName, toAddr, subject, body)
}

type resolvedSMTP struct {
	host     string
	port     int
	security string
	fromAddr string
	fromName string
}

func validateSMTPConfig(cfg SMTPSettings, requireFrom bool) (resolvedSMTP, error) {
	host := strings.TrimSpace(cfg.Host)
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	if host == "" || len(host) > 255 || strings.ContainsFunc(host, unicode.IsSpace) || strings.ContainsFunc(host, unicode.IsControl) || strings.ContainsAny(host, "/\\@?#*") {
		return resolvedSMTP{}, fault.New("INVALID_INPUT", "SMTP 主机地址无效")
	}

	security := strings.ToLower(strings.TrimSpace(cfg.Security))
	if security == "" {
		if cfg.Port == 465 {
			security = "ssl"
		} else {
			security = "starttls"
		}
	}
	switch security {
	case "ssl", "starttls", "none":
	default:
		return resolvedSMTP{}, fault.New("INVALID_INPUT", "不支持的 SMTP 安全模式，仅支持 ssl、starttls 或 none")
	}

	port := cfg.Port
	if port == 0 {
		switch security {
		case "ssl":
			port = 465
		case "starttls":
			port = 587
		case "none":
			port = 25
		}
	}
	if port < 1 || port > 65535 {
		return resolvedSMTP{}, fault.New("INVALID_INPUT", "SMTP 端口必须在 1 到 65535 之间")
	}

	if security == "none" && !isLoopbackHost(host) && !cfg.AllowInsecureRemote {
		return resolvedSMTP{}, fault.New("INSECURE_SMTP", "远程 SMTP 服务器禁止使用明文 none 安全模式")
	}

	if strings.ContainsAny(cfg.Username, "\r\n\x00") || strings.ContainsFunc(cfg.Username, unicode.IsControl) {
		return resolvedSMTP{}, fault.New("INVALID_INPUT", "SMTP 用户名包含非法控制字符")
	}
	if strings.ContainsRune(cfg.Password, 0) || strings.ContainsAny(cfg.Password, "\r\n") {
		return resolvedSMTP{}, fault.New("INVALID_INPUT", "SMTP 密码包含非法控制字符")
	}

	fromRaw := strings.TrimSpace(cfg.FromAddress)
	if fromRaw == "" && strings.Contains(cfg.Username, "@") {
		fromRaw = strings.TrimSpace(cfg.Username)
	}
	var fromAddr string
	if requireFrom || fromRaw != "" {
		var err error
		fromAddr, err = ValidateEmail(fromRaw)
		if err != nil {
			return resolvedSMTP{}, fmt.Errorf("发件人邮箱无效: %w", err)
		}
	}

	fromName, err := validateHeaderText("发件人名称", cfg.FromName, 128)
	if err != nil {
		return resolvedSMTP{}, err
	}

	return resolvedSMTP{
		host:     host,
		port:     port,
		security: security,
		fromAddr: fromAddr,
		fromName: fromName,
	}, nil
}

func validateHeaderText(label, raw string, maxRunes int) (string, error) {
	if strings.ContainsAny(raw, "\r\n\x00") || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", fault.New("INVALID_INPUT", label+"包含换行或控制字符")
	}
	trimmed := strings.TrimSpace(raw)
	if !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxRunes {
		return "", fault.New("INVALID_INPUT", label+"格式无效或过长")
	}
	return trimmed, nil
}

func isLoopbackHost(host string) bool {
	h := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(host), "]"), "[")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func clampTimeout(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= limit {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, limit)
}

func (m *Mailer) dialAndAuth(ctx context.Context, r resolvedSMTP, cfg SMTPSettings) (*smtp.Client, func(), error) {
	addr := net.JoinHostPort(r.host, strconv.Itoa(r.port))
	tlsCfg := &tls.Config{
		ServerName: r.host,
		MinVersion: tls.VersionTLS12,
		RootCAs:    m.rootCAs,
	}

	dialCtx, dialCancel := clampTimeout(ctx, smtpDialTimeout)
	defer dialCancel()

	netDialer := &net.Dialer{Timeout: smtpDialTimeout}
	var conn net.Conn
	var err error
	if r.security == "ssl" {
		conn, err = (&tls.Dialer{NetDialer: netDialer, Config: tlsCfg}).DialContext(dialCtx, "tcp", addr)
	} else {
		conn, err = netDialer.DialContext(dialCtx, "tcp", addr)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("smtp dial %s: %w", addr, err)
	}

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stopWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })

	client, err := smtp.NewClient(conn, r.host)
	if err != nil {
		stopWatch()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("smtp handshake: %w", err)
	}
	cleanup := func() {
		stopWatch()
		_ = client.Close()
	}

	if r.security == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			cleanup()
			return nil, nil, fault.New("SMTP_STARTTLS_UNSUPPORTED", "SMTP 服务器不支持 STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("smtp starttls: %w", err)
		}
	}

	if cfg.Username != "" || cfg.Password != "" {
		hasAuth, mechsStr := client.Extension("AUTH")
		if !hasAuth {
			cleanup()
			return nil, nil, fault.New("SMTP_AUTH_UNSUPPORTED", "SMTP 服务器不支持 AUTH 认证")
		}
		auth, err := selectSMTPAuth(r.host, cfg, mechsStr)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := client.Auth(auth); err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("smtp auth: %w", err)
		}
	}

	return client, cleanup, nil
}

func selectSMTPAuth(host string, cfg SMTPSettings, mechsStr string) (smtp.Auth, error) {
	mechs := strings.Fields(strings.ToUpper(mechsStr))
	hasPlain, hasLogin := false, false
	for _, mech := range mechs {
		switch mech {
		case "PLAIN":
			hasPlain = true
		case "LOGIN":
			hasLogin = true
		}
	}
	if hasPlain {
		return &plainSMTPAuth{
			username:            cfg.Username,
			password:            cfg.Password,
			host:                host,
			allowInsecureRemote: cfg.AllowInsecureRemote,
		}, nil
	}
	if hasLogin {
		return &loginSMTPAuth{
			username:            cfg.Username,
			password:            cfg.Password,
			host:                host,
			allowInsecureRemote: cfg.AllowInsecureRemote,
		}, nil
	}
	return nil, fault.New("SMTP_AUTH_UNSUPPORTED", "SMTP 服务器不支持 PLAIN 或 LOGIN 认证方式")
}

func (m *Mailer) sendOverClient(client *smtp.Client, fromAddr, fromName, toAddr, subject, body string) error {
	// Re-verify header values right before wire serialization.
	if _, err := ValidateEmail(fromAddr); err != nil {
		return err
	}
	if _, err := ValidateEmail(toAddr); err != nil {
		return err
	}
	if _, err := validateHeaderText("发件人名称", fromName, 128); err != nil {
		return err
	}
	if _, err := validateHeaderText("邮件主题", subject, 256); err != nil {
		return err
	}

	msg := m.buildMIMEMessage(fromAddr, fromName, toAddr, subject, body)

	if err := client.Mail(fromAddr); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := client.Rcpt(toAddr); err != nil {
		return fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	return quitClient(client)
}

func quitClient(client *smtp.Client) error {
	if err := client.Quit(); err != nil {
		_ = client.Close()
		return nil
	}
	return nil
}

func (m *Mailer) buildMIMEMessage(fromAddr, fromName, toAddr, subject, body string) []byte {
	nowFn := m.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	fromHeader := "<" + fromAddr + ">"
	if fromName != "" {
		display := fromName
		if !isPlainASCIIHeader(display, true) {
			display = encodeRFC2047UTF8(display)
		}
		fromHeader = display + " <" + fromAddr + ">"
	}

	subjHeader := subject
	if !isPlainASCIIHeader(subjHeader, false) {
		subjHeader = encodeRFC2047UTF8(subjHeader)
	}

	_, domain, _ := strings.Cut(fromAddr, "@")
	if domain == "" {
		domain = "localhost"
	}

	normalized := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	encodedBody := wrapBase64(base64.StdEncoding.EncodeToString([]byte(normalized)), 76)

	var b strings.Builder
	b.WriteString("From: ")
	b.WriteString(fromHeader)
	b.WriteString("\r\n")
	b.WriteString("To: <")
	b.WriteString(toAddr)
	b.WriteString(">\r\n")
	b.WriteString("Subject: ")
	b.WriteString(subjHeader)
	b.WriteString("\r\n")
	b.WriteString("Date: ")
	b.WriteString(now.Format(time.RFC1123Z))
	b.WriteString("\r\n")
	b.WriteString("Message-ID: <")
	b.WriteString(securefs.ID())
	b.WriteString("@")
	b.WriteString(domain)
	b.WriteString(">\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	b.WriteString(encodedBody)
	b.WriteString("\r\n")
	return []byte(b.String())
}

func isPlainASCIIHeader(s string, strictAddressName bool) bool {
	if strings.Contains(s, "=?") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			return false
		}
		if strictAddressName && strings.ContainsRune(`()<>@,;:\".[]`, rune(c)) {
			return false
		}
	}
	return true
}

func encodeRFC2047UTF8(s string) string {
	if s == "" {
		return ""
	}
	const maxChunkBytes = 45
	var out strings.Builder
	start := 0
	chunkBytes := 0
	first := true
	flush := func(end int) {
		if end <= start {
			return
		}
		if !first {
			out.WriteByte(' ')
		}
		first = false
		out.WriteString("=?UTF-8?B?")
		out.WriteString(base64.StdEncoding.EncodeToString([]byte(s[start:end])))
		out.WriteString("?=")
		start = end
		chunkBytes = 0
	}
	for i, r := range s {
		sz := utf8.RuneLen(r)
		if chunkBytes+sz > maxChunkBytes && i > start {
			flush(i)
		}
		chunkBytes += sz
	}
	flush(len(s))
	return out.String()
}

func wrapBase64(s string, width int) string {
	if len(s) <= width {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + (len(s)/width)*2)
	for i := 0; i < len(s); i += width {
		if i > 0 {
			out.WriteString("\r\n")
		}
		end := min(i+width, len(s))
		out.WriteString(s[i:end])
	}
	return out.String()
}

func checkAuthServer(server *smtp.ServerInfo, host string, allowInsecureRemote bool) error {
	if !server.TLS && !isLoopbackHost(host) && !allowInsecureRemote {
		return errors.New("unencrypted connection")
	}
	if server.Name != "" && server.Name != host {
		return errors.New("wrong host name")
	}
	return nil
}

type plainSMTPAuth struct {
	username            string
	password            string
	host                string
	allowInsecureRemote bool
}

func (a *plainSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if err := checkAuthServer(server, a.host, a.allowInsecureRemote); err != nil {
		return "", nil, err
	}
	resp := []byte("\x00" + a.username + "\x00" + a.password)
	return "PLAIN", resp, nil
}

func (a *plainSMTPAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected server challenge")
	}
	return nil, nil
}

type loginSMTPAuth struct {
	username            string
	password            string
	host                string
	allowInsecureRemote bool
	step                int
}

func (a *loginSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if err := checkAuthServer(server, a.host, a.allowInsecureRemote); err != nil {
		return "", nil, err
	}
	return "LOGIN", nil, nil
}

func (a *loginSMTPAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	if strings.Contains(prompt, "password") || (a.step == 2 && !strings.Contains(prompt, "username")) {
		return []byte(a.password), nil
	}
	if strings.Contains(prompt, "username") || a.step == 1 {
		return []byte(a.username), nil
	}
	return nil, errors.New("unexpected LOGIN challenge")
}
