package server

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/release"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

const (
	hubReleaseCacheTTL = 30 * time.Minute
	defaultGitHubAPI   = "https://api.github.com"
)

type ghReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type ghRelease struct {
	TagName     string           `json:"tag_name"`
	Name        string           `json:"name"`
	Body        string           `json:"body"`
	HTMLURL     string           `json:"html_url"`
	PublishedAt string           `json:"published_at"`
	Draft       bool             `json:"draft"`
	Prerelease  bool             `json:"prerelease"`
	Assets      []ghReleaseAsset `json:"assets"`
}

type HubReleaseInfo struct {
	CurrentVersion   string              `json:"current_version"`
	CurrentCommit    string              `json:"current_commit"`
	CurrentBuildTime string              `json:"current_build_time"`
	Repo             string              `json:"repo"`
	LatestVersion    string              `json:"latest_version,omitempty"`
	TagName          string              `json:"tag_name,omitempty"`
	ReleaseName      string              `json:"release_name,omitempty"`
	ReleaseNotes     string              `json:"release_notes,omitempty"`
	ReleaseURL       string              `json:"release_url,omitempty"`
	PublishedAt      string              `json:"published_at,omitempty"`
	UpdateAvailable  bool                `json:"update_available"`
	CheckedAt        string              `json:"checked_at,omitempty"`
	CheckError       string              `json:"check_error,omitempty"`
	Upgrade          *node.UpgradeStatus `json:"upgrade,omitempty"`
}

type hubReleaseManager struct {
	mu          sync.RWMutex
	apiBaseURL  string
	apiClient   *http.Client
	dlClient    *http.Client
	selfExePath func() (string, error)

	cached   *ghRelease
	cachedAt time.Time
	lastErr  string
	upgrade  *node.UpgradeStatus
}

func releaseRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 5 {
		return http.ErrUseLastResponse
	}
	if len(via) > 0 && req.URL.Host != via[0].URL.Host {
		req.Header.Del("Authorization")
	}
	return nil
}
func newHubReleaseManager() *hubReleaseManager {
	return &hubReleaseManager{
		apiBaseURL:  defaultGitHubAPI,
		apiClient:   &http.Client{Timeout: 15 * time.Second, CheckRedirect: releaseRedirect},
		dlClient:    &http.Client{Timeout: 5 * time.Minute, CheckRedirect: releaseRedirect},
		selfExePath: tunnel.SelfBinaryPath,
	}
}

func (m *hubReleaseManager) getUpgradeStatus() *node.UpgradeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.upgrade == nil {
		return nil
	}
	cp := *m.upgrade
	return &cp
}

func (m *hubReleaseManager) buildInfo(repo string, rel *ghRelease, checkedAt time.Time, checkErr string) HubReleaseInfo {
	info := HubReleaseInfo{
		CurrentVersion:   version.Version,
		CurrentCommit:    version.Commit,
		CurrentBuildTime: version.BuildTime,
		Repo:             repo,
		CheckError:       checkErr,
		Upgrade:          m.getUpgradeStatus(),
	}
	if !checkedAt.IsZero() {
		info.CheckedAt = checkedAt.Format(time.RFC3339)
	}
	if rel != nil {
		latestVer := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
		info.LatestVersion = latestVer
		info.TagName = rel.TagName
		info.ReleaseName = rel.Name
		info.ReleaseNotes = rel.Body
		info.ReleaseURL = rel.HTMLURL
		info.PublishedAt = rel.PublishedAt
		info.UpdateAvailable = version.IsNewer(latestVer, version.Version)
	}
	return info
}

func (m *hubReleaseManager) fetchRelease(ctx context.Context, cfg config.ReleaseConfig, tag string) (*ghRelease, error) {
	repo := cfg.EffectiveRepo()
	base := strings.TrimRight(m.apiBaseURL, "/")
	var endpoint string
	if strings.TrimSpace(tag) != "" {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, repo, strings.TrimSpace(tag))
	} else {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/latest", base, repo)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "HostLens/"+version.Version)
	if tok := cfg.EffectiveGitHubToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := m.apiClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub Releases 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("仓库 %s 暂无已发布的 Release", repo)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("GitHub API 返回 HTTP %d: %s", resp.StatusCode, msg)
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析 Release 响应失败: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return nil, fmt.Errorf("Release 响应缺少 tag_name")
	}
	return &rel, nil
}

