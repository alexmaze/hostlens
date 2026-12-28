package subhub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const testLink = "vless://45c8c5dd-33be-446c-b483-2c96bf3b3853@server.example:443?security=reality&sni=example.com&pbk=JxFEMPJW8WaCZ-t7nuWFg6s4J-usFGktK2Y2iDDi_Ek&sid=00112233&flow=xtls-rprx-vision&type=tcp#Reality"
const testYAML = `proxies:
  - {name: 'HK', server: a.example, port: 8443, type: trojan, password: verysecret}
  - {name: 'HK', server: b.example, port: 443, type: trojan, password: verysecret}
  - {name: 'alias', server: b.example, port: 443, type: trojan, password: verysecret}
  - {name: 'bad', type: direct}
rules: [MATCH,DIRECT]
external-controller: "0.0.0.0:9090"
`

func TestImportAndDeviceLifecycle(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.download = func(_ context.Context, raw string) (Subscription, error) {
		if raw != "https://sub.example/secret" {
			t.Fatal("lost URL")
		}
		return Subscription{Body: []byte(testYAML)}, nil
	}
	ctx := t.Context()
	if err = s.SaveSource(ctx, "", SourceInput{Name: "remote", Enabled: true, Content: "https://sub.example/secret"}); err != nil {
		t.Fatal(err)
	}
	id := s.View().Sources[0].ID
	if err = s.SaveSource(ctx, "", SourceInput{Name: "vps", Enabled: true, Content: base64.StdEncoding.EncodeToString([]byte(testLink)), NodeID: "server1"}); err != nil {
		t.Fatal(err)
	}
	v := s.View()
	if v.Count != 3 || v.Sources[0].Skipped != 1 {
		t.Fatalf("%+v", v)
	}
	phone, err := s.SaveDevice(DeviceInfo{Name: "phone", Sources: []string{id}, Provider: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Remove(id, false) == nil {
		t.Fatal("removing selected source should not widen access")
	}
	pc, err := legacyDevice(s, "pc")
	if err != nil {
		t.Fatal(err)
	}
	link, _ := s.Link(phone, false)
	key := strings.TrimPrefix(link, "/sub/")
	pcLink, _ := s.Link(pc, false)
	if key == "" || link == pcLink {
		t.Fatal("missing independent tokens")
	}
	s.download = func(context.Context, string) (Subscription, error) {
		return Subscription{Body: []byte("proxies: []")}, nil
	}
	if s.Refresh(ctx, id) == nil || s.View().Sources[0].Error == "" {
		t.Fatal("bad refresh succeeded")
	}
	raw, _ := os.ReadFile(s.path)
	summary, _ := json.Marshal(s.View())
	for _, secret := range []string{"verysecret", "sub.example", "45c8c5dd", key} {
		if bytes.Contains(raw, []byte(secret)) || bytes.Contains(summary, []byte(secret)) {
			t.Fatal("leaked a secret")
		}
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := s.Download(key)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = yaml.Unmarshal(sub.Body, &doc); err != nil || len(doc) != 1 || len(doc["proxies"].([]any)) != 2 || !strings.Contains(string(sub.Body), "HK (2)") || strings.Contains(string(sub.Body), "server.example") {
		t.Fatal("provider scope/unique naming failed")
	}
	sub, err = s.Download(strings.TrimPrefix(pcLink, "/sub/"))
	if err != nil || !strings.Contains(string(sub.Body), "proxy-groups:") || !strings.Contains(string(sub.Body), "reality-opts:") || strings.Contains(string(sub.Body), "external-controller") {
		t.Fatal("invalid full profile")
	}
	if err = s.SaveSource(ctx, id, SourceInput{Name: "remote", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Download(key); !errors.Is(err, ErrEmpty) {
		t.Fatal("empty scope failed open")
	}
	newLink, err := s.Link(phone, true)
	if err != nil || newLink == link {
		t.Fatal("rotation failed")
	}
	if _, err = s.Download(key); !errors.Is(err, ErrMissing) {
		t.Fatal("old key still works")
	}
	if err = s.Remove(phone, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Download(strings.TrimPrefix(newLink, "/sub/")); !errors.Is(err, ErrMissing) {
		t.Fatal("revoked key still works")
	}
	if err = s.Remove(id, false); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProxyAndFetch(t *testing.T) {
	for _, value := range []string{"127.0.0.1", "::1", "192.168.0.1", "::ffff:10.1.1.1", "169.254.169.254", "fd00::1", "100.64.0.1", "198.18.0.1", "0.0.0.0"} {
		if allowed(netip.MustParseAddr(value)) {
			t.Error(value)
		}
	}
	if !allowed(netip.MustParseAddr("1.1.1.1")) {
		t.Error("public ip blocked")
	}
	for _, u := range []string{"http://example.com", "https://127.0.0.1/secret", "https://user:pass@example.com", "file:///etc/passwd"} {
		if _, err := fetch(t.Context(), u); err == nil || strings.Contains(err.Error(), "secret") {
			t.Error("unsafe URL accepted or exposed")
		}
	}
	for _, raw := range []string{"<html>no nodes</html>", "vless://bad@a:443", strings.Replace(testLink, "sid=00112233", "sid=xx", 1), strings.Replace(testLink, "type=tcp", "type=invalid", 1), "proxies: []"} {
		if _, _, err := parse(raw); err == nil {
			t.Error("invalid source accepted")
		}
	}
	for _, raw := range []string{"ss://YWVzLTI1Ni1nY206cGFzcw@a.example:443#ss", "trojan://pass@b.example:443?sni=test.example#b", "hy2://pass@c.example:443", "vless://45c8c5dd-33be-446c-b483-2c96bf3b3853@server.example:443?security=tls&type=ws&path=%2Fa&host=test.example#WS"} {
		if p, _, err := parse(raw); err != nil || len(p) != 1 {
			t.Error("valid node rejected")
		}
	}
}

func TestSourceExitSelection(t *testing.T) {
	dir := t.TempDir()
	used := []string{}
	relay := func(ctx context.Context, id, addr string) (net.Conn, error) {
		used = append(used, id)
		if addr != "sub.example:443" {
			t.Error("wrong destination")
		}
		return nil, ErrRelayOffline
	}
	s, err := NewWithRelay(dir, relay)
	if err != nil {
		t.Fatal(err)
	}
	direct := 0
	s.download = func(context.Context, string) (Subscription, error) {
		direct++
		return Subscription{Body: []byte(testYAML)}, nil
	}
	input := SourceInput{Name: "import", Enabled: true, Content: "https://sub.example/private"}
	if err = s.SaveSource(t.Context(), "", input); err != nil {
		t.Fatal(err)
	}
	id := s.View().Sources[0].ID
	via := "us-01"
	input.Content = ""
	input.FetchNodeID = &via
	if err = s.SaveSource(t.Context(), id, input); err != nil {
		t.Fatal(err)
	}
	if direct != 1 || len(used) != 0 || s.View().Sources[0].FetchNodeID != via {
		t.Fatal("changing the exit must not contact the subscription provider")
	}
	s, err = NewWithRelay(dir, relay)
	if err != nil {
		t.Fatal(err)
	}
	s.download = func(context.Context, string) (Subscription, error) {
		direct++
		return Subscription{Body: []byte(testYAML)}, nil
	}
	input.FetchNodeID = nil
	if err = s.SaveSource(t.Context(), id, input); err != nil {
		t.Fatal(err)
	}
	if err = s.Refresh(t.Context(), id); !errors.Is(err, ErrRelayOffline) {
		t.Fatal(err)
	}
	view := s.View()
	if direct != 1 || len(used) != 1 || used[0] != via || view.Count != 2 || view.Sources[0].FetchNodeID != via || view.Sources[0].Error == "" {
		t.Fatal("route or cached nodes lost")
	}
	input.FetchNodeID = new(string)
	if err = s.SaveSource(t.Context(), id, input); err != nil || direct != 1 || s.View().Sources[0].FetchNodeID != "" {
		t.Fatal("explicit direct selection failed", err)
	}
	if err = s.Refresh(t.Context(), id); err != nil || direct != 2 {
		t.Fatal("manual direct refresh failed", err)
	}
	input.FetchNodeID = &via
	input.Content = testLink
	if s.SaveSource(t.Context(), "", input) == nil {
		t.Fatal("manual content accepted an exit")
	}
}

func TestOnlyManualUpdatesContactProvider(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	download := func(context.Context, string) (Subscription, error) {
		hits++
		return Subscription{Body: []byte(testYAML)}, nil
	}
	s.download = download
	input := SourceInput{Name: "test", Content: "https://sub.example/private", Enabled: true}
	if err = s.SaveSource(t.Context(), "", input); err != nil {
		t.Fatal(err)
	}
	id := s.View().Sources[0].ID
	if hits != 1 {
		t.Fatal("expected one initial import")
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.download = download
	input.Name = "renamed"
	if err = s.SaveSource(t.Context(), id, input); err != nil {
		t.Fatal(err)
	}
	input.Content = ""
	for _, enabled := range []bool{false, true} {
		input.Enabled = enabled
		if err = s.SaveSource(t.Context(), id, input); err != nil {
			t.Fatal(err)
		}
	}
	deviceID, err := s.SaveDevice(DeviceInfo{Name: "phone", Sources: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	link, err := s.Link(deviceID, false)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err = s.Download(strings.TrimPrefix(link, "/sub/")); err != nil {
			t.Fatal(err)
		}
	}
	if hits != 1 {
		t.Fatal("metadata edit or client download contacted provider")
	}
	if err = s.Refresh(t.Context(), id); err != nil || hits != 2 {
		t.Fatal("manual update must fetch exactly once", err)
	}
}

func TestRealityDefaultsBeforeDeduplication(t *testing.T) {
	implicit, enabled, disabled, plain := parseLink(testLink), parseLink(testLink), parseLink(testLink), parseLink(testLink)
	enabled["reality-opts"].(proxy)["support-x25519mlkem768"] = true
	disabled["reality-opts"].(proxy)["support-x25519mlkem768"] = false
	delete(plain, "reality-opts")
	nodes := aggregate([]source{{SourceInfo: SourceInfo{Enabled: true}, Nodes: []proxy{implicit, enabled, disabled, plain}}}, nil)
	if len(nodes) != 3 || nodes[0]["reality-opts"].(proxy)["support-x25519mlkem768"] != true || nodes[1]["reality-opts"].(proxy)["support-x25519mlkem768"] != false || nodes[2]["reality-opts"] != nil {
		t.Fatal("expected a single enabled node, explicit opt-out and unchanged TLS node")
	}
}

func TestOriginalSubscriptionSnapshot(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	body := "\ufeff# original\r\n" + strings.ReplaceAll(testYAML, "\n", "\r\n") +
		"proxy-groups: [{name: HK组, type: select, proxies: [HK]}]\r\n" +
		"rule-providers: {custom: {type: http, url: 'https://rules.example/private'}}\r\n" +
		"dns: {enable: true}\r\n  "
	hits := 0
	download := func(context.Context, string) (Subscription, error) {
		hits++
		return Subscription{Body: []byte(body)}, nil
	}
	s.download = download
	if err = s.SaveSource(ctx, "", SourceInput{Name: "airport", Enabled: true, Content: "https://sub.example/token"}); err != nil {
		t.Fatal(err)
	}
	src := s.View().Sources[0]
	if !src.HasOriginal {
		t.Fatal("missing original")
	}
	id, err := s.SaveDevice(DeviceInfo{Name: "phone", Sources: []string{src.ID}, Original: true})
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.Link(id, false)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimPrefix(path, "/sub/")
	check := func(want string) {
		t.Helper()
		got, err := s.Download(key)
		if err != nil || string(got.Body) != want {
			t.Fatalf("original subscription changed: %v", err)
		}
	}
	check(body)
	view := s.View()
	summary, err := json.Marshal(view)
	if err != nil || bytes.Contains(summary, []byte("rules.example")) || bytes.Contains(summary, []byte(base64.StdEncoding.EncodeToString([]byte(body)))) || !view.Devices[0].Original || view.Devices[0].LastUsed == 0 {
		t.Fatal("unexpected management view")
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.download = download
	check(body)
	if hits != 1 {
		t.Fatal("download contacted upstream")
	}
	previous := body
	body = "proxies: []"
	if err = s.Refresh(ctx, src.ID); err == nil {
		t.Fatal("invalid refresh succeeded")
	}
	check(previous)
	body = "# updated\n" + testYAML
	if err = s.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	check(body)
	if err = s.SaveSource(ctx, src.ID, SourceInput{Name: "paused"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Download(key); !errors.Is(err, ErrEmpty) || s.View().Devices[0].Count != 0 {
		t.Fatal("paused source distributed")
	}
	if err = s.SaveSource(ctx, src.ID, SourceInput{Name: "resumed", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check(body)
}

func TestOriginalSubscriptionScope(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Old snapshots contain only the parsed nodes. No request may implicitly
	// fetch the original content or substitute a generated profile.
	err = s.change(func(st *state) error {
		st.Sources = []source{
			{SourceInfo: SourceInfo{ID: "old", Remote: true, Enabled: true}, URL: "https://sub.example", Nodes: []proxy{parseLink(testLink)}},
			{SourceInfo: SourceInfo{ID: "managed", Managed: true, Enabled: true}, Nodes: []proxy{parseLink(testLink)}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.View().Sources[0].HasOriginal {
		t.Fatal("old snapshot advertised an original")
	}
	d := DeviceInfo{Name: "phone", Original: true, Sources: []string{"old"}}
	if _, err = s.SaveDevice(d); err == nil || !strings.Contains(err.Error(), "手动更新") {
		t.Fatal("expected manual refresh prompt", err)
	}
	s.download = func(context.Context, string) (Subscription, error) { return Subscription{Body: []byte(testYAML)}, nil }
	if err = s.Refresh(t.Context(), "old"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []DeviceInfo{
		{Name: "all", Original: true},
		{Name: "multiple", Original: true, Sources: []string{"old", "old"}},
		{Name: "missing", Original: true, Sources: []string{"missing"}},
		{Name: "managed", Original: true, Sources: []string{"managed"}},
		{Name: "conflict", Original: true, Sources: d.Sources, Provider: true},
	} {
		if _, err = s.SaveDevice(invalid); err == nil {
			t.Errorf("accepted %s", invalid.Name)
		}
	}
	if _, err = s.SaveDevice(d); err != nil {
		t.Fatal(err)
	}
}
