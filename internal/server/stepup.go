package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type grant struct{ session, action, target string }
type stepStore struct {
	sync.Mutex
	grants map[grant]time.Time
}

func (s *stepStore) clear() { s.Lock(); defer s.Unlock(); s.grants = nil }
func (s *stepStore) put(g grant) {
	s.Lock()
	defer s.Unlock()
	if s.grants == nil {
		s.grants = make(map[grant]time.Time)
	}
	for k, until := range s.grants {
		if !time.Now().Before(until) {
			delete(s.grants, k)
		}
	}
	s.grants[g] = time.Now().Add(5 * time.Minute)
}
func (s *stepStore) valid(g grant, consume bool) bool {
	s.Lock()
	defer s.Unlock()
	if !time.Now().Before(s.grants[g]) {
		return false
	}
	if consume && (g.action == "policy" || g.action == "credential" || g.action == "delete" || g.action == "create" || g.action == "batch" || g.action == "revoke" || g.action == "enrollment") {
		delete(s.grants, g)
	}
	return true
}
func (s *Server) handleStepUp(w http.ResponseWriter, r *http.Request) {
	sess, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, 401, "请登录")
		return
	}
	var in struct{ Action, Target, Code string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in) != nil || in.Action == "" || in.Target == "" {
		writeError(w, 400, "授权参数错误")
		return
	}
	g := grant{sess.ID, in.Action, in.Target}
	if !s.steps.valid(g, false) {
		if in.Code == "" {
			writeError(w, 428, "需要验证")
			return
		}
		ip := s.clientIP(r)
		if !s.checkWebRateLimit(w, ip) {
			return
		}
		if !s.auth.StepUp(sess.ID, in.Code) {
			s.recordWebAuthFailure(ip)
			s.auth.RecordAudit("step_up_failed", sess.Username, ip, r.UserAgent(), "")
			writeError(w, 403, "动态验证码错误或已使用，请等待新验证码")
			return
		}
		s.recordWebAuthSuccess(ip)
		s.steps.put(g)
		s.auth.RecordAudit("step_up", sess.Username, ip, r.UserAgent(), "TOTP")
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) requireGrant(w http.ResponseWriter, r *http.Request, action, target string) bool {
	if s.disableAuthForTest {
		return true
	}
	sess, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, 401, "请登录")
		return false
	}
	if !s.steps.valid(grant{sess.ID, action, target}, true) {
		s.auth.RecordAudit("authorization_required", sess.Username, s.clientIP(r), r.UserAgent(), action+" "+target)
		writeJSON(w, 428, map[string]string{"code": "STEP_UP", "action": action, "target": target, "error": "需要动态验证码"})
		return false
	}
	return true
}

type auditWriter struct {
	http.ResponseWriter
	status int
	detail string
}

func (w *auditWriter) WriteHeader(code int)        { w.status = code; w.ResponseWriter.WriteHeader(code) }
func (w *auditWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *auditWriter) Flush()                      { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (s *Server) privileged(action string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target := r.PathValue("id")
		if target == "" {
			target = "@hub"
		}
		op := action
		if op == "credential" && r.URL.Query().Get("revoke") == "true" {
			op = "revoke"
		}
		if op == "batch" {
			ids := r.URL.Query()["id"]
			sort.Strings(ids)
			if len(ids) == 0 || len(ids) > 256 {
				writeError(w, 400, "请指定升级节点")
				return
			}
			for _, id := range ids {
				if _, ok := s.nodes.Get(id); !ok || strings.Contains(id, ",") {
					writeError(w, 400, "无效节点")
					return
				}
			}
			target = strings.Join(ids, ",")
		}
		if !s.requireGrant(w, r, op, target) {
			return
		}
		if op == "terminal" {
			h(w, r)
			return
		}
		out := &auditWriter{ResponseWriter: w, status: 200}
		h(out, r)
		if sess, ok := sessionFromContext(r.Context()); ok {
			s.auth.RecordAudit(op, sess.Username, s.clientIP(r), r.UserAgent(), fmt.Sprintf("%s %s HTTP %d", r.Pattern, target, out.status)+out.detail)
		}
	}
}
