package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"hostlens/internal/subhub"
	"hostlens/internal/tunnel"
)

func (s *Server) registerSubhubRoutes(mux *http.ServeMux) {
	// Management stays behind the normal Web session and CSRF checks.
	for _, pattern := range []string{
		"GET /api/subhub",
		"POST /api/subhub/templates", "GET /api/subhub/templates/{id}", "PUT /api/subhub/templates/{id}", "DELETE /api/subhub/templates/{id}",
		"POST /api/subhub/preview", "POST /api/subhub/sources/{id}/original", "POST /api/subhub/devices/{id}/pause",
		"POST /api/subhub/sources", "PUT /api/subhub/sources/{id}", "DELETE /api/subhub/sources/{id}",
		"POST /api/subhub/sources/{id}/refresh",
		"POST /api/subhub/devices", "PUT /api/subhub/devices/{id}", "DELETE /api/subhub/devices/{id}",
		"POST /api/subhub/devices/{id}/link", "POST /api/subhub/devices/{id}/rotate",
		"POST /api/subhub/xray/{id}",
	} {
		mux.HandleFunc(pattern, s.handleSubhub)
	}
	s.registerXray(mux)
	mux.HandleFunc("GET /sub/{key}", s.downloadProfile)
	mux.HandleFunc("/sub/", http.NotFound)
}

func (s *Server) downloadProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.subhub == nil {
		http.NotFound(w, r)
		return
	}
	_, err := s.subhub.ServeDownload(r.PathValue("key"), func(sub subhub.Subscription) bool {
		return writeSubscription(w, sub) && r.Method == http.MethodGet
	})
	if errors.Is(err, subhub.ErrMissing) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
}

func writeSubscription(w http.ResponseWriter, sub subhub.Subscription) bool {
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="HostLens.yaml"`)
	if sub.UserInfo != "" {
		w.Header().Set("Subscription-Userinfo", sub.UserInfo)
	}
	n, err := w.Write(sub.Body)
	return err == nil && n == len(sub.Body)
}

func (s *Server) handleSubhub(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.subhub == nil {
		writeJSON(w, 503, map[string]string{"error": "订阅存储未初始化，请检查数据目录和密钥"})
		return
	}
	id := r.PathValue("id")
	var result any = map[string]bool{"ok": true}
	var err error
	decode := func(v any) bool {
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 5<<20)).Decode(v) != nil {
			writeJSON(w, 400, map[string]string{"error": "请求格式无效或内容过大"})
			return false
		}
		return true
	}
	switch r.Pattern {
	case "GET /api/subhub/templates/{id}":
		result, err = s.subhub.Template(id)
	case "POST /api/subhub/templates", "PUT /api/subhub/templates/{id}":
		var in subhub.Version
		if !decode(&in) {
			return
		}
		id, err = s.subhub.SaveTemplate(id, in)
		result = map[string]string{"id": id}
	case "DELETE /api/subhub/templates/{id}":
		err = s.subhub.RemoveTemplate(id)
	case "POST /api/subhub/devices/{id}/pause":
		var in struct {
			Paused bool `json:"paused"`
		}
		if !decode(&in) {
			return
		}
		err = s.subhub.Pause(id, in.Paused)
	case "POST /api/subhub/preview":
		var in struct {
			Device subhub.DeviceInfo `json:"device"`
			YAML   string            `json:"yaml"`
		}
		if !decode(&in) {
			return
		}
		var body string
		body, err = s.subhub.Preview(in.Device, in.YAML)
		result = map[string]string{"body": body}
	case "POST /api/subhub/sources/{id}/original":
		var body string
		body, err = s.subhub.Original(id)
		result = map[string]string{"body": body}
	case "GET /api/subhub":
		result = s.subhub.View()
	case "POST /api/subhub/sources", "PUT /api/subhub/sources/{id}":
		var in subhub.SourceInput
		if !decode(&in) {
			return
		}
		if in.NodeID != "" {
			if _, ok := s.nodes.Get(in.NodeID); !ok {
				err = errors.New("关联服务器不存在")
				break
			}
		}
		err = s.subhub.SaveSource(r.Context(), id, in)
	case "DELETE /api/subhub/sources/{id}":
		err = s.subhub.Remove(id, false)
	case "POST /api/subhub/sources/{id}/refresh":
		err = s.subhub.Refresh(r.Context(), id)
	case "POST /api/subhub/devices", "PUT /api/subhub/devices/{id}":
		var in subhub.DeviceInfo
		if !decode(&in) {
			return
		}
		in.ID = id
		id, err = s.subhub.SaveDevice(in)
		result = map[string]string{"id": id}
	case "DELETE /api/subhub/devices/{id}":
		err = s.subhub.Remove(id, true)
	case "POST /api/subhub/devices/{id}/link", "POST /api/subhub/devices/{id}/rotate":
		var path string
		path, err = s.subhub.Link(id, r.Pattern == "POST /api/subhub/devices/{id}/rotate")
		result = map[string]string{"path": path}
	case "POST /api/subhub/xray/{id}":
		var in tunnel.XrayRequest
		if !decode(&in) {
			return
		}
		if !in.Valid() {
			err = errors.New("操作不支持或尚未确认")
			break
		}
		if in.Action != "status" && !s.requireGrant(w, r, "xray", id) {
			return
		}
		result, err = s.manageXray(r.Context(), id, in)
		if in.Action != "status" {
			if sess, ok := sessionFromContext(r.Context()); ok {
				outcome := "ok"
				if err != nil {
					outcome = "failed"
				}
				s.auth.RecordAudit("xray_"+in.Action, sess.Username, s.clientIP(r), r.UserAgent(), id+" "+outcome)
			}
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		status := 400
		if errors.Is(err, subhub.ErrMissing) {
			status = 404
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) manageXray(ctx context.Context, id string, in tunnel.XrayRequest) (tunnel.XrayStatus, error) {
	var status tunnel.XrayStatus
	node, ok := s.nodes.GetView(id)
	if !ok {
		return status, subhub.ErrMissing
	}
	if node.IsLocal {
		if in.Action != "status" && s.xr != nil {
			if !s.xr.LockControl() {
				return status, errors.New("Xray 任务执行中")
			}
			defer s.xr.UnlockControl()
		}
		return tunnel.ControlXray(ctx, in)
	}
	if !node.Online {
		return status, errors.New("服务器离线")
	}
	if !slices.Contains(node.Capabilities, tunnel.CapXray) {
		return status, errors.New("请先在服务器总览中升级该节点的 Agent")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	err := s.hub.Request(ctx, id, tunnel.MethodXray, in, &status)
	return status, err
}
