package xray

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"hostlens/internal/subhub"
)

func loopback(t *testing.T) int {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Optional integration test. All listeners are loopback-only. Use trusted,
// local executables and a temporary private CA for the test destination.
func TestLoopbackReality(t *testing.T) {
	exe := os.Getenv("HOSTLENS_TEST_XRAY")
	if exe == "" {
		t.Skip("set HOSTLENS_TEST_XRAY for protocol integration")
	}
	dir := t.TempDir()
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	target.EnableHTTP2 = true
	target.StartTLS()
	defer target.Close()
	ca := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: target.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", ca)
	var k credentials
	if e := k.rotate("all"); e != nil {
		t.Fatal(e)
	}
	s := snapshot{Settings: Settings{Name: "Test", Address: "127.0.0.1", Port: loopback(t), SNI: "example.com", Target: "example.com:443"}, Pinned: target.Listener.Addr().String()}
	config := render(s.Settings, k, s.Pinned)
	check := exec.CommandContext(t.Context(), exe, "run", "-test", "-config", "stdin:")
	check.Stdin = bytes.NewReader(config)
	if e := check.Run(); e != nil {
		t.Fatal("production config validation failed", e)
	}
	var doc object
	if e := json.Unmarshal(config, &doc); e != nil {
		t.Fatal(e)
	}
	doc["inbounds"].([]any)[0].(object)["listen"] = "127.0.0.1"
	delete(doc, "routing") // the fixture deliberately uses a loopback destination
	doc["outbounds"] = []object{{"protocol": "freedom", "settings": object{"firewall": []object{{"action": "allow", "ip": []string{"127.0.0.1/32"}}}}}}
	config, _ = json.Marshal(doc)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := exec.CommandContext(ctx, exe, "run", "-config", "stdin:")
	server.Stdin = bytes.NewReader(config)
	if e := server.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); server.Wait() }()
	if e := probe(ctx, exe, s, k); e != nil {
		t.Fatal(e)
	}

	mihomo := os.Getenv("HOSTLENS_TEST_MIHOMO")
	if mihomo == "" {
		return
	}
	svc, e := subhub.New(dir)
	if e != nil {
		t.Fatal(e)
	}
	task, e := svc.BeginManaged("local", subhub.ManagedTask{Action: "install", Publish: true})
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.FinishManaged("local", task.ID, "inst", "Loopback", s.Settings.link(k), true); e != nil {
		t.Fatal(e)
	}
	sources := svc.View().Sources
	if len(sources) != 1 || !sources[0].Managed {
		t.Fatal("expected a single managed source")
	}
	dev, e := svc.SaveDevice(subhub.DeviceInfo{Name: "test", Sources: []string{sources[0].ID}})
	if e != nil {
		t.Fatal(e)
	}
	path, _ := svc.Link(dev, false)
	sub, e := svc.Download(strings.TrimPrefix(path, "/sub/"))
	if e != nil {
		t.Fatal(e)
	}
	var profile object
	if e = yaml.Unmarshal(sub.Body, &profile); e != nil {
		t.Fatal(e)
	}
	port := loopback(t)
	profile["mixed-port"] = port
	// Override only the device's LAN bypass and external URL-test in the lab.
	profile["rules"] = []string{"MATCH,Loopback · VLESS"}
	delete(profile, "proxy-groups")
	b, _ := yaml.Marshal(profile)
	if e = os.WriteFile(filepath.Join(dir, "config.yaml"), b, 0600); e != nil {
		t.Fatal(e)
	}
	cli := exec.CommandContext(ctx, mihomo, "-d", dir)
	if e = cli.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); cli.Wait() }()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Mihomo did not start its local proxy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	proxy, _ := url.Parse("http://" + addr)
	tr := target.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(proxy)
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr, Timeout: 8 * time.Second}).Get(target.URL)
	if err != nil {
		t.Fatal("Mihomo could not reach the TLS fixture", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("Mihomo received unexpected HTTP status %d", resp.StatusCode)
	}
}
