package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"hostlens/internal/auth"
	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
)

func TestLocalPolicyScope(t *testing.T) {
	s, _, restarted := newTestServer(t)
	h := s.Handler()
	const path = "/api/nodes/local/policy"
	initial := "allow_web_edit: true\npermissions:\n  host_terminal: true\nallowed_roots: [/srv]\n"
	if err := config.WritePrivate(s.cfg.LocalFile("policy.yaml"), []byte(initial)); err != nil {
		t.Fatal(err)
	}
	var err error
	s.policy, err = config.NewPolicyManager(s.cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	res := doJSONReq(h, "GET", path, nil, nil, nil)
	var view config.PolicyView
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &view) != nil || !view.Editable || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(res.Body)
	}
	body := map[string]any{"revision": view.Revision, "permissions": map[string]bool{"xray_manage": true, "xray_firewall": true}}
	for _, test := range []struct {
		change map[string]any
		status int
	}{
		{map[string]any{"allow_web_edit": false}, 400},
		{map[string]any{"path": "/tmp/other"}, 400},
		{map[string]any{"allowed_roots": []string{}}, 403},
		{map[string]any{"permissions": map[string]bool{"xray_control": true}}, 403},
		{map[string]any{"permissions": map[string]bool{"host_terminal": false}}, 403},
	} {
		test.change["revision"] = view.Revision
		if r := doJSONReq(h, "PUT", path, test.change, nil, nil); r.Code != test.status {
			t.Fatal(r.Code, r.Body)
		}
	}
	doJSONReq(h, "HEAD", path, body, nil, nil)
	if *restarted {
		t.Fatal("invalid or read-only request restarted Hub")
	}
	// Check the write guard, including the result recorded by the audit wrapper.
	s.disableAuthForTest = false
	put := func() int {
		data, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", path, bytes.NewReader(data))
		req.SetPathValue("id", "local")
		session := auth.SessionView{ID: "session", Username: "admin"}
		req = req.WithContext(context.WithValue(req.Context(), authContextKey{}, session))
		out := httptest.NewRecorder()
		s.privileged("policy", s.handlePolicy)(out, req)
		return out.Code
	}
	s.steps.put(grant{"session", "config", "local"})
	if put() != 428 || *restarted {
		t.Fatal("config grant must not allow a policy write")
	}
	s.steps.put(grant{"session", "policy", "local"})
	if put() != 200 || !*restarted {
		t.Fatal("expected a single authorized restart")
	}
	events := s.auth.ListAuditEvents(1)
	if len(events) != 1 || events[0].Event != "policy" || events[0].Username != "admin" || !strings.Contains(events[0].Detail, "xray_manage=true") {
		t.Fatal(events)
	}
	if put() != 428 {
		t.Fatal("reused policy grant")
	}
	p, err := s.cfg.LoadPolicy()
	if err != nil || !p.AllowWebEdit || !p.Permissions.XrayManage || !p.Permissions.XrayFirewall || !p.Permissions.HostTerminal || !slices.Equal(p.AllowedRoots, []string{"/srv"}) {
		t.Fatal(p, err)
	}
}

func TestRemotePolicyOverTunnel(t *testing.T) {
	s, h := newAuthTestServer(t)
	s.disableAuthForTest = true
	ts := httptest.NewTLSServer(h)
	defer ts.Close()
	n, code, err := s.nodes.Create(node.CreateNodeReq{ID: "policy-node", Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/nodes/" + n.ID + "/policy"
	if res := doJSONReq(h, "GET", path, nil, nil, nil); res.Code != 503 {
		t.Fatal(res.Code)
	}
	s.nodes.SetOnline(n.ID, true, &node.HelloMeta{Capabilities: []string{tunnel.CapSecure}})
	if res := doJSONReq(h, "GET", path, nil, nil, nil); res.Code != 400 {
		t.Fatal(res.Code)
	}
	s.nodes.SetOnline(n.ID, false, nil)
	cfg := config.Default()
	cfg.Agent.HubURL = ts.URL
	cfg.DockerSocket = "/nonexistent.sock"
	cfg.ScanDirs = []string{t.TempDir()}
	configureTestAgent(t, ts, s.nodes, cfg, code, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("timeout waiting for policy session")
	}
	start := func() chan error {
		done := make(chan error, 1)
		ag := tunnel.NewAgent(cfg)
		go func() { done <- ag.Run(ctx) }()
		wait(func() bool { return s.nodes.IsOnline(n.ID) })
		return done
	}
	read := func() config.PolicyView {
		t.Helper()
		r := doJSONReq(h, "GET", path, nil, nil, nil)
		var v config.PolicyView
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &v) != nil {
			t.Fatal(r.Code, r.Body)
		}
		return v
	}
	done := start()
	v := read()
	if v.Exists || v.Editable || v.Policy.Permissions.ConfigRead || !v.Policy.Permissions.Monitoring {
		t.Fatal(v)
	}
	req := config.PolicyUpdate{Revision: v.Revision, Permissions: map[string]*bool{"file_read": new(true)}, AllowedRoots: &[]string{t.TempDir()}}
	if r := doJSONReq(h, "PUT", path, req, nil, nil); r.Code != 403 {
		t.Fatal(r.Code, r.Body)
	}
	cancel()
	<-done
	wait(func() bool { return !s.nodes.IsOnline(n.ID) })
	if err = os.WriteFile(cfg.LocalFile("policy.yaml"), []byte("allow_web_edit: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	done = start()
	v = read()
	if !v.Editable || v.Policy.Permissions.ConfigWrite {
		t.Fatal(v)
	}
	req.Revision = v.Revision
	res := doJSONReq(h, "PUT", path, req, nil, nil)
	var result config.PolicyResult
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &result) != nil || !strings.Contains(res.Body.String(), "file_read=true") {
		t.Fatal(res.Code, res.Body)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no restart")
	}
	wait(func() bool { return !s.nodes.IsOnline(n.ID) })
	done = start()
	v = read()
	cur, _ := s.nodes.GetView(n.ID)
	if v.Revision != result.Revision || v.ActiveRevision != result.Revision || !v.Active.Permissions.FileRead || !cur.SupportsFileManager || cur.SupportsConfigManage {
		t.Fatal(v, cur)
	}
	cancel()
	<-done
}
