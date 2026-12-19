package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/task"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
	"gopkg.in/yaml.v3"
)

type httpBaseline struct {
	Listen              string
	TLSCert             string
	TLSKey              string
	AllowInsecureRemote bool
	AllowedHosts        []string
}

type dbBaseline struct {
	Driver       string
	DSN          string
	MaxOpenConns int
	MaxIdleConns int
}

type renderBaseline struct {
	Concurrency int
	QueueSize   int
}

type cachedConfigState struct {
	cfg             config.Config
	doc             config.Document
	bootHTTP        httpBaseline
	bootDB          dbBaseline
	bootRender      renderBaseline
	effectiveListen string
}

type managedAdapter struct {
	cfg         config.Connection
	token       string
	optionsJSON string
	instance    adapter.Adapter
	cancel      context.CancelFunc
	done        chan struct{}
	started     bool
}

type adapterPlan struct {
	cfg         config.Connection
	token       string
	optionsJSON string
	instance    adapter.Adapter
	reuse       bool
}

func normalizeHTTPBaseline(h config.HTTP) httpBaseline {
	hosts := make([]string, len(h.AllowedHosts))
	copy(hosts, h.AllowedHosts)
	return httpBaseline{
		Listen:              h.Listen,
		TLSCert:             h.TLSCert,
		TLSKey:              h.TLSKey,
		AllowInsecureRemote: h.AllowInsecureRemote,
		AllowedHosts:        hosts,
	}
}

func normalizeDBBaseline(d config.Database) dbBaseline {
	driver := strings.ToLower(strings.TrimSpace(d.Driver))
	switch driver {
	case "", "sqlite3":
		driver = "sqlite"
	case "postgresql":
		driver = "postgres"
	}
	return dbBaseline{
		Driver:       driver,
		DSN:          d.DSN,
		MaxOpenConns: d.MaxOpenConns,
		MaxIdleConns: d.MaxIdleConns,
	}
}

func httpBaselineEqual(a, b httpBaseline) bool {
	return a.Listen == b.Listen &&
		a.TLSCert == b.TLSCert &&
		a.TLSKey == b.TLSKey &&
		a.AllowInsecureRemote == b.AllowInsecureRemote &&
		slices.Equal(a.AllowedHosts, b.AllowedHosts)
}

func dbBaselineEqual(a, b dbBaseline) bool {
	return a.Driver == b.Driver &&
		a.DSN == b.DSN &&
		a.MaxOpenConns == b.MaxOpenConns &&
		a.MaxIdleConns == b.MaxIdleConns
}

func buildNetworksMap(cfg config.Config) map[string]string {
	networks := map[string]string{}
	for _, node := range cfg.Nodes {
		networks[node.NetworkID] = node.IdentityMode
	}
	for _, group := range cfg.EffectiveGroups() {
		networks[group.ID] = group.IdentityMode
	}
	return networks
}

func (e *Engine) CurrentConfig() config.Config {
	if st := e.configCache.Load(); st != nil {
		return st.cfg
	}
	return e.Config
}

func (e *Engine) CurrentDocument() config.Document {
	if st := e.configCache.Load(); st != nil {
		return st.doc
	}
	raw, _ := yaml.Marshal(e.Config)
	return config.Document{Text: string(raw), Revision: config.Revision(raw)}
}

func (e *Engine) EffectiveListen() string {
	if st := e.configCache.Load(); st != nil && st.effectiveListen != "" {
		return st.effectiveListen
	}
	return e.CurrentConfig().HTTP.Listen
}

// RequiresRestart reports whether candidate differs from the startup HTTP transport,
// database connection, or renderer pool capacity baselines. Other runtime sections
// hot-reload live without restart.
func (e *Engine) RequiresRestart(candidate config.Config) bool {
	st := e.configCache.Load()
	if st == nil {
		return false
	}
	return !httpBaselineEqual(st.bootHTTP, normalizeHTTPBaseline(candidate.HTTP)) ||
		!dbBaselineEqual(st.bootDB, normalizeDBBaseline(candidate.Database)) ||
		candidate.Rendering.Concurrency != st.bootRender.Concurrency ||
		candidate.Rendering.QueueSize != st.bootRender.QueueSize
}

