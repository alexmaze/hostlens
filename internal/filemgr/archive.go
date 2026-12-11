package filemgr

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// PrepareDownload validates requested paths and computes download metadata (raw file vs streaming archive).
func (m *Manager) PrepareDownload(rawPaths []string, format string) (*DownloadMeta, []string, int, error) {
	if len(rawPaths) == 0 {
		return nil, nil, http.StatusBadRequest, errors.New("未指定下载路径")
	}

	resolved := make([]string, 0, len(rawPaths))
	for _, rp := range rawPaths {
		p, err := m.ResolvePath(rp, false)
		if err != nil {
			return nil, nil, http.StatusForbidden, err
		}
		if _, err := os.Stat(p); err != nil {
			if os.IsNotExist(err) {
				return nil, nil, http.StatusNotFound, fmt.Errorf("路径不存在: %s", p)
			}
			return nil, nil, http.StatusInternalServerError, err
		}
		resolved = append(resolved, p)
	}

	fmtNorm := strings.ToLower(strings.TrimSpace(format))

	// Single regular file without explicit archive format => raw direct stream
	if len(resolved) == 1 && fmtNorm != "zip" && fmtNorm != "tar.gz" && fmtNorm != "tgz" {
		st, err := os.Stat(resolved[0])
		if err != nil {
			return nil, nil, http.StatusInternalServerError, err
		}
		if !st.IsDir() {
			ct := mime.TypeByExtension(filepath.Ext(resolved[0]))
			if ct == "" {
				ct = "application/octet-stream"
			}
			return &DownloadMeta{
				Filename:      filepath.Base(resolved[0]),
				ContentType:   ct,
				ContentLength: st.Size(),
				IsArchive:     false,
				Format:        "raw",
			}, resolved, http.StatusOK, nil
		}
	}

	// Archive stream: default zip, optional tar.gz
	useTarGz := fmtNorm == "tar.gz" || fmtNorm == "tgz"
	baseName := "archive"
	if len(resolved) == 1 {
		b := filepath.Base(resolved[0])
		if b != "" && b != "/" && b != "." {
			baseName = b
		}
	} else {
		parent := filepath.Base(filepath.Dir(resolved[0]))
		if parent != "" && parent != "/" && parent != "." {
			baseName = parent + "-selected"
		} else {
			baseName = "selected-files"
		}
	}

	if useTarGz {
		return &DownloadMeta{
			Filename:      baseName + ".tar.gz",
			ContentType:   "application/gzip",
			ContentLength: -1,
			IsArchive:     true,
			Format:        "tar.gz",
		}, resolved, http.StatusOK, nil
	}
	return &DownloadMeta{
		Filename:      baseName + ".zip",
		ContentType:   "application/zip",
		ContentLength: -1,
		IsArchive:     true,
		Format:        "zip",
	}, resolved, http.StatusOK, nil
}

// StreamDownload writes either a raw file or a streaming .zip / .tar.gz archive directly to w.
func (m *Manager) StreamDownload(ctx context.Context, rawPaths []string, format string, w io.Writer) error {
	meta, resolved, _, err := m.PrepareDownload(rawPaths, format)
	if err != nil {
		return err
	}
	if !meta.IsArchive {
		f, err := os.Open(resolved[0])
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = copyContext(ctx, w, f)
		return err
	}
	if meta.Format == "tar.gz" {
		return streamTarGz(ctx, resolved, w)
	}
	return streamZip(ctx, resolved, w)
}

func streamZip(ctx context.Context, paths []string, w io.Writer) error {
	zw := zip.NewWriter(w)
	defer zw.Close()

	usedTop := make(map[string]int)
	for _, root := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := filepath.Base(root)
		if base == "/" || base == "." || base == "" {
			base = "root"
		}
		if cnt := usedTop[base]; cnt > 0 {
			usedTop[base] = cnt + 1
			base = fmt.Sprintf("%s_%d", base, cnt+1)
		} else {
			usedTop[base] = 1
		}

		st, err := os.Stat(root)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			if err := addFileToZip(ctx, zw, root, base, st); err != nil {
				return err
			}
			continue
		}

		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if werr != nil {
				// Skip unreadable entries gracefully inside large directory trees
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			zipPath := base
			if rel != "." {
				zipPath = filepath.ToSlash(filepath.Join(base, rel))
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if d.IsDir() {
				hdr, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				hdr.Name = strings.TrimSuffix(zipPath, "/") + "/"
				_, err = zw.CreateHeader(hdr)
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			return addFileToZip(ctx, zw, p, zipPath, info)
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

func addFileToZip(ctx context.Context, zw *zip.Writer, filePath, zipName string, info fs.FileInfo) error {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(zipName)
	hdr.Method = zip.Deflate

	entryWriter, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = copyContext(ctx, entryWriter, f)
	return err
}

func streamTarGz(ctx context.Context, paths []string, w io.Writer) error {
	gw := gzip.NewWriter(w)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()

	usedTop := make(map[string]int)
	for _, root := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := filepath.Base(root)
		if base == "/" || base == "." || base == "" {
			base = "root"
		}
		if cnt := usedTop[base]; cnt > 0 {
			usedTop[base] = cnt + 1
			base = fmt.Sprintf("%s_%d", base, cnt+1)
		} else {
			usedTop[base] = 1
		}

		st, err := os.Stat(root)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			if err := addFileToTar(ctx, tw, root, base, st); err != nil {
				return err
			}
			continue
		}

		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if werr != nil {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			tarPath := base
			if rel != "." {
				tarPath = filepath.ToSlash(filepath.Join(base, rel))
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				link, err := os.Readlink(p)
				if err != nil {
					return nil
				}
				hdr, err := tar.FileInfoHeader(info, link)
				if err != nil {
					return err
				}
				hdr.Name = tarPath
				return tw.WriteHeader(hdr)
			}
			if d.IsDir() {
				hdr, err := tar.FileInfoHeader(info, "")
				if err != nil {
					return err
				}
				hdr.Name = strings.TrimSuffix(tarPath, "/") + "/"
				return tw.WriteHeader(hdr)
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			return addFileToTar(ctx, tw, p, tarPath, info)
		})
		if err != nil {
			return err
		}
	}

	if err := tw.Close(); err != nil {
		return err
	}
	return gw.Close()
}

func addFileToTar(ctx context.Context, tw *tar.Writer, filePath, tarName string, info fs.FileInfo) error {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	hdr, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(tarName)
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = copyContext(ctx, tw, f)
	return err
}

func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 64*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if werr != nil {
				return written, werr
			}
			if nr != nw {
				return written, io.ErrShortWrite
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return written, nil
			}
			return written, rerr
		}
	}
}

