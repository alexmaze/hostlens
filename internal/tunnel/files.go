package tunnel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (a *Agent) handleFileRequest(ctx context.Context, env Envelope, reply func(payload any, status int, errMsg string)) bool {
	switch env.Method {
	case MethodFilesList:
		var params FilesPathParams
		if len(env.Payload) > 0 {
			if err := json.Unmarshal(env.Payload, &params); err != nil {
				reply(nil, 400, "invalid params")
				return true
			}
		}
		res, status, err := a.files.List(params.Path)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesRead:
		var params FilesPathParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.ReadFileMode(params.Path, params.Mode)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesWrite:
		var params FilesWriteParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.WriteFile(params.Path, params.Content)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesMkdir:
		var params FilesPathParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.Mkdir(params.Path)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesTouch:
		var params FilesPathParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.Touch(params.Path)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesRename:
		var params FilesRenameParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.Rename(params.OldPath, params.NewPath)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesMove:
		var params FilesBatchDestParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		status, err := a.files.Move(params.Paths, params.DestDir)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(map[string]bool{"ok": true}, status, "")
		return true

	case MethodFilesCopy:
		var params FilesBatchDestParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		status, err := a.files.Copy(params.Paths, params.DestDir)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(map[string]bool{"ok": true}, status, "")
		return true

	case MethodFilesDelete:
		var params FilesDeleteParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		status, err := a.files.Delete(params.Paths)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(map[string]bool{"ok": true}, status, "")
		return true

	case MethodFilesChmod:
		var params FilesChmodParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		status, err := a.files.Chmod(params.Paths, params.Mode, params.Recursive)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(map[string]bool{"ok": true}, status, "")
		return true

	case MethodFilesExtract:
		var params FilesExtractParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		res, status, err := a.files.Extract(params.ArchivePath, params.DestDir)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(res, status, "")
		return true

	case MethodFilesDownloadMeta:
		var params FilesDownloadParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		meta, _, status, err := a.files.PrepareDownload(params.Paths, params.Format)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(meta, status, "")
		return true

	case MethodFilesTransferDownload:
		var params FilesDownloadParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		if err := a.pushDownloadStream(ctx, params); err != nil {
			reply(nil, 500, err.Error())
			return true
		}
		reply(map[string]bool{"ok": true}, 200, "")
		return true

	case MethodFilesTransferUpload:
		var params FilesUploadTransferParams
		if err := json.Unmarshal(env.Payload, &params); err != nil {
			reply(nil, 400, "invalid params")
			return true
		}
		entry, status, err := a.pullUploadStream(ctx, params)
		if err != nil {
			reply(nil, status, err.Error())
			return true
		}
		reply(entry, status, "")
		return true

	default:
		return false
	}
}

func buildAgentTransferURL(rawHubURL, transferID string) (string, error) {
	raw := strings.TrimSpace(rawHubURL)
	if raw == "" {
		return "", fmt.Errorf("agent.hub_url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	case "http", "https":
	default:
		return "", fmt.Errorf("unsupported hub_url scheme: %s", u.Scheme)
	}
	basePath := strings.TrimRight(u.Path, "/")
	basePath = strings.TrimSuffix(basePath, "/api/agent/connect")
	u.Path = fmt.Sprintf("%s/api/agent/transfer/%s", basePath, url.PathEscape(transferID))
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func (a *Agent) transferHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	if a.cfg.Agent.InsecureSkipVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{Transport: tr}
}

// pushDownloadStream streams the requested file/archive directly to Hub's transfer endpoint.
func (a *Agent) pushDownloadStream(ctx context.Context, params FilesDownloadParams) error {
	transferURL, err := buildAgentTransferURL(a.cfg.Agent.HubURL, params.TransferID)
	if err != nil {
		return err
	}
	meta, _, _, err := a.files.PrepareDownload(params.Paths, params.Format)
	if err != nil {
		return err
	}

	pr, pw := io.Pipe()
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go func() {
		err := a.files.StreamDownload(streamCtx, params.Paths, params.Format, pw)
		_ = pw.CloseWithError(err)
	}()

	req, err := http.NewRequestWithContext(streamCtx, http.MethodPost, transferURL, pr)
	if err != nil {
		_ = pr.Close()
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Agent.Token)
	req.Header.Set("Content-Type", meta.ContentType)
	if meta.ContentLength >= 0 {
		req.ContentLength = meta.ContentLength
	}

	resp, err := a.transferHTTPClient().Do(req)
	if err != nil {
		_ = pr.Close()
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub transfer rejected: HTTP %d", resp.StatusCode)
	}
	return nil
}

// pullUploadStream pulls an uploaded file stream from Hub and writes it atomically to disk.
func (a *Agent) pullUploadStream(ctx context.Context, params FilesUploadTransferParams) (any, int, error) {
	transferURL, err := buildAgentTransferURL(a.cfg.Agent.HubURL, params.TransferID)
	if err != nil {
		return nil, 500, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, transferURL, nil)
	if err != nil {
		return nil, 500, err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Agent.Token)

	resp, err := a.transferHTTPClient().Do(req)
	if err != nil {
		return nil, 502, fmt.Errorf("connect hub transfer failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 502, fmt.Errorf("hub transfer pull failed: HTTP %d", resp.StatusCode)
	}

	return a.files.WriteUploadFile(params.Dir, params.RelPath, resp.Body)
}
