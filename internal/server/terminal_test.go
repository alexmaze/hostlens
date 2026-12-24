package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
)

func newTestTerminalServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.MetaFile = dir + "/meta.json"
	disabled := false
	cfg.LocalNode.Enabled = &disabled
	cfg.LocalNode.ID = "local"
	cfg.LocalNode.Name = "local-test"

	metaStore, err := meta.NewStore(cfg.MetaFile)
	if err != nil {
		t.Fatalf("new meta store: %v", err)
	}
	nodeStore, err := node.NewStore(cfg.DataDir)
	if err != nil {
		t.Fatalf("new node store: %v", err)
	}
	if err := nodeStore.EnsureLocalNode("local", "local-test", "default", "0.5.0", "linux", "amd64", "test-host"); err != nil {
		t.Fatalf("ensure local node: %v", err)
	}
	srv := New(cfg, metaStore, nodeStore)
	srv.disableAuthForTest = true
	t.Cleanup(srv.Close)

	// httptest does not wait for upgraded WebSockets. The terminal handler
	// writes a closing audit record before the test data directory can go away.
	var handlers sync.WaitGroup
	handler := srv.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		ts.Close()
		handlers.Wait()
	})
	return srv, ts
}

func TestTerminalWSOriginRejection(t *testing.T) {
	_, ts := newTestTerminalServer(t)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/nodes/local/terminal/ws?kind=host"

	// 1. Missing Origin must be rejected
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		t.Fatal("expected dial without Origin to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing Origin, got %v", resp)
	}

	// 2. Cross-site Origin must be rejected
	hdr := http.Header{}
	hdr.Set("Origin", "https://evil.example.com")
	_, resp, err = websocket.DefaultDialer.Dial(wsURL, hdr)
	if err == nil {
		t.Fatal("expected dial with evil Origin to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site Origin, got %v", resp)
	}
}

func TestTerminalWSLocalHostSession(t *testing.T) {
	_, ts := newTestTerminalServer(t)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/nodes/local/terminal/ws?kind=host&cols=80&rows=24"

	hdr := http.Header{}
	hdr.Set("Origin", ts.URL)

	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("dial terminal ws failed: %v (resp=%v)", err, resp)
	}
	defer conn.Close()

	// Expect initial ready frame
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	mt, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ready frame: %v", err)
	}
	if mt != websocket.TextMessage {
		t.Fatalf("expected text ready frame, got type %d", mt)
	}
	var ctrl terminalServerControl
	if err := json.Unmarshal(msg, &ctrl); err != nil || ctrl.Type != "ready" {
		t.Fatalf("expected ready control frame, got %q", string(msg))
	}

	// Send resize
	if err := conn.WriteJSON(terminalClientControl{Type: "resize", Cols: 100, Rows: 30}); err != nil {
		t.Fatalf("write resize: %v", err)
	}

	// Send command as binary
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("echo HOSTLENS_WS_OK\n")); err != nil {
		t.Fatalf("write stdin: %v", err)
	}

	var sb strings.Builder
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		mt, data, rerr := conn.ReadMessage()
		if rerr != nil {
			t.Fatalf("read output failed: %v (got so far: %q)", rerr, sb.String())
		}
		if mt == websocket.BinaryMessage {
			sb.Write(data)
			if strings.Contains(sb.String(), "HOSTLENS_WS_OK") {
				return
			}
		}
	}
	t.Fatalf("timed out waiting for HOSTLENS_WS_OK, got: %q", sb.String())
}