// Extract unpacks a .zip, .tar.gz, .tgz, or .tar archive into dstDir with strict Zip Slip protection.
func (m *Manager) Extract(archiveRaw, dstDirRaw string) (*ExtractResult, int, error) {
	archivePath, err := m.ResolvePath(archiveRaw, false)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	st, err := os.Stat(archivePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound, fmt.Errorf("压缩包不存在: %s", archivePath)
		}
		return nil, http.StatusInternalServerError, err
	}
	if st.IsDir() {
		return nil, http.StatusBadRequest, errors.New("源路径是目录而非压缩包")
	}

	if strings.TrimSpace(dstDirRaw) == "" {
		dstDirRaw = filepath.Dir(archivePath)
	}
	dstDir, err := m.ResolvePath(dstDirRaw, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return nil, http.StatusInternalServerError, err
	}

	lower := strings.ToLower(archivePath)
	var filesCount, dirsCount int
	switch {
	case strings.HasSuffix(lower, ".zip"):
		filesCount, dirsCount, err = extractZip(archivePath, dstDir)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		filesCount, dirsCount, err = extractTar(archivePath, dstDir, true)
	case strings.HasSuffix(lower, ".tar"):
		filesCount, dirsCount, err = extractTar(archivePath, dstDir, false)
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("暂不支持的压缩格式（仅支持 .zip / .tar.gz / .tgz / .tar）: %s", filepath.Base(archivePath))
	}
	if err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("解压失败: %w", err)
	}

	return &ExtractResult{
		ArchivePath: archivePath,
		DestDir:     dstDir,
		FilesCount:  filesCount,
		DirsCount:   dirsCount,
	}, http.StatusOK, nil
}

func safeExtractTarget(dstDir, entryName string) (string, error) {
	cleanName := strings.ReplaceAll(entryName, "\\", "/")
	cleanName = strings.TrimLeft(cleanName, "/")
	cleanName = filepath.Clean(cleanName)
	if cleanName == "" || cleanName == "." || cleanName == ".." || strings.HasPrefix(cleanName, "../") {
		return "", fmt.Errorf("非法压缩包路径: %q", entryName)
	}
	target := filepath.Join(dstDir, cleanName)
	if !isWithinRoot(target, dstDir) {
		return "", fmt.Errorf("检测到压缩包路径穿越: %q", entryName)
	}
	return target, nil
}

func extractZip(archivePath, dstDir string) (int, int, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return 0, 0, err
	}
	defer zr.Close()

	files, dirs := 0, 0
	for _, f := range zr.File {
		if f.Name == "" || f.Name == "/" || f.Name == "./" {
			continue
		}
		target, err := safeExtractTarget(dstDir, f.Name)
		if err != nil {
			return files, dirs, err
		}
		// Skip symlinks inside zip for safety
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return files, dirs, err
			}
			dirs++
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return files, dirs, err
		}
		rc, err := f.Open()
		if err != nil {
			return files, dirs, err
		}
		perm := f.Mode().Perm()
		if perm == 0 {
			perm = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			_ = rc.Close()
			return files, dirs, err
		}
		_, copyErr := io.Copy(out, rc)
		closeOut := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return files, dirs, copyErr
		}
		if closeOut != nil {
			return files, dirs, closeOut
		}
		files++
	}
	return files, dirs, nil
}

func extractTar(archivePath, dstDir string, gz bool) (int, int, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()

	var reader io.Reader = f
	if gz {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return 0, 0, err
		}
		defer gr.Close()
		reader = gr
	}

	tr := tar.NewReader(reader)
	files, dirs := 0, 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return files, dirs, err
		}
		if hdr.Name == "" || hdr.Name == "." || hdr.Name == "./" || hdr.Name == "/" {
			continue
		}
		target, err := safeExtractTarget(dstDir, hdr.Name)
		if err != nil {
			return files, dirs, err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return files, dirs, err
			}
			dirs++
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return files, dirs, err
			}
			perm := os.FileMode(hdr.Mode).Perm()
			if perm == 0 {
				perm = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
			if err != nil {
				return files, dirs, err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return files, dirs, copyErr
			}
			if closeErr != nil {
				return files, dirs, closeErr
			}
			files++
		}
	}
	return files, dirs, nil
}
