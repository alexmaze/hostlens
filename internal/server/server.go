package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/auth"
	"hostlens/internal/collector"
	"hostlens/internal/config"
	"hostlens/internal/dns"
	"hostlens/internal/filemgr"
	"hostlens/internal/meta"
	"hostlens/internal/node"
	"hostlens/internal/subhub"
	"hostlens/internal/terminal"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
	"hostlens/internal/xray"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  8192,
	WriteBufferSize: 8192,
	CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == ""
	},
}

type Server struct {
	cfg                 *config.Config
	docker              *collector.DockerCollector
	host                *collector.HostCollector
	aggregator          *collector.Aggregator
	meta                *meta.Store
	nodes               *node.Store
	auth                *auth.Store
	hub                 *tunnel.Hub
	trustedProxies      *trustedProxyMatcher
	agentAuthLimiter    *authFailLimiter
	nodeLimiter         *authFailLimiter
	steps               stepStore
	webLoginIPLimiter   *authFailLimiter
	webLoginAcctLimiter *authFailLimiter
	disableAuthForTest  bool
	upgrades            *upgradeManager
	hubReleases         *hubReleaseManager
	files               *filemgr.Manager
	transfers           *transferBroker
	term                *terminal.Manager
	dns                 *dns.Service
	subhub              *subhub.Service
	xr                  *xray.Manager
	xrCatalog           xray.Catalog
	xrFetch             xray.Fetch
	xrSync              sync.Mutex
	xrPolicy            config.Permissions
	policy              *config.PolicyManager

	localSnapMu    sync.RWMutex
	localSnapCache collector.Snapshot
	localSnapAt    time.Time

	lastViewerAt      atomic.Int64
	viewingActive     atomic.Bool
	viewerIdleTimeout time.Duration
	localModeCh       chan bool

	stopLocal    context.CancelFunc
	stopWatchdog context.CancelFunc
	workers      sync.WaitGroup
	onRestart    func()
}

func New(cfg *config.Config, metaStore *meta.Store, nodeStore *node.Store) *Server {
	docker := collector.NewDockerCollector(cfg.DockerSocket)
	authStore, err := auth.NewStore(cfg.DataDir)
	if err != nil {
		log.Printf("[server] warning: init auth store failed: %v", err)
	}
	policy, policyErr := config.NewPolicyManager(cfg, true)
	if policyErr != nil {
		log.Printf("[server] 无法加载 policy.yaml，已禁用 Xray 管理: %v", policyErr)
	}
	s := &Server{
		policy:              policy,
		xrPolicy:            policy.Active().Permissions,
		cfg:                 cfg,
		docker:              docker,
		host:                collector.NewHostCollector(cfg.PublicIPURL),
		aggregator:          collector.NewAggregator(cfg, docker, metaStore),
		meta:                metaStore,
		nodes:               nodeStore,
		auth:                authStore,
		hub:                 tunnel.NewHub(nodeStore),
		trustedProxies:      newTrustedProxyMatcher(cfg.TrustedProxies),
		nodeLimiter:         newAuthFailLimiter(12, time.Minute, time.Minute),
		agentAuthLimiter:    newAuthFailLimiter(20, time.Minute, 5*time.Minute),
		webLoginIPLimiter:   newAuthFailLimiter(5, 5*time.Minute, 15*time.Minute),
		webLoginAcctLimiter: newAuthFailLimiter(10, 5*time.Minute, 15*time.Minute),
		upgrades:            newUpgradeManager(),
		hubReleases:         newHubReleaseManager(),
		files:               filemgr.New(cfg.FileManager.AllowedRoots, cfg.ScanDirs, cfg.FileManager.MaxUploadMB),
		transfers:           newTransferBroker(),
		term:                terminal.NewManager(cfg.Terminal, cfg.DockerSocket),
		viewerIdleTimeout:   60 * time.Second,
		localModeCh:         make(chan bool, 4),
	}
	if dnsSvc, derr := dns.NewService(cfg.DataDir, cfg.DNS, nodeStore.ListViews); derr != nil {
		log.Printf("[server] warning: init dns service failed: %v", derr)
	} else {
		s.dns = dnsSvc
	}
	s.hub.SetOnHello(s.upgrades.onNodeHello)

	wdCtx, wdCancel := context.WithCancel(context.Background())
	s.stopWatchdog = wdCancel
	if subscriptions, err := subhub.NewWithRelay(cfg.DataDir, s.hub.DialSubscription); err != nil {
		log.Printf("[server] warning: init subhub failed: %v", err)
	} else {
		s.subhub = subscriptions
		s.workers.Go(func() { subscriptions.RunUpdates(wdCtx) })
		s.xrFetch = xray.Cache(filepath.Join(cfg.DataDir, "xray-cache"))
		s.xr = xray.New(s.xrFetch, &s.xrCatalog, s.xrPolicy.XrayFirewall)
		s.workers.Go(func() { s.watchXray(wdCtx) })
		if s.xrPolicy.XrayManage {
			s.workers.Go(func() { s.xr.TrackTraffic(wdCtx) })
		}
	}
	s.workers.Go(func() { s.runViewerWatchdog(wdCtx, 15*time.Second) })

	if cfg.LocalNode.IsEnabled() {
		hostname, _ := os.Hostname()
		_ = nodeStore.EnsureLocalNode(
			cfg.LocalNode.ID,
			cfg.LocalNode.Name,
			cfg.LocalNode.Group,
			version.Version,
			runtime.GOOS,
			runtime.GOARCH,
			hostname,
		)
		ctx, cancel := context.WithCancel(context.Background())
		s.stopLocal = cancel
		s.workers.Go(func() { s.runLocalCollectorLoop(ctx) })
	}

	return s
}

