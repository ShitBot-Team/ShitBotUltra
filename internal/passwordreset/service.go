package passwordreset

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

const (
	passwordAlphabet      = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%"
	defaultPasswordLength = 12
	maxCooldownCacheSize  = 10000
)

var (
	uuidPattern           = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	safeConsolePlayerName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	qqNumericPattern      = regexp.MustCompile(`^[1-9][0-9]{4,19}$`)
)

// Settings configures password reset/change execution, cooldowns, and delivery.
type Settings struct {
	Enabled                 bool         `yaml:"enabled" json:"enabled"`
	CooldownSeconds         int          `yaml:"cooldown_seconds" json:"cooldown_seconds"`
	TemporaryPasswordLength int          `yaml:"temporary_password_length" json:"temporary_password_length"` // 8..32, default 12
	AllowCustomPassword     bool         `yaml:"allow_custom_password" json:"allow_custom_password"`
	RequireForceChange      bool         `yaml:"require_force_change" json:"require_force_change"`
	DeliveryMode            string       `yaml:"delivery_mode" json:"delivery_mode"`   // "auto", "private_message", "email", "both", "reply", "admin"
	ExecutionMode           string       `yaml:"execution_mode" json:"execution_mode"` // "bridge", "command", "auto"
	CommandTemplate         string       `yaml:"command_template" json:"command_template"`
	TargetNodeID            string       `yaml:"target_node_id" json:"target_node_id"`
	SMTP                    SMTPSettings `yaml:"smtp" json:"smtp"`
}

// Dependencies wires persistence, node resolution, game execution, and bot delivery callbacks.
type Dependencies struct {
	DB                  storage.Database
	Settings            Settings
	ResolveSettings     func(networkID string) (Settings, bool)
	Mailer              *Mailer
	Now                 func() time.Time
	ExecuteBridgeReset  func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error)
	ExecuteBridgeChange func(ctx context.Context, nodeID string, req bridge.PasswordChangeRequest) (bridge.PasswordOperationResult, error)
	ExecuteCommand      func(ctx context.Context, nodeID string, cmd string, actorID string) error
	SendPrivateMessage  func(ctx context.Context, actor adapter.Identity, text string) error
	ResolveTargetNode    func(networkID, preferredNodeID string, preferBridge bool) (nodeID string, supportsBridge bool, err error)
	ResolveTargetNodeFor func(ctx context.Context, networkID, preferredNodeID, playerName string, isChange, preferBridge bool) (nodeID string, supportsBridge bool, err error)
}

// PlayerEmail represents a persisted player recovery email mapping.
type PlayerEmail struct {
	NetworkID  string    `json:"network_id"`
	PlayerName string    `json:"player_name"`
	Email      string    `json:"email"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ResetRecord represents an audited password reset/change attempt (never stores plaintext passwords).
type ResetRecord struct {
	ID                 string            `json:"id"`
	NetworkID          string            `json:"network_id"`
	NodeID             string            `json:"node_id"`
	PlayerName         string            `json:"player_name"`
	Actor              *adapter.Identity `json:"actor,omitempty"`
	DeliveryMode       string            `json:"delivery_mode"`
	Status             string            `json:"status"` // "success" | "failed"
	RequireForceChange bool              `json:"require_force_change"`
	ErrorCode          string            `json:"error_code,omitempty"`
	Message            string            `json:"message,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
	CompletedAt        time.Time         `json:"completed_at"`
}

// ResetInput requests a player password reset.
type ResetInput struct {
	NetworkID          string           `json:"network_id"`
	NodeID             string           `json:"node_id,omitempty"`
	Player             bridge.Player    `json:"player"`
	Actor              adapter.Identity `json:"actor"`
	CustomPassword     string           `json:"-"`
	RequireForceChange *bool            `json:"require_force_change,omitempty"`
	DeliveryMode       string           `json:"delivery_mode,omitempty"`
	Reason             string           `json:"reason,omitempty"`
	AdminInitiated     bool             `json:"admin_initiated,omitempty"`
}

// ChangeInput requests changing a player's password to a user-provided new password.
type ChangeInput struct {
	NetworkID      string           `json:"network_id"`
	NodeID         string           `json:"node_id,omitempty"`
	Player         bridge.Player    `json:"player"`
	Actor          adapter.Identity `json:"actor"`
	OldPassword    string           `json:"-"`
	NewPassword    string           `json:"-"`
	DeliveryMode   string           `json:"delivery_mode,omitempty"`
	AdminInitiated bool             `json:"admin_initiated,omitempty"`
}

// ResetOutcome summarizes the completed operation and delivery channels.
type ResetOutcome struct {
	RecordID           string   `json:"record_id"`
	NetworkID          string   `json:"network_id"`
	NodeID             string   `json:"node_id"`
	PlayerName         string   `json:"player_name"`
	ExecutionMode      string   `json:"execution_mode"` // "bridge" | "command"
	DeliveryMode       string   `json:"delivery_mode"`
	DeliveredVia       []string `json:"delivered_via"`
	Warnings           []string `json:"warnings,omitempty"`
	RequireForceChange bool     `json:"require_force_change"`
	ForceChangeApplied bool     `json:"force_change_applied,omitempty"`
	Plugin             string   `json:"plugin,omitempty"`
	GeneratedPassword  string   `json:"generated_password,omitempty"`
}