func (m *hubReleaseManager) checkLatest(ctx context.Context, cfg config.ReleaseConfig, force bool) HubReleaseInfo {
	repo := cfg.EffectiveRepo()

	if !force {
		m.mu.RLock()
		if m.cached != nil && time.Since(m.cachedAt) < hubReleaseCacheTTL {
			rel := m.cached
			at := m.cachedAt
			errStr := m.lastErr
			m.mu.RUnlock()
			return m.buildInfo(repo, rel, at, errStr)
		}
		m.mu.RUnlock()
	}

	rel, err := m.fetchRelease(ctx, cfg, "")
	now := time.Now()

	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
		cachedRel := m.cached
		cachedAt := m.cachedAt
		if cachedAt.IsZero() {
			cachedAt = now
		}
		m.mu.Unlock()
		return m.buildInfo(repo, cachedRel, cachedAt, err.Error())
	}
	m.cached = rel
	m.cachedAt = now
	m.lastErr = ""
	m.mu.Unlock()

	return m.buildInfo(repo, rel, now, "")
}

func applyDownloadProxy(rawURL, proxyURL string) string {
	p := strings.TrimRight(strings.TrimSpace(proxyURL), "/")
	if p == "" {
		return rawURL
	}
	return p + "/" + strings.TrimLeft(rawURL, "/")
}

func parseChecksums(r io.Reader) map[string]string {
	sums := make(map[string]string)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		name = filepath.Base(name)
		if len(hash) == 64 && name != "" {
			sums[name] = hash
		}
	}
	return sums
}

