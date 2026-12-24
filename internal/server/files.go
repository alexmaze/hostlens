package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostlens/internal/filemgr"
	"hostlens/internal/node"
	"hostlens/internal/tunnel"
)

type transferDirection string

const (
	transferDownload transferDirection = "download" // Agent POST -> Browser GET
	transferUpload   transferDirection = "upload"   // Browser POST -> Agent GET
)

type transferSession struct {
	id        string
	nodeID    string
	direction transferDirection
	// For download (Agent POST -> Browser GET):
	agentBodyCh chan io.Reader
	// For upload (Browser POST -> Agent GET):
	browserBody io.Reader
	// Signals completion back to the peer HTTP handler:
	doneCh chan error
	// Signals that Agent has connected to the transfer endpoint:
	connectedCh chan struct{}
	once        sync.Once
	taken       bool
	body        io.Closer
}

func (ts *transferSession) finish(err error) {
	ts.once.Do(func() {
		ts.doneCh <- err
		close(ts.doneCh)
	})
}

type transferBroker struct {
	mu       sync.Mutex
	sessions map[string]*transferSession
}

func newTransferBroker() *transferBroker {
	return &transferBroker{
		sessions: make(map[string]*transferSession),
	}
}

func (b *transferBroker) register(nodeID string, dir transferDirection, browserBody io.Reader) *transferSession {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)

	ts := &transferSession{
		id:          id,
		nodeID:      nodeID,
		direction:   dir,
		agentBodyCh: make(chan io.Reader, 1),
		browserBody: browserBody,
		doneCh:      make(chan error, 1),
		connectedCh: make(chan struct{}),
	}
	b.mu.Lock()
	b.sessions[id] = ts
	b.mu.Unlock()
	return ts
}

func (b *transferBroker) take(id, nodeID string, dir transferDirection) (*transferSession, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ts, ok := b.sessions[id]
	if !ok || ts.nodeID != nodeID || ts.direction != dir || ts.taken {
		return nil, false
	}
	ts.taken = true
	return ts, true
}

func (b *transferBroker) remove(id string) {
	b.mu.Lock()
	delete(b.sessions, id)
	b.mu.Unlock()
}

// resolveFileNode validates that the node exists and, if remote, is online and supports file_manager.
func (s *Server) resolveFileNode(w http.ResponseWriter, r *http.Request) (node.NodeRecord, bool) {
	id := r.PathValue("id")
	rec, ok := s.nodes.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "node not found")
		return node.NodeRecord{}, false
	}
	if rec.IsLocal {
		return rec, true
	}
	view, _ := s.nodes.GetView(id)
	if !view.Online {
		writeError(w, http.StatusServiceUnavailable, "节点当前离线，无法执行文件操作")
		return node.NodeRecord{}, false
	}
	if !view.SupportsFileManager {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("节点「%s」当前 Agent 版本 (v%s) 暂不支持文件管理，请先更新 Agent 至最新版", view.Name, view.AgentVersion))
		return node.NodeRecord{}, false
	}
	return rec, true
}