// Service implements EasyBot-style player password reset/change, email mapping, and audit logs.
type Service struct {
	deps            Dependencies
	mailer          *Mailer
	now             func() time.Time
	settingsMu      sync.RWMutex
	settings        Settings
	mu              sync.Mutex
	playerCooldowns map[string]time.Time
	actorCooldowns  map[string]time.Time
	inFlight        map[string]bool
}

// New creates a password reset Service with the provided dependencies.
func New(deps Dependencies) *Service {
	mailer := deps.Mailer
	if mailer == nil {
		mailer = NewMailer()
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		deps:            deps,
		mailer:          mailer,
		now:             nowFn,
		settings:        deps.Settings,
		playerCooldowns: map[string]time.Time{},
		actorCooldowns:  map[string]time.Time{},
		inFlight:        map[string]bool{},
	}
}

// UpdateSettings replaces the fallback Settings safely at runtime.
func (s *Service) UpdateSettings(settings Settings) {
	s.settingsMu.Lock()
	s.settings = settings
	s.settingsMu.Unlock()
}

func (s *Service) settingsFor(networkID string) Settings {
	if s.deps.ResolveSettings != nil {
		if cfg, ok := s.deps.ResolveSettings(networkID); ok {
			return cfg
		}
	}
	s.settingsMu.RLock()
	cfg := s.settings
	s.settingsMu.RUnlock()
	return cfg
}

// GeneratePassword generates a cryptographically random temporary password of length 8..32
// using a non-ambiguous shell/command-safe alphabet.
func GeneratePassword(length int) (string, error) {
	if length < 8 || length > 32 {
		return "", fault.New("INVALID_INPUT", "临时密码长度必须在 8 到 32 个字符之间")
	}
	maxIdx := big.NewInt(int64(len(passwordAlphabet)))
	buf := make([]byte, length)
	for i := range buf {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", fmt.Errorf("generate random password: %w", err)
		}
		buf[i] = passwordAlphabet[n.Int64()]
	}
	return string(buf), nil
}

// ValidatePassword ensures password is valid UTF-8, 6..64 runes, and free of whitespace,
// control characters, quotes, semicolons, and backslashes.
func ValidatePassword(password string) error {
	if !utf8.ValidString(password) {
		return fault.New("INVALID_INPUT", "密码必须是有效的 UTF-8 字符串")
	}
	count := utf8.RuneCountInString(password)
	if count < 6 || count > 64 {
		return fault.New("INVALID_INPUT", "密码长度必须在 6 到 64 个字符之间")
	}
	for _, r := range password {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == ';' || r == '\'' || r == '"' || r == '\\' {
			return fault.New("INVALID_INPUT", "密码不能包含空白、换行、控制字符、分号、引号或反斜杠")
		}
	}
	return nil
}

func validatePlayerName(name string) error {
	if !utf8.ValidString(name) || strings.TrimSpace(name) != name || name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
		return fault.New("INVALID_PLAYER", "玩家名为空、过长或含控制字符")
	}
	return nil
}

func validatePlayer(p bridge.Player) (bridge.Player, error) {
	if err := validatePlayerName(p.Name); err != nil {
		return bridge.Player{}, err
	}
	p.UUID = strings.ToLower(strings.TrimSpace(p.UUID))
	if p.UUID != "" && !uuidPattern.MatchString(p.UUID) {
		return bridge.Player{}, fault.New("INVALID_PLAYER", "玩家 UUID 格式无效")
	}
	if p.IdentityMode != "" && p.IdentityMode != "online" && p.IdentityMode != "forwarded" && p.IdentityMode != "offline" {
		return bridge.Player{}, fault.New("INVALID_PLAYER", "玩家身份模式无效")
	}
	return p, nil
}

func validateOptionalActor(actor adapter.Identity) (adapter.Identity, bool, error) {
	if actor.Platform == "" && actor.Scope == "" && actor.ID == "" {
		return adapter.Identity{}, false, nil
	}
	if err := actor.Validate(); err != nil {
		return adapter.Identity{}, false, fault.New("INVALID_INPUT", "操作者身份信息无效")
	}
	return actor, true, nil
}

// TestSMTP verifies SMTP connectivity/authentication and optionally sends a test message.
func (s *Service) TestSMTP(ctx context.Context, cfg SMTPSettings, testRecipient string) error {
	return s.mailer.TestConnection(ctx, cfg, testRecipient)
}

// SetEmail creates or updates the recovery email address for a player in a network.
func (s *Service) SetEmail(ctx context.Context, networkID, playerName, email string) error {
	if s.deps.DB == nil {
		return fault.New("INTERNAL", "数据库未初始化")
	}
	if !adapter.ValidID(networkID) {
		return fault.New("INVALID_INPUT", "网络 ID 无效")
	}
	if err := validatePlayerName(playerName); err != nil {
		return err
	}
	cleanEmail, err := ValidateEmail(email)
	if err != nil {
		return err
	}
	nowMs := s.now().UTC().UnixMilli()
	query := `INSERT INTO player_emails(network_id, player_name, email, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(network_id, player_name) DO UPDATE SET email=excluded.email, updated_at=excluded.updated_at`
	if s.deps.DB.Dialect() == storage.DialectMySQL {
		query = `INSERT INTO player_emails(network_id, player_name, email, updated_at) VALUES(?,?,?,?)
			ON DUPLICATE KEY UPDATE email=VALUES(email), updated_at=VALUES(updated_at)`
	}
	_, err = s.deps.DB.ExecContext(ctx, query, networkID, playerName, cleanEmail, nowMs)
	return err
}

