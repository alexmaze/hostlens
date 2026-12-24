package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
)

func (s *Server) nodeEvent(event, id, ip string) {
	if s.auth != nil {
		s.auth.RecordAudit(event, "agent", ip, "", "node="+id)
	}
}

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if ok, _ := s.agentAuthLimiter.Allow(ip); !ok {
		writeError(w, 429, "too many attempts")
		return
	}
	var body struct {
		Digest string `json:"token_hash"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeError(w, 400, "invalid enrollment")
		return
	}
	id, err := s.nodes.Enroll(s.extractAgentToken(r), body.Digest)
	if err != nil {
		if !errors.Is(err, node.ErrCredential) {
			writeError(w, 500, "failed to persist enrollment")
			return
		}
		s.agentAuthLimiter.RecordFailure(ip)
		s.nodeEvent("enrollment_failed", "", ip)
		writeError(w, 401, "凭据无效或已过期")
		return
	}
	s.nodeEvent("agent_enrolled", id, ip)
	writeJSON(w, 200, map[string]string{"node_id": id})
}

func (s *Server) enrollmentResponse(w http.ResponseWriter, status int, id, code string, expiry int64) {
	view, _ := s.nodes.GetView(id)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{"node": view, "node_id": id, "enrollment_code": code, "expires_at": time.Unix(expiry, 0).UTC(),
		"install_command": fmt.Sprintf("sudo /usr/local/bin/hostlens -config /etc/hostlens/agent.yaml -hub '%s' enroll", s.cfg.PublicURL)})
}

func (s *Server) issueCode(w http.ResponseWriter, r *http.Request, revoke bool) {
	id := r.PathValue("id")
	if _, err := config.SecureURL(s.cfg.PublicURL, false); err != nil {
		writeError(w, 409, "请先配置 HTTPS public_url")
		return
	}
	code, expiry, err := s.nodes.IssueEnrollment(id, revoke)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	if revoke {
		s.hub.Disconnect(id)
		s.transfers.revoke(id)
	}
	s.enrollmentResponse(w, 200, id, code, expiry)
}

func (s *Server) handleRotateNodeToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if r.URL.Query().Get("revoke") == "true" {
		s.issueCode(w, r, true)
		return
	}
	rec, ok := s.nodes.Get(id)
	if !ok || rec.IsLocal {
		writeError(w, 400, "invalid node")
		return
	}
	if !s.nodes.IsOnline(id) {
		writeError(w, http.StatusConflict, "节点已离线，未轮换或撤销凭据")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var digest string
	if err := s.hub.Request(ctx, id, tunnel.MethodRotate, nil, &digest); err != nil {
		writeTunnelError(w, err)
		return
	}
	if err := s.nodes.CommitRotation(id, rec.TokenHash, digest); err != nil {
		writeError(w, 409, "轮换未提交")
		return
	}
	s.hub.Disconnect(id)
	s.transfers.revoke(id)
	writeJSON(w, 200, map[string]any{"node_id": id, "reconnecting": true})
}
