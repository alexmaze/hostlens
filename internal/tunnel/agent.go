package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/collector"
	"hostlens/internal/config"
	"hostlens/internal/filemgr"
	"hostlens/internal/subhub"
	"hostlens/internal/terminal"
	"hostlens/internal/version"
	"hostlens/internal/xray"
)

type Agent struct {
	cfg         *config.Config
	permissions config.Permissions
	policyErr   error
	policy      *config.PolicyManager
	restart     chan struct{}
	rotation    sync.Mutex
	xray        *xray.Manager
	docker      *collector.DockerCollector
	host        *collector.HostCollector
	aggregator  *collector.Aggregator
	files       *filemgr.Manager
	term        *terminal.Manager

	snapMu    sync.RWMutex
	snapCache collector.Snapshot
	snapAt    time.Time

	binarySHA256 string
	upgrading    atomic.Bool
}

func NewAgent(cfg *config.Config) *Agent {
	docker := collector.NewDockerCollector(cfg.DockerSocket)
	_, selfSHA, err := SelfBinarySHA256()
	if err != nil {
		log.Printf("[agent] warning: compute self binary sha256: %v", err)
	}
	manager, policyErr := config.NewPolicyManager(cfg, false)
	policy := manager.Active()
	return &Agent{
		xray:         xray.New(fetchXray(cfg), &xray.Catalog{}, policy.Permissions.XrayFirewall),
		permissions:  policy.Permissions,
		policyErr:    policyErr,
		policy:       manager,
		restart:      make(chan struct{}),
		cfg:          cfg,
		docker:       docker,
		host:         collector.NewHostCollector(cfg.PublicIPURL),
		aggregator:   collector.NewAggregator(cfg, docker, nil),
		files:        filemgr.New(policy.AllowedRoots, nil, cfg.FileManager.MaxUploadMB),
		term:         terminal.NewManager(cfg.Terminal, cfg.DockerSocket),
		binarySHA256: selfSHA,
	}
}

func (a *Agent) getSnapshot(ctx context.Context, force bool) collector.Snapshot {
	if !force {
		a.snapMu.RLock()
		if time.Since(a.snapAt) < 3*time.Second && len(a.snapCache.AllowedFiles) > 0 {
			snap := a.snapCache
			a.snapMu.RUnlock()
			return snap
		}
		a.snapMu.RUnlock()
	}
	snap := a.aggregator.Build(ctx)
	if !a.permissions.ConfigRead {
		// Both the domain list and the project list contain copies of each route.
		for i := range snap.Domains {
			snap.Domains[i].RawBlock = ""
		}
		for _, project := range snap.Projects {
			for j := range project.Domains {
				project.Domains[j].RawBlock = ""
			}
		}
	}
	a.snapMu.Lock()
	a.snapCache = snap
	a.snapAt = time.Now()
	a.snapMu.Unlock()
	return snap
}

