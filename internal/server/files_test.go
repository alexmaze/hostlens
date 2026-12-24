package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/filemgr"
	"hostlens/internal/meta"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
)

func TestFileManagerLocalAndRemoteAgentFlow(t *testing.T) {
	dataDir := t.TempDir()
	localRoot := t.TempDir()
	remoteRoot := t.TempDir()

	cfg := config.Default()
	disabled := false
	cfg.LocalNode.Enabled = &disabled
	cfg.DataDir = dataDir
	cfg.MetaFile = filepath.Join(dataDir, "meta.json")
	cfg.FileManager.AllowedRoots = []string{localRoot}

	metaStore, err := meta.NewStore(cfg.MetaFile)
	if err != nil {
		t.Fatal(err)
	}
	nodeStore, err := node.NewStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeStore.EnsureLocalNode("local", "Local Hub", "default", "0.5.0", "linux", "amd64", "test-host"); err != nil {
		t.Fatal(err)
	}

	srv := New(cfg, metaStore, nodeStore)
	srv.disableAuthForTest = true
	defer srv.Close()

	ts := httptest.NewTLSServer(srv.Handler())
	defer ts.Close()

	// 1. Test Local Node Upload + List + Read + Download
	upReq, _ := http.NewRequest(
		http.MethodPost,
		ts.URL+"/api/nodes/local/files/upload?dir="+url.QueryEscape(localRoot)+"&rel_path="+url.QueryEscape("dir1/hello.txt"),
		strings.NewReader("local-content-123"),
	)
	upResp, err := ts.Client().Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("local upload status = %d", upResp.StatusCode)
	}

	dlResp, err := ts.Client().Get(ts.URL + "/api/nodes/local/files/download?path=" + url.QueryEscape(filepath.Join(localRoot, "dir1/hello.txt")))
	if err != nil {
		t.Fatal(err)
	}
	dlBody, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || string(dlBody) != "local-content-123" {
		t.Fatalf("local download unexpected: status=%d body=%q", dlResp.StatusCode, string(dlBody))
	}

	// 2. Register a remote Agent and connect it to the test Hub
	rec, rawToken, err := nodeStore.Create(node.CreateNodeReq{ID: "remote-1", Name: "Remote 1"})
	if err != nil {
		t.Fatal(err)
	}

	agentCfg := config.Default()
	agentCfg.Mode = "agent"
	agentCfg.Agent.HubURL = ts.URL
	agentCfg.Agent.Token = rawToken
	agentCfg.Agent.HeartbeatSeconds = 60
	agentCfg.Agent.SnapshotSeconds = 60
	agentCfg.FileManager.AllowedRoots = []string{remoteRoot}

	configureTestAgent(t, ts, nodeStore, agentCfg, rawToken, []string{remoteRoot})
	agent := tunnel.NewAgent(agentCfg)
	agentCtx, agentCancel := context.WithCancel(context.Background())
	defer agentCancel()
	go func() { _ = agent.Run(agentCtx) }()

	// Wait for agent to connect & advertise file_manager capability
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if view, ok := nodeStore.GetView(rec.ID); ok && view.Online && view.SupportsFileManager {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	view, _ := nodeStore.GetView(rec.ID)
	if !view.Online || !view.SupportsFileManager {
		t.Fatalf("remote agent failed to come online with file_manager capability: %+v", view)
	}

	// 3. Stream upload to remote Agent through Hub transfer pipe
	payload := bytes.Repeat([]byte("remote-stream-data-"), 4096)
	rUpReq, _ := http.NewRequest(
		http.MethodPost,
		ts.URL+"/api/nodes/"+rec.ID+"/files/upload?dir="+url.QueryEscape(remoteRoot)+"&rel_path="+url.QueryEscape("sub/big.txt"),
		bytes.NewReader(payload),
	)
	rUpResp, err := ts.Client().Do(rUpReq)
	if err != nil {
		t.Fatal(err)
	}
	var uploaded filemgr.FileEntry
	_ = json.NewDecoder(rUpResp.Body).Decode(&uploaded)
	rUpResp.Body.Close()
	if rUpResp.StatusCode != http.StatusOK || uploaded.Size != int64(len(payload)) {
		t.Fatalf("remote upload failed: status=%d entry=%+v", rUpResp.StatusCode, uploaded)
	}

	// Verify file on remoteRoot disk
	onDisk, err := os.ReadFile(filepath.Join(remoteRoot, "sub/big.txt"))
	if err != nil || !bytes.Equal(onDisk, payload) {
		t.Fatalf("remote file content mismatch: err=%v len=%d", err, len(onDisk))
	}

	// 4. Stream raw download from remote Agent through Hub transfer pipe
	rDlResp, err := ts.Client().Get(ts.URL + "/api/nodes/" + rec.ID + "/files/download?path=" + url.QueryEscape(filepath.Join(remoteRoot, "sub/big.txt")))
	if err != nil {
		t.Fatal(err)
	}
	rDlBody, _ := io.ReadAll(rDlResp.Body)
	rDlResp.Body.Close()
	if rDlResp.StatusCode != http.StatusOK || !bytes.Equal(rDlBody, payload) {
		t.Fatalf("remote download failed: status=%d len=%d", rDlResp.StatusCode, len(rDlBody))
	}

	// 5. Stream folder zip download from remote Agent
	zResp, err := ts.Client().Get(ts.URL + "/api/nodes/" + rec.ID + "/files/download?format=zip&path=" + url.QueryEscape(filepath.Join(remoteRoot, "sub")))
	if err != nil {
		t.Fatal(err)
	}
	zBody, _ := io.ReadAll(zResp.Body)
	zResp.Body.Close()
	if zResp.StatusCode != http.StatusOK || !strings.Contains(zResp.Header.Get("Content-Type"), "zip") || len(zBody) < 30 {
		t.Fatalf("remote folder zip download failed: status=%d ct=%q len=%d", zResp.StatusCode, zResp.Header.Get("Content-Type"), len(zBody))
	}
}
