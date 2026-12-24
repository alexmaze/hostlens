package node

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"hostlens/internal/collector"
	"hostlens/internal/meta"
)

var (
	ErrNotFound = errors.New("node not found")
	ErrConflict = errors.New("node id already exists")
	ErrIsLocal  = errors.New("cannot perform this action on local node")
	idSanitizer = regexp.MustCompile(`[^a-z0-9-]+`)
)

type NodeRecord struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Group             string   `json:"group"`
	Tags              []string `json:"tags"`
	Note              string   `json:"note"`
	EnrollmentHash    string   `json:"enrollment_hash,omitempty"`
	EnrollmentExpires int64    `json:"enrollment_expires,omitempty"`
	RotatedAt         string   `json:"rotated_at,omitempty"`
	TokenHash         string   `json:"token_hash,omitempty"`
	IsLocal           bool     `json:"is_local"`
	AgentVersion      string   `json:"agent_version,omitempty"`
	BinarySHA256      string   `json:"binary_sha256,omitempty"`
	Capabilities      []string `json:"capabilities,omitempty"`
	OS                string   `json:"os,omitempty"`
	Arch              string   `json:"arch,omitempty"`
	Hostname          string   `json:"hostname,omitempty"`
	CreatedAt         string   `json:"created_at"`
	LastSeenAt        string   `json:"last_seen_at,omitempty"`
}

type NodeCounts struct {
	Projects          int `json:"projects"`
	Domains           int `json:"domains"`
	Containers        int `json:"containers"`
	RunningContainers int `json:"running_containers"`
}