func (a *Agent) Run(ctx context.Context) error {
	wsURL, err := buildAgentWSURL(a.cfg.Agent.HubURL)
	if err != nil {
		return err
	}
	if a.policyErr != nil {
		return a.policyErr
	}
	if _, err := a.cfg.Agent.TLSConfig(); err != nil {
		return err
	}
	if _, err := a.cfg.AgentToken(); err != nil {
		return err
	}

	if a.permissions.XrayManage {
		trafficCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go a.xray.TrackTraffic(trafficCtx)
	}
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		start := time.Now()
		err := a.connectAndServe(ctx, wsURL)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		log.Printf("[agent] disconnected from hub (%v), reconnecting in %s...", err, backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.restart:
			return nil
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (a *Agent) connectAndServe(ctx context.Context, wsURL string) error {
	tc, err := a.cfg.Agent.TLSConfig()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(wsURL, "wss://") {
		return fmt.Errorf("WSS required")
	}
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, TLSClientConfig: tc}
	token, err := a.cfg.AgentToken()
	if err != nil {
		return err
	}
	next := a.cfg.LocalFile("agent.token.next")
	pending := false
	if a.cfg.FilePath != "" {
		if b, e := os.ReadFile(next); e == nil {
			token = string(b)
			pending = true
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	conn, resp, err := dialer.DialContext(ctx, wsURL, header)
	if err != nil && pending && resp != nil && resp.StatusCode == 401 {
		// Only discard an uncommitted candidate after confirming the old token.
		old, e := a.cfg.AgentToken()
		if e != nil {
			return e
		}
		header.Set("Authorization", "Bearer "+old)
		conn, resp, err = dialer.DialContext(ctx, wsURL, header)
		if err == nil {
			pending = false
			_ = os.Remove(next)
		}
	}
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial %s: HTTP %d: %w", wsURL, resp.StatusCode, err)
		}
		return fmt.Errorf("dial %s: %w", wsURL, err)
	}
	defer conn.Close()
	if !verifiedTunnel(conn.NetConn()) {
		return fmt.Errorf("unverified agent tunnel")
	}
	if pending {
		if err := os.Rename(next, a.cfg.LocalFile("agent.token")); err != nil {
			return err
		}
	}

	log.Printf("[agent] connected to hub %s (version=%s)", wsURL, version.Version)

	sessCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var writeMu sync.Mutex
	send := func(env Envelope) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteJSON(env)
	}

	conn.SetReadLimit(maxMsgSize)
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPingHandler(func(appData string) error {
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteMessage(websocket.PongMessage, []byte(appData))
	})

	// Send initial hello
	hostname, _ := os.Hostname()
	caps := a.capabilities()
	helloRaw, _ := json.Marshal(HelloPayload{
		Version:      version.Version,
		BinarySHA256: a.binarySHA256,
		Capabilities: caps,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Hostname:     hostname,
	})
	if err := send(Envelope{Type: TypeHello, Payload: helloRaw}); err != nil {
		return err
	}

	pushHost := func() bool {
		if !a.permissions.Monitoring {
			return true
		}
		info := a.host.Collect(sessCtx)
		if b, err := json.Marshal(info); err == nil {
			if err := send(Envelope{Type: TypeHost, Payload: b}); err != nil {
				cancel()
				return false
			}
		}
		return true
	}
	pushSnapshot := func() bool {
		if !a.permissions.Monitoring {
			return true
		}
		snap := a.getSnapshot(sessCtx, true)
		if b, err := json.Marshal(snap); err == nil {
			if err := send(Envelope{Type: TypeSnapshot, Payload: b}); err != nil {
				cancel()
				return false
			}
		}
		return true
	}

	// Send initial host + snapshot asynchronously so read loop starts immediately
	go func() {
		if !pushHost() {
			return
		}
		pushSnapshot()
	}()

	// Adaptive periodic host metrics & snapshot pushers (pause tickers when Hub is idle)
	modeCh := make(chan ReportModePayload, 4)
	go func() {
		hostInterval := time.Duration(a.cfg.Agent.HeartbeatSeconds) * time.Second
		if hostInterval <= 0 {
			hostInterval = 5 * time.Second
		}
		snapInterval := time.Duration(a.cfg.Agent.SnapshotSeconds) * time.Second
		if snapInterval <= 0 {
			snapInterval = 30 * time.Second
		}

		var (
			hostTicker *time.Ticker
			snapTicker *time.Ticker
			hostC      <-chan time.Time
			snapC      <-chan time.Time
			active     bool
			gotMode    bool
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
				hostTicker = time.NewTicker(hostInterval)
				hostC = hostTicker.C
			}
			if snapTicker == nil {
				snapTicker = time.NewTicker(snapInterval)
				snapC = snapTicker.C
			}
		}
		defer stopTickers()

		// Backward compatibility: if connected to an older Hub that doesn't send TypeReportMode
		// within 5s, fall back to always-active reporting.
		compatTimer := time.NewTimer(5 * time.Second)
		defer compatTimer.Stop()

		for {
			select {
			case <-sessCtx.Done():
				return
			case <-compatTimer.C:
				if !gotMode && !active {
					active = true
					startTickers()
				}
			case mode := <-modeCh:
				gotMode = true
				if mode.Active {
					if !active {
						active = true
						startTickers()
					}
					if mode.Wake {
						if !pushHost() {
							return
						}
						if !pushSnapshot() {
							return
						}
					}
				} else if active {
					active = false
					stopTickers()
				}
			case <-hostC:
				if !pushHost() {
					return
				}
			case <-snapC:
				if !pushSnapshot() {
					return
				}
			}
		}
	}()

	// Track active streams so Hub can cancel them or send bidirectional data
	type activeStream struct {
		cancel   context.CancelFunc
		inCh     chan Envelope
		reliable bool
	}
	var streamMu sync.Mutex
	activeStreams := make(map[string]*activeStream)
	defer func() {
		streamMu.Lock()
		for _, st := range activeStreams {
			st.cancel()
		}
		streamMu.Unlock()
	}()

	// Close connection if parent ctx is cancelled
	go func() {
		select {
		case <-sessCtx.Done():
		case <-a.restart:
		}
		_ = conn.Close()
	}()

	for {
		var env Envelope
		if err := conn.ReadJSON(&env); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))

		switch env.Type {
		case TypeReportMode:
			var mode ReportModePayload
			if json.Unmarshal(env.Payload, &mode) == nil {
				// Coalesce pending mode updates while preserving Wake if any.
				select {
				case prev := <-modeCh:
					if prev.Wake && mode.Active {
						mode.Wake = true
					}
				default:
				}
				modeCh <- mode
			}
		case TypeReq:
			go a.handleRequest(sessCtx, env, send)
		case TypeStreamOpen:
			if !a.allows(env) {
				_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: "Agent 本地策略拒绝此操作", Status: 403})
				continue
			}
			sctx, scancel := context.WithCancel(sessCtx)
			inCh := make(chan Envelope, 128)
			streamMu.Lock()
			activeStreams[env.ID] = &activeStream{cancel: scancel, inCh: inCh, reliable: env.Method == methodSubscription}
			streamMu.Unlock()
			go func(e Envelope) {
				defer func() {
					scancel()
					streamMu.Lock()
					delete(activeStreams, e.ID)
					streamMu.Unlock()
				}()
				if e.Method == methodSubscription {
					serveSubscription(sctx, e, inCh, send, subhub.DialPublic)
					return
				}
				a.handleStreamOpen(sctx, e, inCh, send)
			}(env)
		case TypeStreamData:
			streamMu.Lock()
			st, ok := activeStreams[env.ID]
			streamMu.Unlock()
			if ok && st.inCh != nil {
				select {
				case st.inCh <- env:
				default:
					if st.reliable {
						st.cancel()
					}
				}
			}
		case TypeStreamClose:
			streamMu.Lock()
			if st, ok := activeStreams[env.ID]; ok {
				st.cancel()
				delete(activeStreams, env.ID)
			}
			streamMu.Unlock()
		}
	}
}

