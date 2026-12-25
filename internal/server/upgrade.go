package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hostlens/internal/node"
	"hostlens/internal/release"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

// normalizeGOOS maps either a Go GOOS ("linux", "darwin") or a human-readable
// OS distro string (e.g. "Debian GNU/Linux 12 (bookworm)", "Ubuntu 24.04.4 LTS")
// to a canonical GOOS value.
func normalizeGOOS(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return ""
	case "linux", "darwin":
		return s
	}
	if strings.Contains(s, "darwin") || strings.Contains(s, "macos") || strings.Contains(s, "mac os") {
		return "darwin"
	}
	if strings.Contains(s, "windows") {
		return "windows"
	}
	return "linux"
}

func normalizeGOARCH(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return s
	}
}

const upgradeSuccessTTL = 15 * time.Second

type binaryHashEntry struct {
	modTime int64
	size    int64
	sha256  string
}

type upgradeManager struct {
	mu     sync.RWMutex
	states map[string]*node.UpgradeStatus

	hashMu    sync.RWMutex
	hashCache map[string]binaryHashEntry
}

func newUpgradeManager() *upgradeManager {
	return &upgradeManager{
		states:    make(map[string]*node.UpgradeStatus),
		hashCache: make(map[string]binaryHashEntry),
	}
}

func (m *upgradeManager) get(nodeID string) *node.UpgradeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st, ok := m.states[nodeID]
	if !ok || st == nil {
		return nil
	}
	cp := *st
	return &cp
}

func (m *upgradeManager) delete(nodeID string) {
	m.mu.Lock()
	delete(m.states, nodeID)
	m.mu.Unlock()
}

func (m *upgradeManager) fileSHA256(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	modTime := info.ModTime().UnixNano()
	size := info.Size()

	m.hashMu.RLock()
	if ent, ok := m.hashCache[path]; ok && ent.modTime == modTime && ent.size == size {
		m.hashMu.RUnlock()
		return ent.sha256, nil
	}
	m.hashMu.RUnlock()

	sum, err := tunnel.FileSHA256(path)
	if err != nil {
		return "", err
	}
	m.hashMu.Lock()
	m.hashCache[path] = binaryHashEntry{modTime: modTime, size: size, sha256: sum}
	m.hashMu.Unlock()
	return sum, nil
}

func (m *upgradeManager) onNodeHello(nodeID string, hp tunnel.HelloPayload) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, ok := m.states[nodeID]
	if !ok || st == nil {
		return
	}
	if st.State != "restarting" && st.State != "downloading" {
		return
	}

	now := time.Now().Format(time.RFC3339)
	versionOK := st.TargetVersion == "" || hp.Version == st.TargetVersion
	hashOK := st.TargetSHA256 == "" || hp.BinarySHA256 == st.TargetSHA256

	if versionOK && hashOK {
		st.State = "success"
		st.Message = fmt.Sprintf("已更新至 v%s", hp.Version)
		st.UpdatedAt = now
		log.Printf("[upgrade] node %s reconnected with new version v%s", nodeID, hp.Version)
		time.AfterFunc(upgradeSuccessTTL, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if cur, exists := m.states[nodeID]; exists && cur != nil && cur.State == "success" && cur.UpdatedAt == now {
				delete(m.states, nodeID)
			}
		})
	} else {
		st.State = "failed"
		st.Message = fmt.Sprintf("节点重连后仍运行旧构建 (v%s)", hp.Version)
		st.UpdatedAt = now
		log.Printf("[upgrade] node %s reconnected with mismatched version/hash (got v%s, sha=%s)", nodeID, hp.Version, hp.BinarySHA256)
	}
}

func (s *Server) signedRelease() (release.Proof, release.Manifest, error) {
	proof, err := release.Read(s.cfg.BinariesDir)
	if err != nil {
		return proof, release.Manifest{}, err
	}
	m, err := proof.Verify(s.cfg.ReleaseKeys, version.Version, version.Version)
	return proof, m, err
}