func (s *Server) Close() {
	if s.stopWatchdog != nil {
		s.stopWatchdog()
	}
	if s.stopLocal != nil {
		s.stopLocal()
	}
	// Stop snapshot producers before waiting for their asynchronous writes.
	if s.hub != nil {
		s.hub.Close()
	}
	s.workers.Wait()
	if s.nodes != nil {
		s.nodes.Wait()
	}
}

func (s *Server) notifyLocalMode(active bool) {
	select {
	case <-s.localModeCh:
	default:
	}
	select {
	case s.localModeCh <- active:
	default:
	}
}

func (s *Server) touchViewer() {
	s.lastViewerAt.Store(time.Now().UnixNano())
	if s.viewingActive.CompareAndSwap(false, true) {
		log.Printf("[server] viewer active: waking local and remote collectors")
		s.notifyLocalMode(true)
		s.hub.SetReportingActive(true, true)
	}
}

func (s *Server) checkViewerIdle() {
	if !s.viewingActive.Load() {
		return
	}
	last := time.Unix(0, s.lastViewerAt.Load())
	if time.Since(last) > s.viewerIdleTimeout {
		if s.viewingActive.CompareAndSwap(true, false) {
			log.Printf("[server] no viewer activity for %s: pausing periodic reporting", s.viewerIdleTimeout)
			s.notifyLocalMode(false)
			s.hub.SetReportingActive(false, false)
		}
	}
}

func (s *Server) runViewerWatchdog(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkViewerIdle()
		}
	}
}