func (a *Agent) handleRequest(ctx context.Context, env Envelope, send func(Envelope) error) {
	reply := func(payload any, status int, errMsg string) {
		var raw json.RawMessage
		if payload != nil {
			raw, _ = json.Marshal(payload)
		}
		_ = send(Envelope{
			Type:    TypeRes,
			ID:      env.ID,
			Payload: raw,
			Status:  status,
			Error:   errMsg,
		})
	}

	if !a.allows(env) {
		reply(nil, 403, "Agent 本地策略拒绝此操作")
		return
	}
	switch env.Method {
	case MethodRotate:
		digest, err := a.prepareRotation()
		if err != nil {
			reply(nil, 500, err.Error())
			return
		}
		reply(digest, 200, "")
	case xray.Method:
		var req xray.Request
		if json.Unmarshal(env.Payload, &req) != nil {
			reply(nil, 400, "请求无效")
			return
		}
		result, err := a.xray.Execute(ctx, req)
		if err != nil {
			reply(nil, 400, err.Error())
			return
		}
		reply(result, 200, "")
	case MethodXray:
		var req XrayRequest
		if json.Unmarshal(env.Payload, &req) != nil || !req.Valid() {
			reply(nil, 400, "无效的 Xray 操作")
			return
		}
		if req.Action != "status" {
			if !a.xray.LockControl() {
				reply(nil, 409, "Xray 任务执行中")
				return
			}
			defer a.xray.UnlockControl()
		}
		res, err := ControlXray(ctx, req)
		if err != nil {
			reply(nil, 502, err.Error())
			return
		}
		reply(res, 200, "")
	case MethodHostInfo:
		info := a.host.Collect(ctx)
		reply(info, 200, "")
	case MethodHostServices:
		data := collector.CollectHostServices(ctx)
		reply(data, 200, "")
	case MethodHostCron:
		data := collector.CollectCron(ctx)
		reply(data, 200, "")
	case MethodSnapshotRefresh:
		snap := a.getSnapshot(ctx, true)
		reply(snap, 200, "")
	case MethodConfigRead:
		var params ConfigReadParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return
		}
		snap := a.getSnapshot(ctx, false)
		res, status, err := collector.ReadWhitelistedConfigFile(a.cfg, params.Path, snap.AllowedFiles)
		if status == 403 {
			snap = a.getSnapshot(ctx, true)
			res, status, err = collector.ReadWhitelistedConfigFile(a.cfg, params.Path, snap.AllowedFiles)
		}
		if err != nil {
			reply(nil, status, err.Error())
			return
		}
		reply(res, 200, "")
	case MethodAgentUpgrade:
		var params AgentUpgradeParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &params); err != nil {
				reply(nil, 400, "invalid upgrade params: "+err.Error())
				return
			}
		}
		if !a.upgrading.CompareAndSwap(false, true) {
			reply(nil, 409, "agent upgrade already in progress")
			return
		}
		log.Printf("[agent] starting self-upgrade to v%s (expected_sha256=%s)", params.TargetVersion, params.ExpectedSHA256)
		res, err := performSelfUpgrade(ctx, a.cfg, params)
		if err != nil {
			a.upgrading.Store(false)
			log.Printf("[agent] self-upgrade failed: %v", err)
			reply(nil, 500, err.Error())
			return
		}
		log.Printf("[agent] self-upgrade binary replaced (%s -> %s), exiting for restart...", res.OldVersion, res.NewVersion)
		reply(res, 200, "")
		go func() {
			time.Sleep(350 * time.Millisecond)
			os.Exit(0)
		}()
	case MethodPolicyGet:
		view, err := a.policy.View()
		if err != nil {
			reply(nil, 409, err.Error())
			return
		}
		reply(view, 200, "")
	case MethodPolicyPut:
		req, err := config.DecodePolicyUpdate(bytes.NewReader(env.Payload))
		if err != nil {
			reply(nil, 400, err.Error())
			return
		}
		if !a.xray.LockControl() {
			reply(nil, 409, "Xray 任务执行中，请稍后重试")
			return
		}
		defer a.xray.UnlockControl()
		if a.upgrading.Load() {
			reply(nil, 409, "Agent 升级中")
			return
		}
		result, status, err := a.policy.Save(req)
		if err != nil {
			reply(nil, status, err.Error())
			return
		}
		log.Printf("[agent] policy updated (%v), restarting", result.Changes)
		reply(result, 200, "")
		time.AfterFunc(350*time.Millisecond, func() { close(a.restart) })
	case MethodHostLensConfigGet:
		content, err := a.cfg.EditorText()
		if err != nil {
			reply(nil, 500, "读取配置文件失败: "+err.Error())
			return
		}
		reply(HostLensConfigPayload{
			Path:    a.cfg.FilePath,
			Content: content,
		}, 200, "")
	case MethodHostLensConfigPut:
		var params HostLensConfigUpdateParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params: "+err.Error())
			return
		}
		if _, err := config.ValidateYAML(params.Content, "agent"); err != nil {
			reply(nil, 400, err.Error())
			return
		}
		if err := a.cfg.SaveEditor(params.Content, "agent"); err != nil {
			reply(nil, 500, "写入配置文件失败: "+err.Error())
			return
		}
		log.Printf("[agent] config updated (%s), exiting for restart...", a.cfg.FilePath)
		reply(HostLensConfigUpdateResult{
			Path:       a.cfg.FilePath,
			Restarting: true,
		}, 200, "")
		go func() {
			time.Sleep(350 * time.Millisecond)
			os.Exit(0)
		}()
	default:
		if a.handleFileRequest(ctx, env, reply) {
			return
		}
		reply(nil, 404, "unknown method: "+env.Method)
	}
}