func (s *Server) resolveAgentBinary(goos, goarch string) (string, string, error) {
	if err := node.ValidateOSArch(goos, goarch); err != nil {
		return "", "", err
	}
	_, m, err := s.signedRelease()
	if err != nil {
		return "", "", err
	}
	name := "hostlens-" + goos + "-" + goarch
	path := filepath.Join(s.cfg.BinariesDir, name)
	asset, ok := m.Assets[name]
	if !ok {
		return "", "", fmt.Errorf("platform unavailable")
	}
	digest, err := s.upgrades.fileSHA256(path)
	if err != nil {
		return "", "", err
	}
	if digest != asset.SHA256 {
		return "", "", fmt.Errorf("签名清单与程序不匹配")
	}
	return path, digest, nil
}

func (s *Server) enrichNodeView(v *node.NodeView) {
	if v == nil || v.IsLocal {
		return
	}

	var targetSHA string
	var binErr error
	goos := normalizeGOOS(v.OS)
	goarch := normalizeGOARCH(v.Arch)
	if goos != "" && goarch != "" {
		_, targetSHA, binErr = s.resolveAgentBinary(goos, goarch)
	}

	versionDiff := v.AgentVersion != "" && v.AgentVersion != version.Version
	hashDiff := targetSHA != "" && v.BinarySHA256 != "" && v.BinarySHA256 != targetSHA

	if version.CompareSemVer(version.Version, v.AgentVersion) < 0 {
		v.UpdateUnavailableReason = "不允许降级"
	} else if versionDiff || hashDiff {
		if binErr != nil {
			v.UpdateAvailable = false
			v.UpdateUnavailableReason = fmt.Sprintf("缺少可信的 %s/%s 签名发布包", goos, goarch)
		} else {
			v.UpdateAvailable = true
			if versionDiff {
				v.UpdateReason = "version"
			} else {
				v.UpdateReason = "build"
			}
		}
	}

	if st := s.upgrades.get(v.ID); st != nil {
		// Hide stale "success" state if Hub has since moved to an even newer build
		if st.State == "success" && v.UpdateAvailable {
			return
		}
		v.Upgrade = st
	}
}

func (s *Server) startNodeUpgrade(nodeID string) (*node.UpgradeStatus, int, error) {
	view, ok := s.nodes.GetView(nodeID)
	if !ok {
		return nil, http.StatusNotFound, node.ErrNotFound
	}
	if view.IsLocal {
		return nil, http.StatusBadRequest, node.ErrIsLocal
	}
	if !view.Online {
		return nil, http.StatusConflict, fmt.Errorf("节点「%s」当前离线，无法远程更新", view.Name)
	}
	if !view.SupportsSelfUpgrade {
		return nil, http.StatusBadRequest, fmt.Errorf("节点「%s」当前 Agent 版本 (v%s) 暂不支持远程自更新，请先手动执行一次安装脚本升级", view.Name, view.AgentVersion)
	}

	goos := normalizeGOOS(view.OS)
	goarch := normalizeGOARCH(view.Arch)
	if goos == "" {
		goos = "linux"
	}
	if goarch == "" {
		goarch = "amd64"
	}
	if version.CompareSemVer(version.Version, view.AgentVersion) < 0 {
		return nil, 409, fmt.Errorf("不允许降级")
	}
	_, targetSHA, err := s.resolveAgentBinary(goos, goarch)
	if err != nil {
		return nil, http.StatusNotFound, err
	}

	now := time.Now().Format(time.RFC3339)
	s.upgrades.mu.Lock()
	if cur, exists := s.upgrades.states[nodeID]; exists && (cur.State == "downloading" || cur.State == "restarting") {
		s.upgrades.mu.Unlock()
		return nil, http.StatusConflict, fmt.Errorf("节点「%s」正在更新中", view.Name)
	}
	st := &node.UpgradeStatus{
		State:         "downloading",
		TargetVersion: version.Version,
		TargetSHA256:  targetSHA,
		Message:       fmt.Sprintf("正在下载并校验 v%s...", version.Version),
		StartedAt:     now,
		UpdatedAt:     now,
	}
	s.upgrades.states[nodeID] = st
	cp := *st
	s.upgrades.mu.Unlock()

	go s.runNodeUpgrade(nodeID, now, version.Version, targetSHA)
	return &cp, http.StatusAccepted, nil
}

