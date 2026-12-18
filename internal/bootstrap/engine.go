package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/discord"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/onebotv11"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/qqofficial"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/registry"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/command"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/extension"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/forwarding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/gateway/minecraft"
	"github.com/ShitBot-Team/ShitBotUltra/internal/importer/shitbot"
	"github.com/ShitBot-Team/ShitBotUltra/internal/inventory"
	"github.com/ShitBot-Team/ShitBotUltra/internal/passwordreset"
	"github.com/ShitBot-Team/ShitBotUltra/internal/player"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/task"
	"github.com/ShitBot-Team/ShitBotUltra/internal/telemetry"
	"github.com/ShitBot-Team/ShitBotUltra/internal/updating"
	"github.com/ShitBot-Team/ShitBotUltra/internal/webui"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type Engine struct {
	Config      config.Config
	ConfigStore *config.Store
	DB          storage.Database
	Bindings    *binding.Service
	Players     *player.Service
	Inventory   *inventory.Service
	Renderer    *rendering.Service
	Browser     *rendering.BrowserManager
	Plugins     *extension.Manager
	Updates     *updating.Service
	WebUI       *webui.Service
	Imports       *shitbot.Service
	PasswordReset *passwordreset.Service
	Tasks         *task.Service
	Events      *events.Bus
	Hub         *minecraft.Hub
	Telemetry   *telemetry.Sampler
	Adapters    map[string]adapter.Adapter
	AdminToken   string
	desktopToken string
	Dir          string
	adminTokenMu sync.RWMutex
	otherSecrets map[string]bool
	logger      *slog.Logger
	commands    *command.Service
	router      *forwarding.Router
	ctx         context.Context
	cancel      context.CancelFunc
	queues      [4]chan adapter.Event
	wg          sync.WaitGroup
	closeOnce   sync.Once

	conversationMu sync.Mutex
	conversations  map[string]ObservedConversation
}