func (s *Server) handleFilesList(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	reqPath := r.URL.Query().Get("path")
	if rec.IsLocal {
		res, status, err := s.files.List(reqPath)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res filemgr.ListResult
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesList, tunnel.FilesPathParams{Path: reqPath}, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFilesRead(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	reqPath := r.URL.Query().Get("path")
	mode := r.URL.Query().Get("mode")
	if rec.IsLocal {
		res, status, err := s.files.ReadFileMode(reqPath, mode)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var res filemgr.ReadFileResult
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesRead, tunnel.FilesPathParams{Path: reqPath, Mode: mode}, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFilesWrite(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesWriteParams
	if err := json.NewDecoder(io.LimitReader(r.Body, filemgr.MaxInlineWriteBytes+1024*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		res, status, err := s.files.WriteFile(req.Path, req.Content)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var res filemgr.FileEntry
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesWrite, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFilesMkdir(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesPathParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		res, status, err := s.files.Mkdir(req.Path)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res filemgr.FileEntry
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesMkdir, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleFilesTouch(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesPathParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		res, status, err := s.files.Touch(req.Path)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res filemgr.FileEntry
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesTouch, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleFilesRename(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesRenameParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		res, status, err := s.files.Rename(req.OldPath, req.NewPath)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var res filemgr.FileEntry
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesRename, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFilesMove(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesBatchDestParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		status, err := s.files.Move(req.Paths, req.DestDir)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var res map[string]bool
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesMove, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFilesCopy(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesBatchDestParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		status, err := s.files.Copy(req.Paths, req.DestDir)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	var res map[string]bool
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesCopy, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFilesDelete(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesDeleteParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		status, err := s.files.Delete(req.Paths)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var res map[string]bool
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesDelete, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFilesChmod(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesChmodParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		status, err := s.files.Chmod(req.Paths, req.Mode, req.Recursive)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, map[string]bool{"ok": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var res map[string]bool
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesChmod, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFilesExtract(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	var req tunnel.FilesExtractParams
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body: "+err.Error())
		return
	}
	if rec.IsLocal {
		res, status, err := s.files.Extract(req.ArchivePath, req.DestDir)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, res)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	var res filemgr.ExtractResult
	if err := s.hub.Request(ctx, rec.ID, tunnel.MethodFilesExtract, req, &res); err != nil {
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func setDownloadHeaders(w http.ResponseWriter, meta *filemgr.DownloadMeta, inline bool) {
	w.Header().Set("Content-Type", meta.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Accel-Buffering", "no")
	disp := "attachment"
	if inline && !meta.IsArchive {
		disp = "inline"
	}
	encodedName := url.PathEscape(meta.Filename)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disp, sanitizeHeaderFilename(meta.Filename), encodedName))
	if meta.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(meta.ContentLength, 10))
	}
}

func sanitizeHeaderFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "download"
	}
	return out
}

func (s *Server) handleFilesDownload(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	paths := r.URL.Query()["path"]
	if len(paths) == 0 {
		writeError(w, http.StatusBadRequest, "missing path parameter")
		return
	}
	format := r.URL.Query().Get("format")
	inline := r.URL.Query().Get("inline") == "1"

	if rec.IsLocal {
		meta, _, status, err := s.files.PrepareDownload(paths, format)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		setDownloadHeaders(w, meta, inline)
		_ = s.files.StreamDownload(r.Context(), paths, format, w)
		return
	}

	// 1. Validate & get download metadata from remote Agent
	metaCtx, metaCancel := context.WithTimeout(r.Context(), 15*time.Second)
	var meta filemgr.DownloadMeta
	err := s.hub.Request(metaCtx, rec.ID, tunnel.MethodFilesDownloadMeta, tunnel.FilesDownloadParams{
		Paths:  paths,
		Format: format,
	}, &meta)
	metaCancel()
	if err != nil {
		writeTunnelError(w, err)
		return
	}

	// 2. Register one-time transfer session and trigger Agent to push stream
	ts := s.transfers.register(rec.ID, transferDownload, nil)
	defer s.transfers.remove(ts.id)

	rpcErrCh := make(chan error, 1)
	go func() {
		var ack map[string]bool
		rpcErrCh <- s.hub.Request(r.Context(), rec.ID, tunnel.MethodFilesTransferDownload, tunnel.FilesDownloadParams{
			Paths:      paths,
			Format:     format,
			TransferID: ts.id,
		}, &ack)
	}()

	// 3. Wait for Agent HTTP POST to arrive
	waitTimer := time.NewTimer(20 * time.Second)
	defer waitTimer.Stop()

	var agentBody io.Reader
	select {
	case agentBody = <-ts.agentBodyCh:
	case rpcErr := <-rpcErrCh:
		if rpcErr != nil {
			writeTunnelError(w, rpcErr)
			return
		}
		writeError(w, http.StatusBadGateway, "agent closed download transfer without data")
		return
	case <-waitTimer.C:
		writeError(w, http.StatusGatewayTimeout, "等待节点建立下载流超时")
		return
	case <-r.Context().Done():
		return
	}

	// 4. Stream directly from Agent POST body to Browser response
	setDownloadHeaders(w, &meta, inline)
	_, copyErr := io.Copy(w, agentBody)
	ts.finish(copyErr)
}

func (s *Server) handleFilesUpload(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.resolveFileNode(w, r)
	if !ok {
		return
	}
	dir := r.URL.Query().Get("dir")
	relPath := r.URL.Query().Get("rel_path")
	if strings.TrimSpace(relPath) == "" {
		relPath = r.Header.Get("X-File-Name")
	}
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(relPath) == "" {
		writeError(w, http.StatusBadRequest, "missing dir or rel_path parameter")
		return
	}

	if rec.IsLocal {
		entry, status, err := s.files.WriteUploadFile(dir, relPath, r.Body)
		if err != nil {
			writeError(w, status, err.Error())
			return
		}
		writeJSON(w, status, entry)
		return
	}

	// Register one-time upload transfer session and ask Agent to pull stream
	ts := s.transfers.register(rec.ID, transferUpload, r.Body)
	defer s.transfers.remove(ts.id)

	var entry filemgr.FileEntry
	err := s.hub.Request(r.Context(), rec.ID, tunnel.MethodFilesTransferUpload, tunnel.FilesUploadTransferParams{
		TransferID: ts.id,
		Dir:        dir,
		RelPath:    relPath,
	}, &entry)
	if err != nil {
		ts.finish(err)
		writeTunnelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// handleAgentTransferPush handles POST /api/agent/transfer/{tid} from Agent (download stream).
func (s *Server) handleAgentTransferPush(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.authenticateAgent(w, r)
	if !ok {
		return
	}
	tid := r.PathValue("tid")
	ts, found := s.transfers.take(tid, rec.ID, transferDownload)
	if !found {
		writeError(w, http.StatusNotFound, "transfer session not found or expired")
		return
	}

	s.transfers.mu.Lock()
	ts.body = r.Body
	active := s.transfers.sessions[tid] == ts
	s.transfers.mu.Unlock()
	if !active {
		return
	}
	select {
	case ts.agentBodyCh <- r.Body:
	case <-r.Context().Done():
		return
	}

	select {
	case err := <-ts.doneCh:
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case <-r.Context().Done():
		return
	}
}

// handleAgentTransferPull handles GET /api/agent/transfer/{tid} from Agent (upload stream).
func (s *Server) handleAgentTransferPull(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.authenticateAgent(w, r)
	if !ok {
		return
	}
	tid := r.PathValue("tid")
	ts, found := s.transfers.take(tid, rec.ID, transferUpload)
	if !found {
		writeError(w, http.StatusNotFound, "transfer session not found or expired")
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	_, err := io.Copy(w, ts.browserBody)
	ts.finish(err)
}

func (b *transferBroker) revoke(id string) {
	b.mu.Lock()
	var bodies []io.Closer
	for key, ts := range b.sessions {
		if ts.nodeID != id {
			continue
		}
		delete(b.sessions, key)
		ts.finish(tunnel.ErrSessionDone)
		if ts.body != nil {
			bodies = append(bodies, ts.body)
		}
		if r, ok := ts.browserBody.(io.Closer); ok {
			bodies = append(bodies, r)
		}
	}
	b.mu.Unlock()
	for _, r := range bodies {
		_ = r.Close()
	}
}
