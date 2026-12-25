package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyAuthorizationAndValidation(t *testing.T) {
	c := Default()
	c.Mode = "agent"
	c.FilePath = filepath.Join(t.TempDir(), "agent.yaml")
	path := c.LocalFile("policy.yaml")
	m, err := NewPolicyManager(c, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.View()
	if err != nil || v.Editable || v.Exists || !v.Policy.Permissions.Monitoring || !v.Policy.Permissions.ContainerLogs || len(v.Policy.AllowedRoots) != 0 {
		t.Fatal(v, err)
	}
	req := PolicyUpdate{Revision: v.Revision, Permissions: map[string]*bool{"file_write": new(true)}}
	if _, status, _ := m.Save(req); status != 403 {
		t.Fatal(status)
	}
	write := func(text string) {
		t.Helper()
		if err := WritePrivate(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	initial := "# test\nallow_web_edit: true # local\npermissions:\n  container_logs: false # keep\n"
	write(initial)
	if _, status, _ := m.Save(req); status != 403 {
		t.Fatal("disk-only opt-in must not grant access")
	}
	m, err = NewPolicyManager(c, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err = m.View()
	if err != nil || !v.Editable {
		t.Fatal(v, err)
	}
	req.Revision = v.Revision
	symlink := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(t.TempDir(), symlink); err != nil {
		t.Fatal(err)
	}
	for _, roots := range [][]string{nil, {"relative"}, {"/"}, {"/proc"}, {symlink}, {filepath.Dir(path)}, {"/srv", "/srv/"}} {
		req.AllowedRoots = &roots
		if _, status, e := m.Save(req); status != 400 {
			t.Fatalf("%v: %d %v", roots, status, e)
		}
	}
	for _, key := range []string{"allow_web_edit", "unknown"} {
		if _, status, _ := m.Save(PolicyUpdate{Revision: v.Revision, Permissions: map[string]*bool{key: new(true)}}); status != 400 {
			t.Fatal(key)
		}
	}
	if _, err := os.Stat(path + ".bak"); !os.IsNotExist(err) {
		t.Fatal("unexpected backup")
	}
	write(initial + "# external change\n")
	if _, status, _ := m.Save(req); status != 409 {
		t.Fatal(status)
	}
	write("allow_web_edit: false\n")
	if _, status, _ := m.Save(req); status != 403 {
		t.Fatal("local revocation was ignored")
	}
	write(initial)
	req.AllowedRoots = &[]string{t.TempDir()}
	req.Permissions["monitoring"] = new(false)
	result, status, err := m.Save(req)
	if status != 200 || err != nil {
		t.Fatal(status, err)
	}
	for _, f := range []string{path, path + ".bak"} {
		st, e := os.Stat(f)
		if e != nil || st.Mode().Perm() != 0600 {
			t.Fatal(st, e)
		}
	}
	backup, _ := os.ReadFile(path + ".bak")
	data, _ := os.ReadFile(path)
	if string(backup) != initial || !strings.Contains(string(data), "# local") || !strings.Contains(string(data), "# keep") {
		t.Fatal(string(data), string(backup))
	}
	fresh, err := m.View()
	if err != nil || fresh.ActiveRevision != v.Revision || fresh.Revision != result.Revision || fresh.Active.Permissions.FileWrite || !fresh.Policy.Permissions.FileWrite || fresh.Policy.Permissions.Monitoring || !fresh.Editable {
		t.Fatal(fresh, err)
	}
}

func TestPolicyRejectsUnsafeFiles(t *testing.T) {
	c := Default()
	c.FilePath = filepath.Join(t.TempDir(), "config.yaml")
	path := c.LocalFile("policy.yaml")
	for _, raw := range []string{"", "allow_web_edit: true\n---\nallow_web_edit: false", "permissions: {unknown: true}", "permissions: {file_read: true}"} {
		if err := WritePrivate(path, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.LoadPolicy(); err == nil {
			t.Fatal(raw)
		}
	}
	if err := WritePrivate(path, []byte("allow_web_edit: true")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LoadPolicy(); err == nil {
		t.Fatal("unsafe permissions")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LoadPolicy(); err == nil {
		t.Fatal("symlink")
	}
}

func TestPolicyConcurrentSaveAndBackupFailure(t *testing.T) {
	c := Default()
	c.FilePath = filepath.Join(t.TempDir(), "config.yaml")
	path := c.LocalFile("policy.yaml")
	initial := "allow_web_edit: true\n"
	if err := WritePrivate(path, []byte(initial)); err != nil {
		t.Fatal(err)
	}
	m, err := NewPolicyManager(c, true)
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.View()
	if err != nil {
		t.Fatal(err)
	}
	req := PolicyUpdate{Revision: v.Revision, Permissions: map[string]*bool{"xray_manage": new(true)}}
	if err = os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if _, status, _ := m.Save(req); status != 500 {
		t.Fatal(status)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != initial {
		t.Fatal("failed backup changed original")
	}
	if err = os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	results := make(chan int, 2)
	for range 2 {
		go func() { _, status, _ := m.Save(req); results <- status }()
	}
	first, second := <-results, <-results
	if !(first == 200 && second == 409 || first == 409 && second == 200) {
		t.Fatal(first, second)
	}
	if b, e := os.ReadFile(path + ".bak"); e != nil || string(b) != initial {
		t.Fatal("lost original")
	}
}
