package server

import (
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"

	"hostlens/internal/node"
	"hostlens/internal/version"
)

func (s *Server) publicBaseURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if s.trustedProxies != nil && s.trustedProxies.IsTrustedRemote(r.RemoteAddr) {
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			scheme = strings.TrimSpace(strings.Split(proto, ",")[0])
		}
		if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
			host = strings.TrimSpace(strings.Split(fwdHost, ",")[0])
		}
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

func (s *Server) extractAgentToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (s *Server) authenticateAgent(w http.ResponseWriter, r *http.Request) (node.NodeRecord, bool) {
	ip := s.clientIP(r)
	if allowed, retryAfter := s.agentAuthLimiter.Allow(ip); !allowed {
		secs := int(math.Ceil(retryAfter.Seconds()))
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "too many failed authentication attempts, try again later")
		return node.NodeRecord{}, false
	}

	token := s.extractAgentToken(r)
	rec, ok := s.nodes.FindByToken(token)
	if !ok {
		s.agentAuthLimiter.RecordFailure(ip)
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return node.NodeRecord{}, false
	}

	s.agentAuthLimiter.RecordSuccess(ip)
	return rec, true
}

// handleAgentInstallScript serves an idempotent bash installer/upgrader for remote nodes.
// Requires a valid agent token via ?token=... or Authorization: Bearer ...
func (s *Server) handleAgentInstallScript(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.authenticateAgent(w, r)
	if !ok {
		return
	}
	token := s.extractAgentToken(r)

	baseURL := s.publicBaseURL(r)
	caddyfile := r.URL.Query().Get("caddyfile")
	if caddyfile == "" {
		caddyfile = "/etc/caddy/Caddyfile"
	}

	script := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

HUB_URL=%q
TOKEN=%q
NODE_NAME=%q
CADDYFILE=%q
BIN_PATH="/usr/local/bin/hostlens"
CFG_DIR="/etc/hostlens"
CFG_PATH="${CFG_DIR}/agent.yaml"
SERVICE_PATH="/etc/systemd/system/hostlens-agent.service"

if [ "$(id -u)" -ne 0 ]; then
  echo "请使用 root 或 sudo 运行此安装脚本" >&2
  exit 1
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
RAW_ARCH="$(uname -m)"
case "${RAW_ARCH}" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "暂不支持的架构: ${RAW_ARCH}" >&2
    exit 1
    ;;
esac

echo "[HostLens Agent] 目标节点: ${NODE_NAME} (${OS}/${ARCH})"
echo "[HostLens Agent] 从 Hub 下载二进制 (${HUB_URL})..."

TMP_BIN="${BIN_PATH}.tmp.$$"
curl -fsSL -H "Authorization: Bearer ${TOKEN}" \
  "${HUB_URL}/api/agent/binary/${OS}/${ARCH}" \
  -o "${TMP_BIN}"
chmod +x "${TMP_BIN}"

if systemctl is-active --quiet hostlens-agent 2>/dev/null; then
  echo "[HostLens Agent] 停止旧版本服务..."
  systemctl stop hostlens-agent
fi

mv -f "${TMP_BIN}" "${BIN_PATH}"

mkdir -p "${CFG_DIR}"
if [ ! -f "${CFG_PATH}" ]; then
  echo "[HostLens Agent] 写入配置文件 ${CFG_PATH}..."
  cat > "${CFG_PATH}" <<EOF
mode: "agent"
docker_socket: "/var/run/docker.sock"
caddyfile: "${CADDYFILE}"
scan_dirs:
  - "/srv"
  - "/opt/apps"
public_ip_url: "https://api.ipify.org"
agent:
  hub_url: "${HUB_URL}"
  token: "${TOKEN}"
  heartbeat_seconds: 5
  snapshot_seconds: 30
EOF
  chmod 600 "${CFG_PATH}"
else
  echo "[HostLens Agent] 保留已有配置文件 ${CFG_PATH}（如需更换 token 请手动编辑或删除后重跑）"
fi

cat > "${SERVICE_PATH}" <<'EOF'
[Unit]
Description=HostLens Agent - Multi-Server Collector
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/hostlens -mode agent -config /etc/hostlens/agent.yaml
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now hostlens-agent

echo "[HostLens Agent] 安装/升级完成！当前状态："
systemctl --no-pager -l status hostlens-agent | head -n 12 || true
`, baseURL, token, rec.Name, caddyfile)

	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(script))
}

// handleAgentBinary serves the hostlens binary for the requested os/arch.
func (s *Server) handleAgentBinary(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateAgent(w, r); !ok {
		return
	}

	goos := r.PathValue("os")
	goarch := r.PathValue("arch")
	binPath, sha256Hex, err := s.resolveAgentBinary(goos, goarch)
	if err != nil {
		status := http.StatusNotFound
		if strings.HasPrefix(err.Error(), "unsupported ") {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="hostlens-%s-%s"`, goos, goarch))
	w.Header().Set("X-HostLens-Version", version.Version)
	w.Header().Set("X-HostLens-SHA256", sha256Hex)
	w.Header().Set("Vary", "Accept-Encoding")

	if r.Method == http.MethodGet && strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
		f, err := os.Open(binPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "open binary: "+err.Error())
			return
		}
		defer f.Close()

		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		gz := gzip.NewWriter(w)
		_, _ = io.Copy(gz, f)
		_ = gz.Close()
		return
	}

	http.ServeFile(w, r, binPath)
}
