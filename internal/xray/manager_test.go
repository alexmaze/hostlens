package xray

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func lab(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	f, e := w.Create("xray")
	if e != nil {
		t.Fatal(e)
	}
	f.Write([]byte("verified executable"))
	w.Close()
	c := &Catalog{expires: time.Now().Add(time.Hour), latest: map[string]Release{runtime.GOARCH: {"v26.12.22", hash(archive.Bytes()), runtime.GOARCH}}}
	m := New(func(context.Context, Release) ([]byte, error) { return archive.Bytes(), nil }, c, false)
	m.dir = filepath.Join(dir, "managed")
	m.unit = filepath.Join(dir, "xray.service")
	m.external = func() bool { return false }
	m.environment = func() error { return nil }
	m.target = func(context.Context, Settings) (string, error) { return "203.0.113.8:443", nil }
	m.health = func(context.Context, string, snapshot, credentials) error { return nil }
	m.run = func(ctx context.Context, cmd string, args ...string) (string, error) {
		if cmd == "systemctl" && args[0] == "show" {
			if exists(m.unit) {
				return "LoadState=loaded\nActiveState=active\nFragmentPath=" + m.unit, nil
			}
			return "LoadState=not-found\nActiveState=inactive", nil
		}
		return "", nil
	}
	return m
}

func setting(t *testing.T) Settings {
	return Settings{Name: "测试", Address: "vps.example.org", Port: loopback(t), Target: "example.com:443", SNI: "example.com", Enabled: true}
}

