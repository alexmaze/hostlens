package subhub

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTemplateDistribution(t *testing.T) {
	dir := t.TempDir()
	s, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	s.download = func(context.Context, string) (Subscription, error) {
		return Subscription{Body: []byte(testYAML), UserInfo: "total=1000; download=500; upload=20; expire=1900000000"}, nil
	}
	hours := 6
	if e = s.SaveSource(t.Context(), "", SourceInput{Name: "airport", Content: "https://test.invalid", Enabled: true, Hours: &hours}); e != nil {
		t.Fatal(e)
	}
	if e = s.SaveSource(t.Context(), "", SourceInput{Name: "self", NodeID: "local", Content: testLink, Enabled: true}); e != nil {
		t.Fatal(e)
	}
	src := s.data.Sources[0]
	if src.due(time.Now()) || !src.due(time.Now().Add(6*time.Hour)) {
		t.Fatal("bad schedule")
	}
	q := s.View().Sources[0].Quota
	if q.Total != 1000 || q.Used == nil || *q.Used != 520 || q.Expire != 1900000000 {
		t.Fatal(q)
	}
	for _, b := range builtins {
		body, e := s.Preview(DeviceInfo{TemplateID: b.ID}, "")
		if e != nil || strings.Contains(body, "x-nodes") || strings.Contains(body, "external-controller") || !strings.Contains(body, "self · Reality") {
			t.Fatal(b.ID, e, body)
		}
		if b.ID == "priority" {
			doc, _ := document([]byte(body))
			if values(object(values(doc["proxy-groups"])[1])["proxies"])[0] != "self · Reality" {
				t.Fatal(body)
			}
		}
	}
	tpl := builtins[1].Version
	tpl.Name = "work"
	id, e := s.SaveTemplate("", tpl)
	if e != nil {
		t.Fatal(e)
	}
	d := DeviceInfo{Name: "phone", TemplateID: id, Sources: []string{src.ID}}
	dev, e := s.SaveDevice(d)
	if e != nil {
		t.Fatal(e)
	}
	if s.RemoveTemplate(id) == nil {
		t.Fatal("deleted in use")
	}
	body, e := s.Preview(d, "")
	if e != nil || strings.Contains(body, "self ·") || s.View().Devices[0].LastUsed != 0 {
		t.Fatal(e)
	}
	path, _ := s.Link(dev, false)
	key := strings.TrimPrefix(path, "/sub/")
	sub, e := s.Download(key)
	if e != nil || string(sub.Body) != body {
		t.Fatal(e)
	}
	s, e = New(dir)
	if e != nil || !s.View().Devices[0].Current {
		t.Fatal("lost pull", e)
	}
	s.download = func(context.Context, string) (Subscription, error) { return Subscription{Body: []byte(testYAML)}, nil }
	if e = s.Refresh(t.Context(), src.ID); e != nil || !s.View().Devices[0].Current {
		t.Fatal("identical refresh should not mark generated profile stale", e)
	}
	tpl.YAML = strings.ReplaceAll(tpl.YAML, "7890", "7891")
	if _, e = s.SaveTemplate(id, tpl); e != nil || s.View().Devices[0].Current {
		t.Fatal(e)
	}
	saved, e := s.Template(id)
	if e != nil || len(saved.History) != 1 {
		t.Fatal(e)
	}
	if _, e = s.SaveTemplate(id, tpl); e == nil {
		t.Fatal("stale update")
	}
	previous := saved.History[0]
	previous.Revision = saved.Revision
	if _, e = s.SaveTemplate(id, previous); e != nil {
		t.Fatal(e)
	}
	if e = s.Pause(dev, true); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Download(key); e != ErrEmpty {
		t.Fatal(e)
	}
	_ = s.Pause(dev, false)
	if sub, e = s.Download(key); e != nil || string(sub.Body) != body {
		t.Fatal("rollback", e)
	}
	_, _ = s.Link(dev, true)
	if s.View().Devices[0].LastUsed != 0 {
		t.Fatal("stale pull")
	}
}
func TestEnhanced(t *testing.T) {
	s, _ := New(t.TempDir())
	raw := "proxies:\n - {name: HK, server: h.com, type: trojan, password: pass, port: 443}\nproxy-groups:\n - {name: main, type: select, proxies: [HK]}\nrules: ['MATCH,main']\ndns: {enable: true}"
	for _, in := range []SourceInput{{Name: "base", Content: raw, Enabled: true}, {Name: "extra", Content: testLink, Enabled: true}} {
		if err := s.SaveSource(t.Context(), "", in); err != nil {
			t.Fatal(err)
		}
	}
	v := s.View()
	d := DeviceInfo{Name: "device", BaseID: v.Sources[0].ID, Sources: []string{v.Sources[1].ID}, Targets: []string{"main"}, ExtraRules: "DOMAIN,example.com,DIRECT"}
	body, e := s.Preview(d, "")
	if e != nil || !strings.Contains(body, "enable: true") || strings.Count(body, "extra · Reality") != 2 || strings.Index(body, "DOMAIN") > strings.Index(body, "MATCH") {
		t.Fatal(body, e)
	}
	d.ExtraGroup = "self"
	d.ExtraRules = "DOMAIN,example.com,self"
	body, e = s.Preview(d, "")
	if e != nil || !strings.Contains(body, "name: self") || !strings.Contains(body, "- self") {
		t.Fatal(body, e)
	}
	d.Targets = []string{"missing"}
	if _, e = s.Preview(d, ""); e == nil {
		t.Fatal("missing group")
	}
	for _, raw := range []string{"foo", "proxies: []", "proxy-groups: [{name: A, type: select, proxies: [A]}]\nrules: ['MATCH,A']", "proxy-groups: [{name: A, type: select}]\nrules: ['MATCH,B']"} {
		if _, e = readTemplate(raw); e == nil {
			t.Fatal("invalid template", raw)
		}
	}
}

