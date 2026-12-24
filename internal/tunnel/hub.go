package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/collector"
	"hostlens/internal/node"
)

var (
	ErrNodeOffline = errors.New("node is offline")
	ErrSessionDone = errors.New("agent session closed")
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 45 * time.Second
	pingPeriod = 15 * time.Second
	maxMsgSize = 16 * 1024 * 1024 // 16MB max snapshot payload
)

type CallError struct {
	Status  int
	Message string
}

func (e *CallError) Error() string {
	return e.Message
}

type Hub struct {
	store           *node.Store
	mu              sync.RWMutex
	sessions        map[string]*AgentSession
	closed          bool
	sessionWG       sync.WaitGroup
	seq             atomic.Uint64
	onHello         func(nodeID string, hp HelloPayload)
	reportingActive atomic.Bool
}

func NewHub(store *node.Store) *Hub {
	return &Hub{
		store:    store,
		sessions: make(map[string]*AgentSession),
	}
}

func (h *Hub) SetOnHello(fn func(nodeID string, hp HelloPayload)) {
	h.mu.Lock()
	h.onHello = fn
	h.mu.Unlock()
}

// IsReportingActive reports whether viewers are currently active and agents should push periodic metrics.
func (h *Hub) IsReportingActive() bool {
	return h.reportingActive.Load()
}

// SetReportingActive switches all adaptive-capable agents between active and idle reporting modes.
func (h *Hub) SetReportingActive(active bool, wake bool) {
	h.reportingActive.Store(active)
	raw, err := json.Marshal(ReportModePayload{Active: active, Wake: wake})
	if err != nil {
		return
	}
	env := Envelope{Type: TypeReportMode, Payload: raw}

	h.mu.RLock()
	targets := make([]*AgentSession, 0, len(h.sessions))
	for _, sess := range h.sessions {
		if sess.supportsAdaptive.Load() {
			targets = append(targets, sess)
		}
	}
	h.mu.RUnlock()

	for _, sess := range targets {
		go func(s *AgentSession) {
			_ = s.writeEnvelope(env)
		}(sess)
	}
}

func (h *Hub) nextID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, h.seq.Add(1))
}

func (h *Hub) ServeAgent(nodeID string, conn *websocket.Conn, remoteIP string) {
	sess := newAgentSession(nodeID, conn, remoteIP, h)

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		sess.Close()
		return
	}
	h.sessionWG.Add(1)
	defer h.sessionWG.Done()
	if old, ok := h.sessions[nodeID]; ok {
		old.Close()
	}
	h.sessions[nodeID] = sess
	h.mu.Unlock()

	h.store.SetOnline(nodeID, true, nil)
	if remoteIP != "" {
		log.Printf("[tunnel] node %s connected (remote_ip=%s)", nodeID, remoteIP)
	} else {
		log.Printf("[tunnel] node %s connected", nodeID)
	}

	sess.run()

	h.mu.Lock()
	if cur, ok := h.sessions[nodeID]; ok && cur == sess {
		delete(h.sessions, nodeID)
		h.store.SetOnline(nodeID, false, nil)
		log.Printf("[tunnel] node %s disconnected", nodeID)
	}
	h.mu.Unlock()
}

// Close drains all agent handlers, including replaced sessions. HTTP server
// shutdown leaves upgraded WebSocket connections to the application.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	for _, sess := range h.sessions {
		sess.Close()
	}
	h.mu.Unlock()
	h.sessionWG.Wait()
}

func (h *Hub) Disconnect(nodeID string) {
	h.mu.Lock()
	sess, ok := h.sessions[nodeID]
	if ok {
		delete(h.sessions, nodeID)
	}
	h.mu.Unlock()
	if ok {
		sess.Close()
		h.store.SetOnline(nodeID, false, nil)
	}
}

func (h *Hub) getSession(nodeID string) (*AgentSession, error) {
	h.mu.RLock()
	sess, ok := h.sessions[nodeID]
	h.mu.RUnlock()
	if !ok {
		return nil, ErrNodeOffline
	}
	return sess, nil
}

