package passwordreset

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"net"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type capturedEmail struct {
	AuthMethod string
	AuthUser   string
	AuthPass   string
	MailFrom   string
	RcptTo     []string
	RawData    string
	TLSActive  bool
}

type miniSMTPServer struct {
	t           *testing.T
	listener    net.Listener
	tlsCfg      *tls.Config
	implicitTLS bool
	authMechs   string // e.g. "PLAIN LOGIN" or "LOGIN"
	wantUser    string
	wantPass    string

	mu       sync.Mutex
	messages []capturedEmail
	closed   bool
}

func generateLoopbackTLSConfig(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	serverTLS := &tls.Config{
		MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  priv,
		}},
	}
	return serverTLS, pool
}

func startMiniSMTPServer(t *testing.T, implicitTLS, allowSTARTTLS bool, authMechs, wantUser, wantPass string) (*miniSMTPServer, *x509.CertPool, int) {
	t.Helper()
	tlsCfg, pool := generateLoopbackTLSConfig(t)
	var ln net.Listener
	var err error
	if implicitTLS {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsCfg)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !allowSTARTTLS && !implicitTLS {
		tlsCfg = nil
	}
	srv := &miniSMTPServer{
		t:           t,
		listener:    ln,
		tlsCfg:      tlsCfg,
		implicitTLS: implicitTLS,
		authMechs:   authMechs,
		wantUser:    wantUser,
		wantPass:    wantPass,
	}
	go srv.serve()
	t.Cleanup(srv.close)

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return srv, pool, port
}

func (s *miniSMTPServer) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	_ = s.listener.Close()
}

func (s *miniSMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *miniSMTPServer) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	writeLine := func(line string) error {
		if _, err := rw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return rw.Flush()
	}

	if err := writeLine("220 localhost ESMTP ready"); err != nil {
		return
	}

	var cur capturedEmail
	cur.TLSActive = s.implicitTLS
	authed := s.wantUser == "" && s.wantPass == ""

	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(upper, "EHLO ") || upper == "EHLO" || strings.HasPrefix(upper, "HELO "):
			caps := []string{"250-localhost"}
			if s.tlsCfg != nil && !cur.TLSActive {
				caps = append(caps, "250-STARTTLS")
			}
			if s.authMechs != "" {
				caps = append(caps, "250-AUTH "+s.authMechs)
			}
			caps = append(caps, "250 OK")
			for _, capLine := range caps {
				if err := writeLine(capLine); err != nil {
					return
				}
			}

		case upper == "STARTTLS":
			if s.tlsCfg == nil {
				_ = writeLine("454 TLS not available")
				continue
			}
			if err := writeLine("220 Ready to start TLS"); err != nil {
				return
			}
			tlsConn := tls.Server(conn, s.tlsCfg)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
			cur.TLSActive = true

		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(line[len("AUTH PLAIN"):])
			if payload == "" {
				if err := writeLine("334 "); err != nil {
					return
				}
				resp, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				payload = strings.TrimSpace(resp)
			}
			raw, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				_ = writeLine("535 invalid base64")
				continue
			}
			parts := strings.Split(string(raw), "\x00")
			if len(parts) != 3 || parts[1] != s.wantUser || parts[2] != s.wantPass {
				_ = writeLine("535 authentication failed")
				continue
			}
			cur.AuthMethod = "PLAIN"
			cur.AuthUser = parts[1]
			cur.AuthPass = parts[2]
			authed = true
			_ = writeLine("235 Authentication successful")

		case upper == "AUTH LOGIN":
			if err := writeLine("334 " + base64.StdEncoding.EncodeToString([]byte("Username:"))); err != nil {
				return
			}
			uLine, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			uBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(uLine))
			if err != nil {
				_ = writeLine("535 bad base64")
				continue
			}
			if err := writeLine("334 " + base64.StdEncoding.EncodeToString([]byte("Password:"))); err != nil {
				return
			}
			pLine, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			pBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pLine))
			if err != nil {
				_ = writeLine("535 bad base64")
				continue
			}
			if string(uBytes) != s.wantUser || string(pBytes) != s.wantPass {
				_ = writeLine("535 authentication failed")
				continue
			}
			cur.AuthMethod = "LOGIN"
			cur.AuthUser = string(uBytes)
			cur.AuthPass = string(pBytes)
			authed = true
			_ = writeLine("235 Authentication successful")

		case strings.HasPrefix(upper, "MAIL FROM:"):
			if !authed {
				_ = writeLine("530 authentication required")
				continue
			}
			addr := strings.TrimSpace(line[len("MAIL FROM:"):])
			addr = strings.TrimPrefix(strings.TrimSuffix(addr, ">"), "<")
			cur.MailFrom = addr
			_ = writeLine("250 OK")

		case strings.HasPrefix(upper, "RCPT TO:"):
			addr := strings.TrimSpace(line[len("RCPT TO:"):])
			addr = strings.TrimPrefix(strings.TrimSuffix(addr, ">"), "<")
			cur.RcptTo = append(cur.RcptTo, addr)
			_ = writeLine("250 OK")

		case upper == "DATA":
			if err := writeLine("354 End data with <CR><LF>.<CR><LF>"); err != nil {
				return
			}
			var body strings.Builder
			for {
				dataLine, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				trimmed := strings.TrimRight(dataLine, "\r\n")
				if trimmed == "." {
					break
				}
				if strings.HasPrefix(trimmed, "..") {
					trimmed = trimmed[1:]
				}
				body.WriteString(trimmed)
				body.WriteString("\r\n")
			}
			cur.RawData = body.String()
			s.mu.Lock()
			s.messages = append(s.messages, cur)
			s.mu.Unlock()
			_ = writeLine("250 Message queued")

		case upper == "NOOP":
			_ = writeLine("250 OK")

		case upper == "QUIT":
			_ = writeLine("221 Bye")
			return

		default:
			_ = writeLine("502 Command not implemented")
		}
	}
}

