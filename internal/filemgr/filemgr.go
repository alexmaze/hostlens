package filemgr

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultMaxUploadBytes int64 = 2 * 1024 * 1024 * 1024 // 2GB
	MaxFullReadBytes      int64 = 10 * 1024 * 1024       // 10MB hard cap for full inline read
	SnippetPreviewBytes   int64 = 256 * 1024             // 256KB for head/tail read-only preview
	MaxInlineWriteBytes   int64 = 16 * 1024 * 1024       // 16MB for text save
)

type Bookmark struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

type FileEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	IsDir      bool   `json:"is_dir"`
	IsSymlink  bool   `json:"is_symlink,omitempty"`
	LinkTarget string `json:"link_target,omitempty"`
	Size       int64  `json:"size"`
	Mode       string `json:"mode"`
	Perm       string `json:"perm"`
	ModTime    string `json:"mod_time"`
	Owner      string `json:"owner,omitempty"`
	Group      string `json:"group,omitempty"`
	Ext        string `json:"ext,omitempty"`
}

type ListResult struct {
	Path         string      `json:"path"`
	Parent       string      `json:"parent,omitempty"`
	AllowedRoots []string    `json:"allowed_roots,omitempty"`
	Bookmarks    []Bookmark  `json:"bookmarks,omitempty"`
	Entries      []FileEntry `json:"entries"`
}

type ReadFileResult struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Mode        string `json:"mode"`
	ModTime     string `json:"mod_time"`
	Content     string `json:"content"`
	IsBinary    bool   `json:"is_binary"`
	Truncated   bool   `json:"truncated"`
	PreviewMode string `json:"preview_mode,omitempty"` // full | head | tail
	MimeType    string `json:"mime_type"`
}

type DownloadMeta struct {
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
	ContentLength int64  `json:"content_length"` // -1 for streaming archive
	IsArchive     bool   `json:"is_archive"`
	Format        string `json:"format,omitempty"` // raw | zip | tar.gz
}

type ExtractResult struct {
	ArchivePath string `json:"archive_path"`
	DestDir     string `json:"dest_dir"`
	FilesCount  int    `json:"files_count"`
	DirsCount   int    `json:"dirs_count"`
}

type Manager struct {
	allowedRoots []string
	scanDirs     []string
	maxUpload    int64

	idMu     sync.RWMutex
	uidCache map[uint32]string
	gidCache map[uint32]string
}

func New(allowedRoots []string, scanDirs []string, maxUploadMB int) *Manager {
	if len(allowedRoots) == 0 {
		allowedRoots = scanDirs
	}
	roots := make([]string, 0, len(allowedRoots))
	seen := make(map[string]bool)
	for _, r := range allowedRoots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if !seen[abs] {
			seen[abs] = true
			roots = append(roots, abs)
		}
	}

	maxBytes := DefaultMaxUploadBytes
	if maxUploadMB > 0 {
		maxBytes = int64(maxUploadMB) * 1024 * 1024
	}

	return &Manager{
		allowedRoots: roots,
		scanDirs:     scanDirs,
		maxUpload:    maxBytes,
		uidCache:     make(map[uint32]string),
		gidCache:     make(map[uint32]string),
	}
}

func (m *Manager) MaxUploadBytes() int64 {
	return m.maxUpload
}

func (m *Manager) DefaultPath() string {
	if len(m.allowedRoots) > 0 {
		return m.allowedRoots[0]
	}
	if _, err := os.Stat("/root"); err == nil {
		return "/root"
	}
	return "/"
}

func (m *Manager) bookmarks() []Bookmark {
	var out []Bookmark
	seen := make(map[string]bool)
	add := func(label, p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		if _, err := m.ResolvePath(p, false); err != nil {
			return
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			return
		}
		seen[p] = true
		out = append(out, Bookmark{Label: label, Path: p})
	}

	if len(m.allowedRoots) > 0 {
		for _, r := range m.allowedRoots {
			label := filepath.Base(r)
			if r == "/" {
				label = "/"
			}
			add(label, r)
		}
	} else {
		add("/", "/")
		add("/root", "/root")
		add("/etc", "/etc")
		add("/var/log", "/var/log")
		add("/tmp", "/tmp")
	}

	for _, d := range m.scanDirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		add(filepath.Base(d), d)
	}
	return out
}