func New(ctx context.Context, dir string, cfg config.Config, cs *config.Store, db storage.Database, logger *slog.Logger, factories map[string]adapter.Factory) (*Engine, error) {
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{Config: cfg, ConfigStore: cs, DB: db, Dir: dir, logger: logger, ctx: ctx, cancel: cancel, Events: events.New(), Telemetry: telemetry.New(time.Now().UTC(), string(db.Dialect())), Adapters: map[string]adapter.Adapter{}, commands: command.New(), router: forwarding.New(cfg.Routes)}
	e.WebUI = webui.New(cfg.WebUI)
	success := false
	defer func() {
		if !success {
			e.Close()
		}
	}()
	var err error
	e.AdminToken, err = config.AdminSecret(dir, cfg.HTTP.AdminToken)
	if err != nil {
		return nil, err
	}
	tokens := map[string]string{}
	used := map[string]bool{e.AdminToken: true}
	otherSecrets := map[string]bool{}
	networks := map[string]string{}
	for _, node := range cfg.Nodes {
		token, err := config.Secret(dir, node.Token)
		if err != nil {
			return nil, err
		}
		if used[token] {
			return nil, errors.New("admin and node credentials must be distinct")
		}
		used[token] = true
		otherSecrets[token] = true
		tokens[node.ID] = token
		networks[node.NetworkID] = node.IdentityMode
	}
	for _, group := range cfg.EffectiveGroups() {
		networks[group.ID] = group.IdentityMode
	}
	e.Bindings = binding.NewWithResolver(db, cfg.Binding, cfg.ResolveBindingPolicy)
	e.Players = player.New(db)
	e.Inventory = inventory.New(db, cfg.InventoryRetentionDays)
	e.Imports = shitbot.New(db, dir, cfg.Binding.MaxPlayersPerIdentity, networks)
	prSettings, smtpPass, err := ResolvePasswordResetSettings(dir, cfg.PasswordReset)
	if err != nil {
		return nil, err
	}
	if smtpPass != "" {
		otherSecrets[smtpPass] = true
	}
	e.PasswordReset = passwordreset.New(passwordreset.Dependencies{
		DB:       db,
		Settings: prSettings,
		ExecuteBridgeReset: func(ctx context.Context, nodeID string, req bridge.PasswordResetRequest) (bridge.PasswordOperationResult, error) {
			raw, err := e.Hub.Request(ctx, nodeID, "password.reset", req)
			if err != nil {
				return bridge.PasswordOperationResult{}, err
			}
			var res bridge.PasswordOperationResult
			if json.Unmarshal(raw, &res) != nil {
				return bridge.PasswordOperationResult{}, fault.New("INVALID_RESPONSE", "游戏端密码重置响应格式无效")
			}
			return res, nil
		},
		ExecuteBridgeChange: func(ctx context.Context, nodeID string, req bridge.PasswordChangeRequest) (bridge.PasswordOperationResult, error) {
			raw, err := e.Hub.Request(ctx, nodeID, "password.change", req)
			if err != nil {
				return bridge.PasswordOperationResult{}, err
			}
			var res bridge.PasswordOperationResult
			if json.Unmarshal(raw, &res) != nil {
				return bridge.PasswordOperationResult{}, fault.New("INVALID_RESPONSE", "游戏端密码修改响应格式无效")
			}
			return res, nil
		},
		ExecuteCommand: func(ctx context.Context, nodeID, cmd, actorID string) error {
			_, err := e.Hub.Request(ctx, nodeID, "command.execute", bridge.Command{Command: cmd, ActorID: actorID})
			return err
		},
		SendPrivateMessage: e.sendPrivateMessage,
		ResolveTargetNode:  e.resolvePasswordResetNode,
	})
	e.Hub = minecraft.New(ctx, db, cfg.Nodes, tokens, e)
	browserPath := cfg.Rendering.BrowserPath
	if browserPath != "" {
		browserPath = config.ResolvePath(dir, browserPath)
	}
	e.Renderer, err = rendering.New(ctx, dir, rendering.Options{BrowserPath: browserPath, BrowserVersion: cfg.Rendering.BrowserVersion, Concurrency: cfg.Rendering.Concurrency, QueueSize: cfg.Rendering.QueueSize, Timeout: time.Duration(cfg.Rendering.TimeoutSeconds) * time.Second})
	if err != nil {
		return nil, err
	}
	e.Browser, err = rendering.NewBrowserManager(ctx, dir, e.Renderer, cs, e.Events.Publish)
	if err != nil {
		return nil, err
	}
	e.Plugins, err = extension.New(ctx, dir, e)
	if err != nil {
		return nil, err
	}
	if err := e.registerDataProviders(); err != nil {
		return nil, err
	}
	r := registry.New()
	if err := r.Register("onebot.v11", onebotv11.New); err != nil {
		return nil, err
	}
	if err := r.Register("qq.official", qqofficial.New); err != nil {
		return nil, err
	}
	if err := r.Register("discord", discord.New); err != nil {
		return nil, err
	}
	for kind, factory := range factories {
		if err := r.Register(kind, factory); err != nil {
			return nil, err
		}
	}
	for _, conn := range cfg.Connections {
		if !conn.Enabled {
			continue
		}
		token, err := config.Secret(dir, conn.Token)
		if err != nil {
			return nil, err
		}
		if used[token] {
			return nil, errors.New("bot credentials must not reuse admin or node credentials")
		}
		otherSecrets[token] = true
		options, err := json.Marshal(conn.Options)
		if err != nil {
			return nil, fmt.Errorf("invalid options for connection %s", conn.ID)
		}
		instance, err := r.Create(conn.Type, adapter.Config{ID: conn.ID, Endpoint: conn.Endpoint, Token: token, AccountID: conn.AccountID, QueueSize: 64, RequestTimeout: 15 * time.Second, Options: options})
		if err != nil {
			return nil, err
		}
		e.Adapters[conn.ID] = instance
	}
	for i := range e.queues {
		e.queues[i] = make(chan adapter.Event, 64)
	}
	e.otherSecrets = otherSecrets
	e.Tasks, err = task.New(ctx, db, cfg, e.executeTask, e.Events.Publish, logger)
	if err != nil {
		return nil, err
	}
	success = true
	return e, nil
}

func (e *Engine) CurrentAdminToken() string {
	e.adminTokenMu.RLock()
	defer e.adminTokenMu.RUnlock()
	return e.AdminToken
}

func (e *Engine) SetAdminToken(token string) {
	e.adminTokenMu.Lock()
	defer e.adminTokenMu.Unlock()
	e.AdminToken = token
}

func (e *Engine) DesktopToken() string {
	e.adminTokenMu.RLock()
	defer e.adminTokenMu.RUnlock()
	return e.desktopToken
}

func (e *Engine) SetDesktopToken(token string) {
	e.adminTokenMu.Lock()
	defer e.adminTokenMu.Unlock()
	e.desktopToken = token
}

func (e *Engine) IsDefaultAdminToken() bool {
	return e.CurrentAdminToken() == config.DefaultAdminToken
}

