package main

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hostlens/internal/config"
	"hostlens/internal/tunnel"
)

func TestEnrollAndRecover(t *testing.T) {
	dir := t.TempDir()
	c := config.Default()
	c.FilePath = filepath.Join(dir, "agent.yaml")
	c.Agent.CAFile = c.LocalFile("ca.pem")
	code := "hle_" + strings.Repeat("a", 64)
	received := make(chan string, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/agent/enroll" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+code {
			w.WriteHeader(400)
			return
		}
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&data) != nil || len(data) != 1 {
			w.WriteHeader(400)
			return
		}
		received <- data["token_hash"]
		_, _ = w.Write([]byte(`{"node_id":"lab"}`))
	}))
	defer srv.Close()
	if err := os.WriteFile(c.Agent.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c.Agent.HubURL = srv.URL
	if err := enroll(c, code); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(c.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cfg.AgentToken()
	if err != nil || len(raw) != 67 || tunnel.CredentialHash(raw) != <-received {
		t.Fatal("credential not bound")
	}
	disk, _ := os.ReadFile(cfg.FilePath)
	if strings.Contains(string(disk), raw) || strings.Contains(string(disk), code) {
		t.Fatal("plaintext in YAML")
	}
	p, err := cfg.LoadPolicy()
	if err != nil || p.Permissions.HostTerminal || p.Permissions.FileWrite || p.Permissions.SelfUpgrade {
		t.Fatal("default permissions")
	}
	if err := migrateAgent(cfg); err != nil {
		t.Fatal(err)
	}
	reinstalled, err := cfg.LoadPolicy()
	if err != nil || reinstalled.Permissions != p.Permissions {
		t.Fatal("reinstall changed read-only defaults")
	}
	if err := enroll(cfg, "hle_"+strings.Repeat("b", 64)); err == nil {
		t.Fatal("wrong code")
	}
	if kept, err := cfg.AgentToken(); kept != raw || err != nil {
		t.Fatal("failed registration clobbered credential")
	}
}

func TestLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	raw := "mode: agent\nagent:\n  token: old-secret\n  hub_url: https://hub.example\nscan_dirs: [" + t.TempDir() + "]\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateAgent(c); err != nil {
		t.Fatal(err)
	}
	c, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	token, err := c.AgentToken()
	if err != nil || token != "old-secret" || c.Agent.Token != "" {
		t.Fatal("unsafe migration")
	}
	p, err := c.LoadPolicy()
	if err != nil || !p.Permissions.SelfUpgrade || !p.Permissions.FileWrite || !p.Permissions.HostTerminal {
		t.Fatal("legacy access", err)
	}
	redacted, err := c.EditorText()
	if err != nil || strings.Contains(redacted, token) {
		t.Fatal("exposed token")
	}
	if err = c.SaveEditor(strings.Replace(redacted, "https://hub.example", "https://other.example", 1), "agent"); err == nil {
		t.Fatal("changed trust remotely")
	}
	if err = c.SaveEditor(strings.Replace(redacted, "heartbeat_seconds: 5", "heartbeat_seconds: 10", 1), "agent"); err != nil {
		t.Fatal(err)
	}
}