// RotateAdminToken serializes admin token rotation with config applies and rollbacks.
func (e *Engine) RotateAdminToken(validated string) error {
	e.configMu.Lock()
	defer e.configMu.Unlock()
	if e.TokenConflictsWithOtherSecret(validated) {
		return fault.New("INVALID_INPUT", "新管理 Token 不能与节点或适配器凭据相同")
	}
	if err := config.WriteAdminSecret(e.Dir, e.CurrentConfig().HTTP.AdminToken, validated); err != nil {
		return err
	}
	e.SetAdminToken(validated)
	return nil
}

// ApplyConfigWithAdminToken atomically serializes an optional file-backed admin token
// rotation with config validation, persistence, and live hot-reload.
func (e *Engine) ApplyConfigWithAdminToken(ctx context.Context, nextText, expectedRevision, newAdminToken string) (config.Document, config.Config, bool, error) {
	e.configMu.Lock()
	wroteToken := false
	prevToken := e.CurrentAdminToken()
	tokenRef := ""
	if newAdminToken != "" {
		curCfg := e.CurrentConfig()
		tokenRef = curCfg.HTTP.AdminToken
		if e.TokenConflictsWithOtherSecret(newAdminToken) {
			e.configMu.Unlock()
			return config.Document{}, config.Config{}, false, fault.New("INVALID_INPUT", "新管理 Token 不能与节点或适配器凭据相同")
		}
		if err := config.WriteAdminSecret(e.Dir, tokenRef, newAdminToken); err != nil {
			e.configMu.Unlock()
			return config.Document{}, config.Config{}, false, err
		}
		wroteToken = true
	}
	doc, cfg, restartRequired, connectionsChanged, err := e.applyConfigTextLocked(ctx, nextText, expectedRevision)
	if err != nil && wroteToken && strings.HasPrefix(tokenRef, "file:") && config.IsSecretRef(tokenRef) && prevToken != "" {
		path := filepath.Join(e.Dir, "secrets", strings.TrimPrefix(tokenRef, "file:"))
		_ = securefs.AtomicWrite(path, []byte(prevToken+"\n"))
	}
	e.configMu.Unlock()
	if err == nil && connectionsChanged {
		e.Events.Publish("connections", map[string]any{"nodes": e.Hub.Status(), "adapters": e.AdapterStatus()})
	}
	return doc, cfg, restartRequired, err
}

func (e *Engine) setOtherSecrets(secrets map[string]bool) {
	e.adminTokenMu.Lock()
	e.otherSecrets = secrets
	e.adminTokenMu.Unlock()
}

func (e *Engine) Adapter(id string) adapter.Adapter {
	e.adaptersMu.RLock()
	ma := e.managedAdapters[id]
	e.adaptersMu.RUnlock()
	if ma == nil {
		return nil
	}
	return ma.instance
}

func (e *Engine) startManagedAdapterLocked(id string, ma *managedAdapter) {
	if ma == nil || ma.started || e.closed || e.ctx.Err() != nil {
		return
	}
	childCtx, cancel := context.WithCancel(e.ctx)
	ma.cancel = cancel
	ma.done = make(chan struct{})
	ma.started = true
	instance := ma.instance
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer close(ma.done)
		err := instance.Run(childCtx, func(ctx context.Context, event adapter.Event) error {
			if event.ConnectionID != id || !adapter.ValidID(event.ID) || event.Sender.Validate() != nil || event.Conversation.Validate() != nil {
				return errors.New("invalid adapter event")
			}
			e.ObserveConversation(event)
			index := crc32.ChecksumIEEE([]byte(id+"\x1f"+event.Conversation.Key())) % uint32(len(e.queues))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-childCtx.Done():
				return childCtx.Err()
			case <-e.ctx.Done():
				return e.ctx.Err()
			case e.queues[index] <- event:
				return nil
			default:
				return adapter.ErrBusy
			}
		})
		if err != nil && childCtx.Err() == nil && e.ctx.Err() == nil {
			e.logger.Warn("机器人适配器停止", "connection", id)
			e.Events.Publish("adapter.error", map[string]string{"connection_id": id})
		}
	}()
}