// GetEmail retrieves a player's configured recovery email address.
func (s *Service) GetEmail(ctx context.Context, networkID, playerName string) (string, error) {
	if s.deps.DB == nil {
		return "", fault.New("INTERNAL", "数据库未初始化")
	}
	if !adapter.ValidID(networkID) {
		return "", fault.New("INVALID_INPUT", "网络 ID 无效")
	}
	if err := validatePlayerName(playerName); err != nil {
		return "", err
	}
	var email string
	err := s.deps.DB.QueryRowContext(ctx, "SELECT email FROM player_emails WHERE network_id=? AND player_name=?", networkID, playerName).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fault.New("NOT_FOUND", "未找到该玩家的找回邮箱")
	}
	return email, err
}

// ListEmails lists player recovery emails ordered by most recently updated.
func (s *Service) ListEmails(ctx context.Context, networkID string, limit, offset int) ([]PlayerEmail, error) {
	if s.deps.DB == nil {
		return nil, fault.New("INTERNAL", "数据库未初始化")
	}
	if limit < 1 || limit > 1000 || offset < 0 {
		return nil, fault.New("INVALID_INPUT", "分页参数无效")
	}
	query := "SELECT network_id, player_name, email, updated_at FROM player_emails"
	args := []any{}
	if networkID != "" {
		if !adapter.ValidID(networkID) {
			return nil, fault.New("INVALID_INPUT", "网络 ID 无效")
		}
		query += " WHERE network_id=?"
		args = append(args, networkID)
	}
	query += " ORDER BY updated_at DESC, network_id, player_name LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.deps.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []PlayerEmail{}
	for rows.Next() {
		var item PlayerEmail
		var updatedMs int64
		if err := rows.Scan(&item.NetworkID, &item.PlayerName, &item.Email, &updatedMs); err != nil {
			return nil, err
		}
		item.UpdatedAt = time.UnixMilli(updatedMs).UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

// ListRecords returns audited password reset/change records without exposing passwords.
func (s *Service) ListRecords(ctx context.Context, networkID, playerName string, limit, offset int) ([]ResetRecord, error) {
	if s.deps.DB == nil {
		return nil, fault.New("INTERNAL", "数据库未初始化")
	}
	if limit < 1 || limit > 1000 || offset < 0 {
		return nil, fault.New("INVALID_INPUT", "分页参数无效")
	}
	query := "SELECT id, network_id, node_id, player_name, actor_platform, actor_scope, actor_id, delivery_mode, status, require_force_change, error_code, message, created_at, completed_at FROM password_reset_records"
	clauses := []string{}
	args := []any{}
	if networkID != "" {
		if !adapter.ValidID(networkID) {
			return nil, fault.New("INVALID_INPUT", "网络 ID 无效")
		}
		clauses = append(clauses, "network_id=?")
		args = append(args, networkID)
	}
	if playerName != "" {
		if err := validatePlayerName(playerName); err != nil {
			return nil, err
		}
		clauses = append(clauses, "player_name=?")
		args = append(args, playerName)
	}
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.deps.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records := []ResetRecord{}
	for rows.Next() {
		var rec ResetRecord
		var actor adapter.Identity
		var createdMs, completedMs int64
		if err := rows.Scan(
			&rec.ID, &rec.NetworkID, &rec.NodeID, &rec.PlayerName,
			&actor.Platform, &actor.Scope, &actor.ID,
			&rec.DeliveryMode, &rec.Status, &rec.RequireForceChange,
			&rec.ErrorCode, &rec.Message, &createdMs, &completedMs,
		); err != nil {
			return nil, err
		}
		if actor.Platform != "" || actor.Scope != "" || actor.ID != "" {
			rec.Actor = &actor
		}
		rec.CreatedAt = time.UnixMilli(createdMs).UTC()
		rec.CompletedAt = time.UnixMilli(completedMs).UTC()
		records = append(records, rec)
	}
	return records, rows.Err()
}

type operationParams struct {
	isChange           bool
	networkID          string
	nodeID             string
	player             bridge.Player
	actor              adapter.Identity
	hasActor           bool
	oldPassword        string
	targetPassword     string
	requireForceChange bool
	deliveryMode       string
	reason             string
	adminInitiated     bool
}

// ResetPassword resets a player's password (generating a temporary password unless CustomPassword is supplied)
// and delivers it through the configured channel.
func (s *Service) ResetPassword(ctx context.Context, req ResetInput) (ResetOutcome, error) {
	if !adapter.ValidID(req.NetworkID) {
		return ResetOutcome{}, fault.New("INVALID_INPUT", "网络 ID 无效")
	}
	cfg := s.settingsFor(req.NetworkID)
	if !cfg.Enabled {
		return ResetOutcome{}, fault.New("DISABLED", "密码重置功能未启用")
	}
	player, err := validatePlayer(req.Player)
	if err != nil {
		return ResetOutcome{}, err
	}
	actor, hasActor, err := validateOptionalActor(req.Actor)
	if err != nil {
		return ResetOutcome{}, err
	}

	var password string
	if req.CustomPassword != "" {
		if !cfg.AllowCustomPassword {
			return ResetOutcome{}, fault.New("FORBIDDEN", "当前配置不允许自定义重置密码")
		}
		if err := ValidatePassword(req.CustomPassword); err != nil {
			return ResetOutcome{}, err
		}
		password = req.CustomPassword
	} else {
		pwLen := cfg.TemporaryPasswordLength
		if pwLen == 0 {
			pwLen = defaultPasswordLength
		}
		password, err = GeneratePassword(pwLen)
		if err != nil {
			return ResetOutcome{}, err
		}
	}

	requireForceChange := cfg.RequireForceChange
	if req.RequireForceChange != nil {
		requireForceChange = *req.RequireForceChange
	}

	deliveryMode, err := normalizeDeliveryMode(req.DeliveryMode, cfg.DeliveryMode)
	if err != nil {
		return ResetOutcome{}, err
	}

	return s.executePasswordOperation(ctx, cfg, operationParams{
		isChange:           false,
		networkID:          req.NetworkID,
		nodeID:             req.NodeID,
		player:             player,
		actor:              actor,
		hasActor:           hasActor,
		targetPassword:     password,
		requireForceChange: requireForceChange,
		deliveryMode:       deliveryMode,
		reason:             strings.TrimSpace(req.Reason),
		adminInitiated:     req.AdminInitiated,
	})
}

// ChangePassword changes a player's password to NewPassword via Bridge or command fallback.
func (s *Service) ChangePassword(ctx context.Context, req ChangeInput) (ResetOutcome, error) {
	if !adapter.ValidID(req.NetworkID) {
		return ResetOutcome{}, fault.New("INVALID_INPUT", "网络 ID 无效")
	}
	cfg := s.settingsFor(req.NetworkID)
	if !cfg.Enabled {
		return ResetOutcome{}, fault.New("DISABLED", "密码重置功能未启用")
	}
	player, err := validatePlayer(req.Player)
	if err != nil {
		return ResetOutcome{}, err
	}
	actor, hasActor, err := validateOptionalActor(req.Actor)
	if err != nil {
		return ResetOutcome{}, err
	}
	if req.OldPassword != "" {
		if !utf8.ValidString(req.OldPassword) || strings.ContainsAny(req.OldPassword, "\r\n\x00") || strings.ContainsFunc(req.OldPassword, unicode.IsControl) {
			return ResetOutcome{}, fault.New("INVALID_INPUT", "原密码包含非法字符")
		}
	}
	if err := ValidatePassword(req.NewPassword); err != nil {
		return ResetOutcome{}, err
	}
	deliveryMode, err := normalizeDeliveryMode(req.DeliveryMode, cfg.DeliveryMode)
	if err != nil {
		return ResetOutcome{}, err
	}

	return s.executePasswordOperation(ctx, cfg, operationParams{
		isChange:           true,
		networkID:          req.NetworkID,
		nodeID:             req.NodeID,
		player:             player,
		actor:              actor,
		hasActor:           hasActor,
		oldPassword:        req.OldPassword,
		targetPassword:     req.NewPassword,
		requireForceChange: false,
		deliveryMode:       deliveryMode,
		adminInitiated:     req.AdminInitiated,
	})
}

func (s *Service) executePasswordOperation(ctx context.Context, cfg Settings, params operationParams) (ResetOutcome, error) {
	execMode, err := normalizeExecutionMode(cfg.ExecutionMode)
	if err != nil {
		return ResetOutcome{}, err
	}

	playerKey := params.networkID + "\x1f" + params.player.Name
	actorKey := ""
	if params.hasActor {
		actorKey = params.networkID + "\x1f" + params.actor.Key()
	}

	// Fast in-memory check before DB queries.
	if err := s.checkInMemoryCooldownAndFlight(playerKey, actorKey, cfg.CooldownSeconds); err != nil {
		return ResetOutcome{}, err
	}

	// Persistent DB cooldown check across Core restarts.
	if err := s.checkDBCooldown(ctx, params, cfg.CooldownSeconds); err != nil {
		return ResetOutcome{}, err
	}

	// Acquire per-player in-flight slot and re-check cooldown atomically.
	if err := s.acquireInFlight(playerKey, actorKey, cfg.CooldownSeconds); err != nil {
		return ResetOutcome{}, err
	}
	defer s.releaseInFlight(playerKey)

	startedAt := s.now().UTC()
	recordID := securefs.ID()

	// Resolve target node and execution capability.
	preferredNode := strings.TrimSpace(params.nodeID)
	if preferredNode == "" {
		preferredNode = strings.TrimSpace(cfg.TargetNodeID)
	}
	nodeID, actualExecMode, err := s.resolveExecutionPlan(ctx, cfg, execMode, preferredNode, params.networkID, params.player.Name, params.isChange)
	if err != nil {
		s.writeAuditRecord(ctx, params, recordID, nodeID, "failed", faultCode(err), safeAuditError(err), startedAt)
		return ResetOutcome{}, err
	}

	// Resolve email recipient and validate delivery feasibility BEFORE mutating password in-game.
	recipientEmail, emailErr := s.resolveEmailRecipient(ctx, params.networkID, params.player.Name, params.actor, params.hasActor, cfg.SMTP)
	if emailErr != nil {
		s.writeAuditRecord(ctx, params, recordID, nodeID, "failed", faultCode(emailErr), safeAuditError(emailErr), startedAt)
		return ResetOutcome{}, emailErr
	}

	canEmail := cfg.SMTP.Enabled && recipientEmail != ""
	canPM := s.deps.SendPrivateMessage != nil && params.hasActor
	if err := checkPreFlightDelivery(params.deliveryMode, params.isChange, params.adminInitiated, canEmail, canPM); err != nil {
		s.writeAuditRecord(ctx, params, recordID, nodeID, "failed", faultCode(err), safeAuditError(err), startedAt)
		return ResetOutcome{}, err
	}

	actorID := formatActorID(params.actor, params.hasActor, params.adminInitiated)
	bridgeRes, err := s.runExecution(ctx, cfg, actualExecMode, nodeID, actorID, params)
	if err != nil {
		s.writeAuditRecord(ctx, params, recordID, nodeID, "failed", faultCode(err), safeAuditError(err), startedAt)
		return ResetOutcome{}, err
	}

	// Deliver password / confirmation via requested channel(s).
	deliveredVia, warnings, generatedOut, deliveryErr := s.deliverPassword(ctx, cfg, params, recipientEmail, canEmail, canPM)
	if deliveryErr != nil {
		s.writeAuditRecord(ctx, params, recordID, nodeID, "failed", faultCode(deliveryErr), safeAuditError(deliveryErr), startedAt)
		return ResetOutcome{}, deliveryErr
	}
	if !params.isChange && actualExecMode == "bridge" && params.requireForceChange && !bridgeRes.ForceChangeApplied {
		warnings = append(warnings, "子服登录插件未应用下次强制改密标记（密码已更新），请提醒玩家登录后及时修改")
	}

	opVerb := "重置"
	if params.isChange {
		opVerb = "修改"
	}
	auditSummary := fmt.Sprintf("密码%s成功（执行方式: %s，投递方式: %s）", opVerb, actualExecMode, strings.Join(deliveredVia, ","))
	if actualExecMode == "bridge" {
		pluginLabel := strings.TrimSpace(bridgeRes.Plugin)
		if pluginLabel == "" {
			pluginLabel = "未知插件"
		}
		if !params.isChange && params.requireForceChange {
			forceLabel := "否"
			if bridgeRes.ForceChangeApplied {
				forceLabel = "是"
			}
			auditSummary = fmt.Sprintf("密码%s成功（执行方式: bridge，插件: %s，强制改密已生效: %s，投递方式: %s）", opVerb, pluginLabel, forceLabel, strings.Join(deliveredVia, ","))
		} else {
			auditSummary = fmt.Sprintf("密码%s成功（执行方式: bridge，插件: %s，投递方式: %s）", opVerb, pluginLabel, strings.Join(deliveredVia, ","))
		}
	}
	if err := s.writeAuditRecordErr(ctx, params, recordID, nodeID, "success", "", auditSummary, startedAt); err != nil {
		return ResetOutcome{}, err
	}

	if cfg.CooldownSeconds > 0 {
		s.recordCooldown(playerKey, actorKey, time.Duration(cfg.CooldownSeconds)*time.Second)
	}

	return ResetOutcome{
		RecordID:           recordID,
		NetworkID:          params.networkID,
		NodeID:             nodeID,
		PlayerName:         params.player.Name,
		ExecutionMode:      actualExecMode,
		DeliveryMode:       params.deliveryMode,
		DeliveredVia:       deliveredVia,
		Warnings:           warnings,
		RequireForceChange: params.requireForceChange,
		ForceChangeApplied: bridgeRes.ForceChangeApplied,
		Plugin:             bridgeRes.Plugin,
		GeneratedPassword:  generatedOut,
	}, nil
}

func (s *Service) checkInMemoryCooldownAndFlight(playerKey, actorKey string, cooldownSeconds int) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inFlight[playerKey] {
		return fault.New("BUSY", "该玩家正在进行密码操作，请稍后再试")
	}
	if cooldownSeconds <= 0 {
		return nil
	}
	if until, ok := s.playerCooldowns[playerKey]; ok && now.Before(until) {
		return fault.New("RATE_LIMITED", "该玩家密码操作过于频繁，请稍后再试")
	}
	if actorKey != "" {
		if until, ok := s.actorCooldowns[actorKey]; ok && now.Before(until) {
			return fault.New("RATE_LIMITED", "你的密码操作过于频繁，请稍后再试")
		}
	}
	return nil
}

func (s *Service) acquireInFlight(playerKey, actorKey string, cooldownSeconds int) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inFlight[playerKey] {
		return fault.New("BUSY", "该玩家正在进行密码操作，请稍后再试")
	}
	if cooldownSeconds > 0 {
		if until, ok := s.playerCooldowns[playerKey]; ok && now.Before(until) {
			return fault.New("RATE_LIMITED", "该玩家密码操作过于频繁，请稍后再试")
		}
		if actorKey != "" {
			if until, ok := s.actorCooldowns[actorKey]; ok && now.Before(until) {
				return fault.New("RATE_LIMITED", "你的密码操作过于频繁，请稍后再试")
			}
		}
	}
	s.inFlight[playerKey] = true
	return nil
}