type UpgradeStatus struct {
	State         string `json:"state"`
	TargetVersion string `json:"target_version,omitempty"`
	TargetSHA256  string `json:"target_sha256,omitempty"`
	Message       string `json:"message,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

type NodeView struct {
	RotatedAt               string              `json:"rotated_at,omitempty"`
	Enrolled                bool                `json:"enrolled"`
	ID                      string              `json:"id"`
	Name                    string              `json:"name"`
	Group                   string              `json:"group"`
	Tags                    []string            `json:"tags"`
	Note                    string              `json:"note"`
	IsLocal                 bool                `json:"is_local"`
	Online                  bool                `json:"online"`
	AgentVersion            string              `json:"agent_version,omitempty"`
	BinarySHA256            string              `json:"binary_sha256,omitempty"`
	Capabilities            []string            `json:"capabilities,omitempty"`
	SupportsSelfUpgrade     bool                `json:"supports_self_upgrade"`
	SupportsConfigManage    bool                `json:"supports_config_manage"`
	SupportsFileManager     bool                `json:"supports_file_manager"`
	UpdateAvailable         bool                `json:"update_available"`
	UpdateReason            string              `json:"update_reason,omitempty"`
	UpdateUnavailableReason string              `json:"update_unavailable_reason,omitempty"`
	Upgrade                 *UpgradeStatus      `json:"upgrade,omitempty"`
	OS                      string              `json:"os,omitempty"`
	Arch                    string              `json:"arch,omitempty"`
	Hostname                string              `json:"hostname,omitempty"`
	CreatedAt               string              `json:"created_at"`
	LastSeenAt              string              `json:"last_seen_at,omitempty"`
	LastSnapshotAt          string              `json:"last_snapshot_at,omitempty"`
	Host                    *collector.HostInfo `json:"host,omitempty"`
	Counts                  NodeCounts          `json:"counts"`
}

type HelloMeta struct {
	AgentVersion string
	BinarySHA256 string
	Capabilities []string
	OS           string
	Arch         string
	Hostname     string
}

type CreateNodeReq struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Group string   `json:"group"`
	Tags  []string `json:"tags"`
	Note  string   `json:"note"`
}

type UpdateNodeReq struct {
	Name  *string   `json:"name"`
	Group *string   `json:"group"`
	Tags  *[]string `json:"tags"`
	Note  *string   `json:"note"`
}

type nodeDiskCache struct {
	Host           *collector.HostInfo `json:"host,omitempty"`
	Snapshot       *collector.Snapshot `json:"snapshot,omitempty"`
	LastSnapshotAt string              `json:"last_snapshot_at,omitempty"`
}

type Store struct {
	dataDir string
	mu      sync.RWMutex
	nodes   map[string]*NodeRecord
	online  map[string]bool
	cache   map[string]*nodeDiskCache
	saveWG  sync.WaitGroup
}

// Wait blocks until all in-flight asynchronous snapshot cache writes finish.
func (s *Store) Wait() {
	s.saveWG.Wait()
}

func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "snapshots"), 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dataDir: dataDir,
		nodes:   make(map[string]*NodeRecord),
		online:  make(map[string]bool),
		cache:   make(map[string]*nodeDiskCache),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) nodesPath() string {
	return filepath.Join(s.dataDir, "nodes.json")
}

func (s *Store) snapshotPath(nodeID string) string {
	return filepath.Join(s.dataDir, "snapshots", nodeID+".json")
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.nodesPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var list []*NodeRecord
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	for _, rec := range list {
		if rec.Tags == nil {
			rec.Tags = []string{}
		}
		s.nodes[rec.ID] = rec
		// Load persisted snapshot cache if present
		if cRaw, err := os.ReadFile(s.snapshotPath(rec.ID)); err == nil && len(cRaw) > 0 {
			if err := os.Chmod(s.snapshotPath(rec.ID), 0600); err != nil {
				return err
			}
			var dc nodeDiskCache
			if json.Unmarshal(cRaw, &dc) == nil {
				s.cache[rec.ID] = &dc
			}
		}
	}
	return nil
}

func (s *Store) saveNodesLocked() error {
	list := make([]*NodeRecord, 0, len(s.nodes))
	for _, n := range s.nodes {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].IsLocal != list[j].IsLocal {
			return list[i].IsLocal
		}
		return list[i].CreatedAt < list[j].CreatedAt
	})
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	p := s.nodesPath()
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (s *Store) saveCacheAsync(nodeID string, dc nodeDiskCache) {
	p := s.snapshotPath(nodeID)
	raw, err := json.Marshal(dc)
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

func (s *Store) EnsureLocalNode(id, name, group, version, osName, arch, hostname string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().Format(time.RFC3339)
	if existing, ok := s.nodes[id]; ok {
		existing.IsLocal = true
		existing.AgentVersion = version
		existing.OS = osName
		existing.Arch = arch
		existing.Hostname = hostname
		existing.LastSeenAt = now
		s.online[id] = true
		return s.saveNodesLocked()
	}

	s.nodes[id] = &NodeRecord{
		ID:           id,
		Name:         name,
		Group:        group,
		Tags:         []string{},
		IsLocal:      true,
		AgentVersion: version,
		OS:           osName,
		Arch:         arch,
		Hostname:     hostname,
		CreatedAt:    now,
		LastSeenAt:   now,
	}
	s.online[id] = true
	return s.saveNodesLocked()
}

func (s *Store) Create(req CreateNodeReq) (NodeRecord, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return NodeRecord{}, "", errors.New("node name is required")
	}

	id := sanitizeID(req.ID)
	if id == "" {
		id = sanitizeID(name)
	}
	if id == "" || id == "all" || id == "local" {
		id = "node-" + randomHex(4)
	}
	if _, exists := s.nodes[id]; exists {
		if strings.TrimSpace(req.ID) != "" {
			return NodeRecord{}, "", ErrConflict
		}
		id = id + "-" + randomHex(2)
	}

	group := strings.TrimSpace(req.Group)
	if group == "" {
		group = "default"
	}
	tags := req.Tags
	if tags == nil {
		tags = []string{}
	}

	rec := &NodeRecord{
		ID:    id,
		Name:  name,
		Group: group,
		Tags:  tags,
		Note:  strings.TrimSpace(req.Note),

		IsLocal:   false,
		CreatedAt: time.Now().Format(time.RFC3339),
	}
	rawToken := rec.issueEnrollment()
	s.nodes[id] = rec
	if err := s.saveNodesLocked(); err != nil {
		delete(s.nodes, id)
		return NodeRecord{}, "", err
	}
	return *rec, rawToken, nil
}

func (s *Store) Update(id string, req UpdateNodeReq) (NodeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.nodes[id]
	if !ok {
		return NodeRecord{}, ErrNotFound
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		rec.Name = strings.TrimSpace(*req.Name)
	}
	if req.Group != nil {
		g := strings.TrimSpace(*req.Group)
		if g == "" {
			g = "default"
		}
		rec.Group = g
	}
	if req.Tags != nil {
		rec.Tags = *req.Tags
	}
	if req.Note != nil {
		rec.Note = strings.TrimSpace(*req.Note)
	}
	if err := s.saveNodesLocked(); err != nil {
		return NodeRecord{}, err
	}
	return *rec, nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.nodes[id]
	if !ok {
		return ErrNotFound
	}
	if rec.IsLocal {
		return ErrIsLocal
	}
	delete(s.nodes, id)
	if err := s.saveNodesLocked(); err != nil {
		s.nodes[id] = rec
		return err
	}
	delete(s.online, id)
	delete(s.cache, id)
	_ = os.Remove(s.snapshotPath(id))
	return nil
}

func (s *Store) Get(id string) (NodeRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.nodes[id]
	if !ok {
		return NodeRecord{}, false
	}
	return *rec, true
}

func (s *Store) FindByToken(rawToken string) (NodeRecord, bool) {
	if rawToken == "" {
		return NodeRecord{}, false
	}
	target := []byte(hashToken(rawToken))

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.nodes {
		if rec.IsLocal || rec.TokenHash == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(rec.TokenHash), target) == 1 {
			return *rec, true
		}
	}
	return NodeRecord{}, false
}

func (s *Store) SetOnline(id string, online bool, hello *HelloMeta) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.nodes[id]
	if !ok {
		return
	}
	s.online[id] = online
	now := time.Now().Format(time.RFC3339)
	rec.LastSeenAt = now
	if hello != nil {
		if hello.AgentVersion != "" {
			rec.AgentVersion = hello.AgentVersion
		}
		rec.BinarySHA256 = hello.BinarySHA256
		if hello.Capabilities != nil {
			caps := make([]string, len(hello.Capabilities))
			copy(caps, hello.Capabilities)
			rec.Capabilities = caps
		} else {
			rec.Capabilities = nil
		}
		if hello.OS != "" {
			rec.OS = hello.OS
		}
		if hello.Arch != "" {
			rec.Arch = hello.Arch
		}
		if hello.Hostname != "" {
			rec.Hostname = hello.Hostname
		}
	}
	_ = s.saveNodesLocked()
}

func (s *Store) IsOnline(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.online[id]
}

// TouchLastSeen updates LastSeenAt in memory (no disk write) on WebSocket Pong keepalive.
func (s *Store) TouchLastSeen(id string) {
	s.mu.Lock()
	if rec, ok := s.nodes[id]; ok {
		rec.LastSeenAt = time.Now().Format(time.RFC3339)
	}
	s.mu.Unlock()
}

func (s *Store) UpdateHost(id string, info collector.HostInfo) {
	s.mu.Lock()
	rec, ok := s.nodes[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	rec.LastSeenAt = time.Now().Format(time.RFC3339)
	if info.Hostname != "" {
		rec.Hostname = info.Hostname
	}
	if info.OS != "" {
		rec.OS = info.OS
	}
	if info.Arch != "" {
		rec.Arch = info.Arch
	}
	dc := s.cache[id]
	if dc == nil {
		dc = &nodeDiskCache{}
		s.cache[id] = dc
	}
	cp := info
	dc.Host = &cp
	s.mu.Unlock()
}

func (s *Store) UpdateSnapshot(id string, snap collector.Snapshot) {
	s.mu.Lock()
	rec, ok := s.nodes[id]
	if !ok {
		s.mu.Unlock()
		return
	}
	now := time.Now().Format(time.RFC3339)
	rec.LastSeenAt = now
	dc := s.cache[id]
	if dc == nil {
		dc = &nodeDiskCache{}
		s.cache[id] = dc
	}
	cp := snap
	dc.Snapshot = &cp
	dc.LastSnapshotAt = now
	diskCopy := *dc
	s.mu.Unlock()

	s.saveWG.Add(1)
	go func() {
		defer s.saveWG.Done()
		s.saveCacheAsync(id, diskCopy)
	}()
}

func (s *Store) GetCachedHost(id string) (*collector.HostInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dc := s.cache[id]
	if dc == nil || dc.Host == nil {
		return nil, false
	}
	cp := *dc.Host
	return &cp, true
}

func (s *Store) GetCachedSnapshot(id string) (*collector.Snapshot, string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dc := s.cache[id]
	if dc == nil || dc.Snapshot == nil {
		return nil, "", false
	}
	cp := *dc.Snapshot
	return &cp, dc.LastSnapshotAt, true
}

func hasCapability(caps []string, target string) bool {
	for _, c := range caps {
		if c == target {
			return true
		}
	}
	return false
}

func (s *Store) buildViewLocked(rec *NodeRecord) NodeView {
	caps := make([]string, len(rec.Capabilities))
	copy(caps, rec.Capabilities)
	v := NodeView{RotatedAt: rec.RotatedAt, Enrolled: rec.TokenHash != "",
		ID:                   rec.ID,
		Name:                 rec.Name,
		Group:                rec.Group,
		Tags:                 rec.Tags,
		Note:                 rec.Note,
		IsLocal:              rec.IsLocal,
		Online:               s.online[rec.ID],
		AgentVersion:         rec.AgentVersion,
		BinarySHA256:         rec.BinarySHA256,
		Capabilities:         caps,
		SupportsSelfUpgrade:  hasCapability(rec.Capabilities, "self_upgrade") && hasCapability(rec.Capabilities, "signed_upgrade_v1"),
		SupportsConfigManage: rec.IsLocal || (hasCapability(rec.Capabilities, "hostlens_config") && hasCapability(rec.Capabilities, "verified_tls_v1")),
		SupportsFileManager:  rec.IsLocal || (hasCapability(rec.Capabilities, "file_manager") && hasCapability(rec.Capabilities, "verified_tls_v1")),
		OS:                   rec.OS,
		Arch:                 rec.Arch,
		Hostname:             rec.Hostname,
		CreatedAt:            rec.CreatedAt,
		LastSeenAt:           rec.LastSeenAt,
	}
	if dc := s.cache[rec.ID]; dc != nil {
		v.LastSnapshotAt = dc.LastSnapshotAt
		if dc.Host != nil {
			cp := *dc.Host
			v.Host = &cp
		}
		if dc.Snapshot != nil {
			v.Counts.Projects = len(dc.Snapshot.Projects)
			v.Counts.Domains = len(dc.Snapshot.Domains)
			v.Counts.Containers = len(dc.Snapshot.Containers)
			for _, c := range dc.Snapshot.Containers {
				if c.State == "running" {
					v.Counts.RunningContainers++
				}
			}
		}
	}
	return v
}

func (s *Store) ListViews() []NodeView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	views := make([]NodeView, 0, len(s.nodes))
	for _, rec := range s.nodes {
		views = append(views, s.buildViewLocked(rec))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].IsLocal != views[j].IsLocal {
			return views[i].IsLocal
		}
		if views[i].Online != views[j].Online {
			return views[i].Online
		}
		if views[i].Group != views[j].Group {
			return views[i].Group < views[j].Group
		}
		return views[i].Name < views[j].Name
	})
	return views
}

func (s *Store) GetView(id string) (NodeView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.nodes[id]
	if !ok {
		return NodeView{}, false
	}
	return s.buildViewLocked(rec), true
}

// EnrichSnapshot tags snapshot items with node identity and overlays Hub-stored project metadata.
func EnrichSnapshot(snap collector.Snapshot, nodeID, nodeName string, metaStore *meta.Store) collector.Snapshot {
	nodeMeta := metaStore.AllForNode(nodeID)

	projects := make([]collector.ProjectSummary, len(snap.Projects))
	for i, p := range snap.Projects {
		p.NodeID = nodeID
		p.NodeName = nodeName
		if pm, ok := nodeMeta[p.ID]; ok {
			p.Meta = pm
		}
		if len(p.Domains) > 0 {
			doms := make([]collector.DomainRoute, len(p.Domains))
			for j, d := range p.Domains {
				d.NodeID = nodeID
				d.NodeName = nodeName
				doms[j] = d
			}
			p.Domains = doms
		}
		if len(p.Containers) > 0 {
			ctrs := make([]collector.ContainerInfo, len(p.Containers))
			for j, c := range p.Containers {
				c.NodeID = nodeID
				c.NodeName = nodeName
				ctrs[j] = c
			}
			p.Containers = ctrs
		}
		projects[i] = p
	}

	domains := make([]collector.DomainRoute, len(snap.Domains))
	for i, d := range snap.Domains {
		d.NodeID = nodeID
		d.NodeName = nodeName
		domains[i] = d
	}

	containers := make([]collector.ContainerInfo, len(snap.Containers))
	for i, c := range snap.Containers {
		c.NodeID = nodeID
		c.NodeName = nodeName
		containers[i] = c
	}

	return collector.Snapshot{
		Projects:     projects,
		Domains:      domains,
		Containers:   containers,
		AllowedFiles: snap.AllowedFiles,
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = idSanitizer.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 32 {
		s = s[:32]
	}
	return s
}

// ValidateOSArch checks os/arch strings for safe binary path lookup.
func ValidateOSArch(goos, goarch string) error {
	switch goos {
	case "linux", "darwin":
	default:
		return fmt.Errorf("unsupported os: %s", goos)
	}
	switch goarch {
	case "amd64", "arm64":
	default:
		return fmt.Errorf("unsupported arch: %s", goarch)
	}
	return nil
}