func (e *Engine) reconcileAdapters(plans map[string]adapterPlan) bool {
	type stopping struct {
		cancel context.CancelFunc
		done   chan struct{}
	}
	var toStop []stopping
	changed := false

	e.adaptersMu.Lock()
	for id, existing := range e.managedAdapters {
		plan, keep := plans[id]
		if keep && plan.reuse {
			existing.cfg = plan.cfg
			continue
		}
		changed = true
		delete(e.managedAdapters, id)
		delete(e.Adapters, id)
		if existing.started {
			toStop = append(toStop, stopping{cancel: existing.cancel, done: existing.done})
		}
	}
	for _, plan := range plans {
		if !plan.reuse {
			changed = true
		}
	}
	e.adaptersMu.Unlock()

	for _, item := range toStop {
		if item.cancel != nil {
			item.cancel()
		}
	}
	for _, item := range toStop {
		if item.done == nil {
			continue
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-item.done:
		case <-timer.C:
		}
		timer.Stop()
	}

	e.adaptersMu.Lock()
	for id, plan := range plans {
		if plan.reuse {
			continue
		}
		ma := &managedAdapter{
			cfg:         plan.cfg,
			token:       plan.token,
			optionsJSON: plan.optionsJSON,
			instance:    plan.instance,
		}
		e.managedAdapters[id] = ma
		e.Adapters[id] = ma.instance
		if e.started && !e.closed {
			e.startManagedAdapterLocked(id, ma)
		}
	}
	e.adaptersMu.Unlock()
	return changed
}

func hydrateConfig(ctx context.Context, dir string, cfg config.Config, cs *config.Store, db storage.Database, logger *slog.Logger) (*cachedConfigState, bool, int64, error) {
	effectiveListen := cfg.HTTP.Listen
	var doc config.Document
	fileCfg := cfg
	var configYamlMtimeMillis int64

	if cs != nil {
		var err error
		doc, err = cs.Read()
		if err != nil {
			return nil, false, 0, err
		}
		if decoded, decErr := config.Decode([]byte(doc.Text)); decErr == nil {
			fileCfg = decoded
		} else if logger != nil {
			logger.Warn("无法解析 config.yaml，将回退到启动配置快照", "err", decErr)
		}
		if info, statErr := os.Stat(filepath.Join(dir, "config.yaml")); statErr == nil {
			configYamlMtimeMillis = info.ModTime().UnixMilli()
		}
	} else {
		raw, err := yaml.Marshal(cfg)
		if err != nil {
			return nil, false, 0, err
		}
		doc = config.Document{Text: string(raw), Revision: config.Revision(raw)}
	}

	activeCfg := cfg
	needsSQLPersist := false
	persistStamp := time.Now().UnixMilli()

	stored, err := storage.LoadRuntimeConfigSections(ctx, db)
	if err != nil {
		return nil, false, 0, err
	}

	if len(stored) == 0 {
		needsSQLPersist = true
	} else {
		knownKeys := config.RuntimeSectionKeys()
		patch := make(map[string]json.RawMessage, len(knownKeys))
		var maxUpdatedAt int64
		allMatchRevision := true
		for _, key := range knownKeys {
			row, ok := stored[key]
			if !ok {
				allMatchRevision = false
				continue
			}
			patch[key] = row.Payload
			if row.UpdatedAt > maxUpdatedAt {
				maxUpdatedAt = row.UpdatedAt
			}
			if row.Revision != doc.Revision {
				allMatchRevision = false
			}
		}

		if len(patch) == 0 {
			needsSQLPersist = true
		} else if !allMatchRevision {
			callerMatchesFile := config.RuntimeSectionsEqual(cfg, fileCfg)
			if callerMatchesFile && ((cs != nil && cs.Created()) || configYamlMtimeMillis <= maxUpdatedAt) {
				mergedText, mergeErr := config.SectionText(doc.Text, patch)
				if mergeErr != nil {
					if logger != nil {
						logger.Warn("无法从数据库回填运行时配置，将用当前配置修复数据库", "err", mergeErr)
					}
					needsSQLPersist = true
				} else if mergedCfg, decErr := config.Decode([]byte(mergedText)); decErr != nil {
					if logger != nil {
						logger.Warn("数据库运行时配置校验失败，将用当前配置修复数据库", "err", decErr)
					}
					needsSQLPersist = true
				} else {
					activeCfg = mergedCfg
					if cs != nil && mergedText != doc.Text {
						savedDoc, saveErr := cs.Save(mergedText, doc.Revision)
						if saveErr != nil {
							return nil, false, 0, saveErr
						}
						doc = savedDoc
					} else {
						doc = config.Document{Text: mergedText, Revision: config.Revision([]byte(mergedText))}
					}
					persistStamp = max(time.Now().UnixMilli(), maxUpdatedAt)
					if cs != nil {
						if info, statErr := os.Stat(filepath.Join(dir, "config.yaml")); statErr == nil {
							persistStamp = max(persistStamp, info.ModTime().UnixMilli())
						}
					}
					needsSQLPersist = true
				}
			} else {
				needsSQLPersist = true
			}
		}
	}

	return &cachedConfigState{
		cfg:             activeCfg,
		doc:             doc,
		bootHTTP:        normalizeHTTPBaseline(fileCfg.HTTP),
		bootDB:          normalizeDBBaseline(fileCfg.Database),
		bootRender:      renderBaseline{Concurrency: activeCfg.Rendering.Concurrency, QueueSize: activeCfg.Rendering.QueueSize},
		effectiveListen: effectiveListen,
	}, needsSQLPersist, persistStamp, nil
}

