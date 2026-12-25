package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/tunnel"
)

func (s *Server) handlePolicy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	n, ok := s.nodes.GetView(r.PathValue("id"))
	if !ok {
		writeError(w, 404, "节点不存在")
		return
	}
	if !n.IsLocal {
		if !n.Online {
			writeError(w, 503, "节点离线，无法访问权限策略")
			return
		}
		if !slices.Contains(n.Capabilities, tunnel.CapSecure) || !slices.Contains(n.Capabilities, tunnel.CapPolicy) {
			writeError(w, 400, "请先升级并完成 Agent 安全迁移")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if r.Method != http.MethodPut {
		var view config.PolicyView
		if n.IsLocal {
			var err error
			view, err = s.policy.View()
			if err != nil {
				writeError(w, 409, err.Error())
				return
			}
		} else if err := s.hub.Request(ctx, n.ID, tunnel.MethodPolicyGet, nil, &view); err != nil {
			writeTunnelError(w, err)
			return
		}
		writeJSON(w, 200, view)
		return
	}
	req, err := config.DecodePolicyUpdate(http.MaxBytesReader(w, r.Body, 512*1024))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var result config.PolicyResult
	if n.IsLocal {
		if s.xr != nil {
			if !s.xr.LockControl() {
				writeError(w, 409, "Xray 任务执行中，请稍后重试")
				return
			}
			defer s.xr.UnlockControl()
		}
		var status int
		result, status, err = s.policy.Save(req)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
	} else if err = s.hub.Request(ctx, n.ID, tunnel.MethodPolicyPut, req, &result); err != nil {
		writeTunnelError(w, err)
		return
	}
	if out, ok := w.(*auditWriter); ok {
		out.detail = " " + strings.Join(result.Changes, ", ")
	}
	writeJSON(w, 200, result)
	if n.IsLocal {
		_ = http.NewResponseController(w).Flush()
		s.triggerSelfRestart()
	}
}