func (s *Service) releaseInFlight(playerKey string) {
	s.mu.Lock()
	delete(s.inFlight, playerKey)
	s.mu.Unlock()
}

func (s *Service) recordCooldown(playerKey, actorKey string, cooldown time.Duration) {
	now := s.now()
	until := now.Add(cooldown)
	s.mu.Lock()
	defer s.mu.Unlock()

	pruneCooldownMap(s.playerCooldowns, now)
	s.playerCooldowns[playerKey] = until
	if actorKey != "" {
		pruneCooldownMap(s.actorCooldowns, now)
		s.actorCooldowns[actorKey] = until
	}
}

func pruneCooldownMap(m map[string]time.Time, now time.Time) {
	if len(m) < maxCooldownCacheSize {
		return
	}
	for k, until := range m {
		if !now.Before(until) {
			delete(m, k)
		}
	}
}

func (s *Service) checkDBCooldown(ctx context.Context, params operationParams, cooldownSeconds int) error {
	if s.deps.DB == nil || cooldownSeconds <= 0 {
		return nil
	}
	cooldownMs := int64(cooldownSeconds) * 1000
	nowMs := s.now().UTC().UnixMilli()

	var lastPlayer sql.NullInt64
	err := s.deps.DB.QueryRowContext(
		ctx,
		"SELECT MAX(created_at) FROM password_reset_records WHERE network_id=? AND player_name=? AND status='success'",
		params.networkID, params.player.Name,
	).Scan(&lastPlayer)
	if err != nil {
		return err
	}
	if lastPlayer.Valid && nowMs-lastPlayer.Int64 < cooldownMs {
		return fault.New("RATE_LIMITED", "该玩家密码操作仍在冷却中，请稍后再试")
	}

	if params.hasActor {
		var lastActor sql.NullInt64
		err := s.deps.DB.QueryRowContext(
			ctx,
			"SELECT MAX(created_at) FROM password_reset_records WHERE network_id=? AND actor_platform=? AND actor_scope=? AND actor_id=? AND status='success'",
			params.networkID, params.actor.Platform, params.actor.Scope, params.actor.ID,
		).Scan(&lastActor)
		if err != nil {
			return err
		}
		if lastActor.Valid && nowMs-lastActor.Int64 < cooldownMs {
			return fault.New("RATE_LIMITED", "你的密码操作仍在冷却中，请稍后再试")
		}
	}
	return nil
}