func isWithinRoot(path, root string) bool {
	if root == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == root || strings.HasPrefix(path, root+"/")
}

func isVirtualFSPath(cleanPath string) bool {
	for _, prefix := range []string{"/proc", "/sys", "/dev"} {
		if cleanPath == prefix || strings.HasPrefix(cleanPath, prefix+"/") {
			return true
		}
	}
	return false
}

// ResolvePath cleans rawPath and validates it against allowed_roots and virtual FS write rules.
func (m *Manager) ResolvePath(rawPath string, write bool) (string, error) {
	if len(m.allowedRoots) == 0 {
		return "", fmt.Errorf("未授权文件目录")
	}
	p := strings.TrimSpace(rawPath)
	if p == "" {
		p = m.DefaultPath()
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("path must be absolute: %q", rawPath)
	}
	clean := filepath.Clean(p)

	if write && isVirtualFSPath(clean) {
		return "", fmt.Errorf("禁止对系统虚拟文件系统 (%s) 执行写入或修改操作", clean)
	}

	if len(m.allowedRoots) > 0 {
		if !m.matchesAllowedRoot(clean) {
			return "", fmt.Errorf("路径 %q 不在允许访问的根目录范围内", clean)
		}
		// Check resolved symlink target (or nearest existing ancestor) to prevent symlink escape
		if realTarget, ok := resolveNearestRealPath(clean); ok {
			if !m.matchesAllowedRootResolved(realTarget) {
				return "", fmt.Errorf("路径 %q 的真实目标超出允许访问的根目录范围", clean)
			}
		}
	}

	return clean, nil
}

func (m *Manager) matchesAllowedRoot(clean string) bool {
	for _, r := range m.allowedRoots {
		if isWithinRoot(clean, r) {
			return true
		}
	}
	return false
}

func (m *Manager) matchesAllowedRootResolved(realPath string) bool {
	for _, r := range m.allowedRoots {
		if isWithinRoot(realPath, r) {
			return true
		}
		if rr, err := filepath.EvalSymlinks(r); err == nil {
			if isWithinRoot(realPath, filepath.Clean(rr)) {
				return true
			}
		}
	}
	return false
}

func resolveNearestRealPath(p string) (string, bool) {
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(resolved), true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

func (m *Manager) lookupOwnerGroup(info fs.FileInfo) (string, string) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ""
	}
	uid, gid := st.Uid, st.Gid

	m.idMu.RLock()
	owner, okU := m.uidCache[uid]
	group, okG := m.gidCache[gid]
	m.idMu.RUnlock()

	if !okU {
		if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil {
			owner = u.Username
		} else {
			owner = strconv.FormatUint(uint64(uid), 10)
		}
		m.idMu.Lock()
		m.uidCache[uid] = owner
		m.idMu.Unlock()
	}
	if !okG {
		if g, err := user.LookupGroupId(strconv.FormatUint(uint64(gid), 10)); err == nil {
			group = g.Name
		} else {
			group = strconv.FormatUint(uint64(gid), 10)
		}
		m.idMu.Lock()
		m.gidCache[gid] = group
		m.idMu.Unlock()
	}
	return owner, group
}

func (m *Manager) buildEntry(fullPath string, linfo fs.FileInfo) FileEntry {
	isSymlink := linfo.Mode()&os.ModeSymlink != 0
	isDir := linfo.IsDir()
	size := linfo.Size()
	linkTarget := ""
	if isSymlink {
		if t, err := os.Readlink(fullPath); err == nil {
			linkTarget = t
		}
		if st, err := os.Stat(fullPath); err == nil {
			isDir = st.IsDir()
			if !isDir {
				size = st.Size()
			}
		}
	}

	owner, group := m.lookupOwnerGroup(linfo)
	ext := ""
	if !isDir {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(linfo.Name()), "."))
	}

	return FileEntry{
		Name:       linfo.Name(),
		Path:       fullPath,
		IsDir:      isDir,
		IsSymlink:  isSymlink,
		LinkTarget: linkTarget,
		Size:       size,
		Mode:       fmt.Sprintf("%04o", linfo.Mode().Perm()),
		Perm:       linfo.Mode().String(),
		ModTime:    linfo.ModTime().Format(time.RFC3339),
		Owner:      owner,
		Group:      group,
		Ext:        ext,
	}
}