func (s *miniSMTPServer) Messages() []capturedEmail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedEmail, len(s.messages))
	copy(out, s.messages)
	return out
}

func openTestSQLite(t *testing.T) *sqlite.Store {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "reset.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestGenerateAndValidatePassword(t *testing.T) {
	for _, length := range []int{8, 12, 24, 32} {
		pw, err := GeneratePassword(length)
		if err != nil {
			t.Fatalf("GeneratePassword(%d) failed: %v", length, err)
		}
		if len(pw) != length {
			t.Fatalf("GeneratePassword(%d) len = %d", length, len(pw))
		}
		if err := ValidatePassword(pw); err != nil {
			t.Fatalf("generated password %q failed ValidatePassword: %v", pw, err)
		}
		for _, r := range pw {
			if !strings.ContainsRune(passwordAlphabet, r) {
				t.Fatalf("generated password %q contains unexpected rune %q", pw, r)
			}
		}
		if strings.ContainsAny(pw, "IOl01 \t\r\n;'\"\\") {
			t.Fatalf("generated password %q contains forbidden/ambiguous char", pw)
		}
	}

	for _, badLen := range []int{-1, 0, 7, 33, 64} {
		if _, err := GeneratePassword(badLen); err == nil {
			t.Fatalf("expected GeneratePassword(%d) to fail", badLen)
		}
	}

	validPasswords := []string{"abcdef", "Pass123!@#", "中文密码1234", strings.Repeat("a", 64)}
	for _, pw := range validPasswords {
		if err := ValidatePassword(pw); err != nil {
			t.Fatalf("ValidatePassword(%q) failed: %v", pw, err)
		}
	}

	invalidPasswords := []string{
		"", "short", strings.Repeat("a", 65),
		"\xff\xfeinvalid",
		"has space", "has\ttab", "has\rcr", "has\nlf", "has\x00nul",
		"has;semi", "has'quote", `has"dquote`, `has\slash`,
	}
	for _, pw := range invalidPasswords {
		if err := ValidatePassword(pw); err == nil {
			t.Fatalf("expected ValidatePassword(%q) to fail", pw)
		}
	}
}

func TestEmailCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)
	svc := New(Dependencies{DB: db})

	invalidEmails := []string{
		"",
		"not-an-email",
		"Alice <alice@example.com>",
		"<alice@example.com>",
		"alice@example.com\r\nBcc: evil@example.com",
		"alice @example.com",
		"alice@.example.com",
		strings.Repeat("a", 245) + "@example.com",
	}
	for _, raw := range invalidEmails {
		if err := svc.SetEmail(ctx, "net1", "Alice", raw); err == nil {
			t.Fatalf("expected SetEmail(%q) to fail", raw)
		}
	}

	if err := svc.SetEmail(ctx, "net1", "Alice", "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetEmail(ctx, "net1", "alice", "lower@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetEmail(ctx, "net1", "Alice", "alice2@example.com"); err != nil {
		t.Fatal(err)
	}

	gotUpper, err := svc.GetEmail(ctx, "net1", "Alice")
	if err != nil || gotUpper != "alice2@example.com" {
		t.Fatalf("GetEmail(Alice) = (%q, %v), want alice2@example.com", gotUpper, err)
	}
	gotLower, err := svc.GetEmail(ctx, "net1", "alice")
	if err != nil || gotLower != "lower@example.com" {
		t.Fatalf("GetEmail(alice) = (%q, %v), want lower@example.com", gotLower, err)
	}
	if _, err := svc.GetEmail(ctx, "net1", "Missing"); !fault.Is(err, "NOT_FOUND") {
		t.Fatalf("GetEmail(Missing) = %v, want NOT_FOUND", err)
	}

	list, err := svc.ListEmails(ctx, "net1", 10, 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListEmails = (%d items, %v), want 2", len(list), err)
	}
	page, err := svc.ListEmails(ctx, "net1", 1, 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("ListEmails paginated = (%d items, %v), want 1", len(page), err)
	}
}

