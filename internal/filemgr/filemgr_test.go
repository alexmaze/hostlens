package filemgr

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAllowedRootsAndVirtualFS(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mgr := New([]string{root}, nil, 10)

	if _, err := mgr.ResolvePath(root, false); err != nil {
		t.Fatalf("expected root to be allowed: %v", err)
	}
	if _, err := mgr.ResolvePath(filepath.Join(root, "sub/a.txt"), true); err != nil {
		t.Fatalf("expected child path to be allowed: %v", err)
	}
	if _, err := mgr.ResolvePath(outside, false); err == nil {
		t.Fatal("expected outside path to be rejected")
	}
	if _, err := mgr.ResolvePath(filepath.Join(root, "../escape"), false); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}

	// Symlink escape check
	sym := filepath.Join(root, "escape-link")
	if err := os.Symlink(outside, sym); err != nil {
		t.Fatalf("symlink failed: %v", err)
	}
	if _, err := mgr.ResolvePath(sym, false); err == nil {
		t.Fatal("expected symlink escaping allowed_roots to be rejected")
	}

	// Full-FS manager must still block write to /proc, /sys, /dev
	full := New(nil, nil, 10)
	for _, p := range []string{"/proc", "/proc/1/status", "/sys/class", "/dev/null"} {
		if _, err := full.ResolvePath(p, true); err == nil {
			t.Fatalf("expected write to virtual FS %s to be rejected", p)
		}
		if _, err := full.ResolvePath(p, false); err != nil {
			t.Fatalf("expected read on %s to be allowed: %v", p, err)
		}
	}
}

func TestCRUDMoveCopyChmodUpload(t *testing.T) {
	root := t.TempDir()
	mgr := New([]string{root}, nil, 10)

	// Mkdir & Touch
	dirA := filepath.Join(root, "dirA")
	if _, code, err := mgr.Mkdir(dirA); err != nil || code != 201 {
		t.Fatalf("Mkdir failed: code=%d err=%v", code, err)
	}
	fileA := filepath.Join(dirA, "hello.txt")
	if _, code, err := mgr.Touch(fileA); err != nil || code != 201 {
		t.Fatalf("Touch failed: code=%d err=%v", code, err)
	}

	// Write & Read
	if _, code, err := mgr.WriteFile(fileA, "hello hostlens"); err != nil || code != 200 {
		t.Fatalf("WriteFile failed: code=%d err=%v", code, err)
	}
	res, code, err := mgr.ReadFile(fileA)
	if err != nil || code != 200 || res.Content != "hello hostlens" || res.IsBinary {
		t.Fatalf("ReadFile unexpected: code=%d err=%v res=%+v", code, err, res)
	}

	// Chmod
	if code, err := mgr.Chmod([]string{fileA}, "0755", false); err != nil || code != 200 {
		t.Fatalf("Chmod failed: code=%d err=%v", code, err)
	}
	st, _ := os.Stat(fileA)
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("expected mode 0755, got %04o", st.Mode().Perm())
	}

	// Upload nested folder file
	if entry, code, err := mgr.WriteUploadFile(root, "uploaded/sub/test.log", strings.NewReader("line1\nline2\n")); err != nil || code != 200 {
		t.Fatalf("WriteUploadFile failed: code=%d err=%v", code, err)
	} else if entry.Name != "test.log" {
		t.Fatalf("unexpected entry name: %s", entry.Name)
	}

	// Copy & Move
	dirB := filepath.Join(root, "dirB")
	_, _, _ = mgr.Mkdir(dirB)
	if code, err := mgr.Copy([]string{fileA}, dirB); err != nil || code != 200 {
		t.Fatalf("Copy failed: code=%d err=%v", code, err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "hello.txt")); err != nil {
		t.Fatalf("copied file missing: %v", err)
	}

	renamed := filepath.Join(dirA, "renamed.txt")
	if _, code, err := mgr.Rename(fileA, renamed); err != nil || code != 200 {
		t.Fatalf("Rename failed: code=%d err=%v", code, err)
	}
	if code, err := mgr.Move([]string{renamed}, dirB); err != nil || code != 200 {
		t.Fatalf("Move failed: code=%d err=%v", code, err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "renamed.txt")); err != nil {
		t.Fatalf("moved file missing: %v", err)
	}

	// List
	listRes, code, err := mgr.List(dirB)
	if err != nil || code != 200 || len(listRes.Entries) != 2 {
		t.Fatalf("List unexpected: code=%d err=%v entries=%d", code, err, len(listRes.Entries))
	}

	// Delete
	if code, err := mgr.Delete([]string{dirA}); err != nil || code != 200 {
		t.Fatalf("Delete failed: code=%d err=%v", code, err)
	}
	if _, err := os.Stat(dirA); !os.IsNotExist(err) {
		t.Fatal("expected dirA to be deleted")
	}
}