func (e *Engine) HasCustomAdminToken() bool {
	return config.HasCustomAdminToken(e.CurrentAdminToken())
}

func (e *Engine) TokenConflictsWithOtherSecret(token string) bool {
	if e.otherSecrets[token] {
		return true
	}
	e.adminTokenMu.RLock()
	defer e.adminTokenMu.RUnlock()
	return e.desktopToken != "" && token == e.desktopToken
}

func (e *Engine) Start() error {
	if err := e.Players.Recover(e.ctx); err != nil {
		return err
	}
	if err := e.Tasks.Start(); err != nil {
		return err
	}
	e.Plugins.Start()
	if e.Updates != nil {
		e.Updates.Start()
	}
	for _, queue := range e.queues {
		e.wg.Add(1)
		go func(queue <-chan adapter.Event) {
			defer e.wg.Done()
			for {
				select {
				case <-e.ctx.Done():
					return
				case event := <-queue:
					ctx, cancel := context.WithTimeout(e.ctx, 30*time.Second)
					e.handleBot(ctx, event)
					cancel()
				}
			}
		}(queue)
	}
	for id, instance := range e.Adapters {
		e.wg.Add(1)
		go func(id string, instance adapter.Adapter) {
			defer e.wg.Done()
			err := instance.Run(e.ctx, func(ctx context.Context, event adapter.Event) error {
				if event.ConnectionID != id || !adapter.ValidID(event.ID) || event.Sender.Validate() != nil || event.Conversation.Validate() != nil {
					return errors.New("invalid adapter event")
				}
				e.ObserveConversation(event)
				index := crc32.ChecksumIEEE([]byte(id+"\x1f"+event.Conversation.Key())) % uint32(len(e.queues))
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-e.ctx.Done():
					return e.ctx.Err()
				case e.queues[index] <- event:
					return nil
				default:
					return adapter.ErrBusy
				}
			})
			if err != nil && e.ctx.Err() == nil {
				e.logger.Warn("机器人适配器停止", "connection", id)
				e.Events.Publish("adapter.error", map[string]string{"connection_id": id})
			}
		}(id, instance)
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-e.ctx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(e.ctx, 15*time.Second)
				err := storage.Cleanup(ctx, e.DB, e.Config.InventoryRetentionDays)
				cancel()
				if err != nil && e.ctx.Err() == nil {
					e.logger.Warn("数据保留清理未完成")
				}
				e.Events.Publish("connections", map[string]any{"nodes": e.Hub.Status(), "adapters": e.AdapterStatus()})
			}
		}
	}()
	return nil
}

func (e *Engine) Close() {
	e.closeOnce.Do(func() {
		e.cancel()
		if e.Tasks != nil {
			e.Tasks.Close()
		}
		if e.Hub != nil {
			e.Hub.Close()
		}
		e.wg.Wait()
		if e.Updates != nil {
			e.Updates.Close()
		}
		if e.Plugins != nil {
			e.Plugins.Close()
		}
		if e.Browser != nil {
			e.Browser.Close()
		}
		if e.Renderer != nil {
			e.Renderer.Close()
		}
		e.Events.Close()
	})
}
func (e *Engine) AdapterStatus() []adapter.Status {
	result := make([]adapter.Status, 0, len(e.Adapters))
	for _, a := range e.Adapters {
		result = append(result, a.Status())
	}
	slices.SortFunc(result, func(a, b adapter.Status) int { return strings.Compare(a.ID, b.ID) })
	return result
}

type preferredConnectionKey struct{}

// ResolvePasswordResetSettings converts config.PasswordResetConfig into passwordreset.Settings
// while resolving any file:/env: SMTP password reference.
func ResolvePasswordResetSettings(dir string, cfg config.PasswordResetConfig) (passwordreset.Settings, string, error) {
	smtpPass := ""
	if cfg.SMTP.Password != "" && (cfg.Enabled && cfg.SMTP.Enabled) {
		var err error
		smtpPass, err = config.SMTPSecret(dir, cfg.SMTP.Password)
		if err != nil {
			return passwordreset.Settings{}, "", err
		}
	} else if cfg.SMTP.Password != "" {
		if val, err := config.SMTPSecret(dir, cfg.SMTP.Password); err == nil {
			smtpPass = val
		}
	}
	return passwordreset.Settings{
		Enabled:                 cfg.Enabled,
		CooldownSeconds:         cfg.CooldownSeconds,
		TemporaryPasswordLength: cfg.TemporaryPasswordLength,
		AllowCustomPassword:     cfg.AllowCustomPassword,
		RequireForceChange:      cfg.RequireForceChange,
		DeliveryMode:            cfg.DeliveryMode,
		ExecutionMode:           cfg.ExecutionMode,
		CommandTemplate:         cfg.CommandTemplate,
		TargetNodeID:            cfg.TargetNodeID,
		SMTP: passwordreset.SMTPSettings{
			Enabled:             cfg.SMTP.Enabled,
			Host:                cfg.SMTP.Host,
			Port:                cfg.SMTP.Port,
			Security:            cfg.SMTP.Security,
			Username:            cfg.SMTP.Username,
			Password:            smtpPass,
			FromAddress:         cfg.SMTP.FromAddress,
			FromName:            cfg.SMTP.FromName,
			RecipientDomain:     cfg.SMTP.RecipientDomain,
			SubjectTemplate:     cfg.SMTP.SubjectTemplate,
			BodyTemplate:        cfg.SMTP.BodyTemplate,
			AllowInsecureRemote: cfg.SMTP.AllowInsecureRemote,
		},
	}, smtpPass, nil
}