func (s *Server) runLocalCollectorLoop(ctx context.Context) {
	localID := s.cfg.LocalNode.ID
	collectHost := func() {
		info := s.host.Collect(ctx)
		s.nodes.UpdateHost(localID, info)
	}
	collectSnap := func() {
		snap := s.getLocalSnapshot(ctx, true)
		s.nodes.UpdateSnapshot(localID, snap)
	}

	// Prime cache & CPU baselines once on startup
	collectHost()
	collectSnap()

	var (
		hostTicker *time.Ticker
		snapTicker *time.Ticker
		hostC      <-chan time.Time
		snapC      <-chan time.Time
		active     bool
	)
	stopTickers := func() {
		if hostTicker != nil {
			hostTicker.Stop()
			hostTicker = nil
			hostC = nil
		}
		if snapTicker != nil {
			snapTicker.Stop()
			snapTicker = nil
			snapC = nil
		}
	}
	startTickers := func() {
		if hostTicker == nil {
			hostTicker = time.NewTicker(5 * time.Second)
			hostC = hostTicker.C
		}
		if snapTicker == nil {
			snapTicker = time.NewTicker(30 * time.Second)
			snapC = snapTicker.C
		}
	}
	defer stopTickers()

	if s.viewingActive.Load() {
		active = true
		startTickers()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case wantActive := <-s.localModeCh:
			if wantActive {
				if !active {
					active = true
					startTickers()
				}
				collectHost()
				collectSnap()
			} else if active {
				active = false
				stopTickers()
			}
		case <-hostC:
			collectHost()
		case <-snapC:
			collectSnap()
		}
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/hub/release", s.handleHubRelease)
	mux.HandleFunc("POST /api/hub/upgrade", s.privileged("upgrade", s.handleHubUpgrade))

	// Built-in Web authentication & security settings endpoints
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("GET /api/auth/totp/setup", s.handleAuthTOTPSetup)
	mux.HandleFunc("POST /api/auth/totp/confirm", s.handleAuthTOTPConfirm)
	mux.HandleFunc("POST /api/auth/verify-totp", s.handleAuthVerifyTOTP)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("GET /api/auth/sessions", s.handleAuthListSessions)
	mux.HandleFunc("DELETE /api/auth/sessions/{id}", s.handleAuthRevokeSession)
	mux.HandleFunc("POST /api/auth/sessions/revoke-others", s.handleAuthRevokeOtherSessions)
	mux.HandleFunc("POST /api/auth/password", s.handleAuthChangePassword)
	mux.HandleFunc("POST /api/auth/recovery-codes/regenerate", s.handleAuthRegenerateRecoveryCodes)
	mux.HandleFunc("POST /api/auth/totp/rebind/start", s.handleAuthRebindTOTPStart)
	mux.HandleFunc("POST /api/auth/totp/rebind/confirm", s.handleAuthRebindTOTPConfirm)
	mux.HandleFunc("GET /api/auth/audit", s.handleAuthAudit)

	// Node management endpoints
	mux.HandleFunc("GET /api/nodes", s.handleListNodes)
	mux.HandleFunc("POST /api/nodes", s.privileged("create", s.handleCreateNode))
	mux.HandleFunc("POST /api/nodes/upgrade-all", s.privileged("batch", s.handleUpgradeAllNodes))
	mux.HandleFunc("PATCH /api/nodes/{id}", s.handleUpdateNode)
	mux.HandleFunc("DELETE /api/nodes/{id}", s.privileged("delete", s.handleDeleteNode))
	mux.HandleFunc("POST /api/nodes/{id}/rotate-token", s.privileged("credential", s.handleRotateNodeToken))
	mux.HandleFunc("POST /api/nodes/{id}/upgrade", s.privileged("upgrade", s.handleUpgradeNode))

	// Per-node data endpoints
	mux.HandleFunc("GET /api/nodes/{id}/host", s.handleNodeHost)
	mux.HandleFunc("GET /api/nodes/{id}/host-services", s.handleNodeHostServices)
	mux.HandleFunc("GET /api/nodes/{id}/cron", s.handleNodeCron)
	mux.HandleFunc("GET /api/nodes/{id}/config-file", s.handleNodeConfigFile)
	mux.HandleFunc("GET /api/nodes/{id}/policy", s.handlePolicy)
	mux.HandleFunc("PUT /api/nodes/{id}/policy", s.privileged("policy", s.handlePolicy))
	mux.HandleFunc("GET /api/nodes/{id}/hostlens-config", s.handleGetNodeHostLensConfig)
	mux.HandleFunc("PUT /api/nodes/{id}/hostlens-config", s.privileged("config", s.handlePutNodeHostLensConfig))
	mux.HandleFunc("GET /api/nodes/{id}/containers/{cid}/logs", s.handleNodeContainerLogs)
	mux.HandleFunc("GET /api/nodes/{id}/terminal/ws", s.privileged("terminal", s.handleNodeTerminalWS))
	mux.HandleFunc("PUT /api/nodes/{id}/meta", s.handleNodeUpdateMeta)

	// Per-node file manager endpoints
	mux.HandleFunc("GET /api/nodes/{id}/files/list", s.handleFilesList)
	mux.HandleFunc("GET /api/nodes/{id}/files/read", s.handleFilesRead)
	mux.HandleFunc("PUT /api/nodes/{id}/files/write", s.privileged("files", s.handleFilesWrite))
	mux.HandleFunc("POST /api/nodes/{id}/files/mkdir", s.privileged("files", s.handleFilesMkdir))
	mux.HandleFunc("POST /api/nodes/{id}/files/touch", s.privileged("files", s.handleFilesTouch))
	mux.HandleFunc("POST /api/nodes/{id}/files/rename", s.privileged("files", s.handleFilesRename))
	mux.HandleFunc("POST /api/nodes/{id}/files/move", s.privileged("files", s.handleFilesMove))
	mux.HandleFunc("POST /api/nodes/{id}/files/copy", s.privileged("files", s.handleFilesCopy))
	mux.HandleFunc("POST /api/nodes/{id}/files/delete", s.privileged("files", s.handleFilesDelete))
	mux.HandleFunc("POST /api/nodes/{id}/files/chmod", s.privileged("files", s.handleFilesChmod))
	mux.HandleFunc("POST /api/nodes/{id}/files/extract", s.privileged("files", s.handleFilesExtract))
	mux.HandleFunc("GET /api/nodes/{id}/files/download", s.handleFilesDownload)
	mux.HandleFunc("POST /api/nodes/{id}/files/upload", s.privileged("files", s.handleFilesUpload))

	// Aggregated / flexible snapshot endpoint (?node=all|<id>&refresh=1)
	mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)

	// Cloud DNS management endpoints
	s.registerDNSRoutes(mux)
	s.registerSubhubRoutes(mux)

	// Legacy single-node routes (default to local node)
	mux.HandleFunc("GET /api/host", s.handleLegacyHost)
	mux.HandleFunc("GET /api/host-services", s.handleLegacyHostServices)
	mux.HandleFunc("GET /api/cron", s.handleLegacyCron)
	mux.HandleFunc("GET /api/config-file", s.handleLegacyConfigFile)
	mux.HandleFunc("GET /api/containers/{id}/logs", s.handleLegacyContainerLogs)
	mux.HandleFunc("PUT /api/meta", s.handleLegacyUpdateMeta)

	// Agent tunnel & deployment endpoints (bypass Caddy web basic_auth; authenticated by agent token)
	mux.HandleFunc("GET /api/agent/connect", s.handleAgentConnect)
	mux.HandleFunc("POST /api/agent/enroll", s.handleEnroll)
	mux.HandleFunc("POST /api/nodes/{id}/enrollment", s.privileged("enrollment", func(w http.ResponseWriter, r *http.Request) { s.issueCode(w, r, false) }))
	mux.HandleFunc("POST /api/auth/step-up", s.handleStepUp)
	mux.HandleFunc("GET /api/agent/binary/{os}/{arch}", s.handleAgentBinary)
	mux.HandleFunc("GET /api/agent/binary/{os}/{arch}/parts/{part}", s.handleAgentBinary)
	mux.HandleFunc("POST /api/agent/transfer/{tid}", s.handleAgentTransferPush)
	mux.HandleFunc("GET /api/agent/transfer/{tid}", s.handleAgentTransferPull)

	// Embedded SPA
	subFS, err := fs.Sub(distFS, "dist")
	if err == nil {
		fileServer := http.FileServer(http.FS(subFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)
				return
			}
			cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
			if cleanPath == "" || cleanPath == "." {
				cleanPath = "index.html"
			}
			if f, err := subFS.Open(cleanPath); err == nil {
				f.Close()
				fileServer.ServeHTTP(w, r)
				return
			}
			// SPA fallback to index.html
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
		})
	}

	return s.wrapSecurityAndAuth(mux)
}