func operation(t *testing.T, m *Manager, q Request, expected string) Info {
	t.Helper()
	out, e := m.Execute(t.Context(), q)
	if e != nil {
		t.Fatal(q.Action, e)
	}
	deadline := time.Now().Add(5 * time.Second)
	id := out.Info.Task.ID
	for time.Now().Before(deadline) {
		out, e = m.Execute(t.Context(), Request{Action: "info"})
		if e != nil {
			t.Fatal(e)
		}
		if out.Info.Task.State != "running" {
			if out.Info.Task.State != expected || out.Info.Task.ID != id {
				t.Fatal(q.Action, out.Info.Task)
			}
			return out.Info
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out")
	return Info{}
}

func TestLifecycle(t *testing.T) {
	m := lab(t)
	s := setting(t)
	info := operation(t, m, Request{Action: "install", Settings: s}, "success")
	if info.Status != "managed" || info.Version == "" {
		t.Fatal(info)
	}
	rec, _ := m.load()
	before := rec.Current.Keys
	b, _ := json.Marshal(info)
	for _, k := range []string{before.UUID, before.Private, before.ShortID} {
		if bytes.Contains(b, []byte(k)) || strings.Contains(redact(k, before), k) {
			t.Fatal("sensitive data in public status/log")
		}
	}
	if _, e := m.Execute(t.Context(), Request{Action: "install", Settings: s}); e == nil {
		t.Fatal("duplicate install")
	}
	s.Name = "new"
	m.health = func(context.Context, string, snapshot, credentials) error { return nil }
	info = operation(t, m, Request{Action: "config", Revision: info.Revision, Settings: s}, "success")
	info = operation(t, m, Request{Action: "rotate", Revision: info.Revision, Rotate: "all"}, "success")
	b, _ = os.ReadFile(m.dir + "/state.json")
	if bytes.Contains(b, []byte(before.Private)) || bytes.Contains(b, []byte(before.UUID)) {
		t.Fatal("backup contains revoked credentials")
	}
	rec, _ = m.load()
	current := rec.Current.Keys
	info = operation(t, m, Request{Action: "rollback", Revision: info.Revision}, "success")
	rec, _ = m.load()
	if rec.Current.Keys != current || info.Settings.Name != "测试" {
		t.Fatal("rollback changed credentials or did not restore settings")
	}
	// Simulate a failed protocol check on a changed endpoint.
	orig := info.Settings.Port
	s.Port = loopback(t)
	m.health = func(_ context.Context, _ string, snap snapshot, _ credentials) error {
		if snap.Settings.Port != orig {
			return errors.New("simulated health check failure")
		}
		return nil
	}
	info = operation(t, m, Request{Action: "config", Revision: info.Revision, Settings: s}, "failed")
	if info.Settings.Port != orig || !strings.Contains(info.Task.Message, "已恢复") {
		t.Fatal(info.Task)
	}
	info = operation(t, m, Request{Action: "uninstall", Revision: info.Revision}, "success")
	if info.Status != "empty" || exists(m.unit) || exists(m.dir+"/config.json") {
		t.Fatal("incomplete removal")
	}
	files, _ := os.ReadDir(m.dir)
	if len(files) != 1 || files[0].Name() != "state.json" {
		t.Fatal(files)
	}
}

func TestInterruptedApplyAndConflicts(t *testing.T) {
	m := lab(t)
	s := setting(t)
	original := operation(t, m, Request{Action: "install", Settings: s}, "success")
	r, _ := m.load()
	next := *r.Current
	next.Keys.rotate("all")
	r.Pending = &journal{r.Current, &next, true}
	r.Task.State = "running"
	r.Task.Action = "rotate"
	if e := m.save(r); e != nil {
		t.Fatal(e)
	}
	path := m.dir + "/config.json"
	if e := atomicWrite(path, render(s, next.Keys, next.Current.Pinned), 0600); e != nil {
		t.Fatal(e)
	}
	out, e := m.Execute(t.Context(), Request{Action: "info"})
	if e != nil || out.Info.Status != "managed" || out.Info.Task.State != "failed" {
		t.Fatal(e, out.Info)
	}
	if e := os.WriteFile(path, []byte("manual change"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Execute(t.Context(), Request{Action: "uninstall", Revision: original.Revision}); !errors.Is(e, conflict) {
		t.Fatal("external change overwritten")
	}
	if !same(path, []byte("manual change")) {
		t.Fatal("lost config")
	}
}

func TestGuardrails(t *testing.T) {
	m := lab(t)
	s := setting(t)
	m.external = func() bool { return true }
	if _, e := m.Execute(t.Context(), Request{Action: "install", Settings: s}); e == nil || exists(m.dir) {
		t.Fatal("external install not protected")
	}
	if _, e := extract([]byte("corrupt"), m.catalog.latest[runtime.GOARCH]); e == nil {
		t.Fatal("accepted corrupt archive")
	}
	s.Firewall = true
	if _, e := m.preflight(t.Context(), s, nil); e == nil {
		t.Fatal("no firewall permission")
	}
	s.Firewall = false
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	s.Port = l.Addr().(*net.TCPAddr).Port
	if _, e = m.preflight(t.Context(), s, nil); e == nil {
		t.Fatal("accepted busy port")
	}
	for _, target := range []string{"localhost:443", "127.0.0.1:443", "example.org:443;id", "example.org:70000", "169.254.169.254:80"} {
		s.Target = target
		if s.validate() == nil {
			t.Fatal(target)
		}
	}
}
func TestFirewallOwnership(t *testing.T) {
	m := lab(t)
	lines := "Status: active\n443/tcp ALLOW Anywhere # mine"
	m.run = func(_ context.Context, name string, args ...string) (string, error) {
		if name == "ufw" && args[0] == "status" {
			return lines, nil
		}
		if name == "firewall-cmd" {
			return "", errors.New("inactive")
		}
		t.Fatal("modified an existing rule")
		return "", nil
	}
	if r, err := m.prepareRule(t.Context(), 443, "abc"); err != nil || r.Kind != "" {
		t.Fatal(r, err)
	}
	r, e := m.prepareRule(t.Context(), 8443, "abc")
	if e != nil || r.Kind != "ufw" {
		t.Fatal(e)
	}
	lines += "\n8443/tcp ALLOW Anywhere # replaced"
	if e = m.changeRule(t.Context(), r, false); e == nil {
		t.Fatal("removed externally changed rule")
	}
}
func TestConcurrentAndBadPackage(t *testing.T) {
	m := lab(t)
	ready := make(chan struct{})
	resume := make(chan struct{})
	m.fetch = func(context.Context, Release) ([]byte, error) { close(ready); <-resume; return []byte("bad"), nil }
	q := Request{Action: "install", Settings: setting(t)}
	if _, e := m.Execute(t.Context(), q); e != nil {
		t.Fatal(e)
	}
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("did not fetch")
	}
	if _, e := m.Execute(t.Context(), q); !errors.Is(e, busyError) {
		t.Fatal(e)
	}
	close(resume)
	for range 500 {
		out, e := m.Execute(t.Context(), Request{Action: "task"})
		if e != nil {
			t.Fatal(e)
		}
		if out.Info.Task.State == "failed" && !exists(m.unit) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expected failure before commit")
}

func TestUpgradeRecovery(t *testing.T) {
	m := lab(t)
	i := operation(t, m, Request{Action: "install", Settings: setting(t)}, "success")
	before, _ := m.load()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	f, _ := w.Create("xray")
	f.Write([]byte("new version"))
	w.Close()
	m.catalog.latest[runtime.GOARCH] = Release{"v27.1.1", hash(archive.Bytes()), runtime.GOARCH}
	m.fetch = func(context.Context, Release) ([]byte, error) { return archive.Bytes(), nil }
	m.health = func(_ context.Context, _ string, s snapshot, k credentials) error {
		if s.Version != i.Version {
			return errors.New("new version failed")
		}
		return nil
	}
	failed := operation(t, m, Request{Action: "upgrade", Revision: i.Revision, Version: "v27.1.1"}, "failed")
	if failed.Version != i.Version || failed.Status != "managed" || !strings.Contains(failed.Task.Message, "已恢复") {
		t.Fatal(failed)
	}
	m.health = func(context.Context, string, snapshot, credentials) error { return nil }
	upgraded := operation(t, m, Request{Action: "upgrade", Revision: i.Revision, Version: "v27.1.1"}, "success")
	if upgraded.Version != "v27.1.1" {
		t.Fatal(upgraded)
	}
	restored := operation(t, m, Request{Action: "rollback", Revision: upgraded.Revision}, "success")
	after, _ := m.load()
	if restored.Version != i.Version || before.Current.Keys != after.Current.Keys {
		t.Fatal("rollback did not restore program or preserve credentials")
	}
}

func TestFirewalldOwnsOnlyNewPorts(t *testing.T) {
	m := lab(t)
	runtimePorts := map[string]bool{"443/tcp": true}
	permanent := map[string]bool{"443/tcp": true}
	m.run = func(_ context.Context, cmd string, args ...string) (string, error) {
		if cmd == "ufw" {
			return "Status: inactive", nil
		}
		if cmd != "firewall-cmd" {
			t.Fatal(cmd)
		}
		switch args[0] {
		case "--state":
			return "running", nil
		case "--get-active-zones":
			return "public\n  interfaces: eth0", nil
		case "--zone=public":
			ports := runtimePorts
			if args[len(args)-1] == "--permanent" {
				ports = permanent
			}
			switch args[1] {
			case "--list-ports":
				var list []string
				for spec := range ports {
					list = append(list, spec)
				}
				return strings.Join(list, " "), nil
			case "--add-port=8443/tcp":
				ports["8443/tcp"] = true
				return "", nil
			case "--remove-port=8443/tcp":
				delete(ports, "8443/tcp")
				return "", nil
			}
		}
		t.Fatal(args)
		return "", nil
	}
	old, e := m.prepareRule(t.Context(), 443, "host")
	if e != nil || old.Kind != "" {
		t.Fatal(old, e)
	}
	added, e := m.prepareRule(t.Context(), 8443, "host")
	if e != nil || added.Kind != "firewalld" {
		t.Fatal(added, e)
	}
	for _, add := range []bool{true, true, false, false} {
		if e = m.changeRule(t.Context(), added, add); e != nil {
			t.Fatal(e)
		}
		for _, ports := range []map[string]bool{runtimePorts, permanent} {
			if !ports["443/tcp"] || ports["8443/tcp"] != add {
				t.Fatal(ports)
			}
		}
	}
}
