package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	Hub               *minecraft.Hub
	Telemetry         *telemetry.Sampler
	telemetrySampleMu sync.Mutex
	latestHostMetrics atomic.Pointer[telemetry.HostMetrics]
	Adapters          map[string]adapter.Adapter
	AdminToken      string
	desktopToken    string
	Dir             string
	configMu        sync.Mutex
	configCache     atomic.Pointer[cachedConfigState]
	adaptersMu      sync.RWMutex
	managedAdapters map[string]*managedAdapter
	adapterRegistry *registry.Registry
	started         bool
	closed          bool
	adminTokenMu    sync.RWMutex
	otherSecrets    map[string]bool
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
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(ctx)
	hydratedState, needsSQLPersist, persistStamp, err := hydrateConfig(ctx, dir, cfg, cs, db, logger)
	if err != nil {
		cancel()
		return nil, err
	}
	cfg = hydratedState.cfg
	e := &Engine{
		Config:          cfg,
		ConfigStore:     cs,
		DB:              db,
		Dir:             dir,
		logger:          logger,
		ctx:             ctx,
		cancel:          cancel,
		Events:          events.New(),
		Telemetry:       telemetry.New(time.Now().UTC(), string(db.Dialect())),
		Adapters:        map[string]adapter.Adapter{},
		managedAdapters: map[string]*managedAdapter{},
		commands:        command.New(),
		router:          forwarding.New(cfg.Routes),
	}
	e.configCache.Store(hydratedState)
	e.WebUI = webui.New(cfg.WebUI)
	success := false
	defer func() {
		if !success {
			e.Close()
		}
	}()
	e.AdminToken, err = config.AdminSecret(dir, cfg.HTTP.AdminToken)
	if err != nil {
		return nil, err
	}
	tokens := map[string]string{}
	used := map[string]bool{e.AdminToken: true}
	otherSecrets := map[string]bool{}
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
	}
	networks := buildNetworksMap(cfg)
	e.Bindings = binding.NewWithResolver(db, cfg.Binding, func(networkID string) (config.Binding, bool) {
		return e.CurrentConfig().ResolveBindingPolicy(networkID)
	})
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
		SendPrivateMessage:   e.sendPrivateMessage,
		ResolveTargetNodeFor: e.resolvePasswordResetNodeFor,
	})
	e.Hub = minecraft.New(ctx, db, cfg.Nodes, tokens, e)
	e.Hub.SetCompatNotifier(func(ev minecraft.CompatEvent) {
		eventType := "node.outdated"
		if ev.Compatibility.Status == bridge.CompatIncompatible {
			eventType = "node.incompatible"
		}
		e.Events.Publish(eventType, ev)
		if e.logger != nil {
			if eventType == "node.incompatible" {
				e.logger.Warn("游戏节点版本不兼容，已拒绝连接", "node", ev.NodeID, "protocol", ev.ProtocolVersion, "mc_api", ev.MCAPIVersion, "adapter", ev.AdapterVersion)
			} else {
				e.logger.Info("游戏节点有可用更新", "node", ev.NodeID, "protocol", ev.ProtocolVersion, "mc_api", ev.MCAPIVersion, "latest_mc_api", ev.Compatibility.LatestMCAPIVersion)
			}
		}
	})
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
	e.Browser.SetConfigCoordinator(func() (config.Document, error) {
		return e.CurrentDocument(), nil
	}, e.PatchConfigSections)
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
	e.adapterRegistry = r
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
		e.managedAdapters[conn.ID] = &managedAdapter{
			cfg:         conn,
			token:       token,
			optionsJSON: string(options),
			instance:    instance,
		}
	}
	for i := range e.queues {
		e.queues[i] = make(chan adapter.Event, 64)
	}
	e.otherSecrets = otherSecrets
	e.Tasks, err = task.New(ctx, db, cfg, e.executeTask, e.Events.Publish, logger)
	if err != nil {
		return nil, err
	}
	if needsSQLPersist {
		runtimeMap, err := config.MarshalRuntimeSections(cfg)
		if err != nil {
			return nil, err
		}
		if err := storage.SaveRuntimeConfigSections(ctx, db, runtimeMap, hydratedState.doc.Revision, persistStamp); err != nil {
			return nil, err
		}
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

// SetCoreVersion forwards the host's Core version string to the Minecraft Bridge hub
// for handshake version reporting and compatibility evaluation.
func (e *Engine) SetCoreVersion(version string) {
	if e.Hub != nil {
		e.Hub.SetCoreVersion(version)
	}
}

func (e *Engine) IsDefaultAdminToken() bool {
	return e.CurrentAdminToken() == config.DefaultAdminToken
}

func (e *Engine) HasCustomAdminToken() bool {
	return config.HasCustomAdminToken(e.CurrentAdminToken())
}

func (e *Engine) TokenConflictsWithOtherSecret(token string) bool {
	e.adminTokenMu.RLock()
	defer e.adminTokenMu.RUnlock()
	if e.otherSecrets[token] {
		return true
	}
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
	e.adaptersMu.Lock()
	if !e.closed {
		e.started = true
		for id, ma := range e.managedAdapters {
			e.startManagedAdapterLocked(id, ma)
		}
	}
	e.adaptersMu.Unlock()
	if e.Telemetry != nil {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-e.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				e.sampleAndStoreHostMetrics()
			}
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-e.ctx.Done():
					return
				case <-ticker.C:
					e.sampleAndStoreHostMetrics()
				}
			}
		}()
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
				err := storage.Cleanup(ctx, e.DB, e.CurrentConfig().InventoryRetentionDays)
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
		e.adaptersMu.Lock()
		e.closed = true
		e.started = false
		e.adaptersMu.Unlock()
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
func cloneHostMetrics(src *telemetry.HostMetrics) *telemetry.HostMetrics {
	if src == nil {
		return nil
	}
	cp := *src
	if cp.CPUPercent != nil {
		v := *cp.CPUPercent
		cp.CPUPercent = &v
	}
	return &cp
}