func TestSMTPModesAndSecurity(t *testing.T) {
	ctx := context.Background()

	// 1. Implicit SSL with PLAIN auth and Chinese Subject/FromName.
	sslSrv, sslPool, sslPort := startMiniSMTPServer(t, true, false, "PLAIN", "bot@example.com", "secret-pass")
	mailer := &Mailer{rootCAs: sslPool, now: time.Now}
	sslCfg := SMTPSettings{
		Enabled:         true,
		Host:            "127.0.0.1",
		Port:            sslPort,
		Security:        "ssl",
		Username:        "bot@example.com",
		Password:        "secret-pass",
		FromAddress:     "bot@example.com",
		FromName:        "我的世界管理助手",
		RecipientDomain: "qq.com",
		SubjectTemplate: "玩家 {player} 密码重置 ({qq})",
	}
	if err := mailer.TestConnection(ctx, sslCfg, ""); err != nil {
		t.Fatalf("SSL TestConnection(noop) failed: %v", err)
	}
	if err := mailer.SendPasswordEmail(ctx, sslCfg, "123456789@qq.com", "Steve", "TempPw!234", "请尽快修改密码"); err != nil {
		t.Fatalf("SSL SendPasswordEmail failed: %v", err)
	}
	msgs := sslSrv.Messages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 SSL email, got %d", len(msgs))
	}
	msg := msgs[0]
	if !msg.TLSActive || msg.AuthMethod != "PLAIN" || msg.MailFrom != "bot@example.com" || len(msg.RcptTo) != 1 || msg.RcptTo[0] != "123456789@qq.com" {
		t.Fatalf("unexpected captured SSL SMTP metadata: %+v", msg)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(msg.RawData))
	if err != nil {
		t.Fatalf("parse MIME message failed: %v", err)
	}
	dec := &mime.WordDecoder{}
	decodedSubj, err := dec.DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("decode Subject header failed: %v", err)
	}
	if decodedSubj != "玩家 Steve 密码重置 (123456789)" {
		t.Fatalf("decoded Subject = %q, want %q", decodedSubj, "玩家 Steve 密码重置 (123456789)")
	}
	if !strings.Contains(parsed.Header.Get("Subject"), "=?UTF-8?B?") {
		t.Fatalf("expected RFC 2047 UTF-8 Base64 Subject header, got %q", parsed.Header.Get("Subject"))
	}
	if !strings.Contains(parsed.Header.Get("From"), "=?UTF-8?B?") {
		t.Fatalf("expected RFC 2047 UTF-8 Base64 FromName, got %q", parsed.Header.Get("From"))
	}
	rawBody, err := io.ReadAll(parsed.Body)
	if err != nil {
		t.Fatal(err)
	}
	decodedBodyBytes, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(string(rawBody)), "\r\n", ""))
	if err != nil {
		t.Fatalf("decode base64 MIME body failed: %v", err)
	}
	decodedBody := string(decodedBodyBytes)
	for _, want := range []string{"Steve", "TempPw!234", "请尽快修改密码"} {
		if !strings.Contains(decodedBody, want) {
			t.Fatalf("decoded body missing %q:\n%s", want, decodedBody)
		}
	}

	// 2. STARTTLS with LOGIN auth and TestConnection sending test recipient email.
	stSrv, stPool, stPort := startMiniSMTPServer(t, false, true, "LOGIN", "user1", "pass1")
	stMailer := &Mailer{rootCAs: stPool, now: time.Now}
	stCfg := SMTPSettings{
		Enabled:     true,
		Host:        "127.0.0.1",
		Port:        stPort,
		Security:    "starttls",
		Username:    "user1",
		Password:    "pass1",
		FromAddress: "noreply@example.com",
	}
	if err := stMailer.TestConnection(ctx, stCfg, "tester@example.com"); err != nil {
		t.Fatalf("STARTTLS TestConnection(testRecipient) failed: %v", err)
	}
	stMsgs := stSrv.Messages()
	if len(stMsgs) != 1 || !stMsgs[0].TLSActive || stMsgs[0].AuthMethod != "LOGIN" || stMsgs[0].RcptTo[0] != "tester@example.com" {
		t.Fatalf("unexpected STARTTLS test capture: %+v", stMsgs)
	}

	// 3. Plain "none" on loopback works, while non-loopback "none" is rejected.
	plainSrv, _, plainPort := startMiniSMTPServer(t, false, false, "PLAIN", "u", "p")
	plainMailer := NewMailer()
	plainCfg := SMTPSettings{
		Enabled:     true,
		Host:        "127.0.0.1",
		Port:        plainPort,
		Security:    "none",
		Username:    "u",
		Password:    "p",
		FromAddress: "noreply@example.com",
	}
	if err := plainMailer.SendPasswordEmail(ctx, plainCfg, "bob@example.com", "Bob", "Pw987654", ""); err != nil {
		t.Fatalf("loopback plain SMTP failed: %v", err)
	}
	if len(plainSrv.Messages()) != 1 || plainSrv.Messages()[0].TLSActive {
		t.Fatalf("expected 1 plain loopback message, got %+v", plainSrv.Messages())
	}

	remoteNone := plainCfg
	remoteNone.Host = "smtp.example.com"
	if err := plainMailer.TestConnection(ctx, remoteNone, ""); !fault.Is(err, "INSECURE_SMTP") {
		t.Fatalf("expected INSECURE_SMTP for remote none mode, got %v", err)
	}

	// 4. CRLF header injection protections.
	badSubject := sslCfg
	badSubject.SubjectTemplate = "Hello\r\nBcc: attacker@evil.com"
	if err := mailer.SendPasswordEmail(ctx, badSubject, "123@qq.com", "Steve", "TempPw!234", ""); err == nil {
		t.Fatal("expected CRLF in SubjectTemplate to fail")
	}
	badFromName := sslCfg
	badFromName.FromName = "Bot\nReply-To: evil@evil.com"
	if err := mailer.SendPasswordEmail(ctx, badFromName, "123@qq.com", "Steve", "TempPw!234", ""); err == nil {
		t.Fatal("expected newline in FromName to fail")
	}
	if err := mailer.SendPasswordEmail(ctx, sslCfg, "123@qq.com\r\nCc: x@y.com", "Steve", "TempPw!234", ""); err == nil {
		t.Fatal("expected CRLF in recipient to fail")
	}
}