func (e *Engine) resolvePasswordResetNode(networkID, preferredNodeID string, preferBridge bool) (string, bool, error) {
	statuses := e.Hub.Status()
	hasAction := func(list []string, target string) bool {
		return slices.Contains(list, target)
	}
	supportsBridgeOp := func(s minecraft.NodeStatus) bool {
		return (hasAction(s.AllowedActions, "password.reset") && hasAction(s.Capabilities, "password.reset")) ||
			(hasAction(s.AllowedActions, "password.change") && hasAction(s.Capabilities, "password.change"))
	}
	supportsCmd := func(s minecraft.NodeStatus) bool {
		return hasAction(s.AllowedActions, "command.execute") && hasAction(s.Capabilities, "command.execute")
	}

	if preferredNodeID != "" {
		for _, s := range statuses {
			if s.ID == preferredNodeID {
				if s.NetworkID != networkID {
					return "", false, fault.New("FORBIDDEN", "指定的目标游戏节点不属于该网络")
				}
				if !s.Connected {
					return "", false, fault.New("NODE_OFFLINE", "指定的目标游戏节点未连接")
				}
				return s.ID, supportsBridgeOp(s), nil
			}
		}
		return "", false, fault.New("NOT_FOUND", "指定的目标游戏节点不存在")
	}

	var cmdCandidate string
	var anyOnline string
	for _, s := range statuses {
		if s.NetworkID != networkID || !s.Connected {
			continue
		}
		if anyOnline == "" {
			anyOnline = s.ID
		}
		if supportsBridgeOp(s) {
			return s.ID, true, nil
		}
		if cmdCandidate == "" && supportsCmd(s) {
			cmdCandidate = s.ID
		}
	}
	if cmdCandidate != "" {
		return cmdCandidate, false, nil
	}
	if anyOnline != "" && !preferBridge {
		return anyOnline, false, nil
	}
	if anyOnline != "" {
		return anyOnline, false, nil
	}
	return "", false, fault.New("NODE_OFFLINE", "当前网络没有在线的游戏节点")
}

func (e *Engine) sendPrivateMessage(ctx context.Context, actor adapter.Identity, text string) error {
	target := adapter.Conversation{Identity: actor, Kind: "private"}
	msg := adapter.Text(text)
	if preferredConnID, ok := ctx.Value(preferredConnectionKey{}).(string); ok && preferredConnID != "" {
		if instance := e.Adapters[preferredConnID]; instance != nil {
			if _, err := instance.Send(ctx, target, msg); err == nil {
				return nil
			} else if !errors.Is(err, adapter.ErrUnsupported) {
				return adapterError(err)
			}
		}
	}
	for _, conn := range e.Config.Connections {
		if !conn.Enabled {
			continue
		}
		switch conn.Type {
		case "onebot.v11":
			if actor.Platform != "qq.numeric" || actor.Scope != "global" {
				continue
			}
		case "qq.official":
			if (actor.Platform != "qq.official" && actor.Platform != "qq.channel") || actor.Scope != conn.AccountID {
				continue
			}
		case "discord":
			if actor.Platform != "discord" || actor.Scope != conn.AccountID {
				continue
			}
		default:
			continue
		}
		instance := e.Adapters[conn.ID]
		if instance == nil {
			continue
		}
		if _, err := instance.Send(ctx, target, msg); err != nil {
			return adapterError(err)
		}
		return nil
	}
	return fault.New("UNAVAILABLE", "没有可用的私聊发送适配器")
}
