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

	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/discord"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/onebotv11"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/qqofficial"
	"github.com/ShitBot-Team/ShitBotUltra/internal/adapter/registry"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/command"
	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/events"
	"github.com/ShitBot-Team/ShitBotUltra/internal/extension"
	"github.com/ShitBot-Team/ShitBotUltra/internal/forwarding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/gateway/minecraft"
	"github.com/ShitBot-Team/ShitBotUltra/internal/importer/shitbot"
	"github.com/ShitBot-Team/ShitBotUltra/internal/inventory"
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
	Imports     *shitbot.Service
	Tasks       *task.Service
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
