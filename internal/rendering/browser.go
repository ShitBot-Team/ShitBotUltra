package rendering

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/packagefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/rendering/chromium"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
)

const (
	SourceNpmMirror = "npmmirror"
	SourceOfficial  = "official"
	SourceCustom    = "custom"

	maxBrowserJSONBytes       = 4 << 20
	maxBrowserZipBytes        = 512 << 20
	maxBrowserExtractedBytes  = 1024 << 20
	maxBrowserSingleFileBytes = 256 << 20
	maxBrowserFiles           = 8192
)

type BrowserSourceInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Recommended bool   `json:"recommended"`
}

type ManagedBrowserInfo struct {
	Installed          bool      `json:"installed"`
	Version            string    `json:"version,omitempty"`
	Channel            string    `json:"channel,omitempty"`
	Platform           string    `json:"platform"`
	Source             string    `json:"source,omitempty"`
	Executable         string    `json:"executable,omitempty"`
	ResolvedExecutable string    `json:"resolved_executable,omitempty"`
	BrowserVersion     string    `json:"browser_version,omitempty"`
	SHA256             string    `json:"sha256,omitempty"`
	Size               int64     `json:"size,omitempty"`
	InstalledAt        time.Time `json:"installed_at,omitempty"`
}

type BrowserTaskState struct {
	Phase           string    `json:"phase"`
	Source          string    `json:"source,omitempty"`
	Version         string    `json:"version,omitempty"`
	Channel         string    `json:"channel,omitempty"`
	DownloadURL     string    `json:"download_url,omitempty"`
	DownloadedBytes int64     `json:"downloaded_bytes"`
	TotalBytes      int64     `json:"total_bytes"`
	Progress        float64   `json:"progress"`
	Message         string    `json:"message,omitempty"`
	Error           string    `json:"error,omitempty"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
}

type BrowserState struct {
	Platform                 string              `json:"platform"`
	Supported                bool                `json:"supported"`
	RuntimeEnabled           bool                `json:"runtime_enabled"`
	RuntimeBrowserPath       string              `json:"runtime_browser_path,omitempty"`
	RuntimeBrowserVersion    string              `json:"runtime_browser_version,omitempty"`
	ConfiguredBrowserPath    string              `json:"configured_browser_path,omitempty"`
	ConfiguredBrowserVersion string              `json:"configured_browser_version,omitempty"`
	Managed                  ManagedBrowserInfo  `json:"managed"`
	Task                     BrowserTaskState    `json:"task"`
	Sources                  []BrowserSourceInfo `json:"sources"`
}

type BrowserVersionItem struct {
	Version     string `json:"version"`
	Channel     string `json:"channel,omitempty"`
	Revision    string `json:"revision,omitempty"`
	Platform    string `json:"platform"`
	URL         string `json:"url"`
	Recommended bool   `json:"recommended,omitempty"`
}

type BrowserVersions struct {
	Source    string               `json:"source"`
	Platform  string               `json:"platform"`
	Supported bool                 `json:"supported"`
	FetchedAt time.Time            `json:"fetched_at"`
	Items     []BrowserVersionItem `json:"items"`
}

type BrowserDownloadRequest struct {
	Source      string `json:"source"`
	Version     string `json:"version"`
	Channel     string `json:"channel"`
	DownloadURL string `json:"download_url"`
	SHA256      string `json:"sha256"`
	Apply       *bool  `json:"apply"`
}

type BrowserProbeResponse struct {
	Executable   string `json:"executable"`
	ResolvedPath string `json:"resolved_path"`
	Product      string `json:"product"`
	Revision     string `json:"revision,omitempty"`
	UserAgent    string `json:"user_agent,omitempty"`
	JSVersion    string `json:"js_version,omitempty"`
}

type BrowserApplyResult struct {
	Applied         bool            `json:"applied"`
	LiveEnabled     bool            `json:"live_enabled"`
	BrowserPath     string          `json:"browser_path"`
	BrowserVersion  string          `json:"browser_version"`
	Document        config.Document `json:"-"`
	Config          config.Config   `json:"-"`
	RestartRequired bool            `json:"-"`
}

// BrowserManager downloads, verifies, probes, applies, and uninstalls a Core-managed
// ChromeHeadlessShell distribution inside the Core data directory.
type BrowserManager struct {
	ctx         context.Context
	cancel      context.CancelFunc
	baseDir     string
	installRoot string
	renderer    *Service
	configStore *config.Store
	coordMu     sync.RWMutex
	readDocFn   func() (config.Document, error)
	saveSecFn   func(context.Context, map[string]json.RawMessage, string) (config.Document, config.Config, bool, error)
	publish     func(string, any)
	goos        string
	goarch      string
	endpoints   browserEndpoints
	client      *http.Client
	probeFn     func(context.Context, string) (chromium.ProbeResult, error)
	testHost    string

	mu         sync.Mutex
	wg         sync.WaitGroup
	closed     bool
	taskCancel context.CancelFunc
	task       BrowserTaskState
}

func NewBrowserManager(parent context.Context, baseDir string, renderer *Service, cs *config.Store, publish func(string, any)) (*BrowserManager, error) {
	installRoot := filepath.Join(baseDir, "data", "browsers", "chrome-headless-shell")
	if err := securefs.PrivateDir(installRoot); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	if publish == nil {
		publish = func(string, any) {}
	}
	m := &BrowserManager{
		ctx:         ctx,
		cancel:      cancel,
		baseDir:     baseDir,
		installRoot: installRoot,
		renderer:    renderer,
		configStore: cs,
		publish:     publish,
		goos:        goosRuntime(),
		goarch:      goarchRuntime(),
		endpoints:   defaultBrowserEndpoints(),
		probeFn:     chromium.Probe,
		task:        BrowserTaskState{Phase: "idle"},
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if m.testHost == "" {
				if err := ensurePublicHost(ctx, addr); err != nil {
					return nil, err
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	m.client = &http.Client{
		Transport: transport,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many browser download redirects")
			}
			return m.validateRedirectURL(r.URL)
		},
	}
	return m, nil
}

func (m *BrowserManager) SetConfigCoordinator(
	readFn func() (config.Document, error),
	saveSectionFn func(context.Context, map[string]json.RawMessage, string) (config.Document, config.Config, bool, error),
) {
	m.coordMu.Lock()
	m.readDocFn = readFn
	m.saveSecFn = saveSectionFn
	m.coordMu.Unlock()
}

func (m *BrowserManager) configAccess() (func() (config.Document, error), func(context.Context, map[string]json.RawMessage, string) (config.Document, config.Config, bool, error)) {
	m.coordMu.RLock()
	readFn := m.readDocFn
	saveFn := m.saveSecFn
	m.coordMu.RUnlock()
	return readFn, saveFn
}

func (m *BrowserManager) hasConfigSource() bool {
	readFn, _ := m.configAccess()
	return readFn != nil || m.configStore != nil
}

func (m *BrowserManager) readConfigDocument() (config.Document, error) {
	readFn, _ := m.configAccess()
	if readFn != nil {
		return readFn()
	}
	if m.configStore != nil {
		return m.configStore.Read()
	}
	return config.Document{}, errors.New("configuration store unavailable")
}

func (m *BrowserManager) Close() {
	m.mu.Lock()
	m.closed = true
	if m.taskCancel != nil {
		m.taskCancel()
	}
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *BrowserManager) State() BrowserState {
	m.mu.Lock()
	task := m.task
	m.mu.Unlock()
	return m.buildState(task)
}

func (m *BrowserManager) StartDownload(req BrowserDownloadRequest) (BrowserState, error) {
	source, err := normalizeBrowserSource(req.Source)
	if err != nil {
		return BrowserState{}, err
	}
	platform, exeName, supported := TargetPlatform(m.goos, m.goarch)
	if !supported && source != SourceCustom {
		return BrowserState{}, fault.New("UNSUPPORTED_CAPABILITY", "当前平台 ("+platform+") 没有官方 ChromeHeadlessShell 预编译包，请使用本地 Chromium 或自定义 HTTPS ZIP 地址")
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(req.SHA256))
	if expectedSHA != "" && !packagefs.ValidDigest(expectedSHA) {
		return BrowserState{}, fault.New("INVALID_INPUT", "SHA-256 校验值必须为 64 位十六进制字符串")
	}

	version, channel, downloadURL, resolveLatestStable, err := m.prepareDownloadSpec(source, platform, req)
	if err != nil {
		return BrowserState{}, err
	}

	applyConfig := req.Apply == nil || *req.Apply

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return BrowserState{}, fault.New("UNAVAILABLE", "浏览器管理服务已停止")
	}
	if isTaskPhaseActive(m.task.Phase) {
		m.mu.Unlock()
		return BrowserState{}, fault.New("BUSY", "已有 ChromeHeadlessShell 下载或安装任务正在进行")
	}
	taskCtx, taskCancel := context.WithTimeout(m.ctx, 15*time.Minute)
	m.taskCancel = taskCancel
	m.task = BrowserTaskState{
		Phase:       "downloading",
		Source:      source,
		Version:     version,
		Channel:     channel,
		DownloadURL: downloadURL,
		Message:     "正在准备下载 ChromeHeadlessShell",
		UpdatedAt:   time.Now().UTC(),
	}
	snapshot := m.buildState(m.task)
	m.wg.Add(1)
	m.mu.Unlock()

	m.publish("rendering.browser", snapshot)
	go m.runDownload(taskCtx, taskCancel, source, platform, exeName, version, channel, downloadURL, expectedSHA, resolveLatestStable, applyConfig)
	return snapshot, nil
}

func (m *BrowserManager) Cancel() BrowserState {
	m.mu.Lock()
	if m.taskCancel != nil && isTaskPhaseActive(m.task.Phase) {
		m.taskCancel()
		m.task.Phase = "canceled"
		m.task.Message = "下载任务已取消"
		m.task.UpdatedAt = time.Now().UTC()
	}
	snapshot := m.buildState(m.task)
	m.mu.Unlock()
	m.publish("rendering.browser", snapshot)
	return snapshot
}

func (m *BrowserManager) Probe(ctx context.Context, rawPath string) (BrowserProbeResponse, error) {
	platform, _, _ := TargetPlatform(m.goos, m.goarch)
	input := strings.TrimSpace(rawPath)
	if input == "" {
		managed := m.readManagedLocked(platform)
		if !managed.Installed {
			return BrowserProbeResponse{}, fault.New("NOT_FOUND", "尚未安装托管 ChromeHeadlessShell，请提供本地浏览器路径或先下载安装")
		}
		input = managed.Executable
	}
	resolved := config.ResolvePath(m.baseDir, input)
	if !securefs.IsExecutableFile(resolved) {
		return BrowserProbeResponse{}, fault.New("INVALID_INPUT", "指定的浏览器可执行文件不存在、不是常规文件或缺少执行权限")
	}
	probed, err := m.probeFn(ctx, resolved)
	if err != nil {
		return BrowserProbeResponse{}, fault.New("RENDER_FAILED", "检测浏览器失败，请确认文件为可执行 Chromium/ChromeHeadlessShell："+err.Error())
	}
	return BrowserProbeResponse{
		Executable:   filepath.ToSlash(m.preferredConfigPath(resolved)),
		ResolvedPath: filepath.ToSlash(resolved),
		Product:      probed.Product,
		Revision:     probed.Revision,
		UserAgent:    probed.UserAgent,
		JSVersion:    probed.JSVersion,
	}, nil
}

func (m *BrowserManager) Apply(inputPath, browserVersion, revision string) (BrowserApplyResult, error) {
	platform, _, _ := TargetPlatform(m.goos, m.goarch)
	path := strings.TrimSpace(inputPath)
	version := strings.TrimSpace(browserVersion)
	if path == "" && version == "" {
		managed := m.readManagedLocked(platform)
		if !managed.Installed || managed.Executable == "" || managed.BrowserVersion == "" {
			return BrowserApplyResult{}, fault.New("NOT_FOUND", "尚未安装可用的 ChromeHeadlessShell")
		}
		path = managed.Executable
		version = managed.BrowserVersion
	}
	if (path == "") != (version == "") || path == "" {
		return BrowserApplyResult{}, fault.New("INVALID_INPUT", "浏览器路径与精确版本必须同时填写")
	}
	resolved := config.ResolvePath(m.baseDir, path)
	if !securefs.IsExecutableFile(resolved) {
		return BrowserApplyResult{}, fault.New("INVALID_INPUT", "浏览器可执行文件不存在、不是常规文件或缺少执行权限")
	}
	storedPath := m.preferredConfigPath(resolved)
	var prevCfgPath, prevCfgVer string
	if m.hasConfigSource() {
		if prevDoc, err := m.readConfigDocument(); err == nil {
			if prevCfg, err := config.Decode([]byte(prevDoc.Text)); err == nil {
				prevCfgPath = prevCfg.Rendering.BrowserPath
				prevCfgVer = prevCfg.Rendering.BrowserVersion
			}
		}
	}
	var savedDoc config.Document
	var savedCfg config.Config
	var restartRequired bool
	_, saveFn := m.configAccess()
	if m.hasConfigSource() {
		doc, cfg, rr, err := m.updateRenderingSectionWithRevision(storedPath, version, revision)
		if err != nil {
			return BrowserApplyResult{}, err
		}
		savedDoc = doc
		savedCfg = cfg
		restartRequired = rr
	}
	if m.renderer != nil && saveFn == nil {
		if err := m.renderer.SetBrowser(resolved, version); err != nil {
			if m.hasConfigSource() {
				_, _, _, _ = m.updateRenderingSectionAuto(prevCfgPath, prevCfgVer)
			}
			return BrowserApplyResult{}, err
		}
	}
	m.publish("rendering.browser", m.State())
	return BrowserApplyResult{
		Applied:         true,
		LiveEnabled:     m.renderer != nil && m.renderer.Enabled(),
		BrowserPath:     storedPath,
		BrowserVersion:  version,
		Document:        savedDoc,
		Config:          savedCfg,
		RestartRequired: restartRequired,
	}, nil
}

func (m *BrowserManager) Uninstall() (BrowserState, error) {
	m.mu.Lock()
	if isTaskPhaseActive(m.task.Phase) {
		m.mu.Unlock()
		return BrowserState{}, fault.New("BUSY", "下载或卸载任务进行中，请稍后再试")
	}
	m.task = BrowserTaskState{Phase: "uninstalling", Message: "正在卸载托管 ChromeHeadlessShell", UpdatedAt: time.Now().UTC()}
	m.mu.Unlock()

	clearedConfig := false
	clearedRestartRequired := false
	if m.hasConfigSource() {
		doc, err := m.readConfigDocument()
		if err != nil {
			m.mu.Lock()
			m.task = BrowserTaskState{Phase: "failed", Error: "读取配置失败", Message: err.Error(), UpdatedAt: time.Now().UTC()}
			state := m.buildState(m.task)
			m.mu.Unlock()
			m.publish("rendering.browser", state)
			return BrowserState{}, err
		}
		cfg, decErr := config.Decode([]byte(doc.Text))
		if decErr == nil && cfg.Rendering.BrowserPath != "" && isPathInside(m.installRoot, config.ResolvePath(m.baseDir, cfg.Rendering.BrowserPath)) {
			_, _, rr, saveErr := m.updateRenderingSectionAuto("", "")
			if saveErr != nil {
				m.mu.Lock()
				m.task = BrowserTaskState{Phase: "failed", Error: "更新配置失败", Message: saveErr.Error(), UpdatedAt: time.Now().UTC()}
				state := m.buildState(m.task)
				m.mu.Unlock()
				m.publish("rendering.browser", state)
				return BrowserState{}, saveErr
			}
			clearedConfig = true
			clearedRestartRequired = rr
		}
	}

	if m.renderer != nil {
		curPath, _ := m.renderer.BrowserInfo()
		if curPath != "" && isPathInside(m.installRoot, config.ResolvePath(m.baseDir, curPath)) {
			_ = m.renderer.SetBrowser("", "")
		}
	}

	if entries, err := os.ReadDir(m.installRoot); err == nil {
		for _, entry := range entries {
			_ = os.RemoveAll(filepath.Join(m.installRoot, entry.Name()))
		}
	}

	if clearedConfig {
		m.publish("config.saved", map[string]bool{"restart_required": clearedRestartRequired})
	}

	m.mu.Lock()
	m.task = BrowserTaskState{Phase: "idle", Message: "已卸载托管 ChromeHeadlessShell", UpdatedAt: time.Now().UTC()}
	state := m.buildState(m.task)
	m.mu.Unlock()
	m.publish("rendering.browser", state)
	return state, nil
}

func (m *BrowserManager) buildState(task BrowserTaskState) BrowserState {
	platform, _, supported := TargetPlatform(m.goos, m.goarch)
	managed := m.readManagedLocked(platform)
	var runtimeEnabled bool
	var runtimePath, runtimeVersion string
	if m.renderer != nil {
		runtimeEnabled = m.renderer.Enabled()
		runtimePath, runtimeVersion = m.renderer.BrowserInfo()
	}
	var cfgPath, cfgVersion string
	if m.hasConfigSource() {
		if doc, err := m.readConfigDocument(); err == nil {
			if cfg, err := config.Decode([]byte(doc.Text)); err == nil {
				cfgPath = cfg.Rendering.BrowserPath
				cfgVersion = cfg.Rendering.BrowserVersion
			}
		}
	}
	return BrowserState{
		Platform:                 platform,
		Supported:                supported,
		RuntimeEnabled:           runtimeEnabled,
		RuntimeBrowserPath:       filepath.ToSlash(runtimePath),
		RuntimeBrowserVersion:    runtimeVersion,
		ConfiguredBrowserPath:    cfgPath,
		ConfiguredBrowserVersion: cfgVersion,
		Managed:                  managed,
		Task:                     task,
		Sources:                  m.Sources(),
	}
}

func (m *BrowserManager) manifestPath() string {
	return filepath.Join(m.installRoot, "active.json")
}

func (m *BrowserManager) readManagedLocked(platform string) ManagedBrowserInfo {
	info := ManagedBrowserInfo{Platform: platform}
	var stored ManagedBrowserInfo
	data, err := securefs.ReadFile(m.manifestPath(), 1<<20)
	if err != nil || json.Unmarshal(data, &stored) != nil || stored.Executable == "" {
		return info
	}
	resolved := config.ResolvePath(m.baseDir, stored.Executable)
	if !securefs.IsExecutableFile(resolved) || !isPathInside(m.installRoot, resolved) {
		return info
	}
	stored.Installed = true
	stored.ResolvedExecutable = filepath.ToSlash(resolved)
	if stored.Platform == "" {
		stored.Platform = platform
	}
	return stored
}

func (m *BrowserManager) runDownload(
	ctx context.Context,
	cancel context.CancelFunc,
	source, platform, exeName, version, channel, downloadURL, expectedSHA string,
	resolveLatestStable, applyConfig bool,
) {
	defer m.wg.Done()
	defer cancel()

	var stageDir string
	defer func() {
		if stageDir != "" {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if resolveLatestStable {
		var err error
		version, channel, downloadURL, err = m.resolveLatestVersion(ctx, source)
		if err != nil {
			m.failDownload(ctx, "解析最新版本失败", err)
			return
		}
	} else {
		m.updateTask(func(t *BrowserTaskState) {
			t.Message = "正在下载 ChromeHeadlessShell " + version
		}, true)
	}

	tmpZipPath, actualSHA, downloaded, err := m.downloadArchiveToTemp(ctx, source, downloadURL, expectedSHA)
	if tmpZipPath != "" {
		defer func() { _ = os.Remove(tmpZipPath) }()
	}
	if err != nil {
		m.failDownload(ctx, "下载 ChromeHeadlessShell 失败", err)
		return
	}

	m.updateTask(func(t *BrowserTaskState) {
		t.Phase = "extracting"
		t.DownloadedBytes = downloaded
		t.TotalBytes = downloaded
		t.Progress = 85
		t.Message = "正在安全解压 ChromeHeadlessShell..."
	}, true)

	stageDir = filepath.Join(m.installRoot, ".stage-"+securefs.ID())
	if err := extractBrowserZip(ctx, tmpZipPath, stageDir); err != nil {
		m.failDownload(ctx, "解压 ChromeHeadlessShell 失败", err)
		return
	}
	_ = os.Remove(tmpZipPath)

	stagedExe, err := findExecutable(stageDir, exeName)
	if err != nil {
		m.failDownload(ctx, "压缩包内未找到 "+exeName, err)
		return
	}
	if m.goos != "windows" {
		_ = os.Chmod(stagedExe, 0o755)
	}

	m.updateTask(func(t *BrowserTaskState) {
		t.Phase = "probing"
		t.Progress = 93
		t.Message = "正在通过 CDP 探测真实版本号..."
	}, true)

	probed, err := m.probeFn(ctx, stagedExe)
	if err != nil {
		m.failDownload(ctx, "启动并探测 ChromeHeadlessShell 失败", err)
		return
	}

	finalAbs, storedPath, err := m.promoteManagedInstall(stageDir, version, channel, platform, source, exeName, probed.Product, actualSHA, downloaded)
	if err != nil {
		m.failDownload(ctx, "安装 ChromeHeadlessShell 失败", err)
		return
	}
	stageDir = ""

	configNote := m.maybeApplyInstalledBrowser(applyConfig, finalAbs, storedPath, probed.Product)
	m.updateTask(func(t *BrowserTaskState) {
		t.Phase = "ready"
		t.Progress = 100
		t.Error = ""
		if applyConfig && configNote == "" {
			t.Message = fmt.Sprintf("ChromeHeadlessShell (%s) 已安装并自动启用", probed.Product)
		} else {
			t.Message = fmt.Sprintf("ChromeHeadlessShell (%s) 已安装完成%s", probed.Product, configNote)
		}
	}, true)
}

func (m *BrowserManager) resolveLatestVersion(ctx context.Context, source string) (version, channel, downloadURL string, err error) {
	m.updateTask(func(t *BrowserTaskState) {
		t.Message = "正在查询推荐 Stable 版本..."
	}, true)
	versions, err := m.Versions(ctx, source)
	if err != nil {
		return "", "", "", err
	}
	if len(versions.Items) == 0 {
		return "", "", "", errors.New("未找到适用于当前平台的 ChromeHeadlessShell 版本")
	}
	chosen := versions.Items[0]
	m.updateTask(func(t *BrowserTaskState) {
		t.Version = chosen.Version
		t.Channel = chosen.Channel
		t.DownloadURL = chosen.URL
		t.Message = "正在下载 ChromeHeadlessShell " + chosen.Version
	}, true)
	return chosen.Version, chosen.Channel, chosen.URL, nil
}

func (m *BrowserManager) downloadArchiveToTemp(ctx context.Context, source, rawURL, expectedSHA string) (tmpPath, actualSHA string, downloaded int64, err error) {
	parsedURL, err := m.validateDownloadURL(source, rawURL)
	if err != nil {
		return "", "", 0, err
	}
	tmpZip, err := os.CreateTemp(m.installRoot, ".download-*.zip")
	if err != nil {
		return "", "", 0, err
	}
	tmpPath = tmpZip.Name()
	cleanupOnErr := true
	defer func() {
		_ = tmpZip.Close()
		if cleanupOnErr {
			_ = os.Remove(tmpPath)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("User-Agent", "ShitBotUltra-BrowserManager/1.0")
	resp, err := m.client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBrowserZipBytes {
		return "", "", 0, errors.New("下载压缩包超过大小限制 (512 MiB)")
	}

	totalBytes := resp.ContentLength
	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBrowserZipBytes+1)
	buf := make([]byte, 64*1024)
	lastEmit := time.Now()
	lastPct := -1.0

	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxBrowserZipBytes {
				return "", "", 0, errors.New("下载文件超过 512 MiB 限制")
			}
			if _, err := tmpZip.Write(buf[:n]); err != nil {
				return "", "", 0, err
			}
			_, _ = hasher.Write(buf[:n])
			pct := 0.0
			if totalBytes > 0 {
				pct = min(80.0, (float64(downloaded)/float64(totalBytes))*80.0)
			}
			now := time.Now()
			if now.Sub(lastEmit) >= 250*time.Millisecond || (pct-lastPct >= 2) {
				lastEmit = now
				lastPct = pct
				m.updateTask(func(t *BrowserTaskState) {
					t.DownloadedBytes = downloaded
					t.TotalBytes = totalBytes
					t.Progress = pct
					if totalBytes > 0 {
						t.Message = fmt.Sprintf("正在下载 %.0f%% (%s / %s)", pct/0.8, formatBytes(downloaded), formatBytes(totalBytes))
					} else {
						t.Message = fmt.Sprintf("正在下载 (%s)", formatBytes(downloaded))
					}
				}, true)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", "", 0, readErr
		}
	}
	if err := tmpZip.Close(); err != nil {
		return "", "", 0, err
	}
	actualSHA = hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && actualSHA != expectedSHA {
		return "", "", 0, errors.New("压缩包 SHA-256 校验未通过")
	}
	cleanupOnErr = false
	return tmpPath, actualSHA, downloaded, nil
}

func (m *BrowserManager) promoteManagedInstall(stageDir, version, channel, platform, source, exeName, product, actualSHA string, downloaded int64) (finalAbs, storedPath string, err error) {
	targetName := sanitizeDirSegment(version + "-" + platform + "-" + securefs.ID()[:8])
	targetDir := filepath.Join(m.installRoot, targetName)
	if err := os.Rename(stageDir, targetDir); err != nil {
		return "", "", err
	}
	finalRelUnderInstall := findExecutableRelative(targetDir, exeName)
	if finalRelUnderInstall == "" {
		return "", "", errors.New("安装目录缺少可执行文件 " + exeName)
	}
	finalAbs = filepath.Join(targetDir, finalRelUnderInstall)
	storedPath = m.preferredConfigPath(finalAbs)

	record := ManagedBrowserInfo{
		Installed:      true,
		Version:        version,
		Channel:        channel,
		Platform:       platform,
		Source:         source,
		Executable:     storedPath,
		BrowserVersion: product,
		SHA256:         actualSHA,
		Size:           downloaded,
		InstalledAt:    time.Now().UTC(),
	}
	manifestBytes, _ := json.MarshalIndent(record, "", "  ")
	if err := securefs.AtomicWrite(m.manifestPath(), manifestBytes); err != nil {
		return "", "", err
	}
	// Clean older managed directories only after active.json swaps cleanly.
	if entries, err := os.ReadDir(m.installRoot); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "active.json" || name == targetName || strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".download-") {
				continue
			}
			_ = os.RemoveAll(filepath.Join(m.installRoot, name))
		}
	}
	return finalAbs, storedPath, nil
}

func (m *BrowserManager) maybeApplyInstalledBrowser(applyConfig bool, finalAbs, storedPath, product string) string {
	if !applyConfig {
		return ""
	}
	_, saveFn := m.configAccess()
	if !m.hasConfigSource() {
		if m.renderer != nil {
			if err := m.renderer.SetBrowser(finalAbs, product); err != nil {
				return "（已安装完成，但加载到当前运行实例失败：" + err.Error() + "）"
			}
		}
		return ""
	}
	prevCfgPath, prevCfgVer := "", ""
	if prevDoc, err := m.readConfigDocument(); err == nil {
		if prevCfg, err := config.Decode([]byte(prevDoc.Text)); err == nil {
			prevCfgPath = prevCfg.Rendering.BrowserPath
			prevCfgVer = prevCfg.Rendering.BrowserVersion
		}
	}
	_, _, rr, err := m.updateRenderingSectionAuto(storedPath, product)
	if err != nil {
		return "（已安装完成，但写入配置失败：" + err.Error() + "）"
	}
	if m.renderer != nil && saveFn == nil {
		if setErr := m.renderer.SetBrowser(finalAbs, product); setErr != nil {
			_, _, _, _ = m.updateRenderingSectionAuto(prevCfgPath, prevCfgVer)
			return "（配置回滚：加载到当前运行实例失败：" + setErr.Error() + "）"
		}
	}
	m.publish("config.saved", map[string]bool{"restart_required": rr})
	return ""
}

func (m *BrowserManager) failDownload(ctx context.Context, prefix string, err error) {
	m.mu.Lock()
	if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
		m.task.Phase = "canceled"
		m.task.Error = ""
		m.task.Message = "下载任务已取消"
	} else {
		m.task.Phase = "failed"
		m.task.Error = prefix
		if err != nil {
			m.task.Message = prefix + "：" + err.Error()
		} else {
			m.task.Message = prefix
		}
	}
	m.task.UpdatedAt = time.Now().UTC()
	state := m.buildState(m.task)
	m.mu.Unlock()
	m.publish("rendering.browser", state)
}

func (m *BrowserManager) updateTask(fn func(*BrowserTaskState), broadcast bool) {
	m.mu.Lock()
	fn(&m.task)
	m.task.UpdatedAt = time.Now().UTC()
	var snapshot BrowserState
	if broadcast {
		snapshot = m.buildState(m.task)
	}
	m.mu.Unlock()
	if broadcast {
		m.publish("rendering.browser", snapshot)
	}
}

func (m *BrowserManager) preferredConfigPath(absPath string) string {
	absBase, err1 := filepath.Abs(m.baseDir)
	absTarget, err2 := filepath.Abs(absPath)
	if err1 == nil && err2 == nil {
		if rel, err := filepath.Rel(absBase, absTarget); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return absPath
}

func (m *BrowserManager) updateRenderingSectionAuto(browserPath, browserVersion string) (config.Document, config.Config, bool, error) {
	for attempt := 0; attempt < 3; attempt++ {
		doc, err := m.readConfigDocument()
		if err != nil {
			return config.Document{}, config.Config{}, false, err
		}
		saved, cfg, rr, err := m.updateRenderingSectionWithRevision(browserPath, browserVersion, doc.Revision)
		if err == nil {
			return saved, cfg, rr, nil
		}
		if fault.Public(err).Code != "REVISION_CONFLICT" {
			return config.Document{}, config.Config{}, false, err
		}
	}
	return config.Document{}, config.Config{}, false, fault.New("REVISION_CONFLICT", "配置正被其他编辑者并发修改，请重试")
}

func (m *BrowserManager) updateRenderingSectionWithRevision(browserPath, browserVersion, revision string) (config.Document, config.Config, bool, error) {
	doc, err := m.readConfigDocument()
	if err != nil {
		return config.Document{}, config.Config{}, false, err
	}
	if revision == "" || doc.Revision != revision {
		return config.Document{}, config.Config{}, false, fault.New("REVISION_CONFLICT", "配置已变更，请重新读取后再应用")
	}
	cfg, err := config.Decode([]byte(doc.Text))
	if err != nil {
		return config.Document{}, config.Config{}, false, fault.New("INVALID_CONFIG", err.Error())
	}
	cfg.Rendering.BrowserPath = browserPath
	cfg.Rendering.BrowserVersion = browserVersion
	rawRendering, err := json.Marshal(cfg.Rendering)
	if err != nil {
		return config.Document{}, config.Config{}, false, err
	}
	_, saveFn := m.configAccess()
	if saveFn != nil {
		return saveFn(m.ctx, map[string]json.RawMessage{"rendering": rawRendering}, revision)
	}
	text, err := config.SectionText(doc.Text, map[string]json.RawMessage{"rendering": rawRendering})
	if err != nil {
		return config.Document{}, config.Config{}, false, err
	}
	saved, err := m.configStore.Save(text, revision)
	if err != nil {
		return config.Document{}, config.Config{}, false, err
	}
	savedCfg, err := config.Decode([]byte(saved.Text))
	if err != nil {
		return config.Document{}, config.Config{}, false, err
	}
	return saved, savedCfg, false, nil
}

func isTaskPhaseActive(phase string) bool {
	return phase == "downloading" || phase == "extracting" || phase == "probing" || phase == "uninstalling"
}