func (e *Engine) sampleAndStoreHostMetrics() *telemetry.HostMetrics {
	e.telemetrySampleMu.Lock()
	defer e.telemetrySampleMu.Unlock()
	if e.Telemetry == nil {
		return nil
	}
	m := e.Telemetry.Sample()
	if m.CPUPercent == nil {
		if prev := e.latestHostMetrics.Load(); prev != nil && prev.CPUPercent != nil {
			v := *prev.CPUPercent
			m.CPUPercent = &v
		}
	}
	e.latestHostMetrics.Store(&m)
	return cloneHostMetrics(&m)
}

func (e *Engine) LatestHostMetrics() *telemetry.HostMetrics {
	if e.Telemetry == nil {
		return nil
	}
	if cached := e.latestHostMetrics.Load(); cached != nil {
		return cloneHostMetrics(cached)
	}
	e.telemetrySampleMu.Lock()
	defer e.telemetrySampleMu.Unlock()
	if cached := e.latestHostMetrics.Load(); cached != nil {
		return cloneHostMetrics(cached)
	}
	m := e.Telemetry.Sample()
	e.latestHostMetrics.Store(&m)
	return cloneHostMetrics(&m)
}

func (e *Engine) AdapterStatus() []adapter.Status {
	e.adaptersMu.RLock()
	result := make([]adapter.Status, 0, len(e.managedAdapters))
	for _, ma := range e.managedAdapters {
		result = append(result, ma.instance.Status())
	}
	e.adaptersMu.RUnlock()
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

func isProxyPlatform(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "velocity", "bungee", "bungeecord", "waterfall", "proxy":
		return true
	default:
		return false
	}
}

func (e *Engine) resolvePasswordResetNodeFor(ctx context.Context, networkID, preferredNodeID, playerName string, isChange, preferBridge bool) (string, bool, error) {
	statuses := e.Hub.Status()
	requiredAction := "password.reset"
	if isChange {
		requiredAction = "password.change"
	}
	hasAction := func(list []string, target string) bool {
		return slices.Contains(list, target)
	}
	supportsBridgeOp := func(s minecraft.NodeStatus) bool {
		return hasAction(s.AllowedActions, requiredAction) && hasAction(s.Capabilities, requiredAction)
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

	// Prefer the sub-server node where the player is currently online so online
	// auth plugins (e.g. AuthMe forceLogout) act on the live session directly.
	if e.Players != nil && strings.TrimSpace(playerName) != "" {
		if profile, err := e.Players.Get(ctx, networkID, playerName); err == nil && profile.Online && profile.NodeID != "" {
			for _, s := range statuses {
				if s.ID == profile.NodeID && s.NetworkID == networkID && s.Connected && supportsBridgeOp(s) {
					return s.ID, true, nil
				}
			}
		}
	}

	var proxyBridgeCandidate string
	var subserverCmdCandidate string
	var proxyCmdCandidate string
	var anyOnline string
	for _, s := range statuses {
		if s.NetworkID != networkID || !s.Connected {
			continue
		}
		if anyOnline == "" {
			anyOnline = s.ID
		}
		isProxy := isProxyPlatform(s.Platform)
		if supportsBridgeOp(s) {
			if !isProxy {
				return s.ID, true, nil
			}
			if proxyBridgeCandidate == "" {
				proxyBridgeCandidate = s.ID
			}
		}
		if supportsCmd(s) {
			if !isProxy && subserverCmdCandidate == "" {
				subserverCmdCandidate = s.ID
			} else if isProxy && proxyCmdCandidate == "" {
				proxyCmdCandidate = s.ID
			}
		}
	}
	if proxyBridgeCandidate != "" {
		return proxyBridgeCandidate, true, nil
	}
	if subserverCmdCandidate != "" {
		return subserverCmdCandidate, false, nil
	}
	if proxyCmdCandidate != "" {
		return proxyCmdCandidate, false, nil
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
		if instance := e.Adapter(preferredConnID); instance != nil {
			if _, err := instance.Send(ctx, target, msg); err == nil {
				return nil
			} else if !errors.Is(err, adapter.ErrUnsupported) {
				return adapterError(err)
			}
		}
	}
	for _, conn := range e.CurrentConfig().Connections {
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
		instance := e.Adapter(conn.ID)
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
