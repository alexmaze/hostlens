package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
)

func newTestServer(t *testing.T) (*Server, string, *bool) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	initialYAML := "listen: \"127.0.0.1:3083\"\nscan_dirs:\n  - \"/tmp\"\n"
	if err := os.WriteFile(cfgPath, []byte(initialYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.MetaFile = filepath.Join(cfg.DataDir, "meta.json")
	enabled := false
	cfg.LocalNode.Enabled = &enabled

	metaStore, err := meta.NewStore(cfg.MetaFile, cfg.LocalNode.ID)
	if err != nil {
		t.Fatal(err)
	}
	nodeStore, err := node.NewStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeStore.EnsureLocalNode("local", "Local Hub", "default", "0.3.0", "linux", "amd64", "test-host"); err != nil {
		t.Fatal(err)
	}

	srv := New(cfg, metaStore, nodeStore)
	srv.disableAuthForTest = true
	restarted := false
	srv.onRestart = func() {
		restarted = true
	}
	t.Cleanup(srv.Close)
	return srv, cfgPath, &restarted
}

func TestLocalHostLensConfigGetAndPut(t *testing.T) {
	srv, cfgPath, restarted := newTestServer(t)
	h := srv.Handler()

	// GET local config
	req := httptest.NewRequest(http.MethodGet, "/api/nodes/local/hostlens-config", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got tunnel.HostLensConfigPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Path != cfgPath {
		t.Fatalf("path=%q want %q", got.Path, cfgPath)
	}
	if got.Content == "" {
		t.Fatalf("expected non-empty content")
	}

	// PUT invalid YAML (unknown field)
	badBody, _ := json.Marshal(tunnel.HostLensConfigUpdateParams{Content: "unknown_key: 123\n"})
	req = httptest.NewRequest(http.MethodPut, "/api/nodes/local/hostlens-config", bytes.NewReader(badBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid yaml, got %d: %s", rec.Code, rec.Body.String())
	}
	if *restarted {
		t.Fatalf("should not restart on invalid yaml")
	}

	// PUT valid YAML
	updated := "listen: \"127.0.0.1:3084\"\nscan_dirs:\n  - \"/srv/apps\"\n"
	okBody, _ := json.Marshal(tunnel.HostLensConfigUpdateParams{Content: updated})
	req = httptest.NewRequest(http.MethodPut, "/api/nodes/local/hostlens-config", bytes.NewReader(okBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !*restarted {
		t.Fatalf("expected restart trigger on valid save")
	}
	disk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != updated {
		t.Fatalf("disk=%q want %q", string(disk), updated)
	}
}

func TestRemoteHostLensConfigRejectsOfflineAndLegacy(t *testing.T) {
	srv, _, _ := newTestServer(t)
	h := srv.Handler()

	created, _, err := srv.nodes.Create(node.CreateNodeReq{ID: "node-01", Name: "Node 01"})
	if err != nil {
		t.Fatal(err)
	}

	// Offline node -> 503
	req := httptest.NewRequest(http.MethodGet, "/api/nodes/"+created.ID+"/hostlens-config", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for offline node, got %d", rec.Code)
	}

	// Online legacy node without hostlens_config capability -> 400
	srv.nodes.SetOnline(created.ID, true, &node.HelloMeta{
		AgentVersion: "0.2.0",
		Capabilities: []string{tunnel.CapSelfUpgrade},
	})
	req = httptest.NewRequest(http.MethodGet, "/api/nodes/"+created.ID+"/hostlens-config", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for legacy agent, got %d: %s", rec.Code, rec.Body.String())
	}
}