func TestScheduledRefreshKeepsLastGoodData(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	s.download = func(context.Context, string) (Subscription, error) {
		hits++
		switch hits {
		case 1:
			return Subscription{Body: []byte(testYAML), UserInfo: "expire=1900000000"}, nil
		case 2:
			return Subscription{Body: []byte("proxies: []")}, nil
		default:
			return Subscription{Body: []byte(testLink)}, nil
		}
	}
	hours := 1
	if err = s.SaveSource(t.Context(), "", SourceInput{Name: "provider", Content: "https://example.invalid", Enabled: true, Hours: &hours}); err != nil {
		t.Fatal(err)
	}
	src := &s.data.Sources[0]
	id := src.ID
	src.History = nil
	src.Updated = 1
	src.Enabled = false
	if err = s.refresh(t.Context(), id, true); err != nil || hits != 1 {
		t.Fatal("paused", err)
	}
	src.Enabled = true
	if err = s.refresh(t.Context(), id, true); err == nil || hits != 2 {
		t.Fatal("scheduled refresh", err)
	}
	v := s.View().Sources[0]
	if len(v.History) != 1 || v.History[0].Error == "" || v.Quota.Expire != 1900000000 || len(v.Nodes) != 3 {
		t.Fatal(v)
	}
	if err = s.refresh(t.Context(), id, true); err != nil || hits != 2 {
		t.Fatal("retry too early", err)
	}
	if err = s.Refresh(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	u := s.View().Sources[0].History[0]
	if len(u.Added) != 1 || len(u.Removed) != 3 || u.Added[0] != "Reality" {
		t.Fatal(u)
	}
}

func TestDeviceSourcesStaySeparate(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.download = func(context.Context, string) (Subscription, error) { return Subscription{Body: []byte(testYAML)}, nil }
	for i, content := range []string{"https://airport.example/a", "https://airport.example/b", testLink, "trojan://pass@mine.example:443#mine", testYAML + "proxy-groups: [{name: pick, type: select, proxies: [HK]}]\n"} {
		if err = s.SaveSource(t.Context(), "", SourceInput{Name: []string{"A", "B", "one", "two", "manual"}[i], Enabled: true, Content: content}); err != nil {
			t.Fatal(err)
		}
	}
	v := s.View().Sources
	a, b, x, y, manual := v[0].ID, v[1].ID, v[2].ID, v[3].ID, v[4].ID
	if !v[0].Airport || v[2].Airport || !v[4].Airport {
		t.Fatal("wrong selection categories")
	}
	for _, ids := range [][]string{nil, {}, {a, b}, {x, b}, {manual, x}} {
		if _, err = s.SaveDevice(DeviceInfo{Name: "mixed", Sources: ids}); err == nil {
			t.Fatal("accepted", ids)
		}
	}
	if _, err = s.SaveDevice(DeviceInfo{Name: "enhance", BaseID: manual, Sources: []string{x}, Targets: []string{"pick"}}); err == nil {
		t.Fatal("combined an airport with a personal node")
	}
	if _, err = s.SaveDevice(DeviceInfo{Name: "airport", Sources: []string{a}, Original: true}); err != nil {
		t.Fatal(err)
	}
	id, err := s.SaveDevice(DeviceInfo{Name: "personal", Sources: []string{x, y}, TemplateID: "smart"})
	if err != nil {
		t.Fatal(err)
	}
	path, _ := s.Link(id, false)
	if _, err = s.SaveDevice(DeviceInfo{ID: id, Name: "personal", Sources: []string{x, a}}); err == nil {
		t.Fatal("mixed on edit")
	}
	if err = s.SaveSource(t.Context(), y, SourceInput{Name: "two", Enabled: true, Content: "https://airport.example/c"}); err == nil {
		t.Fatal("source conversion bypassed isolation")
	}
	if err = s.SaveSource(t.Context(), "", SourceInput{Name: "third", Enabled: true, Content: "trojan://pass@new.example:443#new"}); err != nil {
		t.Fatal(err)
	}
	sub, err := s.Download(strings.TrimPrefix(path, "/sub/"))
	if err != nil || strings.Contains(string(sub.Body), "verysecret") || strings.Contains(string(sub.Body), "new.example") || !strings.Contains(string(sub.Body), "mine.example") {
		t.Fatal("unexpected scope", err)
	}
	legacy, err := legacyDevice(s, "old")
	if err != nil {
		t.Fatal(err)
	}
	link, _ := s.Link(legacy, false)
	if _, err = s.SaveDevice(DeviceInfo{ID: legacy, Name: "old", Sources: []string{a}, Original: true}); err != nil {
		t.Fatal(err)
	}
	if updated, _ := s.Link(legacy, false); updated != link {
		t.Fatal("link changed")
	}
}