func TestResetPasswordBridgeEmailCooldownAndAudit(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	nowMu := sync.Mutex{}
	nowFn := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	smtpSrv, pool, port := startMiniSMTPServer(t, true, false, "PLAIN", "sender@example.com", "pw")
	var bridgeCalls []bridge.PasswordResetRequest
	var bridgeNodes []string

	settings := Settings{
		Enabled:                 true,
		CooldownSeconds:         60,
		TemporaryPasswordLength: 14,
		AllowCustomPassword:     false,
		RequireForceChange:      true,
		DeliveryMode:            "email",
		ExecutionMode:           "bridge",
		TargetNodeID:            "lobby-1",
		SMTP: SMTPSettings{
			Enabled:         true,
			Host:            "127.0.0.1",
			Port:            port,
			Security:        "ssl",
			Username:        "sender@example.com",
			Password:        "pw",
			FromAddress:     "sender@example.com",
			FromName:        "服务器密码助手",
			RecipientDomain: "qq.com",
		},
	}

	deps := Dependencies{
		DB:       db,
		Settings: settings,
		Mailer:   &Mailer{rootCAs: pool, now: nowFn},
		Now:      nowFn,
		ResolveTargetNode: func(networkID, preferredNodeID string, preferBridge bool) (string, bool, error) {
			return preferredNodeID, true, nil
		},
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			bridgeNodes = append(bridgeNodes, nodeID)
			bridgeCalls = append(bridgeCalls, req)
			return bridge.PasswordOperationResult{Accepted: true, Plugin: "AuthMe", ForceChangeApplied: req.RequireForceChange}, nil
		},
	}
	svc := New(deps)

	// Custom password rejected when AllowCustomPassword=false.
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID:      "net1",
		Player:         bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:          adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "100001"},
		CustomPassword: "CustomPass123",
	}); !fault.Is(err, "FORBIDDEN") {
		t.Fatalf("expected FORBIDDEN for custom password, got %v", err)
	}

	// Reset using qq.numeric fallback recipient 100001@qq.com.
	out, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "100001"},
	})
	if err != nil {
		t.Fatalf("ResetPassword failed: %v", err)
	}
	if out.ExecutionMode != "bridge" || out.NodeID != "lobby-1" || !out.RequireForceChange || !out.ForceChangeApplied || out.Plugin != "AuthMe" || out.GeneratedPassword != "" {
		t.Fatalf("unexpected ResetOutcome: %+v", out)
	}
	if len(out.DeliveredVia) != 1 || out.DeliveredVia[0] != "email" {
		t.Fatalf("DeliveredVia = %v, want [email]", out.DeliveredVia)
	}
	if len(bridgeCalls) != 1 || len(bridgeNodes) != 1 || bridgeNodes[0] != "lobby-1" || len(bridgeCalls[0].TemporaryPassword) != 14 || !bridgeCalls[0].RequireForceChange {
		t.Fatalf("unexpected bridge call: %+v", bridgeCalls)
	}
	genPw := bridgeCalls[0].TemporaryPassword
	if len(smtpSrv.Messages()) != 1 || smtpSrv.Messages()[0].RcptTo[0] != "100001@qq.com" {
		t.Fatalf("expected qq.numeric email delivery, got %+v", smtpSrv.Messages())
	}

	// Cooldown blocks same player even with a different actor.
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "200002"},
	}); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected per-player RATE_LIMITED, got %v", err)
	}

	// Cooldown ALSO blocks same actor resetting a different player.
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Alex", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "100001"},
	}); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected per-actor RATE_LIMITED, got %v", err)
	}

	// Fresh Service instance (simulating Core restart) still enforces DB cooldown!
	restarted := New(deps)
	if _, err := restarted.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "300003"},
	}); !fault.Is(err, "RATE_LIMITED") {
		t.Fatalf("expected DB-backed RATE_LIMITED after restart, got %v", err)
	}

	// Advance clock past cooldown and set explicit player_emails override.
	advance(61 * time.Second)
	if err := svc.SetEmail(ctx, "net1", "Steve", "override@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "100001"},
	}); err != nil {
		t.Fatalf("ResetPassword after cooldown failed: %v", err)
	}
	if got := smtpSrv.Messages()[1].RcptTo[0]; got != "override@example.com" {
		t.Fatalf("expected player_emails override over qq.numeric, got %q", got)
	}

	// Verify audit records never store plaintext passwords and record require_force_change.
	records, err := svc.ListRecords(ctx, "net1", "Steve", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 audit records, got %d", len(records))
	}
	for _, rec := range records {
		if rec.Status != "success" || !rec.RequireForceChange {
			t.Fatalf("unexpected audit record: %+v", rec)
		}
		if strings.Contains(rec.Message, genPw) || strings.Contains(rec.Message, bridgeCalls[1].TemporaryPassword) {
			t.Fatalf("audit record leaked password! %+v", rec)
		}
	}
}