func (s *Server) defaultNodeID() string {
	if s.cfg.LocalNode.IsEnabled() {
		return s.cfg.LocalNode.ID
	}
	views := s.nodes.ListViews()
	if len(views) > 0 {
		return views[0].ID
	}
	return "local"
}

func (s *Server) getLocalSnapshot(ctx context.Context, forceRefresh bool) collector.Snapshot {
	if !forceRefresh {
		s.localSnapMu.RLock()
		if time.Since(s.localSnapAt) < 3*time.Second && len(s.localSnapCache.AllowedFiles) > 0 {
			snap := s.localSnapCache
			s.localSnapMu.RUnlock()
			return snap
		}
		s.localSnapMu.RUnlock()
	}

	snap := s.aggregator.Build(ctx)
	s.localSnapMu.Lock()
	s.localSnapCache = snap
	s.localSnapAt = time.Now()
	s.localSnapMu.Unlock()
	s.nodes.UpdateSnapshot(s.cfg.LocalNode.ID, snap)
	return snap
}

func (s *Server) invalidateLocalSnapshot() {
	s.localSnapMu.Lock()
	s.localSnapAt = time.Time{}
	s.localSnapMu.Unlock()
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":     "ok",
		"version":    version.Version,
		"commit":     version.Commit,
		"build_time": version.BuildTime,
		"mode":       s.cfg.Mode,
	})
}

