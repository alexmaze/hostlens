package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"hostlens/internal/node"
	"hostlens/internal/subhub"
	"hostlens/internal/tunnel"
	"hostlens/internal/xray"
)

func (s *Server) registerXray(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent/xray/{arch}/{version}", s.serveXrayPackage)
	for _, route := range []struct{ method, action string }{
		{"GET", "info"}, {"GET", "logs"}, {"GET", "release"}, {"GET", "suggest"}, {"GET", "tasks/{taskId}"},
		{"POST", "probe"}, {"POST", "preflight"}, {"POST", "share"}, {"POST", "install"}, {"PUT", "config"}, {"POST", "rotate"}, {"POST", "upgrade"},
		{"POST", "rollback"}, {"POST", "uninstall"}, {"POST", "sync"}, {"POST", "reachability"},
	} {
		mux.HandleFunc(route.method+" /api/subhub/xray/{id}/"+route.action, func(w http.ResponseWriter, r *http.Request) {
			action := route.action
			if r.PathValue("taskId") != "" {
				action = "task"
			}
			s.xrayAPI(w, r, action)
		})
	}
}

func (s *Server) serveXrayPackage(w http.ResponseWriter, r *http.Request) {
	n, ok := s.authenticateAgent(w, r)
	if !ok {
		return
	}
	if s.xrFetch == nil || !slices.Contains(n.Capabilities, xray.Capability) || normalizeGOARCH(n.Arch) != r.PathValue("arch") {
		writeError(w, 403, "未授权")
		return
	}
	rel, e := s.xrCatalog.Resolve(r.Context(), r.PathValue("arch"), r.PathValue("version"))
	if e != nil || rel.Version != r.PathValue("version") {
		writeError(w, 409, "版本已变化")
		return
	}
	b, e := s.xrFetch(r.Context(), rel)
	if e != nil {
		writeError(w, 502, e.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	_, _ = w.Write(b)
}

func (s *Server) xrCall(ctx context.Context, n node.NodeView, q xray.Request) (xray.Result, error) {
	var out xray.Result
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if n.IsLocal && s.xrPolicy.XrayManage {
		return s.xr.Execute(ctx, q)
	}
	if n.IsLocal || !slices.Contains(n.Capabilities, xray.Capability) {
		return out, errors.New("请升级 Agent 并在目标机 policy.yaml 启用 xray_manage")
	}
	if !n.Online {
		return out, errors.New("服务器离线")
	}
	e := s.hub.Request(ctx, n.ID, xray.Method, q, &out)
	return out, e
}

func (s *Server) xrayAPI(w http.ResponseWriter, r *http.Request, action string) {
	w.Header().Set("Cache-Control", "no-store")
	if s.subhub == nil || s.xr == nil {
		writeError(w, 503, "订阅存储未初始化")
		return
	}
	id := r.PathValue("id")
	n, ok := s.nodes.GetView(id)
	if !ok {
		writeError(w, 404, "服务器不存在")
		return
	}
	if n.IsLocal && !s.xrPolicy.XrayManage || !n.IsLocal && !slices.Contains(n.Capabilities, xray.Capability) {
		writeError(w, 403, "请在目标机配置目录的 policy.yaml 启用 xray_manage 并重启 HostLens")
		return
	}
	if !n.IsLocal && !n.Online {
		writeError(w, 409, "服务器离线")
		return
	}
	ctx := r.Context()
	var q xray.Request
	if r.Method != "GET" {
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&q) != nil {
			writeError(w, 400, "请求参数无效")
			return
		}
	}
	q.Action = action
	q.TaskID = ""
	t := subhub.ManagedTask{Action: action, IP: s.clientIP(r)}
	if sess, ok := sessionFromContext(ctx); ok {
		t.User = sess.Username
	}
	switch action {
	case "release":
		rel, err := s.xrCatalog.Latest(ctx, normalizeGOARCH(n.Arch))
		if err != nil {
			writeError(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, rel)
		return
	case "info", "task", "logs", "suggest", "preflight":
	case "sync":
		if !s.requireGrant(w, r, "xray", id) {
			return
		}
		if e := s.syncXray(ctx, id); e != nil {
			writeError(w, 409, e.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	case "reachability":
		q.Action = "info"
	case "share", "probe":
		if !s.requireGrant(w, r, "xray", id) {
			return
		}
	default:
		if !s.requireGrant(w, r, "xray", id) {
			return
		}
		if action == "install" || action == "config" {
			t.Name = q.Settings.Name
			t.Publish = q.Publish
		}
		var e error
		t, e = s.subhub.BeginManaged(id, t)
		if e != nil {
			writeError(w, 409, e.Error())
			return
		}
		q.TaskID = t.ID
	}
	res, err := s.xrCall(ctx, n, q)
	if q.TaskID != "" || action == "share" || action == "probe" || action == "logs" {
		outcome := "ok"
		if err != nil {
			outcome = "failed"
		}
		s.auth.RecordAudit("xray_"+action, t.User, t.IP, r.UserAgent(), id+" "+outcome)
	}
	if err != nil {
		if q.TaskID != "" {
			// A lost response may mean the task is already running. The watcher
			// reconciles uncertain delivery against the Agent's durable task ID.
			var ce *tunnel.CallError
			if n.IsLocal || errors.As(err, &ce) {
				_ = s.subhub.FinishManaged(id, t.ID, "", "", "", false)
			}
		}
		writeError(w, 400, err.Error())
		return
	}
	info := res.Info
	switch action {
	case "share":
		writeJSON(w, 200, map[string]string{"url": res.Link})
		return
	case "reachability":
		if info.Status != "managed" {
			writeError(w, 400, "未托管")
			return
		}
		check, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		conn, e := subhub.DialPublic(check, "tcp", net.JoinHostPort(info.Settings.Address, strconv.Itoa(info.Settings.Port)))
		if e == nil {
			conn.Close()
		}
		writeJSON(w, 200, map[string]bool{"reachable": e == nil})
		return
	case "task":
		if info.Task.ID != r.PathValue("taskId") {
			writeError(w, 404, "任务不存在")
			return
		}
	case "preflight":
		if info.Status == "empty" {
			rel, e := s.xrCatalog.Resolve(ctx, normalizeGOARCH(n.Arch), q.Version)
			if e != nil {
				writeError(w, 502, e.Error())
				return
			}
			info.Version = rel.Version
		}
	}
	_, info.Pending = s.subhub.ManagedTasks()[id]
	writeJSON(w, 200, info)
}

func (s *Server) watchXray(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for id := range s.subhub.ManagedTasks() {
				_ = s.syncXray(ctx, id)
			}
		}
	}
}

func (s *Server) syncXray(ctx context.Context, id string) error {
	s.xrSync.Lock()
	defer s.xrSync.Unlock()
	t, ok := s.subhub.ManagedTasks()[id]
	if !ok {
		return nil
	}
	n, ok := s.nodes.GetView(id)
	if !ok {
		return subhub.ErrMissing
	}
	res, e := s.xrCall(ctx, n, xray.Request{Action: "task"})
	if e != nil {
		return e
	}
	job := res.Info.Task
	if job.ID != t.ID {
		if time.Since(time.Unix(t.Started, 0)) < time.Minute {
			return errors.New("等待服务器确认")
		}
		job.State = "failed"
	}
	if job.State == "running" {
		return errors.New("任务执行中")
	}
	success := job.State == "success"
	if success {
		res, e = s.xrCall(ctx, n, xray.Request{Action: "sync"})
		if e != nil {
			return e
		}
		if res.Info.Task.ID != t.ID {
			return errors.New("任务已变化")
		}
	}
	e = s.subhub.FinishManaged(id, t.ID, res.Instance, res.Info.Settings.Name, res.Link, success)
	if e == nil {
		s.auth.RecordAudit("xray_"+t.Action+"_result", t.User, t.IP, "", id+" "+job.State)
	}
	return e
}
