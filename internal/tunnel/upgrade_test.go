package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildAgentBinaryURL(t *testing.T) {
	cases := []struct {
		hubURL string
		goos   string
		goarch string
		want   string
	}{
		{"https://lens.example.com", "linux", "amd64", "https://lens.example.com/api/agent/binary/linux/amd64"},
		{"https://lens.example.com/", "linux", "arm64", "https://lens.example.com/api/agent/binary/linux/arm64"},
		{"wss://lens.example.com/api/agent/connect", "linux", "amd64", "https://lens.example.com/api/agent/binary/linux/amd64"},
		{"wss://127.0.0.1:3083/sub/api/agent/connect", "linux", "amd64", "https://127.0.0.1:3083/sub/api/agent/binary/linux/amd64"},
	}
	for _, tc := range cases {
		got, err := buildAgentBinaryURL(tc.hubURL, tc.goos, tc.goarch)
		if err != nil {
			t.Fatalf("buildAgentBinaryURL(%q) unexpected error: %v", tc.hubURL, err)
		}
		if got != tc.want {
			t.Fatalf("buildAgentBinaryURL(%q) = %q, want %q", tc.hubURL, got, tc.want)
		}
	}
}

func TestDownloadAndReplaceBinary_Success(t *testing.T) {
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "hostlens")
	oldContent := []byte("#!/bin/sh\necho 'hostlens v0.2.2'\n")
	if err := os.WriteFile(exePath, oldContent, 0o755); err != nil {
		t.Fatal(err)
	}

	newContent := []byte("#!/bin/sh\necho 'hostlens v0.3.0'\n")
	sum := sha256.Sum256(newContent)
	expectedSHA := hex.EncodeToString(sum[:])

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(newContent)
	}))
	defer srv.Close()

	actualSHA, detectedVer, err := downloadAndReplaceBinary(
		context.Background(),
		srv.Client(),
		srv.URL,
		"hl_test_token",
		exePath,
		expectedSHA, int64(len(newContent)), "0.3.0",
	)
	if err != nil {
		t.Fatalf("downloadAndReplaceBinary failed: %v", err)
	}
	if gotAuth != "Bearer hl_test_token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if actualSHA != expectedSHA {
		t.Fatalf("sha256 = %s, want %s", actualSHA, expectedSHA)
	}
	if detectedVer != "0.3.0" {
		t.Fatalf("detectedVer = %q, want %q", detectedVer, "0.3.0")
	}

	// Verify replaced binary content
	gotNew, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotNew) != string(newContent) {
		t.Fatalf("exePath content mismatch")
	}

	// Verify .bak backup contains old binary
	gotBak, err := os.ReadFile(exePath + ".bak")
	if err != nil {
		t.Fatalf("expected backup file: %v", err)
	}
	if string(gotBak) != string(oldContent) {
		t.Fatalf("backup content mismatch")
	}
}

func TestDownloadAndReplaceBinary_SHA256Mismatch(t *testing.T) {
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "hostlens")
	oldContent := []byte("#!/bin/sh\necho 'hostlens v0.2.2'\n")
	if err := os.WriteFile(exePath, oldContent, 0o755); err != nil {
		t.Fatal(err)
	}

	content := []byte("#!/bin/sh\necho 'hostlens v0.3.0'\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	_, _, err := downloadAndReplaceBinary(
		context.Background(),
		srv.Client(),
		srv.URL,
		"hl_test",
		exePath,
		strings.Repeat("0", 64), int64(len(content)), "0.3.0",
	)
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got: %v", err)
	}

	// Original binary must remain untouched
	got, _ := os.ReadFile(exePath)
	if string(got) != string(oldContent) {
		t.Fatalf("original binary was modified on sha256 mismatch")
	}
}

func TestDownloadAndReplaceBinary_SmokeTestFailure(t *testing.T) {
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "hostlens")
	oldContent := []byte("#!/bin/sh\necho 'hostlens v0.2.2'\n")
	if err := os.WriteFile(exePath, oldContent, 0o755); err != nil {
		t.Fatal(err)
	}

	badContent := []byte("#!/bin/sh\nexit 1\n")
	sum := sha256.Sum256(badContent)
	expectedSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(badContent)
	}))
	defer srv.Close()

	_, _, err := downloadAndReplaceBinary(
		context.Background(),
		srv.Client(),
		srv.URL,
		"hl_test",
		exePath,
		expectedSHA, int64(len(badContent)), "0.3.0",
	)
	if err == nil || !strings.Contains(err.Error(), "smoke test") {
		t.Fatalf("expected smoke test failure, got: %v", err)
	}

	got, _ := os.ReadFile(exePath)
	if string(got) != string(oldContent) {
		t.Fatalf("original binary was modified on smoke test failure")
	}
}

func TestUpgradeSlowLink(t *testing.T) {
	const partSize = UpgradePartSize
	content := "#!/bin/sh\necho 'hostlens v0.3.0'\nexit 0\n" + strings.Repeat("a", partSize) + strings.Repeat("b", partSize)
	sum := sha256.Sum256([]byte(content))
	var calls [3]atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/parts/") {
			// A single long transfer stalls before reaching the end of the file.
			io.WriteString(w, content[:partSize])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		i, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/parts/"))
		if err != nil || i < 0 || i >= len(calls) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := calls[i].Add(1)
		if i == 1 && n == 1 {
			io.WriteString(w, "truncated")
			return
		}
		if i == 2 && n == 1 {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		start := i * partSize
		io.WriteString(w, content[start:min(start+partSize, len(content))])
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	exe := filepath.Join(t.TempDir(), "hostlens")
	client := srv.Client()
	client.Timeout = 500 * time.Millisecond
	if _, _, err := downloadAndReplaceBinary(ctx, client, srv.URL, "test", exe, hex.EncodeToString(sum[:]), int64(len(content)), "0.3.0"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int32{1, 2, 2} {
		if got := calls[i].Load(); got != want {
			t.Errorf("part %d: got %d requests, want %d", i, got, want)
		}
	}
}

func TestUpgradePartFailureCancelsOtherDownloads(t *testing.T) {
	started := make(chan struct{})
	var rejected atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/parts/0":
			close(started)
			<-r.Context().Done()
		case "/parts/1":
			select {
			case <-started:
			case <-r.Context().Done():
				return
			}
			rejected.Add(1)
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	exe := filepath.Join(dir, "hostlens")
	if err := os.WriteFile(exe, []byte("original"), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, _, err := downloadAndReplaceBinary(ctx, srv.Client(), srv.URL, "test", exe, strings.Repeat("0", 64), UpgradePartSize+1, "0.3.0")
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || rejected.Load() != 1 {
		t.Fatalf("expected one 403 and cancellation, got %v, requests=%d", err, rejected.Load())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
	if data, err := os.ReadFile(exe); err != nil || string(data) != "original" {
		t.Fatal("previous binary was not preserved")
	}
}
