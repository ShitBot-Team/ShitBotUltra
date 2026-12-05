package rendering

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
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

var (
	cftVersionPattern  = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){3}$`)
	customLabelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

type browserEndpoints struct {
	officialLastKnownGood  string
	officialMilestones     string
	officialDownloadBase   string
	npmmirrorLastKnownGood string
	npmmirrorMilestones    string
	npmmirrorDownloadBase  string
}

func defaultBrowserEndpoints() browserEndpoints {
	return browserEndpoints{
		officialLastKnownGood:  "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json",
		officialMilestones:     "https://googlechromelabs.github.io/chrome-for-testing/latest-versions-per-milestone-with-downloads.json",
		officialDownloadBase:   "https://storage.googleapis.com/chrome-for-testing-public/",
		npmmirrorLastKnownGood: "https://cdn.npmmirror.com/binaries/chrome-for-testing/last-known-good-versions-with-downloads.json",
		npmmirrorMilestones:    "https://cdn.npmmirror.com/binaries/chrome-for-testing/latest-versions-per-milestone-with-downloads.json",
		npmmirrorDownloadBase:  "https://cdn.npmmirror.com/binaries/chrome-for-testing/",
	}
}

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

// BrowserManager downloads, extracts, probes, applies, and removes a managed
// ChromeHeadlessShell installation inside the Core data directory.
type BrowserManager struct {
	ctx         context.Context
	cancel      context.CancelFunc
	baseDir     string
	installRoot string
	renderer    *Service
	configStore *config.Store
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

func TargetPlatform(goos, goarch string) (platform, exeName string, supported bool) {
	switch goos {
	case "windows":
		switch goarch {
		case "amd64":
			return "win64", "chrome-headless-shell.exe", true
		case "386":
			return "win32", "chrome-headless-shell.exe", true
		}
		return "win-" + goarch, "chrome-headless-shell.exe", false
	case "linux":
		if goarch == "amd64" {
			return "linux64", "chrome-headless-shell", true
		}
		return "linux-" + goarch, "chrome-headless-shell", false
	case "darwin":
		switch goarch {
		case "arm64":
			return "mac-arm64", "chrome-headless-shell", true
		case "amd64":
			return "mac-x64", "chrome-headless-shell", true
		}
		return "mac-" + goarch, "chrome-headless-shell", false
	}
	return goos + "-" + goarch, "chrome-headless-shell", false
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
		goos:        runtime.GOOS,
		goarch:      runtime.GOARCH,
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

func (m *BrowserManager) Sources() []BrowserSourceInfo {
	return []BrowserSourceInfo{
		{ID: SourceNpmMirror, Name: "国内镜像 (npmmirror)", Recommended: true},
		{ID: SourceOfficial, Name: "Google 官方源 (Chrome for Testing)", Recommended: false},
		{ID: SourceCustom, Name: "自定义 HTTPS ZIP 地址", Recommended: false},
	}
}

func (m *BrowserManager) State() BrowserState {
	m.mu.Lock()
	task := m.task
	m.mu.Unlock()
	return m.buildState(task)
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
	if m.configStore != nil {
		if doc, err := m.configStore.Read(); err == nil {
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
	if err != nil {
		return info
	}
	if json.Unmarshal(data, &stored) != nil || stored.Executable == "" {
		return info
	}
	resolved := config.ResolvePath(m.baseDir, stored.Executable)
	stat, err := os.Stat(resolved)
	if err != nil || !stat.Mode().IsRegular() || !isPathInside(m.installRoot, resolved) {
		return info
	}
	stored.Installed = true
	stored.ResolvedExecutable = filepath.ToSlash(resolved)
	if stored.Platform == "" {
		stored.Platform = platform
	}
	return stored
}

func (m *BrowserManager) Versions(ctx context.Context, source string) (BrowserVersions, error) {
	source, err := normalizeBrowserSource(source)
	if err != nil {
		return BrowserVersions{}, err
	}
	if source == SourceCustom {
		return BrowserVersions{}, fault.New("INVALID_INPUT", "自定义地址源不提供版本列表，请直接填写 HTTPS ZIP 地址")
	}
	platform, _, supported := TargetPlatform(m.goos, m.goarch)
	result := BrowserVersions{
		Source:    source,
		Platform:  platform,
		Supported: supported,
		FetchedAt: time.Now().UTC(),
		Items:     []BrowserVersionItem{},
	}
	if !supported {
		return result, nil
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	channelsURL := m.endpoints.npmmirrorLastKnownGood
	milestonesURL := m.endpoints.npmmirrorMilestones
	if source == SourceOfficial {
		channelsURL = m.endpoints.officialLastKnownGood
		milestonesURL = m.endpoints.officialMilestones
	}

	var channelsPayload struct {
		Channels map[string]struct {
			Channel   string `json:"channel"`
			Version   string `json:"version"`
			Revision  string `json:"revision"`
			Downloads struct {
				Shell []struct {
					Platform string `json:"platform"`
					URL      string `json:"url"`
				} `json:"chrome-headless-shell"`
			} `json:"downloads"`
		} `json:"channels"`
	}
	if err := m.fetchJSON(fetchCtx, source, channelsURL, &channelsPayload); err != nil {
		return BrowserVersions{}, fault.New("UPDATE_UNAVAILABLE", "获取 ChromeHeadlessShell 版本列表失败："+err.Error())
	}

	byVersion := map[string]BrowserVersionItem{}
	add := func(ver, channel, revision, rawURL string, recommended bool) {
		if ver == "" || rawURL == "" {
			return
		}
		if source == SourceNpmMirror {
			rawURL = m.rewriteMirrorDownloadURL(rawURL, ver, platform)
		}
		if existing, ok := byVersion[ver]; ok {
			if existing.Channel == "" && channel != "" {
				existing.Channel = channel
			}
			if recommended {
				existing.Recommended = true
			}
			byVersion[ver] = existing
			return
		}
		byVersion[ver] = BrowserVersionItem{
			Version:     ver,
			Channel:     channel,
			Revision:    revision,
			Platform:    platform,
			URL:         rawURL,
			Recommended: recommended,
		}
	}

	for _, name := range []string{"Stable", "Beta", "Dev", "Canary"} {
		ch, ok := channelsPayload.Channels[name]
		if !ok {
			continue
		}
		for _, dl := range ch.Downloads.Shell {
			if dl.Platform == platform {
				add(ch.Version, name, ch.Revision, dl.URL, name == "Stable")
				break
			}
		}
	}

	// Best-effort milestone index for older stable branches; channel list remains usable if unavailable.
	var milestonesPayload struct {
		Milestones map[string]struct {
			Milestone string `json:"milestone"`
			Version   string `json:"version"`
			Revision  string `json:"revision"`
			Downloads struct {
				Shell []struct {
					Platform string `json:"platform"`
					URL      string `json:"url"`
				} `json:"chrome-headless-shell"`
			} `json:"downloads"`
		} `json:"milestones"`
	}
	if m.fetchJSON(fetchCtx, source, milestonesURL, &milestonesPayload) == nil {
		for _, ms := range milestonesPayload.Milestones {
			for _, dl := range ms.Downloads.Shell {
				if dl.Platform == platform {
					add(ms.Version, "Milestone "+ms.Milestone, ms.Revision, dl.URL, false)
					break
				}
			}
		}
	}

	items := make([]BrowserVersionItem, 0, len(byVersion))
	for _, item := range byVersion {
		items = append(items, item)
	}
	slices.SortFunc(items, compareBrowserVersions)
	if len(items) > 20 {
		items = items[:20]
	}
	result.Items = items
	return result, nil
}

func compareBrowserVersions(a, b BrowserVersionItem) int {
	rank := func(item BrowserVersionItem) int {
		switch item.Channel {
		case "Stable":
			return 0
		case "Beta":
			return 1
		case "Dev":
			return 2
		case "Canary":
			return 3
		default:
			return 4
		}
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra - rb
	}
	return -compareDottedVersions(a.Version, b.Version)
}

func compareDottedVersions(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := max(len(pa), len(pb))
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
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

	version := strings.TrimSpace(req.Version)
	channel := strings.TrimSpace(req.Channel)
	downloadURL := strings.TrimSpace(req.DownloadURL)
	resolveLatestStable := false

	switch source {
	case SourceCustom:
		if downloadURL == "" {
			return BrowserState{}, fault.New("INVALID_INPUT", "使用自定义源时必须填写 HTTPS 下载地址")
		}
		if _, err := m.validateDownloadURL(source, downloadURL); err != nil {
			return BrowserState{}, err
		}
		if version == "" {
			version = "custom"
		} else if !customLabelPattern.MatchString(version) {
			return BrowserState{}, fault.New("INVALID_INPUT", "自定义版本标识格式无效")
		}
	case SourceOfficial, SourceNpmMirror:
		if downloadURL != "" {
			if _, err := m.validateDownloadURL(source, downloadURL); err != nil {
				return BrowserState{}, err
			}
			if version == "" {
				version = extractVersionFromURL(downloadURL)
			}
		}
		if version == "" || strings.EqualFold(version, "stable") {
			if downloadURL != "" {
				return BrowserState{}, fault.New("INVALID_INPUT", "请填写对应的版本号，例如 142.0.7444.59")
			}
			resolveLatestStable = true
			channel = "Stable"
		} else if !cftVersionPattern.MatchString(version) {
			return BrowserState{}, fault.New("INVALID_INPUT", "版本号格式无效，应为四段式版本号，如 142.0.7444.59")
		} else if downloadURL == "" {
			downloadURL = m.directAssetURL(source, version, platform)
		}
	}

	applyConfig := true
	if req.Apply != nil {
		applyConfig = *req.Apply
	}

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
		Progress:    0,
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
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return BrowserProbeResponse{}, fault.New("INVALID_INPUT", "指定的浏览器可执行文件不存在或不是常规文件")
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

type BrowserApplyResult struct {
	Applied        bool               `json:"applied"`
	LiveEnabled    bool               `json:"live_enabled"`
	BrowserPath    string             `json:"browser_path"`
	BrowserVersion string             `json:"browser_version"`
	Document       config.Document    `json:"-"`
	Config         config.Config      `json:"-"`
	RestartRequired bool              `json:"-"`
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
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return BrowserApplyResult{}, fault.New("INVALID_INPUT", "浏览器可执行文件不存在或不是常规文件")
	}
	storedPath := m.preferredConfigPath(resolved)
	var savedDoc config.Document
	var savedCfg config.Config
	if m.configStore != nil {
		doc, err := m.updateRenderingSectionWithRevision(storedPath, version, revision)
		if err != nil {
			return BrowserApplyResult{}, err
		}
		savedDoc = doc
		savedCfg, err = config.Decode([]byte(doc.Text))
		if err != nil {
			return BrowserApplyResult{}, err
		}
	}
	if m.renderer != nil {
		if err := m.renderer.SetBrowser(resolved, version); err != nil {
			return BrowserApplyResult{}, err
		}
	}
	m.publish("rendering.browser", m.State())
	return BrowserApplyResult{
		Applied:        true,
		LiveEnabled:    m.renderer != nil && m.renderer.Enabled(),
		BrowserPath:    storedPath,
		BrowserVersion: version,
		Document:       savedDoc,
		Config:         savedCfg,
	}, nil
}

func (m *BrowserManager) Uninstall() (BrowserState, error) {
	m.mu.Lock()
	if isTaskPhaseActive(m.task.Phase) {
		m.mu.Unlock()
		return BrowserState{}, fault.New("BUSY", "下载任务进行中，请先取消后再卸载")
	}
	m.mu.Unlock()

	if entries, err := os.ReadDir(m.installRoot); err == nil {
		for _, entry := range entries {
			_ = os.RemoveAll(filepath.Join(m.installRoot, entry.Name()))
		}
	}

	if m.renderer != nil {
		curPath, _ := m.renderer.BrowserInfo()
		if curPath != "" && isPathInside(m.installRoot, config.ResolvePath(m.baseDir, curPath)) {
			_ = m.renderer.SetBrowser("", "")
		}
	}

	if m.configStore != nil {
		if doc, err := m.configStore.Read(); err == nil {
			if cfg, err := config.Decode([]byte(doc.Text)); err == nil && cfg.Rendering.BrowserPath != "" {
				if isPathInside(m.installRoot, config.ResolvePath(m.baseDir, cfg.Rendering.BrowserPath)) {
					if _, saveErr := m.updateRenderingSectionAuto("", ""); saveErr == nil {
						m.publish("config.saved", map[string]bool{"restart_required": false})
					}
				}
			}
		}
	}

	m.mu.Lock()
	m.task = BrowserTaskState{
		Phase:     "idle",
		Message:   "已卸载托管 ChromeHeadlessShell",
		UpdatedAt: time.Now().UTC(),
	}
	state := m.buildState(m.task)
	m.mu.Unlock()
	m.publish("rendering.browser", state)
	return state, nil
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

	fail := func(msg string, err error) {
		m.mu.Lock()
		if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
			m.task.Phase = "canceled"
			m.task.Error = ""
			m.task.Message = "下载任务已取消"
		} else {
			m.task.Phase = "failed"
			m.task.Error = msg
			if err != nil {
				m.task.Message = msg + "：" + err.Error()
			} else {
				m.task.Message = msg
			}
		}
		m.task.UpdatedAt = time.Now().UTC()
		state := m.buildState(m.task)
		m.mu.Unlock()
		m.publish("rendering.browser", state)
	}

	if resolveLatestStable {
		m.updateTask(func(t *BrowserTaskState) {
			t.Message = "正在查询推荐 Stable 版本..."
		}, true)
		versions, err := m.Versions(ctx, source)
		if err != nil || len(versions.Items) == 0 {
			if err == nil {
				err = errors.New("未找到适用于当前平台的 ChromeHeadlessShell 版本")
			}
			fail("解析最新版本失败", err)
			return
		}
		chosen := versions.Items[0]
		version = chosen.Version
		channel = chosen.Channel
		downloadURL = chosen.URL
		m.updateTask(func(t *BrowserTaskState) {
			t.Version = version
			t.Channel = channel
			t.DownloadURL = downloadURL
			t.Message = "正在下载 ChromeHeadlessShell " + version
		}, true)
	} else {
		m.updateTask(func(t *BrowserTaskState) {
			t.Message = "正在下载 ChromeHeadlessShell " + version
		}, true)
	}

	parsedURL, err := m.validateDownloadURL(source, downloadURL)
	if err != nil {
		fail("下载地址无效", err)
		return
	}

	tmpZip, err := os.CreateTemp(m.installRoot, ".download-*.zip")
	if err != nil {
		fail("创建临时下载文件失败", err)
		return
	}
	tmpZipPath := tmpZip.Name()
	defer func() { _ = tmpZip.Close(); _ = os.Remove(tmpZipPath) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		fail("构建下载请求失败", err)
		return
	}
	req.Header.Set("User-Agent", "ShitBotUltra-BrowserManager/1.0")
	resp, err := m.client.Do(req)
	if err != nil {
		fail("下载 ChromeHeadlessShell 失败", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fail(fmt.Sprintf("下载服务返回异常状态 HTTP %d", resp.StatusCode), nil)
		return
	}
	if resp.ContentLength > maxBrowserZipBytes {
		fail("下载压缩包超过大小限制 (512 MiB)", nil)
		return
	}

	totalBytes := resp.ContentLength
	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBrowserZipBytes+1)
	buf := make([]byte, 64*1024)
	var downloaded int64
	lastEmit := time.Now()
	lastPct := -1.0

	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxBrowserZipBytes {
				fail("下载文件超过 512 MiB 限制", nil)
				return
			}
			if _, wErr := tmpZip.Write(buf[:n]); wErr != nil {
				fail("写入下载缓存失败", wErr)
				return
			}
			_, _ = hasher.Write(buf[:n])
			var pct float64
			if totalBytes > 0 {
				pct = (float64(downloaded) / float64(totalBytes)) * 80.0
				if pct > 80 {
					pct = 80
				}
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
			fail("读取下载流失败", readErr)
			return
		}
	}
	if err := tmpZip.Close(); err != nil {
		fail("关闭临时压缩包失败", err)
		return
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && actualSHA != expectedSHA {
		fail("压缩包 SHA-256 校验未通过", nil)
		return
	}

	m.updateTask(func(t *BrowserTaskState) {
		t.Phase = "extracting"
		t.DownloadedBytes = downloaded
		t.TotalBytes = totalBytes
		t.Progress = 85
		t.Message = "正在安全解压 ChromeHeadlessShell..."
	}, true)

	stageDir = filepath.Join(m.installRoot, ".stage-"+securefs.ID())
	if err := extractBrowserZip(ctx, tmpZipPath, stageDir); err != nil {
		fail("解压 ChromeHeadlessShell 失败", err)
		return
	}
	_ = os.Remove(tmpZipPath)

	stagedExe, err := findExecutable(stageDir, exeName)
	if err != nil {
		fail("压缩包内未找到 "+exeName, err)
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
		fail("启动并探测 ChromeHeadlessShell 失败", err)
		return
	}

	targetName := sanitizeDirSegment(version + "-" + platform + "-" + securefs.ID()[:8])
	targetDir := filepath.Join(m.installRoot, targetName)
	if err := os.Rename(stageDir, targetDir); err != nil {
		fail("安装 ChromeHeadlessShell 目录失败", err)
		return
	}
	stageDir = ""

	finalRelUnderInstall := findExecutableRelative(targetDir, exeName)
	if finalRelUnderInstall == "" {
		fail("安装目录缺少可执行文件 "+exeName, nil)
		return
	}
	finalAbs := filepath.Join(targetDir, finalRelUnderInstall)
	storedPath := m.preferredConfigPath(finalAbs)

	record := ManagedBrowserInfo{
		Installed:      true,
		Version:        version,
		Channel:        channel,
		Platform:       platform,
		Source:         source,
		Executable:     storedPath,
		BrowserVersion: probed.Product,
		SHA256:         actualSHA,
		Size:           downloaded,
		InstalledAt:    time.Now().UTC(),
	}
	manifestBytes, _ := json.MarshalIndent(record, "", "  ")
	if err := securefs.AtomicWrite(m.manifestPath(), manifestBytes); err != nil {
		fail("写入浏览器安装清单失败", err)
		return
	}

	// Clean up older managed versions after switching active.json cleanly.
	if entries, err := os.ReadDir(m.installRoot); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "active.json" || name == targetName || strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".download-") {
				continue
			}
			_ = os.RemoveAll(filepath.Join(m.installRoot, name))
		}
	}

	var configNote string
	if applyConfig {
		if m.renderer != nil {
			_ = m.renderer.SetBrowser(finalAbs, probed.Product)
		}
		if m.configStore != nil {
			if _, err := m.updateRenderingSectionAuto(storedPath, probed.Product); err != nil {
				configNote = "（已加载到当前运行实例，但写入 config.yaml 失败：" + err.Error() + "）"
			} else {
				m.publish("config.saved", map[string]bool{"restart_required": false})
			}
		}
	}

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

func (m *BrowserManager) updateRenderingSectionAuto(browserPath, browserVersion string) (config.Document, error) {
	for attempt := 0; attempt < 3; attempt++ {
		doc, err := m.configStore.Read()
		if err != nil {
			return config.Document{}, err
		}
		saved, err := m.updateRenderingSectionWithRevision(browserPath, browserVersion, doc.Revision)
		if err == nil {
			return saved, nil
		}
		fe := fault.Public(err)
		if fe.Code != "REVISION_CONFLICT" {
			return config.Document{}, err
		}
	}
	return config.Document{}, fault.New("REVISION_CONFLICT", "配置正被其他编辑者并发修改，请重试")
}

func (m *BrowserManager) updateRenderingSectionWithRevision(browserPath, browserVersion, revision string) (config.Document, error) {
	doc, err := m.configStore.Read()
	if err != nil {
		return config.Document{}, err
	}
	if revision == "" || doc.Revision != revision {
		return config.Document{}, fault.New("REVISION_CONFLICT", "配置已变更，请重新读取后再应用")
	}
	cfg, err := config.Decode([]byte(doc.Text))
	if err != nil {
		return config.Document{}, fault.New("INVALID_CONFIG", err.Error())
	}
	cfg.Rendering.BrowserPath = browserPath
	cfg.Rendering.BrowserVersion = browserVersion
	rawRendering, err := json.Marshal(cfg.Rendering)
	if err != nil {
		return config.Document{}, err
	}
	text, err := config.SectionText(doc.Text, map[string]json.RawMessage{"rendering": rawRendering})
	if err != nil {
		return config.Document{}, err
	}
	return m.configStore.Save(text, revision)
}

func (m *BrowserManager) fetchJSON(ctx context.Context, source, rawURL string, out any) error {
	if _, err := m.validateDownloadURL(source, rawURL); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ShitBotUltra-BrowserManager/1.0")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBrowserJSONBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxBrowserJSONBytes {
		return errors.New("version manifest too large")
	}
	return json.Unmarshal(data, out)
}

func (m *BrowserManager) directAssetURL(source, version, platform string) string {
	suffix := version + "/" + platform + "/chrome-headless-shell-" + platform + ".zip"
	if source == SourceOfficial {
		return strings.TrimRight(m.endpoints.officialDownloadBase, "/") + "/" + suffix
	}
	return strings.TrimRight(m.endpoints.npmmirrorDownloadBase, "/") + "/" + suffix
}

func (m *BrowserManager) rewriteMirrorDownloadURL(rawURL, version, platform string) string {
	base := strings.TrimRight(m.endpoints.npmmirrorDownloadBase, "/") + "/"
	for _, prefix := range []string{
		"https://storage.googleapis.com/chrome-for-testing-public/",
		"https://edgedl.me.gvt1.com/edgedl/chrome/chrome-for-testing/",
	} {
		if strings.HasPrefix(rawURL, prefix) {
			return base + strings.TrimPrefix(rawURL, prefix)
		}
	}
	if strings.HasPrefix(rawURL, base) {
		return rawURL
	}
	if m.testHost != "" {
		if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(u.Host, m.testHost) {
			return rawURL
		}
	}
	return base + version + "/" + platform + "/chrome-headless-shell-" + platform + ".zip"
}

func (m *BrowserManager) validateDownloadURL(source, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return nil, fault.New("INVALID_INPUT", "仅支持安全的 HTTPS 下载地址")
	}
	if m.testHost != "" && strings.EqualFold(u.Host, m.testHost) {
		return u, nil
	}
	host := strings.ToLower(u.Hostname())
	if !isAllowedDownloadHost(source, host) {
		return nil, fault.New("INVALID_INPUT", "下载地址域名不在所选下载源的允许列表中："+host)
	}
	return u, nil
}

func (m *BrowserManager) validateRedirectURL(u *url.URL) error {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return errors.New("untrusted browser download redirect scheme or host")
	}
	if m.testHost != "" && strings.EqualFold(u.Host, m.testHost) {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if isForbiddenHostname(host) {
		return errors.New("refusing redirect to private or local host")
	}
	return nil
}

func isAllowedDownloadHost(source, host string) bool {
	if isForbiddenHostname(host) {
		return false
	}
	switch source {
	case SourceOfficial:
		switch host {
		case "googlechromelabs.github.io", "storage.googleapis.com", "edgedl.me.gvt1.com", "dl.google.com":
			return true
		}
		return false
	case SourceNpmMirror:
		return host == "npmmirror.com" || host == "cdn.npmmirror.com" || host == "registry.npmmirror.com" || strings.HasSuffix(host, ".npmmirror.com")
	case SourceCustom:
		return true
	default:
		return false
	}
}

func isForbiddenHostname(host string) bool {
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isPrivateIP(ip)
	}
	return false
}

func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

func ensurePublicHost(ctx context.Context, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if isForbiddenHostname(strings.ToLower(host)) {
		return errors.New("refusing connection to local or private address")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return errors.New("refusing connection to private IP")
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errors.New("no IP addresses resolved")
	}
	for _, ip := range ips {
		if isPrivateIP(ip.IP) {
			return errors.New("refusing connection to resolved private IP")
		}
	}
	return nil
}

func extractBrowserZip(ctx context.Context, archivePath, dest string) error {
	if err := securefs.PrivateDir(dest); err != nil {
		return err
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return errors.New("下载文件不是有效的 ZIP 压缩包")
	}
	defer reader.Close()
	if len(reader.File) > maxBrowserFiles {
		return errors.New("浏览器压缩包条目过多")
	}
	var total int64
	for _, f := range reader.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return errors.New("浏览器压缩包不允许包含符号链接")
		}
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.ToSlash(f.Name), "./"), "/")
		if name == "" || name == "." {
			continue
		}
		if !packagefs.SafePath(name) {
			return errors.New("浏览器压缩包包含非法路径：" + name)
		}
		target := filepath.Join(dest, filepath.FromSlash(name))
		if !isPathInside(dest, target) {
			return errors.New("浏览器压缩包路径越界：" + name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		perm := os.FileMode(0o644)
		if (f.Mode()&0o111) != 0 || isLikelyExecutable(filepath.Base(target)) {
			perm = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			_ = rc.Close()
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, maxBrowserSingleFileBytes+1))
		closeOutErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if n > maxBrowserSingleFileBytes {
			return errors.New("压缩包单文件过大")
		}
		total += n
		if total > maxBrowserExtractedBytes {
			return errors.New("解压后浏览器总大小超出 1 GiB 限制")
		}
	}
	return nil
}

func isLikelyExecutable(name string) bool {
	lower := strings.ToLower(name)
	return lower == "chrome-headless-shell" || lower == "chrome-headless-shell.exe" ||
		lower == "chrome_crashpad_handler" || strings.HasSuffix(lower, ".so") ||
		strings.Contains(lower, ".so.") || strings.HasSuffix(lower, ".dylib")
}

func findExecutable(root, exeName string) (string, error) {
	rel := findExecutableRelative(root, exeName)
	if rel == "" {
		return "", os.ErrNotExist
	}
	return filepath.Join(root, rel), nil
}

func findExecutableRelative(root, exeName string) string {
	var best string
	bestDepth := 999
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.EqualFold(d.Name(), exeName) {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || !filepath.IsLocal(rel) {
			return nil
		}
		depth := strings.Count(filepath.ToSlash(rel), "/")
		if depth <= 3 && depth < bestDepth {
			best = rel
			bestDepth = depth
		}
		return nil
	})
	return best
}

func normalizeBrowserSource(source string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "", SourceNpmMirror:
		return SourceNpmMirror, nil
	case SourceOfficial:
		return SourceOfficial, nil
	case SourceCustom:
		return SourceCustom, nil
	default:
		return "", fault.New("INVALID_INPUT", "不支持的下载源，可选 npmmirror、official 或 custom")
	}
}

func extractVersionFromURL(rawURL string) string {
	for _, seg := range strings.Split(rawURL, "/") {
		if cftVersionPattern.MatchString(seg) {
			return seg
		}
	}
	return "custom"
}

func sanitizeDirSegment(value string) string {
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "browser"
	}
	return out
}

func isTaskPhaseActive(phase string) bool {
	return phase == "downloading" || phase == "extracting" || phase == "probing"
}

func isPathInside(root, target string) bool {
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	return rel != "." && filepath.IsLocal(rel)
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
