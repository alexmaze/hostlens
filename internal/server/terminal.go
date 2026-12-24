package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/terminal"
	"hostlens/internal/tunnel"
)

const (
	termWSPingPeriod = 25 * time.Second
	termWSPongWait   = 60 * time.Second
	termWSWriteWait  = 10 * time.Second
	termWSMaxMsgSize = 64 * 1024 // 64KB max single browser frame (paste/resize)
)

type terminalClientControl struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

type terminalServerControl struct {
	Type    string `json:"type"` // "ready" | "error" | "exit" | "pong"
	Message string `json:"message,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// checkTerminalWSOrigin enforces strict same-origin validation for browser WebSocket upgrades
// to prevent Cross-Site WebSocket Hijacking (CSWSH), since cookie-authenticated GET requests
// bypass standard non-GET CSRF checks.
func (s *Server) checkTerminalWSOrigin(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
		if sfs != "same-origin" && sfs != "none" {
			return false
		}
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}

	if s.cfg != nil && s.cfg.PublicURL != "" {
		pu, err := url.Parse(s.cfg.PublicURL)
		return err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, pu.Host)
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if s.trustedProxies != nil && s.trustedProxies.IsTrustedRemote(r.RemoteAddr) {
		if fwdHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fwdHost != "" {
			if strings.EqualFold(u.Host, fwdHost) {
				return true
			}
		}
	}

	return false
}

func parseUint16Query(r *http.Request, key string, fallback uint16) uint16 {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 65535 {
		return fallback
	}
	return uint16(n)
}

func (s *Server) handleNodeTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkTerminalWSOrigin(r) {
		writeAuthError(w, http.StatusForbidden, "CSRF_REJECTED", "跨站 WebSocket 请求被拒绝（Origin 校验失败）")
		return
	}

	nodeID := strings.TrimSpace(r.PathValue("id"))
	nodeView, ok := s.nodes.Get(nodeID)
	if !ok {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}

	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	if kind == "" {
		kind = terminal.KindHost
	}
	containerID := strings.TrimSpace(r.URL.Query().Get("container_id"))
	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	shell := strings.TrimSpace(r.URL.Query().Get("shell"))
	cols := parseUint16Query(r, "cols", 80)
	rows := parseUint16Query(r, "rows", 24)

	upgrader := websocket.Upgrader{
		ReadBufferSize:  8192,
		WriteBufferSize: 8192,
		CheckOrigin:     s.checkTerminalWSOrigin,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var wsWriteMu sync.Mutex
	writeWS := func(msgType int, data []byte) error {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(termWSWriteWait))
		return conn.WriteMessage(msgType, data)
	}
	writeCtrl := func(ctrl terminalServerControl) error {
		raw, _ := json.Marshal(ctrl)
		return writeWS(websocket.TextMessage, raw)
	}
	closeWithCtrl := func(ctrl terminalServerControl) {
		_ = writeCtrl(ctrl)
		wsWriteMu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		wsWriteMu.Unlock()
	}

	// Open underlying local or remote terminal session
	openCtx, openCancel := context.WithTimeout(r.Context(), 15*time.Second)
	var sess terminal.Session
	if nodeView.IsLocal {
		sess, err = s.term.Open(openCtx, terminal.OpenOptions{
			Kind:        kind,
			ContainerID: containerID,
			Cwd:         cwd,
			Shell:       shell,
			Cols:        cols,
			Rows:        rows,
		})
	} else {
		sess, err = s.hub.OpenTerminal(openCtx, nodeID, tunnel.TerminalOpenParams{
			Kind:        kind,
			ContainerID: containerID,
			Cwd:         cwd,
			Shell:       shell,
			Cols:        cols,
			Rows:        rows,
		})
	}
	openCancel()
	if err != nil {
		closeWithCtrl(terminalServerControl{
			Type:    "error",
			Message: err.Error(),
		})
		return
	}
	defer sess.Close()

	// Audit logging
	username := "admin"
	if sv, ok := sessionFromContext(r.Context()); ok && sv.Username != "" {
		username = sv.Username
	}
	ip := s.clientIP(r)
	ua := r.UserAgent()
	targetDesc := fmt.Sprintf("节点 %s (%s)", nodeView.Name, nodeID)
	if kind == terminal.KindContainer {
		shortCID := containerID
		if len(shortCID) > 12 {
			shortCID = shortCID[:12]
		}
		targetDesc += fmt.Sprintf(" · 容器 %s", shortCID)
	} else {
		targetDesc += " · 宿主机 Shell"
		if cwd != "" {
			targetDesc += fmt.Sprintf(" (%s)", cwd)
		}
	}
	startedAt := time.Now()
	if s.auth != nil {
		s.auth.RecordAudit("terminal_open", username, ip, ua, "打开终端: "+targetDesc)
	}
	log.Printf("[terminal] open %s by %s (%s)", targetDesc, username, ip)

	if err := writeCtrl(terminalServerControl{Type: "ready"}); err != nil {
		return
	}

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	touch := func() {
		lastActivity.Store(time.Now().UnixNano())
		s.touchViewer()
	}

	conn.SetReadLimit(termWSMaxMsgSize)
	_ = conn.SetReadDeadline(time.Now().Add(termWSPongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(termWSPongWait))
		s.touchViewer()
		return nil
	})

	done := make(chan struct{})
	var closeOnce sync.Once
	finish := func() {
		closeOnce.Do(func() {
			close(done)
			_ = sess.Close()
		})
	}
	defer finish()

	var exitReason atomic.Value

	// Ping + Idle timeout watchdog
	idleTimeout := s.term.IdleTimeout()
	go func() {
		pingTicker := time.NewTicker(termWSPingPeriod)
		defer pingTicker.Stop()
		for {
			select {
			case <-done:
				return
			case <-pingTicker.C:
				if sv, ok := sessionFromContext(r.Context()); ok && !s.auth.SessionActive(sv.ID) {
					exitReason.Store("登录会话已失效")
					finish()
					_ = conn.Close()
					return
				}
				last := time.Unix(0, lastActivity.Load())
				if time.Since(last) > idleTimeout {
					exitReason.Store("会话空闲超时已自动断开")
					closeWithCtrl(terminalServerControl{
						Type:   "exit",
						Reason: "会话空闲超时已自动断开",
					})
					finish()
					_ = conn.Close()
					return
				}
				wsWriteMu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(termWSWriteWait))
				err := conn.WriteMessage(websocket.PingMessage, nil)
				wsWriteMu.Unlock()
				if err != nil {
					finish()
					return
				}
			}
		}
	}()

	// Goroutine: PTY/Exec stdout -> Browser WebSocket
	go func() {
		defer finish()
		buf := make([]byte, 4096)
		for {
			n, rerr := sess.Read(buf)
			if n > 0 {
				touch()
				if werr := writeWS(websocket.BinaryMessage, buf[:n]); werr != nil {
					return
				}
			}
			if rerr != nil {
				reason := "终端会话已结束"
				if !errors.Is(rerr, io.EOF) && !isBenignTerminalClose(rerr) {
					reason = rerr.Error()
				}
				exitReason.Store(reason)
				closeWithCtrl(terminalServerControl{
					Type:   "exit",
					Reason: reason,
				})
				return
			}
		}
	}()

	// Main loop: Browser WebSocket -> PTY/Exec stdin & resize
	for {
		msgType, payload, rerr := conn.ReadMessage()
		if rerr != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(termWSPongWait))
		touch()

		switch msgType {
		case websocket.BinaryMessage:
			if len(payload) > 0 {
				if _, werr := sess.Write(payload); werr != nil {
					goto cleanup
				}
			}
		case websocket.TextMessage:
			var ctrl terminalClientControl
			if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
				switch ctrl.Type {
				case "resize":
					_ = sess.Resize(ctrl.Cols, ctrl.Rows)
				case "ping":
					_ = writeCtrl(terminalServerControl{Type: "pong"})
				}
			}
		}
	}

cleanup:
	finish()
	dur := time.Since(startedAt).Round(time.Second)
	reasonStr, _ := exitReason.Load().(string)
	detail := fmt.Sprintf("关闭终端: %s（时长 %s）", targetDesc, dur)
	if reasonStr != "" {
		detail += " · " + reasonStr
	}
	if s.auth != nil {
		s.auth.RecordAudit("terminal_close", username, ip, ua, detail)
	}
	log.Printf("[terminal] close %s duration=%s", targetDesc, dur)
}

func isBenignTerminalClose(err error) bool {
	if err == nil {
		return true
	}
	msg := err.Error()
	return msg == "EOF" ||
		strings.Contains(msg, "input/output error") ||
		strings.Contains(msg, "use of closed network connection") ||
		strings.Contains(msg, "file already closed")
}
