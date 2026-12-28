package server

import (
	"context"
	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hostlens/internal/subhub"
)

func TestSubhubAuthBoundary(t *testing.T) {
	srv, h := newAuthTestServer(t)
	if err := srv.auth.InitAdmin("admin", "TestPassword123!", false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{{"GET", "/api/subhub"}, {"POST", "/api/subhub/xray/local"}, {"POST", "/api/subhub/devices/test/link"}, {"POST", "/api/subhub/sources"}} {
		res := doJSONReq(h, tc.method, tc.path, nil, nil, nil)
		if res.Code != http.StatusUnauthorized {
			t.Fatal(tc.path, res.Code)
		}
	}
	res := doJSONReq(h, "POST", "/api/subhub/xray/local", nil, nil, map[string]string{"Origin": "https://other.example"})
	if res.Code != 403 {
		t.Fatal(res.Code)
	}
	if err := srv.subhub.SaveSource(t.Context(), "", subhub.SourceInput{Name: "one", Content: "trojan://pass@example.com:443"}); err != nil {
		t.Fatal(err)
	}
	src := srv.subhub.View().Sources[0].ID
	id, err := srv.subhub.SaveDevice(subhub.DeviceInfo{Name: "test", Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	path, err := srv.subhub.Link(id, false)
	if err != nil {
		t.Fatal(err)
	}
	if res = doJSONReq(h, "GET", path, nil, nil, nil); res.Code != 503 {
		t.Fatal(res.Code)
	}
	if err = srv.subhub.SaveSource(t.Context(), src, subhub.SourceInput{Name: "one", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	res = doJSONReq(h, "GET", path, nil, nil, nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "proxies:") || !strings.Contains(res.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(res.Code)
	}
	if res.Header().Get("Profile-Update-Interval") != "" {
		t.Fatal("download must not request scheduled updates")
	}
	if res = doJSONReq(h, "GET", "/sub/invalid", nil, nil, nil); res.Code != 404 {
		t.Fatal(res.Code)
	}
	if res = doJSONReq(h, "POST", path, nil, nil, nil); res.Code == 200 {
		t.Fatal("unexpected POST")
	}
}

func TestXrayAgentStatus(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = show ] || exit 1\necho LoadState=loaded\necho ActiveState=active\necho SubState=running\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	srv, h := newAuthTestServer(t)
	srv.disableAuthForTest = true
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	rec, token, err := srv.nodes.Create(node.CreateNodeReq{ID: "test-xray", Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Agent.HubURL, cfg.Agent.Token = ts.URL, token
	cfg.PublicIPURL = ts.URL + "/api/health"
	cfg.ScanDirs = []string{dir}
	cfg.DockerSocket = filepath.Join(dir, "no-docker")
	configureTestAgent(t, ts, srv.nodes, cfg, token, nil)
	agent := tunnel.NewAgent(cfg)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = agent.Run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		view, _ := srv.nodes.GetView(rec.ID)
		if view.Online && slices.Contains(view.Capabilities, tunnel.CapXray) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	res := doJSONReq(h, "POST", "/api/subhub/xray/"+rec.ID, map[string]string{"action": "status"}, nil, nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"sub":"running"`) {
		t.Fatal(res.Body.String())
	}
	res = doJSONReq(h, "POST", "/api/subhub/xray/"+rec.ID, map[string]string{"action": "restart"}, nil, nil)
	if res.Code != 400 {
		t.Fatal(res.Code)
	}
}

func TestSubhubSwitchToOriginal(t *testing.T) {
	srv, h := newAuthTestServer(t)
	srv.disableAuthForTest = true
	raw := "\n# keep this comment\nproxies:\n  - {name: HK, type: trojan, server: a.example, port: 443, password: pass}\nrules: ['MATCH,HK']\n\n"
	if err := srv.subhub.SaveSource(t.Context(), "", subhub.SourceInput{Name: "manual", Content: raw, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	src := srv.subhub.View().Sources[0].ID
	id, err := srv.subhub.SaveDevice(subhub.DeviceInfo{Name: "phone", Sources: []string{src}})
	if err != nil {
		t.Fatal(err)
	}
	path, err := srv.subhub.Link(id, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, original := range []bool{true, false} {
		in := map[string]any{"name": "phone", "sources": []string{src}, "original": original}
		if res := doJSONReq(h, "PUT", "/api/subhub/devices/"+id, in, nil, nil); res.Code != 200 {
			t.Fatal(res.Body.String())
		}
		res := doJSONReq(h, "GET", path, nil, nil, nil)
		if res.Code != 200 || (res.Body.String() == raw) != original || !strings.Contains(res.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("wrong download after switching original=%t: status %d", original, res.Code)
		}
	}
}

func TestWriteSubscriptionUserInfo(t *testing.T) {
	for _, info := range []string{"", "upload=100; download=200; total=400; expire=1900000000"} {
		w := httptest.NewRecorder()
		writeSubscription(w, subhub.Subscription{Body: []byte("original"), UserInfo: info})
		headers := w.Result().Header
		if headers.Get("Subscription-Userinfo") != info || (len(headers.Values("Subscription-Userinfo")) > 0) != (info != "") || w.Body.String() != "original" {
			t.Fatal("incorrect subscription response")
		}
	}
}

func TestSubhubPreviewAndPause(t *testing.T) {
	srv, h := newAuthTestServer(t)
	if e := srv.auth.InitAdmin("admin", "TestPassword123!", false); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"templates", "preview", "sources/test/original", "devices/test/pause"} {
		if res := doJSONReq(h, "POST", "/api/subhub/"+path, nil, nil, nil); res.Code != 401 {
			t.Fatal(path, res.Code)
		}
	}
	srv.disableAuthForTest = true
	if err := srv.subhub.SaveSource(t.Context(), "", subhub.SourceInput{Enabled: true, Name: "test", Content: "trojan://secret@host.example:443#test"}); err != nil {
		t.Fatal(err)
	}
	d := subhub.DeviceInfo{Name: "test", TemplateID: "priority", Sources: []string{srv.subhub.View().Sources[0].ID}}
	id, e := srv.subhub.SaveDevice(d)
	if e != nil {
		t.Fatal(e)
	}
	path, _ := srv.subhub.Link(id, false)
	preview := doJSONReq(h, "POST", "/api/subhub/preview", map[string]any{"device": d}, nil, nil)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), "fallback") || preview.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(preview.Code)
	}
	doJSONReq(h, "HEAD", path, nil, nil, nil)
	if srv.subhub.View().Devices[0].LastUsed != 0 {
		t.Fatal("preview or HEAD acknowledged device update")
	}
	if res := doJSONReq(h, "GET", path, nil, nil, nil); res.Code != 200 || !srv.subhub.View().Devices[0].Current {
		t.Fatal(res.Code)
	}
	for _, paused := range []bool{true, false} {
		res := doJSONReq(h, "POST", "/api/subhub/devices/"+id+"/pause", map[string]bool{"paused": paused}, nil, nil)
		if res.Code != 200 {
			t.Fatal(res.Code)
		}
		want := 200
		if paused {
			want = 503
		}
		if res = doJSONReq(h, "GET", path, nil, nil, nil); res.Code != want {
			t.Fatal(res.Code)
		}
	}
}
