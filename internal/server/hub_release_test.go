package server

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"hostlens/internal/release"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
)

func TestParseChecksums(t *testing.T) {
	input := strings.Join([]string{
		"# comment",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  hostlens-linux-amd64",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb *dist-bins/hostlens-linux-arm64",
		"short  ignored",
	}, "\n")
	got := parseChecksums(strings.NewReader(input))
	if got["hostlens-linux-amd64"] != strings.Repeat("a", 64) {
		t.Fatalf("unexpected amd64 hash: %q", got["hostlens-linux-amd64"])
	}
	if got["hostlens-linux-arm64"] != strings.Repeat("b", 64) {
		t.Fatalf("unexpected arm64 hash: %q", got["hostlens-linux-arm64"])
	}
	if _, ok := got["ignored"]; ok {
		t.Fatalf("expected invalid line to be ignored")
	}
}

func TestHubReleaseCheckAndUpgrade(t *testing.T) {
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, "bin")
	distDir := filepath.Join(tmpDir, "dist-bins")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fakeExe := filepath.Join(binDir, "hostlens")
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\necho 'hostlens v0.4.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	newSelfBytes := []byte("#!/bin/sh\necho 'hostlens v9.9.9 (commit abcdef1, built 2026-12-22T00:00:00Z)'\n")
	newOtherBytes := []byte("fake-other-arch-binary")
	selfSum := sha256.Sum256(newSelfBytes)
	otherSum := sha256.Sum256(newOtherBytes)

	selfAsset := fmt.Sprintf("hostlens-%s-%s", runtime.GOOS, runtime.GOARCH)
	otherAsset := "hostlens-linux-arm64"
	if selfAsset == otherAsset {
		otherAsset = "hostlens-linux-amd64"
	}

	checksumsText := fmt.Sprintf("%s  %s\n%s  %s\n",
		hex.EncodeToString(selfSum[:]), selfAsset,
		hex.EncodeToString(otherSum[:]), otherAsset,
	)

	pub, key, _ := ed25519.GenerateKey(nil)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	if err := os.WriteFile(filepath.Join(tmpDir, "test.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(release.Manifest{KeyID: "test", Version: "9.9.9", Commit: "abcdef1", Assets: map[string]release.Asset{
		selfAsset: {Size: int64(len(newSelfBytes)), SHA256: hex.EncodeToString(selfSum[:])}, otherAsset: {Size: int64(len(newOtherBytes)), SHA256: hex.EncodeToString(otherSum[:])}}})
	sig := ed25519.Sign(key, manifest)
	var apiHits atomic.Int32
	var ghSrv *httptest.Server
	ghSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/alexmaze/hostlens/releases/latest":
			apiHits.Add(1)
			rel := ghRelease{
				TagName:     "v9.9.9",
				Name:        "v9.9.9",
				Body:        "Release notes",
				HTMLURL:     "https://github.com/alexmaze/hostlens/releases/tag/v9.9.9",
				PublishedAt: "2026-12-22T01:00:00Z",
				Assets: []ghReleaseAsset{
					{Name: "manifest.json", BrowserDownloadURL: ghSrv.URL + "/manifest.json"}, {Name: "manifest.sig", BrowserDownloadURL: ghSrv.URL + "/manifest.sig"},
					{Name: selfAsset, BrowserDownloadURL: ghSrv.URL + "/dl/" + selfAsset},
					{Name: otherAsset, BrowserDownloadURL: ghSrv.URL + "/dl/" + otherAsset},
					{Name: "checksums.txt", BrowserDownloadURL: ghSrv.URL + "/dl/checksums.txt"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/manifest.json":
			w.Write(manifest)
		case "/manifest.sig":
			w.Write(sig)
		case "/dl/" + selfAsset:
			_, _ = w.Write(newSelfBytes)
		case "/dl/" + otherAsset:
			_, _ = w.Write(newOtherBytes)
		case "/dl/checksums.txt":
			_, _ = w.Write([]byte(checksumsText))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	cfg := config.Default()
	cfg.ReleaseKeys = tmpDir
	cfg.DataDir = filepath.Join(tmpDir, "data")
	cfg.MetaFile = filepath.Join(cfg.DataDir, "meta.json")
	cfg.BinariesDir = distDir
	disabled := false
	cfg.LocalNode.Enabled = &disabled

	metaStore, err := meta.NewStore(cfg.MetaFile, "local")
	if err != nil {
		t.Fatal(err)
	}
	nodeStore, err := node.NewStore(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}

	srv := New(cfg, metaStore, nodeStore)
	defer srv.Close()
	srv.disableAuthForTest = true
	srv.hubReleases.apiBaseURL = ghSrv.URL
	srv.hubReleases.apiClient = ghSrv.Client()
	srv.hubReleases.dlClient = ghSrv.Client()
	srv.hubReleases.selfExePath = func() (string, error) { return fakeExe, nil }

	restarted := make(chan struct{}, 1)
	srv.onRestart = func() {
		select {
		case restarted <- struct{}{}:
		default:
		}
	}

	handler := srv.Handler()

	// 1. Check latest release (miss -> hits GitHub API)
	req := httptest.NewRequest(http.MethodGet, "/api/hub/release", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/hub/release status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var info HubReleaseInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.UpdateAvailable || info.LatestVersion != "9.9.9" {
		t.Fatalf("unexpected release info: %+v", info)
	}

	// 2. Cached call should not hit GitHub API again
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/hub/release", nil))
	if apiHits.Load() != 1 {
		t.Fatalf("expected cached check (1 API hit), got %d", apiHits.Load())
	}

	// 3. Force refresh hits API again
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/hub/release?force=1", nil))
	if apiHits.Load() != 2 {
		t.Fatalf("expected force check (2 API hits), got %d", apiHits.Load())
	}

	// 4. Trigger Hub upgrade
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, httptest.NewRequest(http.MethodPost, "/api/hub/upgrade", nil))
	if rec4.Code != http.StatusAccepted {
		t.Fatalf("POST /api/hub/upgrade status = %d, body = %s", rec4.Code, rec4.Body.String())
	}

	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		st := srv.hubReleases.getUpgradeStatus()
		t.Fatalf("timed out waiting for hub restart; status = %+v", st)
	}

	// Verify binary swapped, backup created, and dist-bins updated
	gotExe, err := os.ReadFile(fakeExe)
	if err != nil || string(gotExe) != string(newSelfBytes) {
		t.Fatalf("hub binary not replaced: err=%v", err)
	}
	if _, err := os.Stat(fakeExe + ".bak"); err != nil {
		t.Fatalf("expected backup binary at %s.bak: %v", fakeExe, err)
	}
	gotDistSelf, err := os.ReadFile(filepath.Join(distDir, selfAsset))
	if err != nil || string(gotDistSelf) != string(newSelfBytes) {
		t.Fatalf("dist-bins self asset not updated: err=%v", err)
	}
	gotDistOther, err := os.ReadFile(filepath.Join(distDir, otherAsset))
	if err != nil || string(gotDistOther) != string(newOtherBytes) {
		t.Fatalf("dist-bins other asset not updated: err=%v", err)
	}
}