func TestResetFallbackCommandPrivateMessageBothAndAuto(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)

	var commands []string
	var pmMessages []string

	svc := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:             true,
			AllowCustomPassword: true,
			DeliveryMode:        "private_message",
			ExecutionMode:       "auto",
			CommandTemplate:     "authme password {player} {password}",
			TargetNodeID:        "survival-1",
		},
		ResolveTargetNode: func(networkID, preferredNodeID string, preferBridge bool) (string, bool, error) {
			// Simulate node that does NOT support password.reset bridge capability -> command fallback!
			return preferredNodeID, false, nil
		},
		ExecuteCommand: func(ctx context.Context, nodeID string, cmd string, actorID string) error {
			commands = append(commands, nodeID+":"+cmd)
			return nil
		},
		SendPrivateMessage: func(ctx context.Context, actor adapter.Identity, text string) error {
			pmMessages = append(pmMessages, text)
			return nil
		},
	})

	// Test single-pass replacement when custom password literally contains "{player}".
	out, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID:      "net1",
		Player:         bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:          adapter.Identity{Platform: "discord", Scope: "guild-1", ID: "user-1"},
		CustomPassword: "My{player}Pw9",
	})
	if err != nil {
		t.Fatalf("ResetPassword command fallback failed: %v", err)
	}
	if out.ExecutionMode != "command" || len(out.DeliveredVia) != 1 || out.DeliveredVia[0] != "private_message" {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	if len(commands) != 1 || commands[0] != "survival-1:authme password Steve My{player}Pw9" {
		t.Fatalf("unexpected command rendered: %v", commands)
	}
	if len(pmMessages) != 1 || !strings.Contains(pmMessages[0], "My{player}Pw9") {
		t.Fatalf("unexpected PM content: %v", pmMessages)
	}

	// Unsafe player name must fail command template rendering BEFORE executing.
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Bad Player", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "discord", Scope: "guild-1", ID: "user-1"},
	}); !fault.Is(err, "INVALID_PLAYER") {
		t.Fatalf("expected INVALID_PLAYER for space in command mode, got %v", err)
	}

	// DeliveryMode "both" succeeds with warning if email succeeds and PM fails.
	smtpSrv, pool, port := startMiniSMTPServer(t, true, false, "PLAIN", "u@example.com", "p")
	svcBoth := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:       true,
			DeliveryMode:  "both",
			ExecutionMode: "command",
			CommandTemplate: "authme password {player} {password}",
			TargetNodeID:  "survival-1",
			SMTP: SMTPSettings{
				Enabled:         true,
				Host:            "127.0.0.1",
				Port:            port,
				Security:        "ssl",
				Username:        "u@example.com",
				Password:        "p",
				FromAddress:     "u@example.com",
				RecipientDomain: "qq.com",
			},
		},
		Mailer: &Mailer{rootCAs: pool, now: time.Now},
		ExecuteCommand: func(ctx context.Context, nodeID string, cmd string, actorID string) error {
			return nil
		},
		SendPrivateMessage: func(ctx context.Context, actor adapter.Identity, text string) error {
			return errors.New("pm send failed")
		},
	})
	bothOut, err := svcBoth.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Alex", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "888888"},
	})
	if err != nil {
		t.Fatalf("DeliveryMode both should succeed when email succeeds: %v", err)
	}
	if len(bothOut.DeliveredVia) != 1 || bothOut.DeliveredVia[0] != "email" || len(bothOut.Warnings) == 0 {
		t.Fatalf("expected email delivery with PM failure warning, got %+v", bothOut)
	}
	if len(smtpSrv.Messages()) != 1 {
		t.Fatalf("expected 1 SMTP email, got %d", len(smtpSrv.Messages()))
	}

	// Pre-flight check: "email" mode with disabled SMTP fails BEFORE mutating game password.
	mutated := false
	svcPreFlight := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:       true,
			DeliveryMode:  "email",
			ExecutionMode: "bridge",
			TargetNodeID:  "lobby",
		},
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			mutated = true
			return bridge.PasswordOperationResult{Accepted: true}, nil
		},
	})
	if _, err := svcPreFlight.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Alex", IdentityMode: "offline"},
	}); !fault.Is(err, "DELIVERY_UNAVAILABLE") {
		t.Fatalf("expected DELIVERY_UNAVAILABLE pre-flight error, got %v", err)
	}
	if mutated {
		t.Fatal("password was mutated on game server even though delivery was unavailable!")
	}

	// Admin-initiated "auto" fallback returns GeneratedPassword when no email/PM exists.
	svcAdmin := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:       true,
			DeliveryMode:  "auto",
			ExecutionMode: "bridge",
			TargetNodeID:  "lobby",
		},
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			return bridge.PasswordOperationResult{Accepted: true}, nil
		},
	})
	adminOut, err := svcAdmin.ResetPassword(ctx, ResetInput{
		NetworkID:      "net1",
		Player:         bridge.Player{Name: "AdminTarget", IdentityMode: "offline"},
		AdminInitiated: true,
	})
	if err != nil {
		t.Fatalf("admin auto fallback failed: %v", err)
	}
	if adminOut.GeneratedPassword == "" || len(adminOut.DeliveredVia) != 1 || adminOut.DeliveredVia[0] != "admin" {
		t.Fatalf("expected GeneratedPassword and admin delivery, got %+v", adminOut)
	}

	// DeliveryMode "reply" returns GeneratedPassword directly.
	replyOut, err := svcAdmin.ResetPassword(ctx, ResetInput{
		NetworkID:    "net1",
		Player:       bridge.Player{Name: "ReplyTarget", IdentityMode: "offline"},
		DeliveryMode: "reply",
	})
	if err != nil {
		t.Fatalf("reply mode failed: %v", err)
	}
	if replyOut.GeneratedPassword == "" || len(replyOut.DeliveredVia) != 1 || replyOut.DeliveredVia[0] != "reply" {
		t.Fatalf("expected GeneratedPassword and reply delivery, got %+v", replyOut)
	}

	// DeliveryMode "auto" falls back to private_message when SMTP delivery fails.
	var fallbackPM string
	svcAutoFallback := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:       true,
			DeliveryMode:  "auto",
			ExecutionMode: "bridge",
			TargetNodeID:  "lobby",
			SMTP: SMTPSettings{
				Enabled:         true,
				Host:            "127.0.0.1",
				Port:            1, // closed port -> email send fails
				Security:        "none",
				FromAddress:     "u@example.com",
				RecipientDomain: "qq.com",
			},
		},
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			return bridge.PasswordOperationResult{Accepted: true}, nil
		},
		SendPrivateMessage: func(ctx context.Context, actor adapter.Identity, text string) error {
			fallbackPM = text
			return nil
		},
	})
	autoOut, err := svcAutoFallback.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "AutoFallback", IdentityMode: "offline"},
		Actor:     adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "999999"},
	})
	if err != nil {
		t.Fatalf("auto fallback to PM failed: %v", err)
	}
	if len(autoOut.DeliveredVia) != 1 || autoOut.DeliveredVia[0] != "private_message" || len(autoOut.Warnings) == 0 || fallbackPM == "" {
		t.Fatalf("expected PM fallback with warning, got out=%+v pm=%q", autoOut, fallbackPM)
	}
}