func TestStreamDownloadAndExtractZipSlip(t *testing.T) {
	root := t.TempDir()
	mgr := New([]string{root}, nil, 10)

	srcDir := filepath.Join(root, "pkg")
	_ = os.MkdirAll(filepath.Join(srcDir, "nested"), 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("alpha"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "nested/b.txt"), []byte("beta"), 0o644)

	// Stream zip
	var zipBuf bytes.Buffer
	if err := mgr.StreamDownload(context.Background(), []string{srcDir}, "zip", &zipBuf); err != nil {
		t.Fatalf("StreamDownload zip failed: %v", err)
	}
	zipFile := filepath.Join(root, "pkg.zip")
	if err := os.WriteFile(zipFile, zipBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(root, "extracted-zip")
	extRes, code, err := mgr.Extract(zipFile, outDir)
	if err != nil || code != 200 {
		t.Fatalf("Extract zip failed: code=%d err=%v", code, err)
	}
	if extRes.FilesCount != 2 {
		t.Fatalf("expected 2 extracted files, got %d", extRes.FilesCount)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "pkg/nested/b.txt"))
	if err != nil || string(got) != "beta" {
		t.Fatalf("extracted content mismatch: %q err=%v", string(got), err)
	}

	// Stream tar.gz and extract
	var tgzBuf bytes.Buffer
	if err := mgr.StreamDownload(context.Background(), []string{srcDir}, "tar.gz", &tgzBuf); err != nil {
		t.Fatalf("StreamDownload tar.gz failed: %v", err)
	}
	tgzFile := filepath.Join(root, "pkg.tar.gz")
	_ = os.WriteFile(tgzFile, tgzBuf.Bytes(), 0o644)
	outTgz := filepath.Join(root, "extracted-tgz")
	if _, code, err := mgr.Extract(tgzFile, outTgz); err != nil || code != 200 {
		t.Fatalf("Extract tar.gz failed: code=%d err=%v", code, err)
	}

	// Zip Slip rejection test
	evilZip := filepath.Join(root, "evil.zip")
	var evilBuf bytes.Buffer
	zw := zip.NewWriter(&evilBuf)
	w, _ := zw.Create("../../evil.txt")
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	_ = os.WriteFile(evilZip, evilBuf.Bytes(), 0o644)

	if _, _, err := mgr.Extract(evilZip, filepath.Join(root, "safe")); err == nil {
		t.Fatal("expected Zip Slip archive to be rejected")
	}
}

func TestLargeFileGuardAndHeadTailPreview(t *testing.T) {
	root := t.TempDir()
	mgr := New([]string{root}, nil, 20)

	bigPath := filepath.Join(root, "huge.log")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("FIRST_LINE_MARKER\n")
	// Pad beyond 10MB
	chunk := bytes.Repeat([]byte("0123456789abcdef\n"), 64*1024) // ~1.08MB
	for i := 0; i < 10; i++ {
		_, _ = f.Write(chunk)
	}
	_, _ = f.WriteString("LAST_LINE_MARKER\n")
	_ = f.Close()

	// Full read must be rejected with 413
	if _, code, err := mgr.ReadFileMode(bigPath, "full"); err == nil || code != 413 {
		t.Fatalf("expected 413 for >10MB full read, got code=%d err=%v", code, err)
	}

	// Head preview returns first 256KB
	headRes, code, err := mgr.ReadFileMode(bigPath, "head")
	if err != nil || code != 200 || !headRes.Truncated || headRes.PreviewMode != "head" {
		t.Fatalf("head preview failed: code=%d err=%v res=%+v", code, err, headRes)
	}
	if !strings.HasPrefix(headRes.Content, "FIRST_LINE_MARKER\n") {
		t.Fatalf("head preview missing first line marker")
	}

	// Tail preview returns last 256KB
	tailRes, code, err := mgr.ReadFileMode(bigPath, "tail")
	if err != nil || code != 200 || !tailRes.Truncated || tailRes.PreviewMode != "tail" {
		t.Fatalf("tail preview failed: code=%d err=%v res=%+v", code, err, tailRes)
	}
	if !strings.HasSuffix(tailRes.Content, "LAST_LINE_MARKER\n") {
		t.Fatalf("tail preview missing last line marker")
	}
}