func (a *Agent) handleStreamOpen(ctx context.Context, env Envelope, inCh <-chan Envelope, send func(Envelope) error) {
	if env.Method == MethodTerminalOpen {
		a.handleTerminalStream(ctx, env, inCh, send)
		return
	}
	if env.Method != MethodContainerLogs {
		_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: "unsupported stream method"})
		return
	}
	var params ContainerLogsParams
	if err := json.Unmarshal(env.Payload, &params); err != nil {
		_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: "invalid params"})
		return
	}
	tail := params.Tail
	if tail == "" {
		tail = "200"
	}
	err := a.docker.StreamLogs(ctx, params.ContainerID, tail, params.Follow, func(stream, line string) {
		raw, _ := json.Marshal(LogFrame{Stream: stream, Line: line})
		_ = send(Envelope{
			Type:    TypeStreamData,
			ID:      env.ID,
			Payload: raw,
		})
	})
	errMsg := ""
	if err != nil && ctx.Err() == nil {
		errMsg = err.Error()
	}
	_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: errMsg})
}

func buildAgentWSURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("agent.hub_url is required")
	}
	u, err := config.SecureURL(raw, true)
	if err != nil {
		return "", err
	}
	u.Scheme = "wss"
	if u.Path == "" || u.Path == "/" {
		u.Path = "/api/agent/connect"
	} else if !strings.HasSuffix(u.Path, "/api/agent/connect") {
		u.Path = strings.TrimRight(u.Path, "/") + "/api/agent/connect"
	}
	return u.String(), nil
}
