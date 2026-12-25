package server

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"hostlens/internal/config"
	"hostlens/internal/node"
	"hostlens/internal/release"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

func TestUpgradeManagerOnNodeHello(t *testing.T) {
	m := newUpgradeManager()
	m.states["n1"] = &node.UpgradeStatus{
		State:         "restarting",
		TargetVersion: "0.3.0",
		TargetSHA256:  "abc123",
	}

	m.onNodeHello("n1", tunnel.HelloPayload{
		Version:      "0.3.0",
		BinarySHA256: "abc123",
	})
	st := m.get("n1")
	if st == nil || st.State != "success" {
		t.Fatalf("expected success state, got %+v", st)
	}

	m.states["n2"] = &node.UpgradeStatus{
		State:         "restarting",
		TargetVersion: "0.3.0",
		TargetSHA256:  "abc123",
	}
	m.onNodeHello("n2", tunnel.HelloPayload{
		Version:      "0.2.2",
		BinarySHA256: "oldhash",
	})
	st2 := m.get("n2")
	if st2 == nil || st2.State != "failed" {
		t.Fatalf("expected failed state on mismatch, got %+v", st2)
	}
}

func TestEnrichNodeView(t *testing.T) {
	cfg := config.Default()
	cfg.BinariesDir = t.TempDir() // empty dir -> cross-arch missing
	s := &Server{
		cfg:      cfg,
		upgrades: newUpgradeManager(),
	}

	// Same arch as hub, older version -> update available (version)
	v1 := node.NodeView{
		ID:           "node-same-arch",
		Online:       true,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		AgentVersion: "0.2.2",
	}
	s.enrichNodeView(&v1)
	if v1.UpdateAvailable || v1.UpdateUnavailableReason == "" {
		t.Fatal("unsigned Hub executable must not be distributed")
	}
	writeSignedAgentRelease(t, cfg, []byte("binary"))
	v1.UpdateUnavailableReason = ""
	s.enrichNodeView(&v1)
	if !v1.UpdateAvailable || v1.UpdateReason != "version" {
		t.Fatalf("expected version update available, got %+v", v1)
	}

	// Same arch, same version, different binary hash -> update available (build)
	v2 := node.NodeView{
		ID:           "node-new-build",
		Online:       true,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		AgentVersion: version.Version,
		BinarySHA256: "different-build-hash",
	}
	s.enrichNodeView(&v2)
	if !v2.UpdateAvailable || v2.UpdateReason != "build" {
		t.Fatalf("expected build update available, got %+v", v2)
	}

	// Distro pretty OS string (overwritten by HostInfo) still resolves to linux/amd64
	if runtime.GOOS == "linux" {
		vDistro := node.NodeView{
			ID:           "node-debian",
			Online:       true,
			OS:           "Debian GNU/Linux 12 (bookworm)",
			Arch:         runtime.GOARCH,
			AgentVersion: "0.2.1",
		}
		s.enrichNodeView(&vDistro)
		if !vDistro.UpdateAvailable || vDistro.UpdateReason != "version" {
			t.Fatalf("expected distro OS string to resolve to linux update available, got %+v", vDistro)
		}
	}

	// Cross arch missing binary -> update_unavailable_reason set
	otherArch := "arm64"
	if runtime.GOARCH == "arm64" {
		otherArch = "amd64"
	}
	if err := os.Remove(filepath.Join(cfg.BinariesDir, "hostlens-linux-"+otherArch)); err != nil {
		t.Fatal(err)
	}
	v3 := node.NodeView{
		ID:           "node-other-arch",
		Online:       true,
		OS:           runtime.GOOS,
		Arch:         otherArch,
		AgentVersion: "0.2.2",
	}
	s.enrichNodeView(&v3)
	if v3.UpdateAvailable || v3.UpdateUnavailableReason == "" {
		t.Fatalf("expected unavailable reason for missing cross-arch binary, got %+v", v3)
	}
}

func writeSignedAgentRelease(t *testing.T, cfg *config.Config, data []byte) {
	t.Helper()
	cfg.ReleaseKeys = t.TempDir()
	pub, key, _ := ed25519.GenerateKey(nil)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	if err := os.WriteFile(filepath.Join(cfg.ReleaseKeys, "test.pem"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(cfg.BinariesDir, "hostlens-linux-"+arch), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof, err := release.Sign(cfg.BinariesDir, "test", version.Version, "test", key)
	if err != nil {
		t.Fatal(err)
	}
	if err = proof.Save(cfg.BinariesDir); err != nil {
		t.Fatal(err)
	}
}

func TestAgentBinaryParts(t *testing.T) {
	s, _, _ := newTestServer(t)
	s.cfg.BinariesDir = t.TempDir()
	data := append(bytes.Repeat([]byte("a"), tunnel.UpgradePartSize), []byte("last part")...)
	writeSignedAgentRelease(t, s.cfg, data)
	_, code, err := s.nodes.Create(node.CreateNodeReq{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("test-token"))
	if _, err = s.nodes.Enroll(code, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, tc := range []struct {
		path, encoding string
		want           []byte
	}{
		{"", "gzip", data},
		{"/parts/0", "gzip", data[:tunnel.UpgradePartSize]},
		{"/parts/1", "gzip", data[tunnel.UpgradePartSize:]},
		{"/parts/1", "", data[tunnel.UpgradePartSize:]},
		{"/parts/2", "", nil},
		{"/parts/-1", "", nil},
		{"/parts/9223372036854775807", "", nil},
		{"/parts/abc", "", nil},
	} {
		r := httptest.NewRequest(http.MethodGet, "https://hub.test/api/agent/binary/linux/amd64"+tc.path, nil)
		r.Header.Set("Authorization", "Bearer test-token")
		r.Header.Set("Accept-Encoding", tc.encoding)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if tc.want == nil {
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", tc.path, w.Code)
			}
			continue
		}
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != tc.encoding {
			t.Fatalf("%s: %d encoding %q", tc.path, w.Code, w.Header().Get("Content-Encoding"))
		}
		var reader io.Reader = w.Body
		if tc.encoding == "gzip" {
			gz, err := gzip.NewReader(reader)
			if err != nil {
				t.Fatal(err)
			}
			defer gz.Close()
			reader = gz
		}
		got, err := io.ReadAll(reader)
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Errorf("%s: incorrect bytes (%d), err=%v", tc.path, len(got), err)
		}
	}
}