func TestChangePasswordAndDisabledAndBridgeReject(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)

	var gotChange bridge.PasswordChangeRequest
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	rejectNext := false
	svc := New(Dependencies{
		DB:  db,
		Now: func() time.Time { return now },
		Settings: Settings{
			Enabled:       true,
			ExecutionMode: "bridge",
			TargetNodeID:  "lobby",
		},
		ExecuteBridgeChange: func(ctx context.Context, nodeID string, req bridge.PasswordChangeRequest) (bridge.PasswordOperationResult, error) {
			if rejectNext {
				return bridge.PasswordOperationResult{Accepted: false, Message: "原密码错误"}, nil
			}
			gotChange = req
			return bridge.PasswordOperationResult{Accepted: true, Plugin: "AuthMe"}, nil
		},
	})

	out, err := svc.ChangePassword(ctx, ChangeInput{
		NetworkID:   "net1",
		Player:      bridge.Player{Name: "Steve", IdentityMode: "offline"},
		Actor:       adapter.Identity{Platform: "discord", Scope: "guild", ID: "u1"},
		OldPassword: "OldPass1",
		NewPassword: "NewPass2!",
	})
	if err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	if gotChange.NewPassword != "NewPass2!" || out.Plugin != "AuthMe" || out.GeneratedPassword != "" {
		t.Fatalf("unexpected ChangePassword result: req=%+v out=%+v", gotChange, out)
	}

	now = now.Add(time.Second)
	rejectNext = true
	if _, err := svc.ChangePassword(ctx, ChangeInput{
		NetworkID:   "net1",
		Player:      bridge.Player{Name: "Steve", IdentityMode: "offline"},
		OldPassword: "BadOld",
		NewPassword: "NewPass3!",
	}); !fault.Is(err, "BRIDGE_REJECTED") {
		t.Fatalf("expected BRIDGE_REJECTED, got %v", err)
	}

	// Verify failed record was audited without leaking passwords.
	recs, err := svc.ListRecords(ctx, "net1", "Steve", 10, 0)
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 change records, got (%d, %v)", len(recs), err)
	}
	if recs[0].Status != "failed" || recs[0].ErrorCode != "BRIDGE_REJECTED" || recs[0].Message != "原密码错误" {
		t.Fatalf("expected latest record to be failed BRIDGE_REJECTED, got %+v", recs[0])
	}
	for _, r := range recs {
		if strings.Contains(r.Message, "NewPass2!") || strings.Contains(r.Message, "NewPass3!") {
			t.Fatalf("audit record leaked password: %+v", r)
		}
	}

	// Disabled service rejects operations.
	svc.UpdateSettings(Settings{Enabled: false})
	if _, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID: "net1",
		Player:    bridge.Player{Name: "Steve", IdentityMode: "offline"},
	}); !fault.Is(err, "DISABLED") {
		t.Fatalf("expected DISABLED error, got %v", err)
	}
}