func (s *Server) runNodeUpgrade(nodeID, startedAt, targetVersion, targetSHA string) {
	// Leave time for verification, the smoke test and delivery of the Agent's error.
	ctx, cancel := context.WithTimeout(context.Background(), tunnel.UpgradeDownloadTimeout+time.Minute)
	defer cancel()

	var res tunnel.AgentUpgradeResult
	proof, _, err := s.signedRelease()
	if err == nil {
		err = s.hub.Request(ctx, nodeID, tunnel.MethodAgentUpgrade, tunnel.AgentUpgradeParams{
			TargetVersion:  targetVersion,
			ExpectedSHA256: targetSHA, Proof: proof,
		}, &res)
	}

	now := time.Now().Format(time.RFC3339)
	if err != nil {
		s.upgrades.mu.Lock()
		if cur, ok := s.upgrades.states[nodeID]; ok && cur.StartedAt == startedAt && cur.State == "downloading" {
			cur.State = "failed"
			cur.Message = err.Error()
			if errors.Is(err, context.DeadlineExceeded) {
				cur.Message = "等待 Agent 升级结果超时，请检查目标机 hostlens-agent 日志及到 Hub 的网络"
			}
			cur.UpdatedAt = now
		}
		s.upgrades.mu.Unlock()
		s.nodeEvent("agent_upgrade_failed", nodeID, "")
		log.Printf("[upgrade] node %s upgrade RPC failed: %v", nodeID, err)
		return
	}

	s.upgrades.mu.Lock()
	if cur, ok := s.upgrades.states[nodeID]; ok && cur.StartedAt == startedAt && cur.State == "downloading" {
		cur.State = "restarting"
		cur.Message = fmt.Sprintf("二进制校验通过，等待 Agent 重启连回 v%s...", targetVersion)
		cur.UpdatedAt = now
	}
	s.upgrades.mu.Unlock()
	log.Printf("[upgrade] node %s binary swapped, waiting for reconnect...", nodeID)

	// Watch for reconnect timeout (60s)
	time.AfterFunc(60*time.Second, func() {
		s.upgrades.mu.Lock()
		defer s.upgrades.mu.Unlock()
		if cur, ok := s.upgrades.states[nodeID]; ok && cur.StartedAt == startedAt && cur.State == "restarting" {
			cur.State = "failed"
			cur.Message = "等待 Agent 重连超时（60s），请检查目标机 systemctl status hostlens-agent"
			cur.UpdatedAt = time.Now().Format(time.RFC3339)
			log.Printf("[upgrade] node %s reconnect timed out after upgrade", nodeID)
		}
	})
}

func (s *Server) handleUpgradeNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st, status, err := s.startNodeUpgrade(id)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, status, map[string]any{
		"node_id": id,
		"upgrade": st,
	})
}

func (s *Server) handleUpgradeAllNodes(w http.ResponseWriter, r *http.Request) {
	requested := map[string]bool{}
	for _, id := range r.URL.Query()["id"] {
		requested[id] = true
	}
	views := s.nodes.ListViews()
	started := make([]string, 0)
	skipped := make([]map[string]string, 0)

	for i := range views {
		v := &views[i]
		if !requested[v.ID] {
			continue
		}
		s.enrichNodeView(v)
		if v.IsLocal || !v.Online || !v.UpdateAvailable {
			continue
		}
		if !v.SupportsSelfUpgrade {
			skipped = append(skipped, map[string]string{
				"node_id": v.ID,
				"name":    v.Name,
				"reason":  "当前 Agent 版本暂不支持远程自更新，需先手动升级一次",
			})
			continue
		}
		if _, _, err := s.startNodeUpgrade(v.ID); err != nil {
			skipped = append(skipped, map[string]string{
				"node_id": v.ID,
				"name":    v.Name,
				"reason":  err.Error(),
			})
			continue
		}
		started = append(started, v.ID)
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"started": started,
		"skipped": skipped,
	})
}
