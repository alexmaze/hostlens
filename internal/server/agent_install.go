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
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

func (s *Server) extractAgentToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	return ""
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
		s.nodeEvent("agent_auth_failed", "", ip)
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return node.NodeRecord{}, false
	}

	s.agentAuthLimiter.RecordSuccess(ip)
	return rec, true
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

	_, manifest, err := s.signedRelease()
	if err != nil || manifest.Check("hostlens-"+goos+"-"+goarch, binPath) != nil {
		s.nodeEvent("release_rejected", "", s.clientIP(r))
		writeError(w, 409, "二进制验签失败")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="hostlens-%s-%s"`, goos, goarch))
	w.Header().Set("X-HostLens-Version", version.Version)
	w.Header().Set("X-HostLens-SHA256", sha256Hex)
	w.Header().Set("Vary", "Accept-Encoding")

	compress := r.Method == http.MethodGet && strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip")
	if rawPart := r.PathValue("part"); compress || rawPart != "" {
		f, err := os.Open(binPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "open binary: "+err.Error())
			return
		}
		defer f.Close()

		var src io.Reader = f
		if rawPart != "" {
			part, err := strconv.ParseInt(rawPart, 10, 64)
			size := manifest.Assets["hostlens-"+goos+"-"+goarch].Size
			if err != nil || part < 0 || part > (size-1)/tunnel.UpgradePartSize {
				writeError(w, http.StatusBadRequest, "invalid binary part")
				return
			}
			src = io.NewSectionReader(f, part*tunnel.UpgradePartSize, tunnel.UpgradePartSize)
		}
		if compress {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = io.Copy(gz, src)
			_ = gz.Close()
		} else {
			_, _ = io.Copy(w, src)
		}
		return
	}

	http.ServeFile(w, r, binPath)
}
