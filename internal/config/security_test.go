package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorKeepsSecretsLocal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	raw := "public_url: https://hub.test\nrelease:\n  github_token: test-secret\ndns:\n  master_key: test-secret\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := cfg.EditorText()
	if err != nil || strings.Contains(editor, "test-secret") {
		t.Fatal("secret visible")
	}
	if err := cfg.SaveEditor(editor, "hub"); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(path)
	if err != nil || saved.Release.GitHubToken != "test-secret" || saved.DNS.MasterKey != "test-secret" {
		t.Fatal("secret dropped")
	}
	if err := saved.CheckRoots([]string{filepath.Dir(path)}); err == nil {
		t.Fatal("config directory allowed")
	}
	if err := saved.CheckRoots([]string{"/etc/hostlens/release-keys.d"}); err == nil {
		t.Fatal("trust directory allowed")
	}
}