// --- Node Management Handlers ---

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	views := s.nodes.ListViews()
	for i := range views {
		s.enrichNodeView(&views[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes":          views,
		"hub_version":    version.Version,
		"hub_commit":     version.Commit,
		"hub_build_time": version.BuildTime,
		"public_url":     strings.TrimRight(s.cfg.PublicURL, "/"),
	})
}

func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	var req node.CreateNodeReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if _, err := config.SecureURL(s.cfg.PublicURL, false); err != nil {
		writeError(w, 409, "请先配置 HTTPS public_url")
		return
	}
	rec, rawToken, err := s.nodes.Create(req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, node.ErrConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	s.enrollmentResponse(w, 201, rec.ID, rawToken, rec.EnrollmentExpires)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req node.UpdateNodeReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if _, err := s.nodes.Update(id, req); err != nil {
		if errors.Is(err, node.ErrNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	view, _ := s.nodes.GetView(id)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	if err := s.nodes.Delete(id); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, node.ErrNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, node.ErrIsLocal) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	s.hub.Disconnect(id)
	s.transfers.revoke(id)
	s.upgrades.delete(id)
	_ = s.meta.DeleteNode(id)
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

// --- Agent WebSocket Endpoint ---

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.authenticateAgent(w, r)
	if !ok {
		return
	}
	ip := s.clientIP(r)
	if ok, _ := s.nodeLimiter.Allow(rec.ID); !ok {
		writeError(w, 429, "节点连接过于频繁")
		return
	}
	s.nodeLimiter.RecordFailure(rec.ID)
	if s.nodes.IsOnline(rec.ID) {
		s.nodeEvent("agent_duplicate", rec.ID, ip)
		writeError(w, 409, "已有在线连接")
		return
	}
	remoteIP := parsePublicIP(ip)
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.hub.ServeAuthenticated(rec, conn, remoteIP, func(event string) { s.nodeEvent(event, rec.ID, ip) })
}

func parsePublicIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return ""
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return ""
	}
	return ip.String()
}

// --- Snapshot & Per-Node Data Handlers ---