// RemoteIP returns the observed public remote IP of the currently connected agent session, if any.
func (h *Hub) RemoteIP(nodeID string) string {
	h.mu.RLock()
	sess, ok := h.sessions[nodeID]
	h.mu.RUnlock()
	if !ok {
		return ""
	}
	return sess.remoteIP
}

// Request sends an RPC request to a connected agent and unmarshals the payload into out.
func (h *Hub) Request(ctx context.Context, nodeID, method string, params any, out any) error {
	sess, err := h.getSession(nodeID)
	if err != nil {
		return err
	}

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}

	reqID := h.nextID("req")
	ch := make(chan Envelope, 1)
	sess.addPending(reqID, ch)
	defer sess.removePending(reqID)

	if err := sess.writeEnvelope(Envelope{
		Type:    TypeReq,
		ID:      reqID,
		Method:  method,
		Payload: rawParams,
	}); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-sess.done:
		return ErrSessionDone
	case res := <-ch:
		if res.Error != "" {
			status := res.Status
			if status == 0 {
				status = 500
			}
			return &CallError{Status: status, Message: res.Error}
		}
		if out != nil && len(res.Payload) > 0 {
			if err := json.Unmarshal(res.Payload, out); err != nil {
				return err
			}
		}
		return nil
	}
}

// StreamContainerLogs opens a multiplexed log stream on the remote agent.
func (h *Hub) StreamContainerLogs(ctx context.Context, nodeID, containerID, tail string, follow bool, onLine func(stream, line string)) error {
	sess, err := h.getSession(nodeID)
	if err != nil {
		return err
	}

	params, _ := json.Marshal(ContainerLogsParams{
		ContainerID: containerID,
		Tail:        tail,
		Follow:      follow,
	})

	streamID := h.nextID("stm")
	ch := make(chan Envelope, 128)
	sess.addStream(streamID, ch)
	defer func() {
		sess.removeStream(streamID)
		_ = sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: streamID})
	}()

	if err := sess.writeEnvelope(Envelope{
		Type:    TypeStreamOpen,
		ID:      streamID,
		Method:  MethodContainerLogs,
		Payload: params,
	}); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sess.done:
			return ErrSessionDone
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			switch msg.Type {
			case TypeStreamData:
				var frame LogFrame
				if err := json.Unmarshal(msg.Payload, &frame); err == nil {
					onLine(frame.Stream, frame.Line)
				}
			case TypeStreamClose:
				if msg.Error != "" {
					return errors.New(msg.Error)
				}
				return nil
			}
		}
	}
}

type AgentSession struct {
	nodeID               string
	conn                 *websocket.Conn
	remoteIP             string
	hub                  *Hub
	supportsAdaptive     atomic.Bool
	supportsTerminal     atomic.Bool
	supportsSubscription atomic.Bool

	writeMu sync.Mutex
	done    chan struct{}
	once    sync.Once

	pendingMu sync.Mutex
	pending   map[string]chan Envelope

	streamMu sync.Mutex
	streams  map[string]chan Envelope
}

func newAgentSession(nodeID string, conn *websocket.Conn, remoteIP string, hub *Hub) *AgentSession {
	return &AgentSession{
		nodeID:   nodeID,
		conn:     conn,
		remoteIP: remoteIP,
		hub:      hub,
		done:     make(chan struct{}),
		pending:  make(map[string]chan Envelope),
		streams:  make(map[string]chan Envelope),
	}
}

func (s *AgentSession) Close() {
	s.once.Do(func() {
		close(s.done)
		_ = s.conn.Close()
	})
}

func (s *AgentSession) addPending(id string, ch chan Envelope) {
	s.pendingMu.Lock()
	s.pending[id] = ch
	s.pendingMu.Unlock()
}

func (s *AgentSession) removePending(id string) {
	s.pendingMu.Lock()
	delete(s.pending, id)
	s.pendingMu.Unlock()
}