func (s *Service) resolveExecutionPlan(ctx context.Context, cfg Settings, execMode, preferredNode, networkID, playerName string, isChange bool) (nodeID string, actualMode string, err error) {
	hasBridgeFn := s.deps.ExecuteBridgeReset != nil
	if isChange {
		hasBridgeFn = s.deps.ExecuteBridgeChange != nil
	}
	hasCommandFn := s.deps.ExecuteCommand != nil && strings.TrimSpace(cfg.CommandTemplate) != ""

	preferBridge := execMode == "bridge" || execMode == "auto"
	var supportsBridge bool
	if s.deps.ResolveTargetNodeFor != nil {
		nodeID, supportsBridge, err = s.deps.ResolveTargetNodeFor(ctx, networkID, preferredNode, playerName, isChange, preferBridge)
		if err != nil {
			return preferredNode, "", err
		}
		if strings.TrimSpace(nodeID) == "" {
			return preferredNode, "", fault.New("NO_TARGET_NODE", "未解析到可用的目标游戏节点")
		}
	} else if s.deps.ResolveTargetNode != nil {
		nodeID, supportsBridge, err = s.deps.ResolveTargetNode(networkID, preferredNode, preferBridge)
		if err != nil {
			return preferredNode, "", err
		}
		if strings.TrimSpace(nodeID) == "" {
			return preferredNode, "", fault.New("NO_TARGET_NODE", "未解析到可用的目标游戏节点")
		}
	} else {
		if preferredNode == "" {
			return "", "", fault.New("NO_TARGET_NODE", "未配置目标游戏节点")
		}
		nodeID = preferredNode
		supportsBridge = preferBridge && hasBridgeFn
	}

	switch execMode {
	case "bridge":
		if !supportsBridge || !hasBridgeFn {
			return nodeID, "", fault.New("UNSUPPORTED_CAPABILITY", "目标游戏节点不支持桥接密码操作")
		}
		return nodeID, "bridge", nil
	case "command":
		if !hasCommandFn {
			return nodeID, "", fault.New("INVALID_CONFIG", "未配置可用的控制台命令执行模板")
		}
		return nodeID, "command", nil
	case "auto":
		if supportsBridge && hasBridgeFn {
			return nodeID, "bridge", nil
		}
		if hasCommandFn {
			return nodeID, "command", nil
		}
		return nodeID, "", fault.New("UNSUPPORTED_CAPABILITY", "目标游戏节点既不支持桥接密码操作，也未配置命令回退模板")
	default:
		return nodeID, "", fault.New("INVALID_INPUT", "不支持的执行模式")
	}
}