func (m *Manager) List(rawPath string) (*ListResult, int, error) {
	dir, err := m.ResolvePath(rawPath, false)
	if err != nil {
		return nil, http.StatusForbidden, err
	}

	st, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound, fmt.Errorf("目录不存在: %s", dir)
		}
		if os.IsPermission(err) {
			return nil, http.StatusForbidden, fmt.Errorf("没有权限访问目录: %s", dir)
		}
		return nil, http.StatusInternalServerError, err
	}
	if !st.IsDir() {
		return nil, http.StatusBadRequest, fmt.Errorf("路径不是目录: %s", dir)
	}

	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsPermission(err) {
			return nil, http.StatusForbidden, fmt.Errorf("没有权限读取目录: %s", dir)
		}
		return nil, http.StatusInternalServerError, err
	}

	entries := make([]FileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		info, err := de.Info()
		if err != nil {
			continue
		}
		fullPath := filepath.Join(dir, de.Name())
		entries = append(entries, m.buildEntry(fullPath, info))
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := ""
	if dir != "/" {
		p := filepath.Dir(dir)
		if _, err := m.ResolvePath(p, false); err == nil {
			parent = p
		}
	}

	return &ListResult{
		Path:         dir,
		Parent:       parent,
		AllowedRoots: m.allowedRoots,
		Bookmarks:    m.bookmarks(),
		Entries:      entries,
	}, http.StatusOK, nil
}

func (m *Manager) ReadFile(rawPath string) (*ReadFileResult, int, error) {
	return m.ReadFileMode(rawPath, "full")
}

// ReadFileMode reads a file according to mode ("full", "head", or "tail").
// Full reads above MaxFullReadBytes (10MB) are rejected with 413.
func (m *Manager) ReadFileMode(rawPath string, mode string) (*ReadFileResult, int, error) {
	clean, err := m.ResolvePath(rawPath, false)
	if err != nil {
		return nil, http.StatusForbidden, err
	}

	st, err := os.Stat(clean)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound, fmt.Errorf("文件不存在: %s", clean)
		}
		if os.IsPermission(err) {
			return nil, http.StatusForbidden, fmt.Errorf("没有权限读取文件: %s", clean)
		}
		return nil, http.StatusInternalServerError, err
	}
	if st.IsDir() {
		return nil, http.StatusBadRequest, fmt.Errorf("目标是一个目录而非文件: %s", clean)
	}

	modeNorm := strings.ToLower(strings.TrimSpace(mode))
	if modeNorm == "" {
		modeNorm = "full"
	}
	switch modeNorm {
	case "full", "head", "tail":
	default:
		return nil, http.StatusBadRequest, fmt.Errorf("不支持的读取模式: %q", mode)
	}

	if modeNorm == "full" && st.Size() > MaxFullReadBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf(
			"文件过大（%.1f MB，上限 %d MB），已拒绝完整读取；请直接下载或使用开头/末尾 256 KB 只读预览",
			float64(st.Size())/(1024*1024),
			MaxFullReadBytes/(1024*1024),
		)
	}

	f, err := os.Open(clean)
	if err != nil {
		if os.IsPermission(err) {
			return nil, http.StatusForbidden, err
		}
		return nil, http.StatusInternalServerError, err
	}
	defer f.Close()

	var (
		data      []byte
		truncated bool
	)

	switch modeNorm {
	case "head":
		data, err = io.ReadAll(io.LimitReader(f, SnippetPreviewBytes))
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		truncated = st.Size() > SnippetPreviewBytes
	case "tail":
		offset := st.Size() - SnippetPreviewBytes
		if offset > 0 {
			if _, err := f.Seek(offset, io.SeekStart); err != nil {
				return nil, http.StatusInternalServerError, err
			}
			truncated = true
		}
		data, err = io.ReadAll(io.LimitReader(f, SnippetPreviewBytes))
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		// If we seeked mid-file, advance past the first partial line for cleaner log viewing
		if truncated {
			if idx := bytes.IndexByte(data, '\n'); idx >= 0 && idx+1 < len(data) {
				data = data[idx+1:]
			}
		}
	default:
		data, err = io.ReadAll(io.LimitReader(f, MaxFullReadBytes+1))
		if err != nil {
			return nil, http.StatusInternalServerError, err
		}
		if int64(len(data)) > MaxFullReadBytes {
			return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("文件过大（上限 %d MB），已拒绝完整读取", MaxFullReadBytes/(1024*1024))
		}
	}

	mimeType := mime.TypeByExtension(filepath.Ext(clean))
	if mimeType == "" && len(data) > 0 {
		mimeType = http.DetectContentType(data)
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	isBinary := bytes.IndexByte(sample, 0) >= 0

	content := ""
	if !isBinary {
		content = string(data)
	}

	return &ReadFileResult{
		Path:        clean,
		Name:        filepath.Base(clean),
		Size:        st.Size(),
		Mode:        fmt.Sprintf("%04o", st.Mode().Perm()),
		ModTime:     st.ModTime().Format(time.RFC3339),
		Content:     content,
		IsBinary:    isBinary,
		Truncated:   truncated,
		PreviewMode: modeNorm,
		MimeType:    mimeType,
	}, http.StatusOK, nil
}