func (s *Server) getNodeSnapshot(ctx context.Context, rec node.NodeRecord, force bool) collector.Snapshot {
	if rec.IsLocal {
		snap := s.getLocalSnapshot(ctx, force)
		return node.EnrichSnapshot(snap, rec.ID, rec.Name, s.meta)
	}

	if force && s.nodes.IsOnline(rec.ID) {
		rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		var fresh collector.Snapshot
		err := s.hub.Request(rctx, rec.ID, tunnel.MethodSnapshotRefresh, nil, &fresh)
		cancel()
		if err == nil {
			s.nodes.UpdateSnapshot(rec.ID, fresh)
			return node.EnrichSnapshot(fresh, rec.ID, rec.Name, s.meta)
		}
	}

	if cached, _, ok := s.nodes.GetCachedSnapshot(rec.ID); ok {
		return node.EnrichSnapshot(*cached, rec.ID, rec.Name, s.meta)
	}
	return collector.Snapshot{
		Projects:   []collector.ProjectSummary{},
		Domains:    []collector.DomainRoute{},
		Containers: []collector.ContainerInfo{},
	}
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	nodeParam := strings.TrimSpace(r.URL.Query().Get("node"))
	if nodeParam == "" {
		nodeParam = "all"
	}

	if nodeParam != "all" {
		rec, ok := s.nodes.Get(nodeParam)
		if !ok {
			writeError(w, http.StatusNotFound, "node not found")
			return
		}
		snap := s.getNodeSnapshot(r.Context(), rec, force)
		writeJSON(w, http.StatusOK, snap)
		return
	}

	// Aggregate across all registered nodes concurrently
	views := s.nodes.ListViews()
	results := make([]collector.Snapshot, len(views))
	var wg sync.WaitGroup
	for i, v := range views {
		rec, ok := s.nodes.Get(v.ID)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(idx int, nr node.NodeRecord) {
			defer wg.Done()
			results[idx] = s.getNodeSnapshot(r.Context(), nr, force)
		}(i, rec)
	}
	wg.Wait()

	agg := collector.Snapshot{
		Projects:   []collector.ProjectSummary{},
		Domains:    []collector.DomainRoute{},
		Containers: []collector.ContainerInfo{},
	}
	for _, snap := range results {
		agg.Projects = append(agg.Projects, snap.Projects...)
		agg.Domains = append(agg.Domains, snap.Domains...)
		agg.Containers = append(agg.Containers, snap.Containers...)
	}

	statusRank := map[string]int{"running": 0, "partial": 1, "stopped": 2, "idle": 3}
	sort.Slice(agg.Projects, func(i, j int) bool {
		ri, rj := statusRank[agg.Projects[i].Status], statusRank[agg.Projects[j].Status]
		if ri != rj {
			return ri < rj
		}
		if len(agg.Projects[i].Domains) != len(agg.Projects[j].Domains) {
			return len(agg.Projects[i].Domains) > len(agg.Projects[j].Domains)
		}
		if agg.Projects[i].Name != agg.Projects[j].Name {
			return agg.Projects[i].Name < agg.Projects[j].Name
		}
		return agg.Projects[i].NodeName < agg.Projects[j].NodeName
	})

	writeJSON(w, http.StatusOK, agg)
}

