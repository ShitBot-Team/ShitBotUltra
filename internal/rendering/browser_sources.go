package rendering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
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
	npmmirrorDirectory     string
	npmmirrorDownloadBase  string
}

func defaultBrowserEndpoints() browserEndpoints {
	return browserEndpoints{
		officialLastKnownGood:  "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json",
		officialMilestones:     "https://googlechromelabs.github.io/chrome-for-testing/latest-versions-per-milestone-with-downloads.json",
		officialDownloadBase:   "https://storage.googleapis.com/chrome-for-testing-public/",
		npmmirrorLastKnownGood: "https://cdn.npmmirror.com/binaries/chrome-for-testing/last-known-good-versions.json",
		npmmirrorDirectory:     "https://registry.npmmirror.com/-/binary/chrome-for-testing/",
		npmmirrorDownloadBase:  "https://cdn.npmmirror.com/binaries/chrome-for-testing/",
	}
}

func goosRuntime() string   { return runtime.GOOS }
func goarchRuntime() string { return runtime.GOARCH }

// TargetPlatform maps Go OS/architecture pairs to Chrome for Testing archive platforms.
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

func (m *BrowserManager) Sources() []BrowserSourceInfo {
	return []BrowserSourceInfo{
		{ID: SourceNpmMirror, Name: "国内镜像 (npmmirror)", Recommended: true},
		{ID: SourceOfficial, Name: "Google 官方源 (Chrome for Testing)", Recommended: false},
		{ID: SourceCustom, Name: "自定义 HTTPS ZIP 地址", Recommended: false},
	}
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
		if source == SourceNpmMirror && m.npmmirrorDirectoryVersions(fetchCtx, platform, &result) {
			return result, nil
		}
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
		if len(ch.Downloads.Shell) == 0 {
			add(ch.Version, name, ch.Revision, m.directAssetURL(source, ch.Version, platform), name == "Stable")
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
	if milestonesURL != "" && m.fetchJSON(fetchCtx, source, milestonesURL, &milestonesPayload) == nil {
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

func (m *BrowserManager) npmmirrorDirectoryVersions(ctx context.Context, platform string, result *BrowserVersions) bool {
	if strings.TrimSpace(m.endpoints.npmmirrorDirectory) == "" {
		return false
	}
	var entries []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := m.fetchJSON(ctx, SourceNpmMirror, m.endpoints.npmmirrorDirectory, &entries); err != nil {
		return false
	}
	versions := make([]string, 0, 16)
	for _, entry := range entries {
		if entry.Type != "dir" {
			continue
		}
		ver := strings.TrimSuffix(strings.TrimSpace(entry.Name), "/")
		if cftVersionPattern.MatchString(ver) {
			versions = append(versions, ver)
		}
	}
	if len(versions) == 0 {
		return false
	}
	slices.SortFunc(versions, func(a, b string) int {
		return -compareDottedVersions(a, b)
	})
	if len(versions) > 8 {
		versions = versions[:8]
	}
	items := make([]BrowserVersionItem, 0, len(versions))
	for i, ver := range versions {
		items = append(items, BrowserVersionItem{
			Version:     ver,
			Platform:    platform,
			URL:         m.directAssetURL(SourceNpmMirror, ver, platform),
			Recommended: i == 0,
		})
	}
	result.Items = items
	return true
}

func (m *BrowserManager) prepareDownloadSpec(source, platform string, req BrowserDownloadRequest) (version, channel, downloadURL string, resolveLatestStable bool, err error) {
	version = strings.TrimSpace(req.Version)
	channel = strings.TrimSpace(req.Channel)
	downloadURL = strings.TrimSpace(req.DownloadURL)

	switch source {
	case SourceCustom:
		if downloadURL == "" {
			return "", "", "", false, fault.New("INVALID_INPUT", "使用自定义源时必须填写 HTTPS 下载地址")
		}
		if _, err := m.validateDownloadURL(source, downloadURL); err != nil {
			return "", "", "", false, err
		}
		if version == "" {
			version = "custom"
		} else if !customLabelPattern.MatchString(version) {
			return "", "", "", false, fault.New("INVALID_INPUT", "自定义版本标识格式无效")
		}
		return version, channel, downloadURL, false, nil

	case SourceOfficial, SourceNpmMirror:
		if downloadURL != "" {
			if _, err := m.validateDownloadURL(source, downloadURL); err != nil {
				return "", "", "", false, err
			}
			if version == "" {
				version = extractVersionFromURL(downloadURL)
			}
		}
		if version == "" || strings.EqualFold(version, "stable") {
			if downloadURL != "" {
				return "", "", "", false, fault.New("INVALID_INPUT", "请填写对应的版本号，例如 142.0.7444.59")
			}
			return version, "Stable", "", true, nil
		}
		if !cftVersionPattern.MatchString(version) {
			return "", "", "", false, fault.New("INVALID_INPUT", "版本号格式无效，应为四段式版本号，如 142.0.7444.59")
		}
		if downloadURL == "" {
			downloadURL = m.directAssetURL(source, version, platform)
		}
		return version, channel, downloadURL, false, nil
	}
	return "", "", "", false, fault.New("INVALID_INPUT", "不支持的下载源")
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
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra - rb
	}
	return -compareDottedVersions(a.Version, b.Version)
}

func compareDottedVersions(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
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
	if isForbiddenHostname(strings.ToLower(u.Hostname())) {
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
