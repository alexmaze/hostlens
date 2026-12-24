package server

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
	"hostlens/internal/xray"
)

func TestManagedXrayAPI(t *testing.T) {
	s, h := newAuthTestServer(t)
	if err := s.auth.InitAdmin("admin", "TestPassword123!", false); err != nil {
		t.Fatal(err)
	}
	if err := s.nodes.EnsureLocalNode("local", "Local", "", "test", "linux", "amd64", "localhost"); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"install", "share", "upgrade", "rotate", "uninstall", "rollback", "sync"} {
		resp := doJSONReq(h, "POST", "/api/subhub/xray/local/"+action, map[string]string{}, nil, nil)
		if resp.Code != 401 {
			t.Fatal(action, resp.Code)
		}
	}
	s.disableAuthForTest = true
	if w := doJSONReq(h, "GET", "/api/subhub/xray/local/info", nil, nil, nil); w.Code != 403 {
		t.Fatal("default local policy")
	}
	if w := doJSONReq(h, "GET", "/api/agent/xray/amd64/v26.3.27", nil, nil, nil); w.Code != 401 {
		t.Fatal("anonymous download")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = show ] || exit 1\necho LoadState=loaded\necho ActiveState=active\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	rec, code, e := s.nodes.Create(node.CreateNodeReq{ID: "remote", Name: "Remote"})
	if e != nil {
		t.Fatal(e)
	}
	cfg := config.Default()
	cfg.Agent.HubURL = ts.URL
	cfg.ScanDirs = []string{dir}
	cfg.DockerSocket = filepath.Join(dir, "socket")
	configureTestAgent(t, ts, s.nodes, cfg, code, nil)
	if e = os.WriteFile(cfg.LocalFile("policy.yaml"), []byte("permissions:\n  xray_manage: true\n"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = tunnel.NewAgent(cfg).Run(ctx) }()
	defer func() { cancel(); <-done }()
	for range 150 {
		if v, _ := s.nodes.GetView(rec.ID); v.Online && slices.Contains(v.Capabilities, xray.Capability) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	resp := doJSONReq(h, "GET", "/api/subhub/xray/remote/info", nil, nil, nil)
	if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"status":"external"`) || strings.Contains(resp.Body.String(), "Link") || resp.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(resp.Code, resp.Body.String())
	}
	resp = doJSONReq(h, "POST", "/api/subhub/xray/remote/install", map[string]bool{}, nil, nil)
	if resp.Code != 400 || len(s.subhub.ManagedTasks()) != 0 {
		t.Fatal("external install must be preserved", resp.Code)
	}
}