func (s *Server) serveNodeHost(w http.ResponseWriter, r *http.Request, nodeID string) {
	rec, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	if rec.IsLocal {
		info := s.host.Collect(r.Context())
		s.nodes.UpdateHost(rec.ID, info)
		writeJSON(w, http.StatusOK, info)
		return
	}
	if info, ok := s.nodes.GetCachedHost(rec.ID); ok {
		writeJSON(w, http.StatusOK, info)
		return
	}
	if !s.nodes.IsOnline(rec.ID) {
		writeError(w, http.StatusServiceUnavailable, "node is offline and has no cached host info")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var info collector.HostInfo
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodHostInfo, nil, &info); err != nil {
		writeTunnelError(w, err)
		return
	}
	if info.PublicIP == "" {
		if rip := s.hub.RemoteIP(rec.ID); rip != "" {
			info.PublicIP = rip
		}
	}
	s.nodes.UpdateHost(rec.ID, info)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) serveNodeHostServices(w http.ResponseWriter, r *http.Request, nodeID string) {
	rec, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	if rec.IsLocal {
		data := collector.CollectHostServices(r.Context())
		writeJSON(w, http.StatusOK, data)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	var data collector.HostServicesData
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodHostServices, nil, &data); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) serveNodeCron(w http.ResponseWriter, r *http.Request, nodeID string) {
	rec, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	if rec.IsLocal {
		data := collector.CollectCron(r.Context())
		writeJSON(w, http.StatusOK, data)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	var data collector.CronData
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodHostCron, nil, &data); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) serveNodeConfigFile(w http.ResponseWriter, r *http.Request, nodeID string) {
	rec, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	reqPath := r.URL.Query().Get("path")
	if reqPath == "" {
		writeError(w, http.StatusBadRequest, "missing path parameter")
		return
	}

	if rec.IsLocal {
		snap := s.getLocalSnapshot(r.Context(), false)
		res, status, err := collector.ReadWhitelistedConfigFile(s.cfg, reqPath, snap.AllowedFiles)
		if status == http.StatusForbidden {
			snap = s.getLocalSnapshot(r.Context(), true)
			res, status, err = collector.ReadWhitelistedConfigFile(s.cfg, reqPath, snap.AllowedFiles)
		}
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res collector.ConfigFileContent
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodConfigRead, tunnel.ConfigReadParams{Path: reqPath}, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) serveNodeContainerLogs(w http.ResponseWriter, r *http.Request, nodeID, containerID string) {
	rec, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	if containerID == "" {
		writeError(w, http.StatusBadRequest, "missing container id")
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "200"
	}
	follow := r.URL.Query().Get("follow") != "0"

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher.Flush()

	onLine := func(stream, line string) {
		payload, _ := json.Marshal(map[string]string{
			"stream": stream,
			"line":   line,
		})
		fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
	}

	var err error
	if rec.IsLocal {
		err = s.docker.StreamLogs(r.Context(), containerID, tail, follow, onLine)
	} else {
		err = s.hub.StreamContainerLogs(r.Context(), rec.ID, containerID, tail, follow, onLine)
	}
	if err != nil && r.Context().Err() == nil {
		payload, _ := json.Marshal(map[string]string{"error": err.Error()})
		fmt.Fprintf(w, "event: error\ndata: %s\n\n", payload)
		flusher.Flush()
	}
}

func (s *Server) serveNodeUpdateMeta(w http.ResponseWriter, r *http.Request, nodeID string) {
	if _, ok := s.nodes.Get(nodeID); !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	projectID := r.URL.Query().Get("id")
	if projectID == "" {
		writeError(w, http.StatusBadRequest, "missing id query parameter")
		return
	}
	if decoded, err := url.QueryUnescape(projectID); err == nil {
		projectID = decoded
	}

	var pm meta.ProjectMeta
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&pm); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}

	saved, err := s.meta.SetForNode(nodeID, projectID, pm)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if nodeID == s.cfg.LocalNode.ID {
		s.invalidateLocalSnapshot()
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleNodeHost(w http.ResponseWriter, r *http.Request) {
	s.serveNodeHost(w, r, r.PathValue("id"))
}

func (s *Server) handleNodeHostServices(w http.ResponseWriter, r *http.Request) {
	s.serveNodeHostServices(w, r, r.PathValue("id"))
}

func (s *Server) handleNodeCron(w http.ResponseWriter, r *http.Request) {
	s.serveNodeCron(w, r, r.PathValue("id"))
}

func (s *Server) handleNodeConfigFile(w http.ResponseWriter, r *http.Request) {
	s.serveNodeConfigFile(w, r, r.PathValue("id"))
}

func (s *Server) handleNodeContainerLogs(w http.ResponseWriter, r *http.Request) {
	s.serveNodeContainerLogs(w, r, r.PathValue("id"), r.PathValue("cid"))
}

func (s *Server) handleNodeUpdateMeta(w http.ResponseWriter, r *http.Request) {
	s.serveNodeUpdateMeta(w, r, r.PathValue("id"))
}

func (s *Server) handleGetNodeHostLensConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok := s.nodes.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	if rec.IsLocal {
		content, err := s.cfg.EditorText()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取配置文件失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, tunnel.HostLensConfigPayload{
			Path:    s.cfg.FilePath,
			Content: content,
		})
		return
	}

	view, _ := s.nodes.GetView(id)
	if !view.Online {
		writeError(w, http.StatusServiceUnavailable, "节点当前离线，无法读取配置")
		return
	}
	if !view.SupportsConfigManage {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("节点「%s」当前 Agent 版本 (v%s) 暂不支持远程配置管理，请先更新 Agent 至最新版", view.Name, view.AgentVersion))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var res tunnel.HostLensConfigPayload
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodHostLensConfigGet, nil, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	var err error
	res.Content, err = config.Redact(res.Content)
	if err != nil {
		writeError(w, 502, "invalid config")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePutNodeHostLensConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok := s.nodes.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}

	var req tunnel.HostLensConfigUpdateParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 512*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}

	if rec.IsLocal {
		if _, err := config.ValidateYAML(req.Content, "hub"); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.cfg.SaveEditor(req.Content, "hub"); err != nil {
			writeError(w, http.StatusInternalServerError, "写入配置文件失败: "+err.Error())
			return
		}
		log.Printf("[hub] config updated (%s), exiting for restart...", s.cfg.FilePath)
		writeJSON(w, http.StatusOK, tunnel.HostLensConfigUpdateResult{
			Path:       s.cfg.FilePath,
			Restarting: true,
		})
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		s.triggerSelfRestart()
		return
	}

	view, _ := s.nodes.GetView(id)
	if !view.Online {
		writeError(w, http.StatusServiceUnavailable, "节点当前离线，无法保存配置")
		return
	}
	if !view.SupportsConfigManage {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("节点「%s」当前 Agent 版本 (v%s) 暂不支持远程配置管理，请先更新 Agent 至最新版", view.Name, view.AgentVersion))
		return
	}
	if _, err := config.ValidateYAML(req.Content, "agent"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res tunnel.HostLensConfigUpdateResult
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodHostLensConfigPut, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) triggerSelfRestart() {
	if s.onRestart != nil {
		s.onRestart()
		return
	}
	go func() {
		time.Sleep(350 * time.Millisecond)
		os.Exit(0)
	}()
}

