package server

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"gopkg.in/yaml.v3"
	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func configureTestAgent(t *testing.T, ts *httptest.Server, store *node.Store, cfg *config.Config, code string, roots []string) {
	t.Helper()
	dir := t.TempDir()
	cfg.Mode = "agent"
	cfg.FilePath = filepath.Join(dir, "agent.yaml")
	cfg.Agent.CAFile = filepath.Join(dir, "ca.pem")
	cfg.PublicIPURL = ts.URL + "/api/health"
	if err := os.WriteFile(cfg.Agent.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	raw, digest := tunnel.NewCredential()
	if _, err := store.Enroll(code, digest); err != nil {
		t.Fatal(err)
	}
	cfg.Agent.Token = raw
	if len(roots) > 0 {
		policy := config.Policy{AllowedRoots: roots, Permissions: config.Permissions{Monitoring: true, FileRead: true, FileWrite: true}}
		b, _ := yaml.Marshal(policy)
		if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAgentEnrollmentAndRotation(t *testing.T) {
	s, h := newAuthTestServer(t)
	s.disableAuthForTest = true
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	s.cfg.PublicURL = ts.URL
	s.trustedProxies = newTrustedProxyMatcher([]string{"172.18.0.2"})
	r := doJSONReq(h, "POST", "/api/nodes", map[string]string{"name": "lab"}, nil, nil)
	var created struct {
		Code    string `json:"enrollment_code"`
		Command string `json:"install_command"`
	}
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &created) != nil || created.Code == "" || strings.Contains(created.Command, created.Code) || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("enrollment response")
	}
	raw, digest := tunnel.NewCredential()
	headers := map[string]string{"Authorization": "Bearer " + created.Code}
	for i, status := range []int{200, 401} {
		resp := doJSONReq(h, "POST", ts.URL+"/api/agent/enroll", map[string]string{"token_hash": digest}, nil, headers)
		if resp.Code != status {
			t.Fatalf("attempt %d: %d", i, resp.Code)
		}
	}
	if res := doJSONReq(h, "POST", "/api/nodes/lab/rotate-token", nil, nil, nil); res.Code != 409 {
		t.Fatal("offline rotation must not trigger emergency revocation")
	}
	if _, ok := s.nodes.FindByToken(raw); !ok {
		t.Fatal("offline rotation revoked credential")
	}
	auth := map[string]string{"Authorization": "Bearer " + raw}
	plain := httptest.NewRequest("GET", "/api/agent/connect", nil)
	plain.Header.Set("Authorization", "Bearer "+raw)
	plain.Header.Set("X-Forwarded-Proto", "https")
	plain.RemoteAddr = "172.18.0.9:55555"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, plain)
	if w.Code != 401 {
		t.Fatal("untrusted plaintext proxy accepted")
	}
	for _, path := range []string{ts.URL + "/api/agent/connect?token=x"} {
		if doJSONReq(h, "GET", path, nil, nil, auth).Code != 401 {
			t.Fatal("insecure connection accepted")
		}
	}
	cfg := config.Default()
	cfg.Mode = "agent"
	cfg.Agent.HubURL = ts.URL
	cfg.FilePath = filepath.Join(t.TempDir(), "agent.yaml")
	cfg.Agent.CAFile = cfg.LocalFile("ca.pem")
	cfg.DockerSocket = cfg.LocalFile("docker.sock")
	cfg.ScanDirs = []string{t.TempDir()}
	cfg.PublicIPURL = "http://127.0.0.1:1"
	if err := os.WriteFile(cfg.Agent.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.WritePrivate(cfg.LocalFile("agent.token"), []byte(raw)); err != nil {
		t.Fatal(err)
	}
	orphan, _ := tunnel.NewCredential()
	if err := config.WritePrivate(cfg.LocalFile("agent.token.next"), []byte(orphan)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = tunnel.NewAgent(cfg).Run(ctx) }()
	defer func() { cancel(); <-done }()
	wait := func(rotated bool) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			v, _ := s.nodes.GetView("lab")
			actual, _ := cfg.AgentToken()
			_, valid := s.nodes.FindByToken(actual)
			if v.Online && valid && (actual != raw) == rotated && slices.Contains(v.Capabilities, tunnel.CapRotate) {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("agent failed to reconnect")
	}
	wait(false)
	if doJSONReq(h, "GET", ts.URL+"/api/agent/connect", nil, nil, auth).Code != 409 {
		t.Fatal("duplicate allowed")
	}
	res := doJSONReq(h, "POST", "/api/nodes/lab/rotate-token", nil, nil, nil)
	if res.Code != 200 {
		t.Fatalf("rotate status %d %s", res.Code, res.Body.String())
	}
	if _, ok := s.nodes.FindByToken(raw); ok {
		t.Fatal("old credential accepted")
	}
	wait(true)
	if _, ok := s.nodes.FindByToken(orphan); ok {
		t.Fatal("abandoned candidate used")
	}
	res = doJSONReq(h, "POST", "/api/nodes/lab/rotate-token?revoke=true", nil, nil, nil)
	if res.Code != 200 || s.nodes.IsOnline("lab") {
		t.Fatal("revocation")
	}
}

func TestGrantBoundaries(t *testing.T) {
	var steps stepStore
	g := grant{"session", "files", "a"}
	steps.put(g)
	if !steps.valid(g, true) || !steps.valid(g, true) {
		t.Fatal("short grant lost")
	}
	if steps.valid(grant{"other", "files", "a"}, true) || steps.valid(grant{"session", "files", "b"}, true) {
		t.Fatal("cross-session grant")
	}
	steps.grants[g] = time.Now().Add(-time.Second)
	if steps.valid(g, true) {
		t.Fatal("expired grant")
	}
	for _, action := range []string{"batch", "create", "delete", "credential", "enrollment", "revoke", "policy"} {
		g = grant{"id", action, "a,b"}
		steps.put(g)
		if steps.valid(grant{"id", action, "a,c"}, true) || !steps.valid(g, true) || steps.valid(g, true) {
			t.Fatal(action)
		}
	}
}