func (s *Service) runExecution(ctx context.Context, cfg Settings, actualMode, nodeID, actorID string, params operationParams) (bridge.PasswordOperationResult, error) {
	switch actualMode {
	case "bridge":
		var res bridge.PasswordOperationResult
		var err error
		if params.isChange {
			res, err = s.deps.ExecuteBridgeChange(ctx, nodeID, bridge.PasswordChangeRequest{
				Player:      params.player,
				NewPassword: params.targetPassword,
				ActorID:     actorID,
			})
		} else {
			res, err = s.deps.ExecuteBridgeReset(ctx, nodeID, bridge.PasswordResetRequest{
				Player:             params.player,
				TemporaryPassword:  params.targetPassword,
				RequireForceChange: params.requireForceChange,
				Reason:             params.reason,
				ActorID:            actorID,
			})
		}
		if err != nil {
			return bridge.PasswordOperationResult{}, err
		}
		if !res.Accepted {
			msg := strings.TrimSpace(res.Message)
			if params.targetPassword != "" && strings.Contains(msg, params.targetPassword) {
				msg = strings.ReplaceAll(msg, params.targetPassword, "[redacted]")
			}
			if msg == "" {
				msg = "游戏端拒绝执行密码操作"
			}
			return bridge.PasswordOperationResult{}, fault.New("BRIDGE_REJECTED", msg)
		}
		return res, nil
	case "command":
		cmd, err := renderCommand(cfg.CommandTemplate, params.player.Name, params.targetPassword)
		if err != nil {
			return bridge.PasswordOperationResult{}, err
		}
		return bridge.PasswordOperationResult{}, s.deps.ExecuteCommand(ctx, nodeID, cmd, actorID)
	default:
		return bridge.PasswordOperationResult{}, fault.New("INVALID_INPUT", "未知执行模式")
	}
}

