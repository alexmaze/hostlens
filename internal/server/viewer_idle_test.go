package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
)

func TestViewerActiveIdleLifecycle(t *testing.T) {
	dir := t.TempDir()
	enabled := false
	cfg := &config.Config{
		Mode:    "hub",
		DataDir: dir,
		LocalNode: config.LocalNodeConfig{
			Enabled: &enabled,
		},
	}
	metaStore, err := meta.NewStore(dir + "/meta.json")
	if err != nil {
		t.Fatalf("meta store: %v", err)
	}
	nodeStore, err := node.NewStore(dir)
	if err != nil {
		t.Fatalf("node store: %v", err)
	}

	srv := New(cfg, metaStore, nodeStore)
	srv.disableAuthForTest = true
	defer srv.Close()
	srv.viewerIdleTimeout = 80 * time.Millisecond

	handler := srv.Handler()

	// Starts idle
	if srv.viewingActive.Load() || srv.hub.IsReportingActive() {
		t.Fatalf("expected server to start in idle mode")
	}

	// /api/health must NOT wake viewers
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if srv.viewingActive.Load() {
		t.Fatalf("/api/health should not trigger viewer active state")
	}

	// /api/nodes MUST wake viewers
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/nodes", nil))
	if !srv.viewingActive.Load() || !srv.hub.IsReportingActive() {
		t.Fatalf("/api/nodes should trigger viewer active state")
	}

	// Before timeout, checkViewerIdle keeps active
	srv.checkViewerIdle()
	if !srv.viewingActive.Load() {
		t.Fatalf("expected still active before idle timeout")
	}

	// After timeout, checkViewerIdle transitions back to idle
	time.Sleep(100 * time.Millisecond)
	srv.checkViewerIdle()
	if srv.viewingActive.Load() || srv.hub.IsReportingActive() {
		t.Fatalf("expected transition back to idle after timeout")
	}
}