func TestDefaultBridgeModeForceChangeWarningAndRejectRedaction(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLite(t)

	var seenNode string
	var seenIsChange bool
	rejectEcho := false
	svc := New(Dependencies{
		DB: db,
		Settings: Settings{
			Enabled:            true,
			DeliveryMode:       "admin",
			ExecutionMode:      "", // defaults to "bridge"
			RequireForceChange: true,
			TargetNodeID:       "paper-1",
		},
		ResolveTargetNodeFor: func(ctx context.Context, networkID, preferredNodeID, playerName string, isChange, preferBridge bool) (string, bool, error) {
			seenNode = preferredNodeID
			seenIsChange = isChange
			if !preferBridge {
				return "", false, errors.New("expected preferBridge=true for default execution mode")
			}
			return preferredNodeID, true, nil
		},
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			if rejectEcho {
				return bridge.PasswordOperationResult{Accepted: false, Plugin: "AuthMe", Message: "bad pw " + req.TemporaryPassword}, nil
			}
			return bridge.PasswordOperationResult{Accepted: true, Plugin: "AuthMe", ForceChangeApplied: false}, nil
		},
	})

	out, err := svc.ResetPassword(ctx, ResetInput{
		NetworkID:      "net1",
		Player:         bridge.Player{Name: "OfflinePlayer", IdentityMode: "offline"},
		AdminInitiated: true,
	})
	if err != nil {
		t.Fatalf("expected default bridge reset to succeed, got %v", err)
	}
	if out.ExecutionMode != "bridge" || seenNode != "paper-1" || seenIsChange {
		t.Fatalf("unexpected resolution: out=%+v seenNode=%q seenIsChange=%v", out, seenNode, seenIsChange)
	}
	if out.ForceChangeApplied || len(out.Warnings) == 0 {
		t.Fatalf("expected warning when force_change_applied is false, got %+v", out)
	}
	recs, err := svc.ListRecords(ctx, "net1", "OfflinePlayer", 5, 0)
	if err != nil || len(recs) != 1 || !strings.Contains(recs[0].Message, "AuthMe") || !strings.Contains(recs[0].Message, "强制改密已生效: 否") {
		t.Fatalf("expected plugin and force_change status in audit summary, got recs=%+v err=%v", recs, err)
	}

	rejectEcho = true
	_, err = svc.ResetPassword(ctx, ResetInput{
		NetworkID:      "net1",
		Player:         bridge.Player{Name: "RejectPlayer", IdentityMode: "offline"},
		AdminInitiated: true,
	})
	if !fault.Is(err, "BRIDGE_REJECTED") {
		t.Fatalf("expected BRIDGE_REJECTED, got %v", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("expected rejected password message to redact temporary password, got %q", err.Error())
	}
}