func renderCommand(tmpl, playerName, password string) (string, error) {
	if strings.ContainsAny(tmpl, "\r\n\x00") || strings.ContainsFunc(tmpl, unicode.IsControl) {
		return "", fault.New("INVALID_CONFIG", "命令模板包含非法控制字符")
	}
	trimmed := strings.TrimSpace(tmpl)
	if trimmed == "" {
		return "", fault.New("INVALID_CONFIG", "命令模板不能为空")
	}
	if !strings.Contains(trimmed, "{player}") || !strings.Contains(trimmed, "{password}") {
		return "", fault.New("INVALID_CONFIG", "命令模板必须同时包含 {player} 和 {password} 占位符")
	}
	if !safeConsolePlayerName.MatchString(playerName) {
		return "", fault.New("INVALID_PLAYER", "该玩家名包含特殊字符，不能安全用于控制台命令模板")
	}
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	return strings.NewReplacer("{player}", playerName, "{password}", password).Replace(trimmed), nil
}

func (s *Service) resolveEmailRecipient(ctx context.Context, networkID, playerName string, actor adapter.Identity, hasActor bool, smtpCfg SMTPSettings) (string, error) {
	if s.deps.DB != nil {
		email, err := s.GetEmail(ctx, networkID, playerName)
		if err == nil {
			return ValidateEmail(email)
		}
		if !fault.Is(err, "NOT_FOUND") {
			return "", err
		}
	}
	if hasActor && actor.Platform == "qq.numeric" && qqNumericPattern.MatchString(actor.ID) {
		domain := strings.TrimSpace(smtpCfg.RecipientDomain)
		if domain == "" {
			domain = "qq.com"
		}
		return ValidateEmail(actor.ID + "@" + domain)
	}
	return "", nil
}

func checkPreFlightDelivery(deliveryMode string, isChange, adminInitiated, canEmail, canPM bool) error {
	switch deliveryMode {
	case "email":
		if !canEmail {
			return fault.New("DELIVERY_UNAVAILABLE", "邮件投递不可用：请检查 SMTP 配置与玩家绑定邮箱")
		}
	case "private_message":
		if !canPM {
			return fault.New("DELIVERY_UNAVAILABLE", "私聊投递不可用：缺少可私聊的操作者身份或发送通道")
		}
	case "both":
		if !canEmail && !canPM {
			return fault.New("DELIVERY_UNAVAILABLE", "邮件与私聊投递通道均不可用")
		}
	case "auto":
		if !canEmail && !canPM && !adminInitiated && !isChange {
			return fault.New("DELIVERY_UNAVAILABLE", "没有可用的密码投递通道（邮件和私聊均不可用）")
		}
	case "reply", "admin":
		return nil
	default:
		return fault.New("INVALID_INPUT", "不支持的投递模式")
	}
	return nil
}