func (s *AgentSession) addStream(id string, ch chan Envelope) {
	s.streamMu.Lock()
	s.streams[id] = ch
	s.streamMu.Unlock()
}

func (s *AgentSession) removeStream(id string) {
	s.streamMu.Lock()
	delete(s.streams, id)
	s.streamMu.Unlock()
}

func (s *AgentSession) writeEnvelope(env Envelope) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return s.conn.WriteJSON(env)
}

func (s *AgentSession) writePing() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return s.conn.WriteMessage(websocket.PingMessage, nil)
}

func (s *AgentSession) run() {
	defer s.Close()

	s.conn.SetReadLimit(maxMsgSize)
	_ = s.conn.SetReadDeadline(time.Now().Add(pongWait))
	s.conn.SetPongHandler(func(string) error {
		_ = s.conn.SetReadDeadline(time.Now().Add(pongWait))
		s.hub.store.TouchLastSeen(s.nodeID)
		return nil
	})

	// Ping loop
	go func() {
		ticker := time.NewTicker(pingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
				if err := s.writePing(); err != nil {
					s.Close()
					return
				}
			}
		}
	}()

	for {
		var env Envelope
		if err := s.conn.ReadJSON(&env); err != nil {
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(pongWait))

		switch env.Type {
		case TypeHello:
			var hp HelloPayload
			if json.Unmarshal(env.Payload, &hp) == nil {
				for _, cap := range hp.Capabilities {
					switch cap {
					case CapAdaptiveReport:
						s.supportsAdaptive.Store(true)
					case CapSubscription:
						s.supportsSubscription.Store(true)
					case CapTerminal:
						s.supportsTerminal.Store(true)
					}
				}
				s.hub.store.SetOnline(s.nodeID, true, &node.HelloMeta{
					AgentVersion: hp.Version,
					BinarySHA256: hp.BinarySHA256,
					Capabilities: hp.Capabilities,
					OS:           hp.OS,
					Arch:         hp.Arch,
					Hostname:     hp.Hostname,
				})
				if s.supportsAdaptive.Load() {
					active := s.hub.IsReportingActive()
					if raw, err := json.Marshal(ReportModePayload{Active: active, Wake: false}); err == nil {
						go func() {
							_ = s.writeEnvelope(Envelope{Type: TypeReportMode, Payload: raw})
						}()
					}
				}
				s.hub.mu.RLock()
				cb := s.hub.onHello
				s.hub.mu.RUnlock()
				if cb != nil {
					cb(s.nodeID, hp)
				}
			}
		case TypeHost:
			var info collector.HostInfo
			if json.Unmarshal(env.Payload, &info) == nil {
				if info.PublicIP == "" && s.remoteIP != "" {
					info.PublicIP = s.remoteIP
				}
				s.hub.store.UpdateHost(s.nodeID, info)
			}
		case TypeSnapshot:
			var snap collector.Snapshot
			if json.Unmarshal(env.Payload, &snap) == nil {
				s.hub.store.UpdateSnapshot(s.nodeID, snap)
			}
		case TypeRes:
			s.pendingMu.Lock()
			ch, ok := s.pending[env.ID]
			s.pendingMu.Unlock()
			if ok {
				select {
				case ch <- env:
				default:
				}
			}
		case TypeStreamData, TypeStreamClose:
			s.streamMu.Lock()
			ch, ok := s.streams[env.ID]
			s.streamMu.Unlock()
			if ok {
				if strings.HasPrefix(env.ID, "sub-") {
					// A TLS stream cannot tolerate dropped frames. Terminate only
					// this stream on backpressure, leaving the control loop live.
					select {
					case ch <- env:
					default:
						s.removeStream(env.ID)
						close(ch)
					}
					continue
				}
				select {
				case ch <- env:
				default:
					// Drop frame if consumer is stalled on data; block slightly for close
					if env.Type == TypeStreamClose {
						select {
						case ch <- env:
						case <-time.After(100 * time.Millisecond):
						}
					}
				}
			}
		}
	}
}