func (m *hubReleaseManager) downloadToTemp(
	ctx context.Context,
	cfg config.ReleaseConfig,
	rawURL, destDir, expectedSHA string,
) (string, string, error) {
	dlURL := applyDownloadProxy(rawURL, cfg.EffectiveProxyURL())
	if !strings.HasPrefix(dlURL, "https://") {
		return "", "", fmt.Errorf("HTTPS release URL required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "HostLens/"+version.Version)
	if tok := cfg.EffectiveGitHubToken(); tok != "" && cfg.EffectiveProxyURL() == "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := m.dlClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", "", fmt.Errorf("下载返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建目录 %s 失败: %w", destDir, err)
	}

	tmp, err := os.CreateTemp(destDir, ".hostlens-release-*.tmp")
	if err != nil {
		return "", "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, release.MaxSize+1))
	closeErr := tmp.Close()
	if err != nil {
		return "", "", fmt.Errorf("写入文件失败: %w", err)
	}
	if closeErr != nil {
		return "", "", fmt.Errorf("关闭文件失败: %w", closeErr)
	}
	if written > release.MaxSize {
		return "", "", fmt.Errorf("发布包超过大小限制")
	}
	if written == 0 {
		return "", "", fmt.Errorf("下载的文件为空")
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if exp := strings.ToLower(strings.TrimSpace(expectedSHA)); exp != "" && actualSHA != exp {
		return "", "", fmt.Errorf("SHA256 校验失败: 期望 %s，实际 %s", exp, actualSHA)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", "", err
	}

	cleanup = false
	return tmpPath, actualSHA, nil
}

func (m *hubReleaseManager) fetchMetadata(ctx context.Context, cfg config.ReleaseConfig, rawURL string) ([]byte, error) {
	dlURL := applyDownloadProxy(rawURL, cfg.EffectiveProxyURL())
	if !strings.HasPrefix(dlURL, "https://") {
		return nil, fmt.Errorf("HTTPS release URL required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "HostLens/"+version.Version)
	if tok := cfg.EffectiveGitHubToken(); tok != "" && cfg.EffectiveProxyURL() == "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := m.apiClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载签名清单 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载签名清单 返回 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16385))
}

func copyFileWithMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".hostlens-copy-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) handleHubRelease(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	info := s.hubReleases.checkLatest(r.Context(), s.cfg.Release, force)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleHubUpgrade(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tag string `json:"tag"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req)
	}

	s.hubReleases.mu.Lock()
	if s.hubReleases.upgrade != nil && (s.hubReleases.upgrade.State == "downloading" || s.hubReleases.upgrade.State == "restarting") {
		cp := *s.hubReleases.upgrade
		s.hubReleases.mu.Unlock()
		writeError(w, http.StatusConflict, fmt.Sprintf("Hub 正在更新中 (%s)", cp.Message))
		return
	}

	now := time.Now().Format(time.RFC3339)
	targetLabel := strings.TrimPrefix(strings.TrimSpace(req.Tag), "v")
	if targetLabel == "" && s.hubReleases.cached != nil {
		targetLabel = strings.TrimPrefix(strings.TrimSpace(s.hubReleases.cached.TagName), "v")
	}
	msg := "正在获取最新 Release 信息..."
	if targetLabel != "" {
		msg = fmt.Sprintf("正在下载并校验 Hub v%s...", targetLabel)
	}
	st := &node.UpgradeStatus{
		State:         "downloading",
		TargetVersion: targetLabel,
		Message:       msg,
		StartedAt:     now,
		UpdatedAt:     now,
	}
	s.hubReleases.upgrade = st
	cp := *st
	s.hubReleases.mu.Unlock()

	go s.runHubUpgrade(now, strings.TrimSpace(req.Tag))

	writeJSON(w, http.StatusAccepted, map[string]any{
		"upgrade": cp,
	})
}

func (s *Server) setHubUpgradeFailed(startedAt, errMsg string) {
	s.hubReleases.mu.Lock()
	defer s.hubReleases.mu.Unlock()
	if s.hubReleases.upgrade != nil && s.hubReleases.upgrade.StartedAt == startedAt {
		s.hubReleases.upgrade.State = "failed"
		s.hubReleases.upgrade.Message = errMsg
		s.hubReleases.upgrade.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	s.nodeEvent("hub_upgrade_failed", s.cfg.LocalNode.ID, "")
	log.Printf("[hub-upgrade] failed: %s", errMsg)
}

func (s *Server) setHubUpgradeMessage(startedAt, targetVersion, msg string) {
	s.hubReleases.mu.Lock()
	defer s.hubReleases.mu.Unlock()
	if s.hubReleases.upgrade != nil && s.hubReleases.upgrade.StartedAt == startedAt {
		if targetVersion != "" {
			s.hubReleases.upgrade.TargetVersion = targetVersion
		}
		s.hubReleases.upgrade.Message = msg
		s.hubReleases.upgrade.UpdatedAt = time.Now().Format(time.RFC3339)
	}
}

func (s *Server) runHubUpgrade(startedAt, requestedTag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	rel, err := s.hubReleases.fetchRelease(ctx, s.cfg.Release, requestedTag)
	if err != nil {
		s.setHubUpgradeFailed(startedAt, err.Error())
		return
	}
	targetVer := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	s.setHubUpgradeMessage(startedAt, targetVer, fmt.Sprintf("正在校验 Release v%s 资产列表...", targetVer))

	assets := make(map[string]ghReleaseAsset, len(rel.Assets))
	for _, a := range rel.Assets {
		assets[a.Name] = a
	}

	selfAssetName := fmt.Sprintf("hostlens-%s-%s", runtime.GOOS, runtime.GOARCH)
	if _, ok := assets[selfAssetName]; !ok {
		s.setHubUpgradeFailed(startedAt, fmt.Sprintf("Release v%s 缺少当前平台二进制 %s", targetVer, selfAssetName))
		return
	}

	var proof release.Proof
	for name, dst := range map[string]*[]byte{"manifest.json": &proof.Data, "manifest.sig": &proof.Signature} {
		a, ok := assets[name]
		if !ok {
			s.setHubUpgradeFailed(startedAt, "缺少 "+name)
			return
		}
		*dst, err = s.hubReleases.fetchMetadata(ctx, s.cfg.Release, a.BrowserDownloadURL)
		if err != nil {
			s.setHubUpgradeFailed(startedAt, err.Error())
			return
		}
	}
	manifest, err := proof.Verify(s.cfg.ReleaseKeys, targetVer, version.Version)
	if err != nil {
		s.setHubUpgradeFailed(startedAt, err.Error())
		return
	}
	exePath, err := s.hubReleases.selfExePath()
	if err != nil {
		s.setHubUpgradeFailed(startedAt, fmt.Sprintf("定位 Hub 二进制路径失败: %v", err))
		return
	}

	// Determine which binaries to download: always current platform + amd64/arm64 for dist-bins
	wanted := []string{selfAssetName}
	if s.cfg.BinariesDir != "" {
		for _, archName := range []string{"hostlens-linux-amd64", "hostlens-linux-arm64"} {
			if archName == selfAssetName {
				continue
			}
			if _, ok := assets[archName]; ok {
				wanted = append(wanted, archName)
			}
		}
	}

	downloaded := make(map[string]string, len(wanted))
	defer func() {
		for _, p := range downloaded {
			if p != "" {
				_ = os.Remove(p)
			}
		}
	}()

	var selfSHA string
	for _, name := range wanted {
		asset := assets[name]
		s.setHubUpgradeMessage(startedAt, targetVer, fmt.Sprintf("正在下载并校验 %s (v%s)...", name, targetVer))
		destDir := filepath.Dir(exePath)
		if name != selfAssetName && s.cfg.BinariesDir != "" {
			destDir = s.cfg.BinariesDir
		}
		signed, ok := manifest.Assets[name]
		if !ok {
			s.setHubUpgradeFailed(startedAt, "签名清单缺少 "+name)
			return
		}
		tmpPath, sha, derr := s.hubReleases.downloadToTemp(ctx, s.cfg.Release, asset.BrowserDownloadURL, destDir, signed.SHA256)
		if derr != nil {
			s.setHubUpgradeFailed(startedAt, fmt.Sprintf("下载 %s 失败: %v", name, derr))
			return
		}
		downloaded[name] = tmpPath
		if err := manifest.Check(name, tmpPath); err != nil {
			s.setHubUpgradeFailed(startedAt, err.Error())
			return
		}
		if name == selfAssetName {
			selfSHA = sha
		}
	}

	// Smoke-test the new Hub binary before replacing anything
	s.setHubUpgradeMessage(startedAt, targetVer, fmt.Sprintf("正在校验新二进制 v%s...", targetVer))
	smokeCtx, smokeCancel := context.WithTimeout(ctx, 10*time.Second)
	out, err := exec.CommandContext(smokeCtx, downloaded[selfAssetName], "-version").CombinedOutput()
	smokeCancel()
	if err != nil {
		s.setHubUpgradeFailed(startedAt, fmt.Sprintf("新二进制冒烟测试失败: %v (%s)", err, strings.TrimSpace(string(out))))
		return
	}
	if fields := strings.Fields(string(out)); len(fields) < 2 || fields[0] != "hostlens" || fields[1] != "v"+targetVer {
		s.setHubUpgradeFailed(startedAt, fmt.Sprintf("新二进制输出异常: %q", strings.TrimSpace(string(out))))
		return
	}

	// Update dist-bins/ atomically so Hub can immediately upgrade remote Agents
	if s.cfg.BinariesDir != "" {
		if err := os.MkdirAll(s.cfg.BinariesDir, 0o755); err != nil {
			s.setHubUpgradeFailed(startedAt, fmt.Sprintf("创建 binaries_dir 失败: %v", err))
			return
		}
		for name, tmpPath := range downloaded {
			dst := filepath.Join(s.cfg.BinariesDir, name)
			if name == selfAssetName {
				if err := copyFileWithMode(tmpPath, dst, 0o755); err != nil {
					s.setHubUpgradeFailed(startedAt, fmt.Sprintf("更新 %s 失败: %v", dst, err))
					return
				}
			} else {
				if err := os.Rename(tmpPath, dst); err != nil {
					s.setHubUpgradeFailed(startedAt, fmt.Sprintf("更新 %s 失败: %v", dst, err))
					return
				}
				downloaded[name] = ""
			}
		}
		if err := proof.Save(s.cfg.BinariesDir); err != nil {
			s.setHubUpgradeFailed(startedAt, err.Error())
			return
		}
	}

	// Backup current Hub binary and atomically swap
	if _, statErr := os.Stat(exePath); statErr == nil {
		if err := copyFileWithMode(exePath, exePath+".bak", 0o755); err != nil {
			s.setHubUpgradeFailed(startedAt, fmt.Sprintf("备份当前二进制失败: %v", err))
			return
		}
	}
	if err := os.Rename(downloaded[selfAssetName], exePath); err != nil {
		s.setHubUpgradeFailed(startedAt, fmt.Sprintf("替换 Hub 二进制失败: %v", err))
		return
	}
	downloaded[selfAssetName] = ""

	s.hubReleases.mu.Lock()
	if s.hubReleases.upgrade != nil && s.hubReleases.upgrade.StartedAt == startedAt {
		s.hubReleases.upgrade.State = "restarting"
		s.hubReleases.upgrade.TargetVersion = targetVer
		s.hubReleases.upgrade.TargetSHA256 = selfSHA
		s.hubReleases.upgrade.Message = fmt.Sprintf("二进制校验通过，正在重启 Hub 至 v%s...", targetVer)
		s.hubReleases.upgrade.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	s.hubReleases.mu.Unlock()

	log.Printf("[hub-upgrade] binary swapped to v%s (sha=%s), triggering self-restart", targetVer, selfSHA)
	s.triggerSelfRestart()
}