func (s *Service) deliverPassword(ctx context.Context, cfg Settings, params operationParams, recipientEmail string, canEmail, canPM bool) (deliveredVia []string, warnings []string, generatedOut string, err error) {
	expireHint := ""
	if !params.isChange {
		if params.requireForceChange {
			expireHint = "下次登录游戏时将被要求强制修改密码，请尽快上线更新。"
		} else {
			expireHint = "请尽快登录游戏并使用改密命令修改为个人密码。"
		}
	} else {
		expireHint = "你的游戏密码已按你的请求修改完成，如非本人操作请立即联系管理员。"
	}

	pmText := formatPrivateMessage(params.player.Name, params.targetPassword, params.requireForceChange, params.isChange)

	tryEmail := func() error {
		return s.mailer.SendPasswordEmail(ctx, cfg.SMTP, recipientEmail, params.player.Name, params.targetPassword, expireHint)
	}
	tryPM := func() error {
		return s.deps.SendPrivateMessage(ctx, params.actor, pmText)
	}

	switch params.deliveryMode {
	case "email":
		if err := tryEmail(); err != nil {
			return nil, nil, "", fault.New("DELIVERY_FAILED", "密码已更新但邮件投递失败")
		}
		return []string{"email"}, nil, "", nil

	case "private_message":
		if err := tryPM(); err != nil {
			return nil, nil, "", fault.New("DELIVERY_FAILED", "密码已更新但私聊投递失败")
		}
		return []string{"private_message"}, nil, "", nil

	case "both":
		if canEmail {
			if err := tryEmail(); err != nil {
				warnings = append(warnings, "邮件投递失败")
			} else {
				deliveredVia = append(deliveredVia, "email")
			}
		} else {
			warnings = append(warnings, "邮件投递未就绪，已跳过")
		}
		if canPM {
			if err := tryPM(); err != nil {
				warnings = append(warnings, "私聊投递失败")
			} else {
				deliveredVia = append(deliveredVia, "private_message")
			}
		} else {
			warnings = append(warnings, "私聊投递未就绪，已跳过")
		}
		if len(deliveredVia) == 0 {
			return nil, warnings, "", fault.New("DELIVERY_FAILED", "密码已更新但邮件和私聊投递均失败")
		}
		return deliveredVia, warnings, "", nil

	case "auto":
		if canEmail {
			if err := tryEmail(); err != nil {
				warnings = append(warnings, "邮件投递失败，已尝试备用渠道")
			} else {
				return []string{"email"}, nil, "", nil
			}
		}
		if canPM {
			if err := tryPM(); err != nil {
				warnings = append(warnings, "私聊投递失败")
			} else {
				return []string{"private_message"}, warnings, "", nil
			}
		}
		if params.adminInitiated {
			outPw := ""
			if !params.isChange {
				outPw = params.targetPassword
			}
			return []string{"admin"}, warnings, outPw, nil
		}
		if params.isChange {
			return []string{"reply"}, warnings, "", nil
		}
		return nil, warnings, "", fault.New("DELIVERY_FAILED", "密码已更新但所有可用投递通道均失败")

	case "reply":
		outPw := ""
		if !params.isChange {
			outPw = params.targetPassword
		}
		return []string{"reply"}, nil, outPw, nil

	case "admin":
		outPw := ""
		if !params.isChange {
			outPw = params.targetPassword
		}
		return []string{"admin"}, nil, outPw, nil

	default:
		return nil, nil, "", fault.New("INVALID_INPUT", "不支持的投递模式")
	}
}

func formatPrivateMessage(playerName, password string, requireForceChange, isChange bool) string {
	if isChange {
		return fmt.Sprintf("玩家 %s 的游戏密码已修改成功。\n如非本人操作，请及时联系服务器管理员。", playerName)
	}
	hint := "请尽快登录游戏并使用改密命令修改为个人密码，勿泄露给他人。"
	if requireForceChange {
		hint = "下次登录游戏时将被要求强制修改密码，请尽快上线更新，勿泄露给他人。"
	}
	return fmt.Sprintf("玩家 %s 的游戏密码已重置。\n新临时密码：%s\n安全提示：%s", playerName, password, hint)
}

func normalizeDeliveryMode(override, configured string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(override))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(configured))
	}
	if mode == "" {
		mode = "auto"
	}
	switch mode {
	case "auto", "private_message", "email", "both", "reply", "admin":
		return mode, nil
	default:
		return "", fault.New("INVALID_INPUT", "不支持的密码投递模式")
	}
}

func normalizeExecutionMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		mode = "bridge"
	}
	switch mode {
	case "auto", "bridge", "command":
		return mode, nil
	default:
		return "", fault.New("INVALID_INPUT", "不支持的密码执行模式")
	}
}

func formatActorID(actor adapter.Identity, hasActor, adminInitiated bool) string {
	if hasActor {
		return actor.Key()
	}
	if adminInitiated {
		return "admin"
	}
	return "system"
}

func (s *Service) writeAuditRecord(ctx context.Context, params operationParams, id, nodeID, status, errorCode, message string, createdAt time.Time) {
	_ = s.writeAuditRecordErr(ctx, params, id, nodeID, status, errorCode, message, createdAt)
}

func (s *Service) writeAuditRecordErr(ctx context.Context, params operationParams, id, nodeID, status, errorCode, message string, createdAt time.Time) error {
	if s.deps.DB == nil {
		return nil
	}
	completedAt := s.now().UTC()
	if completedAt.Before(createdAt) {
		completedAt = createdAt
	}
	_, err := s.deps.DB.ExecContext(
		ctx,
		`INSERT INTO password_reset_records(id,network_id,node_id,player_name,actor_platform,actor_scope,actor_id,delivery_mode,status,require_force_change,error_code,message,created_at,completed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id,
		params.networkID,
		nodeID,
		params.player.Name,
		params.actor.Platform,
		params.actor.Scope,
		params.actor.ID,
		params.deliveryMode,
		status,
		params.requireForceChange,
		errorCode,
		message,
		createdAt.UnixMilli(),
		completedAt.UnixMilli(),
	)
	return err
}

func faultCode(err error) string {
	if err == nil {
		return ""
	}
	return fault.Public(err).Code
}

func safeAuditError(err error) string {
	if err == nil {
		return ""
	}
	return fault.Public(err).Message
}