func (m *Manager) WriteFile(rawPath string, content string) (*FileEntry, int, error) {
	if int64(len(content)) > MaxInlineWriteBytes {
		return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("保存内容过大（在线编辑上限 %d MB）", MaxInlineWriteBytes/(1024*1024))
	}
	clean, err := m.ResolvePath(rawPath, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}

	perm := os.FileMode(0o644)
	if st, err := os.Stat(clean); err == nil {
		if st.IsDir() {
			return nil, http.StatusBadRequest, fmt.Errorf("目标是目录，无法作为文件写入: %s", clean)
		}
		perm = st.Mode().Perm()
	}

	if err := writeAtomic(clean, strings.NewReader(content), perm, MaxInlineWriteBytes); err != nil {
		return nil, http.StatusInternalServerError, err
	}

	linfo, err := os.Lstat(clean)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	entry := m.buildEntry(clean, linfo)
	return &entry, http.StatusOK, nil
}

func (m *Manager) Mkdir(rawPath string) (*FileEntry, int, error) {
	clean, err := m.ResolvePath(rawPath, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	if _, err := os.Lstat(clean); err == nil {
		return nil, http.StatusConflict, fmt.Errorf("路径已存在: %s", clean)
	}
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	linfo, err := os.Lstat(clean)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	entry := m.buildEntry(clean, linfo)
	return &entry, http.StatusCreated, nil
}

func (m *Manager) Touch(rawPath string) (*FileEntry, int, error) {
	clean, err := m.ResolvePath(rawPath, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	if _, err := os.Lstat(clean); err == nil {
		return nil, http.StatusConflict, fmt.Errorf("文件已存在: %s", clean)
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	f, err := os.OpenFile(clean, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	_ = f.Close()

	linfo, err := os.Lstat(clean)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	entry := m.buildEntry(clean, linfo)
	return &entry, http.StatusCreated, nil
}

func (m *Manager) Rename(oldRaw, newRaw string) (*FileEntry, int, error) {
	oldPath, err := m.ResolvePath(oldRaw, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	newPath, err := m.ResolvePath(newRaw, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	if oldPath == "/" || newPath == "/" {
		return nil, http.StatusBadRequest, errors.New("不能重命名根目录")
	}
	if oldPath == newPath {
		linfo, err := os.Lstat(oldPath)
		if err != nil {
			return nil, http.StatusNotFound, err
		}
		entry := m.buildEntry(oldPath, linfo)
		return &entry, http.StatusOK, nil
	}
	if _, err := os.Lstat(oldPath); err != nil {
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound, fmt.Errorf("源路径不存在: %s", oldPath)
		}
		return nil, http.StatusInternalServerError, err
	}
	if _, err := os.Lstat(newPath); err == nil {
		return nil, http.StatusConflict, fmt.Errorf("目标路径已存在: %s", newPath)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	linfo, err := os.Lstat(newPath)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	entry := m.buildEntry(newPath, linfo)
	return &entry, http.StatusOK, nil
}

func (m *Manager) Move(rawPaths []string, dstDirRaw string) (int, error) {
	if len(rawPaths) == 0 {
		return http.StatusBadRequest, errors.New("未指定要移动的路径")
	}
	dstDir, err := m.ResolvePath(dstDirRaw, true)
	if err != nil {
		return http.StatusForbidden, err
	}
	st, err := os.Stat(dstDir)
	if err != nil || !st.IsDir() {
		return http.StatusBadRequest, fmt.Errorf("目标目录不存在或不是目录: %s", dstDir)
	}

	for _, rp := range rawPaths {
		src, err := m.ResolvePath(rp, true)
		if err != nil {
			return http.StatusForbidden, err
		}
		if src == "/" {
			return http.StatusBadRequest, errors.New("不能移动根目录")
		}
		if isWithinRoot(dstDir, src) {
			return http.StatusBadRequest, fmt.Errorf("不能将目录 %s 移动到自身或子目录中", src)
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		if src == dst {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			return http.StatusConflict, fmt.Errorf("目标已存在: %s", dst)
		}
		if err := os.Rename(src, dst); err != nil {
			if err := copyRecursive(src, dst); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("移动 %s 失败: %w", src, err)
			}
			if err := os.RemoveAll(src); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("清理源路径 %s 失败: %w", src, err)
			}
		}
	}
	return http.StatusOK, nil
}

func (m *Manager) Copy(rawPaths []string, dstDirRaw string) (int, error) {
	if len(rawPaths) == 0 {
		return http.StatusBadRequest, errors.New("未指定要复制的路径")
	}
	dstDir, err := m.ResolvePath(dstDirRaw, true)
	if err != nil {
		return http.StatusForbidden, err
	}
	st, err := os.Stat(dstDir)
	if err != nil || !st.IsDir() {
		return http.StatusBadRequest, fmt.Errorf("目标目录不存在或不是目录: %s", dstDir)
	}

	for _, rp := range rawPaths {
		src, err := m.ResolvePath(rp, false)
		if err != nil {
			return http.StatusForbidden, err
		}
		if src == "/" {
			return http.StatusBadRequest, errors.New("不能复制根目录")
		}
		if isWithinRoot(dstDir, src) {
			return http.StatusBadRequest, fmt.Errorf("不能将目录 %s 复制到自身或子目录中", src)
		}
		dst := uniqueCopyDest(dstDir, filepath.Base(src))
		if err := copyRecursive(src, dst); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("复制 %s 失败: %w", src, err)
		}
	}
	return http.StatusOK, nil
}

func uniqueCopyDest(dstDir, name string) string {
	cand := filepath.Join(dstDir, name)
	if _, err := os.Lstat(cand); os.IsNotExist(err) {
		return cand
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i <= 999; i++ {
		suffix := " copy"
		if i > 1 {
			suffix = fmt.Sprintf(" copy %d", i)
		}
		cand = filepath.Join(dstDir, base+suffix+ext)
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return filepath.Join(dstDir, fmt.Sprintf("%s_%d%s", base, time.Now().Unix(), ext))
}

func copyRecursive(src, dst string) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if linfo.IsDir() {
		if err := os.MkdirAll(dst, linfo.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyRecursive(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, linfo.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func (m *Manager) Delete(rawPaths []string) (int, error) {
	if len(rawPaths) == 0 {
		return http.StatusBadRequest, errors.New("未指定要删除的路径")
	}
	resolved := make([]string, 0, len(rawPaths))
	for _, rp := range rawPaths {
		p, err := m.ResolvePath(rp, true)
		if err != nil {
			return http.StatusForbidden, err
		}
		if p == "/" {
			return http.StatusBadRequest, errors.New("禁止删除根目录 /")
		}
		for _, r := range m.allowedRoots {
			if p == r {
				return http.StatusForbidden, fmt.Errorf("禁止删除允许的根目录本身: %s", p)
			}
		}
		resolved = append(resolved, p)
	}

	for _, p := range resolved {
		if err := os.RemoveAll(p); err != nil {
			return http.StatusInternalServerError, fmt.Errorf("删除 %s 失败: %w", p, err)
		}
	}
	return http.StatusOK, nil
}

func (m *Manager) Chmod(rawPaths []string, modeStr string, recursive bool) (int, error) {
	if len(rawPaths) == 0 {
		return http.StatusBadRequest, errors.New("未指定目标路径")
	}
	modeStr = strings.TrimSpace(modeStr)
	if modeStr == "" {
		return http.StatusBadRequest, errors.New("权限模式不能为空（例如 0644 或 755）")
	}
	parsed, err := strconv.ParseUint(modeStr, 8, 32)
	if err != nil || parsed > 0o7777 {
		return http.StatusBadRequest, fmt.Errorf("无效的八进制权限值: %q", modeStr)
	}
	perm := os.FileMode(parsed)

	for _, rp := range rawPaths {
		p, err := m.ResolvePath(rp, true)
		if err != nil {
			return http.StatusForbidden, err
		}
		if p == "/" {
			return http.StatusBadRequest, errors.New("禁止修改根目录权限")
		}
		if !recursive {
			if err := os.Chmod(p, perm); err != nil {
				return http.StatusInternalServerError, fmt.Errorf("修改 %s 权限失败: %w", p, err)
			}
			continue
		}
		err = filepath.WalkDir(p, func(walkPath string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			return os.Chmod(walkPath, perm)
		})
		if err != nil {
			return http.StatusInternalServerError, fmt.Errorf("递归修改 %s 权限失败: %w", p, err)
		}
	}
	return http.StatusOK, nil
}

// WriteUploadFile saves a streamed upload into dstDir/relPath safely, supporting folder uploads.
func (m *Manager) WriteUploadFile(dstDirRaw, relPath string, r io.Reader) (*FileEntry, int, error) {
	dstDir, err := m.ResolvePath(dstDirRaw, true)
	if err != nil {
		return nil, http.StatusForbidden, err
	}
	st, err := os.Stat(dstDir)
	if err != nil || !st.IsDir() {
		return nil, http.StatusBadRequest, fmt.Errorf("目标目录不存在: %s", dstDir)
	}

	rel := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	rel = strings.TrimLeft(rel, "/")
	rel = filepath.Clean(rel)
	if rel == "" || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, http.StatusBadRequest, fmt.Errorf("无效的上传文件路径: %q", relPath)
	}

	target := filepath.Join(dstDir, rel)
	if !isWithinRoot(target, dstDir) {
		return nil, http.StatusForbidden, fmt.Errorf("上传路径越界: %q", relPath)
	}
	if _, err := m.ResolvePath(target, true); err != nil {
		return nil, http.StatusForbidden, err
	}

	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("创建父目录失败: %w", err)
	}

	perm := os.FileMode(0o644)
	if existing, err := os.Stat(target); err == nil && !existing.IsDir() {
		perm = existing.Mode().Perm()
	}

	if err := writeAtomic(target, r, perm, m.maxUpload); err != nil {
		if errors.Is(err, errUploadTooLarge) {
			return nil, http.StatusRequestEntityTooLarge, fmt.Errorf("文件超出大小限制（最大 %d MB）", m.maxUpload/(1024*1024))
		}
		return nil, http.StatusInternalServerError, err
	}

	linfo, err := os.Lstat(target)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	entry := m.buildEntry(target, linfo)
	return &entry, http.StatusOK, nil
}

var errUploadTooLarge = errors.New("upload exceeds size limit")

func writeAtomic(target string, r io.Reader, perm os.FileMode, maxBytes int64) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".hostlens-upload-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var n int64
	if maxBytes > 0 {
		n, err = io.Copy(tmp, io.LimitReader(r, maxBytes+1))
		if err != nil {
			_ = tmp.Close()
			return err
		}
		if n > maxBytes {
			_ = tmp.Close()
			return errUploadTooLarge
		}
	} else {
		_, err = io.Copy(tmp, r)
		if err != nil {
			_ = tmp.Close()
			return err
		}
	}

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