// --- Legacy single-node wrappers ---

func (s *Server) handleLegacyHost(w http.ResponseWriter, r *http.Request) {
	s.serveNodeHost(w, r, s.defaultNodeID())
}

func (s *Server) handleLegacyHostServices(w http.ResponseWriter, r *http.Request) {
	s.serveNodeHostServices(w, r, s.defaultNodeID())
}

func (s *Server) handleLegacyCron(w http.ResponseWriter, r *http.Request) {
	s.serveNodeCron(w, r, s.defaultNodeID())
}

func (s *Server) handleLegacyConfigFile(w http.ResponseWriter, r *http.Request) {
	s.serveNodeConfigFile(w, r, s.defaultNodeID())
}

func (s *Server) handleLegacyContainerLogs(w http.ResponseWriter, r *http.Request) {
	s.serveNodeContainerLogs(w, r, s.defaultNodeID(), r.PathValue("id"))
}

func (s *Server) handleLegacyUpdateMeta(w http.ResponseWriter, r *http.Request) {
	s.serveNodeUpdateMeta(w, r, s.defaultNodeID())
}

func writeTunnelError(w http.ResponseWriter, err error) {
	var ce *tunnel.CallError
	if errors.As(err, &ce) {
		writeError(w, ce.Status, ce.Message)
		return
	}
	if errors.Is(err, tunnel.ErrNodeOffline) || errors.Is(err, tunnel.ErrSessionDone) {
		writeError(w, http.StatusServiceUnavailable, "节点当前离线，无法实时获取数据")
		return
	}
	writeError(w, http.StatusBadGateway, err.Error())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