// ApplyConfigText validates, caches, persists (SQL + config.yaml), and hot-reloads
// a full YAML configuration document without restarting Core.
func (e *Engine) ApplyConfigText(ctx context.Context, nextText, expectedRevision string) (config.Document, config.Config, bool, error) {
	e.configMu.Lock()
	doc, cfg, restartRequired, connectionsChanged, err := e.applyConfigTextLocked(ctx, nextText, expectedRevision)
	e.configMu.Unlock()
	if err == nil && connectionsChanged {
		e.Events.Publish("connections", map[string]any{"nodes": e.Hub.Status(), "adapters": e.AdapterStatus()})
	}
	return doc, cfg, restartRequired, err
}

// PatchConfigSections merges one or more configuration sections onto the current
// in-memory document, validates, caches, persists (SQL + config.yaml), and hot-reloads live.
func (e *Engine) PatchConfigSections(ctx context.Context, sections map[string]json.RawMessage, expectedRevision string) (config.Document, config.Config, bool, error) {
	e.configMu.Lock()
	currentDoc := e.CurrentDocument()
	if e.ConfigStore != nil {
		diskDoc, err := e.ConfigStore.Read()
		if err != nil {
			e.configMu.Unlock()
			return config.Document{}, config.Config{}, false, err
		}
		if expectedRevision != "" && (expectedRevision != currentDoc.Revision || expectedRevision != diskDoc.Revision) {
			e.configMu.Unlock()
			return config.Document{}, config.Config{}, false, fault.New("REVISION_CONFLICT", "配置已变更，请保留草稿并重新读取后合并")
		}
	} else if expectedRevision != "" && expectedRevision != currentDoc.Revision {
		e.configMu.Unlock()
		return config.Document{}, config.Config{}, false, fault.New("REVISION_CONFLICT", "配置已变更，请保留草稿并重新读取后合并")
	}

	nextText, err := config.SectionText(currentDoc.Text, sections)
	if err != nil {
		e.configMu.Unlock()
		return config.Document{}, config.Config{}, false, err
	}
	doc, cfg, restartRequired, connectionsChanged, err := e.applyConfigTextLocked(ctx, nextText, expectedRevision)
	e.configMu.Unlock()
	if err == nil && connectionsChanged {
		e.Events.Publish("connections", map[string]any{"nodes": e.Hub.Status(), "adapters": e.AdapterStatus()})
	}
	return doc, cfg, restartRequired, err
}

