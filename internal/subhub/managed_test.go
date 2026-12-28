package subhub

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Simulate a device persisted before explicit source selection was required.
func legacyDevice(s *Service, name string) (string, error) {
	d := device{DeviceInfo: DeviceInfo{ID: token(12), Name: name, Sources: []string{}}, Token: token(32)}
	err := s.change(func(st *state) error { st.Devices = append(st.Devices, d); return nil })
	return d.ID, err
}

func TestManagedDistribution(t *testing.T) {
	dir := t.TempDir()
	svc, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	dev, e := legacyDevice(svc, "默认全部")
	if e != nil {
		t.Fatal(e)
	}
	path, _ := svc.Link(dev, false)
	start, e := svc.BeginManaged("host", ManagedTask{Action: "install", Name: "测试", Publish: false})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.BeginManaged("host", ManagedTask{Action: "install"}); e == nil {
		t.Fatal("accepted parallel install")
	}
	svc, e = New(dir)
	if e != nil || svc.ManagedTasks()["host"].ID != start.ID {
		t.Fatal("lost pending operation")
	}
	link := "vless://11111111-2222-4333-8444-555555555555@proxy.example.com:443?type=tcp&security=reality&flow=xtls-rprx-vision&sni=example.com&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=1234567890abcdef"
	if e = svc.FinishManaged("host", start.ID, "abc", "测试", link, true); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Download(strings.TrimPrefix(path, "/sub/")); !errors.Is(e, ErrEmpty) {
		t.Fatal("distributed despite opt-out")
	}
	src := svc.View().Sources[0]
	if !src.Managed || src.Enabled {
		t.Fatal(src)
	}
	if e = svc.Remove(src.ID, false); e == nil {
		t.Fatal("unprotected managed source")
	}
	if e = svc.SaveSource(t.Context(), src.ID, SourceInput{Name: "测试", NodeID: "host", Content: link}); e == nil {
		t.Fatal("source override")
	}
	if e = svc.SaveSource(t.Context(), src.ID, SourceInput{Name: "测试", NodeID: "host", Enabled: true}); e != nil {
		t.Fatal(e)
	}
	id, e := svc.SaveDevice(DeviceInfo{Name: "指定", Sources: []string{src.ID}})
	if e != nil {
		t.Fatal(e)
	}
	selected, _ := svc.Link(id, false)
	task, _ := svc.BeginManaged("host", ManagedTask{Action: "config"})
	if e = svc.FinishManaged("host", task.ID, "abc", "重命名", strings.Replace(link, ":443", ":8443", 1), true); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{path, selected} {
		b, e := svc.Download(strings.TrimPrefix(p, "/sub/"))
		if e != nil || !strings.Contains(string(b.Body), "port: 8443") {
			t.Fatal("device did not get updated port")
		}
	}
	task, _ = svc.BeginManaged("host", ManagedTask{Action: "uninstall"})
	if e = svc.FinishManaged("host", task.ID, "", "", "", true); e != nil {
		t.Fatal(e)
	}
	v := svc.View()
	if len(v.Sources) != 1 || !v.Sources[0].Removed || v.Sources[0].Nodes == nil || v.Sources[0].Enabled || len(v.Devices[1].Sources) != 1 {
		t.Fatal("lost device selections")
	}
	task, _ = svc.BeginManaged("host", ManagedTask{Action: "install", Publish: true})
	if e = svc.FinishManaged("host", task.ID, "new", "重装", link, true); e != nil || svc.View().Sources[0].ID != src.ID {
		t.Fatal("unstable source ID")
	}
}

func TestRealityOptionsForExistingDevices(t *testing.T) {
	dir := t.TempDir()
	svc, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Recreate an encrypted snapshot written before the REALITY option existed.
	p := parseLink(testLink)
	delete(p["reality-opts"].(proxy), "support-x25519mlkem768")
	if !normalize(p) {
		t.Fatal("invalid test node")
	}
	err = svc.change(func(st *state) error {
		st.Sources = []source{{SourceInfo: SourceInfo{ID: "managed", Name: "lab", Enabled: true, Managed: true}, Nodes: []proxy{p}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, name := range []string{"full", "provider"} {
		id, err := svc.SaveDevice(DeviceInfo{Name: name, Sources: []string{"managed"}, Provider: name == "provider"})
		if err != nil {
			t.Fatal(err)
		}
		path, err := svc.Link(id, false)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, strings.TrimPrefix(path, "/sub/"))
	}
	svc, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		raw, err := svc.Download(key)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Proxies []proxy `yaml:"proxies"`
		}
		if err = yaml.Unmarshal(raw.Body, &doc); err != nil || len(doc.Proxies) != 1 {
			t.Fatal("invalid subscription", err)
		}
		opts := doc.Proxies[0]["reality-opts"].(proxy)
		if opts["support-x25519mlkem768"] != true || opts["short-id"] != "00112233" || opts["public-key"] != p["reality-opts"].(proxy)["public-key"] {
			t.Fatal("incorrect Mihomo REALITY options")
		}
	}
	if _, ok := svc.data.Sources[0].Nodes[0]["reality-opts"].(proxy)["support-x25519mlkem768"]; ok {
		t.Fatal("download mutated shared snapshot")
	}
}