func (e *Engine) applyConfigTextLocked(ctx context.Context, nextText, expectedRevision string) (config.Document, config.Config, bool, bool, error) {
	prevState := e.configCache.Load()
	currentDoc := prevState.doc
	currentCfg := prevState.cfg

	diskRev := currentDoc.Revision
	if e.ConfigStore != nil {
		diskDoc, err := e.ConfigStore.Read()
		if err != nil {
			return config.Document{}, config.Config{}, false, false, err
		}
		diskRev = diskDoc.Revision
	}
	if expectedRevision != "" && (expectedRevision != currentDoc.Revision || expectedRevision != diskRev) {
		return config.Document{}, config.Config{}, false, false, fault.New("REVISION_CONFLICT", "配置已变更，请保留草稿并重新读取后合并")
	}

	nextCfg, err := config.Decode([]byte(nextText))
	if err != nil {
		return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
	}

	// Pre-flight validate all credentials, paths, schedules, and adapter instances
	// BEFORE mutating cache, SQL, config.yaml, or any live subsystem.
	adminToken, err := config.AdminSecret(e.Dir, nextCfg.HTTP.AdminToken)
	if err != nil {
		return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
	}
	if !config.IsLoopbackListen(nextCfg.HTTP.Listen) {
		if !config.HasCustomAdminToken(adminToken) {
			return config.Document{}, config.Config{}, false, false, fault.New("INSECURE_DEFAULT_TOKEN", "开放非本机（公网）监听前，请先修改默认管理 Token（admin123）")
		}
	}
	used := map[string]bool{adminToken: true}
	otherSecrets := map[string]bool{}
	nodeTokens := make(map[string]string, len(nextCfg.Nodes))
	for _, node := range nextCfg.Nodes {
		token, err := config.Secret(e.Dir, node.Token)
		if err != nil {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
		}
		if used[token] {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", "admin and node credentials must be distinct")
		}
		used[token] = true
		otherSecrets[token] = true
		nodeTokens[node.ID] = token
	}

	connPlans := make(map[string]adapterPlan, len(nextCfg.Connections))
	e.adaptersMu.RLock()
	existingAdapters := make(map[string]*managedAdapter, len(e.managedAdapters))
	for id, ma := range e.managedAdapters {
		existingAdapters[id] = ma
	}
	e.adaptersMu.RUnlock()

	for _, conn := range nextCfg.Connections {
		if !conn.Enabled {
			continue
		}
		token, err := config.Secret(e.Dir, conn.Token)
		if err != nil {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
		}
		if used[token] {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", "bot credentials must not reuse admin or node credentials")
		}
		otherSecrets[token] = true
		options, err := json.Marshal(conn.Options)
		if err != nil {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", fmt.Sprintf("invalid options for connection %s", conn.ID))
		}
		optionsJSON := string(options)
		if existing := existingAdapters[conn.ID]; existing != nil &&
			existing.cfg.Type == conn.Type &&
			existing.cfg.Endpoint == conn.Endpoint &&
			existing.cfg.AccountID == conn.AccountID &&
			existing.cfg.AllowInsecureRemote == conn.AllowInsecureRemote &&
			existing.token == token &&
			existing.optionsJSON == optionsJSON {
			connPlans[conn.ID] = adapterPlan{
				cfg:         conn,
				token:       token,
				optionsJSON: optionsJSON,
				instance:    existing.instance,
				reuse:       true,
			}
			continue
		}
		instance, err := e.adapterRegistry.Create(conn.Type, adapter.Config{
			ID:             conn.ID,
			Endpoint:       conn.Endpoint,
			Token:          token,
			AccountID:      conn.AccountID,
			QueueSize:      64,
			RequestTimeout: 15 * time.Second,
			Options:        options,
		})
		if err != nil {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
		}
		connPlans[conn.ID] = adapterPlan{
			cfg:         conn,
			token:       token,
			optionsJSON: optionsJSON,
			instance:    instance,
		}
	}

	prSettings, smtpPass, err := ResolvePasswordResetSettings(e.Dir, nextCfg.PasswordReset)
	if err != nil {
		return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
	}
	if smtpPass != "" {
		otherSecrets[smtpPass] = true
	}

	browserPath := strings.TrimSpace(nextCfg.Rendering.BrowserPath)
	browserVersion := strings.TrimSpace(nextCfg.Rendering.BrowserVersion)
	if browserPath != "" {
		browserPath = config.ResolvePath(e.Dir, browserPath)
		if !securefs.IsExecutableFile(browserPath) || browserVersion == "" {
			return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", "renderer requires an existing browser executable and exact browser_version")
		}
	}
	renderOpts := rendering.Options{
		BrowserPath:    browserPath,
		BrowserVersion: browserVersion,
		Concurrency:    nextCfg.Rendering.Concurrency,
		QueueSize:      nextCfg.Rendering.QueueSize,
		Timeout:        time.Duration(nextCfg.Rendering.TimeoutSeconds) * time.Second,
	}

	if err := task.ValidateTasks(nextCfg); err != nil {
		return config.Document{}, config.Config{}, false, false, fault.New("INVALID_CONFIG", err.Error())
	}

	runtimeMap, err := config.MarshalRuntimeSections(nextCfg)
	if err != nil {
		return config.Document{}, config.Config{}, false, false, err
	}
	prevRows, err := storage.LoadRuntimeConfigSections(ctx, e.DB)
	if err != nil {
		return config.Document{}, config.Config{}, false, false, err
	}

	newDoc := config.Document{Text: nextText, Revision: config.Revision([]byte(nextText))}

	// 1. Persist runtime sections to SQL before touching live memory state.
	if err := storage.SaveRuntimeConfigSections(ctx, e.DB, runtimeMap, newDoc.Revision, time.Now().UnixMilli()); err != nil {
		return config.Document{}, config.Config{}, false, false, err
	}

	// 2. Write-through to config.yaml; roll back SQL with exact previous rows on failure.
	if e.ConfigStore != nil {
		savedDoc, err := e.ConfigStore.Save(nextText, diskRev)
		if err != nil {
			rbErr := storage.RestoreRuntimeConfigSections(context.WithoutCancel(ctx), e.DB, prevRows, config.RuntimeSectionKeys())
			if rbErr != nil {
				e.logger.Warn("回滚 runtime_config_sections 失败", "err", rbErr)
				return config.Document{}, config.Config{}, false, false, fmt.Errorf("%w (rollback runtime_config_sections failed: %v)", err, rbErr)
			}
			return config.Document{}, config.Config{}, false, false, err
		}
		newDoc = savedDoc
	}

	// 3. Swap in-memory cache using savedDoc and update credentials only after persistence succeeds.
	newState := &cachedConfigState{
		cfg:             nextCfg,
		doc:             newDoc,
		bootHTTP:        prevState.bootHTTP,
		bootDB:          prevState.bootDB,
		bootRender:      prevState.bootRender,
		effectiveListen: prevState.effectiveListen,
	}
	e.configCache.Store(newState)
	e.Config = nextCfg
	e.SetAdminToken(adminToken)
	e.setOtherSecrets(otherSecrets)

	// 4. Live hot-apply across all subsystems (all pre-flight validated).
	if e.Bindings != nil {
		e.Bindings.UpdateDefault(nextCfg.Binding)
	}
	if e.Imports != nil {
		e.Imports.UpdatePolicy(nextCfg.Binding.MaxPlayersPerIdentity, buildNetworksMap(nextCfg))
	}
	if e.Inventory != nil {
		e.Inventory.SetRetentionDays(nextCfg.InventoryRetentionDays)
	}
	if e.router != nil {
		e.router.Replace(nextCfg.Routes)
	}
	nodesChanged := false
	if e.Hub != nil {
		nodesChanged = e.Hub.Reconcile(nextCfg.Nodes, nodeTokens)
	}
	adaptersChanged := e.reconcileAdapters(connPlans)
	if e.Tasks != nil {
		_ = e.Tasks.Reconcile(nextCfg)
	}
	if e.Renderer != nil {
		_ = e.Renderer.UpdateOptions(renderOpts)
	}
	if e.PasswordReset != nil {
		e.PasswordReset.UpdateSettings(prSettings)
	}
	if e.WebUI != nil && nextCfg.WebUI != currentCfg.WebUI {
		e.WebUI.SetEnabled(nextCfg.WebUI)
	}

	return newDoc, nextCfg, e.RequiresRestart(nextCfg), nodesChanged || adaptersChanged, nil
}
