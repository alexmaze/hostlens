package tunnel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/release"
	"hostlens/internal/version"
)

// FileSHA256 computes the lowercase hex SHA256 digest of a file on disk.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SelfBinaryPath resolves the real path of the currently executing binary.
func SelfBinaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

// SelfBinarySHA256 returns the resolved executable path and its SHA256 hex digest.
func SelfBinarySHA256() (string, string, error) {
	exe, err := SelfBinaryPath()
	if err != nil {
		return "", "", err
	}
	sum, err := FileSHA256(exe)
	if err != nil {
		return exe, "", err
	}
	return exe, sum, nil
}

// buildAgentBinaryURL converts an agent's hub_url into the HTTP(S) binary download endpoint.
func buildAgentBinaryURL(rawHubURL, goos, goarch string) (string, error) {
	raw := strings.TrimSpace(rawHubURL)
	if raw == "" {
		return "", fmt.Errorf("agent.hub_url is required")
	}
	u, err := config.SecureURL(raw, true)
	if err != nil {
		return "", err
	}
	u.Scheme = "https"
	basePath := strings.TrimRight(u.Path, "/")
	basePath = strings.TrimSuffix(basePath, "/api/agent/connect")
	u.Path = fmt.Sprintf("%s/api/agent/binary/%s/%s", basePath, goos, goarch)
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func performSelfUpgrade(ctx context.Context, cfg *config.Config, params AgentUpgradeParams) (*AgentUpgradeResult, error) {
	manifest, err := params.Proof.Verify(cfg.ReleaseKeys, params.TargetVersion, version.Version)
	if err != nil {
		return nil, err
	}
	asset, ok := manifest.Assets["hostlens-"+runtime.GOOS+"-"+runtime.GOARCH]
	if !ok || asset.SHA256 != params.ExpectedSHA256 {
		return nil, fmt.Errorf("升级平台或摘要不匹配")
	}
	exePath, err := SelfBinaryPath()
	if err != nil {
		return nil, fmt.Errorf("resolve executable path: %w", err)
	}
	downloadURL, err := buildAgentBinaryURL(cfg.Agent.HubURL, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, fmt.Errorf("build download url: %w", err)
	}

	client, err := cfg.Agent.Client()
	if err != nil {
		return nil, err
	}
	token, err := cfg.AgentToken()
	if err != nil {
		return nil, err
	}
	actualSHA, detectedVer, err := downloadAndReplaceBinary(ctx, client, downloadURL, token, exePath, asset.SHA256, asset.Size, manifest.Version)
	if err != nil {
		return nil, err
	}

	newVer := params.TargetVersion
	if detectedVer != "" {
		newVer = detectedVer
	}
	return &AgentUpgradeResult{
		Status:     "restarting",
		OldVersion: version.Version,
		NewVersion: newVer,
		SHA256:     actualSHA,
		BinaryPath: exePath,
	}, nil
}

const (
	// Part numbers refer to the uncompressed signed file. Each response can
	// be independently gzip encoded, including the shorter final part.
	UpgradePartSize        = 256 << 10
	UpgradeDownloadTimeout = 15 * time.Minute
)

func downloadUpgrade(ctx context.Context, client *http.Client, url, token string, dst *os.File, size int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	count := (size + UpgradePartSize - 1) / UpgradePartSize
	var next, completed atomic.Int64
	var wg sync.WaitGroup
	for range min(count, 5) {
		wg.Go(func() {
			for ctx.Err() == nil {
				part := next.Add(1) - 1
				if part >= count {
					return
				}
				offset := part * UpgradePartSize
				length := min(size-offset, UpgradePartSize)
				endpoint := url
				if count > 1 {
					endpoint = fmt.Sprintf("%s/parts/%d", url, part)
				}
				data, err := fetchUpgradePart(ctx, client, endpoint, token, length)
				if err != nil {
					cancel(fmt.Errorf("升级包分片 %d/%d 下载失败: %w", part+1, count, err))
					return
				}
				if _, err := dst.WriteAt(data, offset); err != nil {
					cancel(fmt.Errorf("write downloaded binary: %w", err))
					return
				}
				completed.Add(1)
			}
		})
	}
	wg.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("升级包下载超时（已完成 %d/%d 个分片），请检查 Agent 到 Hub 的网络: %w", completed.Load(), count, ctx.Err())
	}
	return context.Cause(ctx)
}

func fetchUpgradePart(ctx context.Context, client *http.Client, endpoint, token string, length int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	// A stalled TCP connection must not consume the whole upgrade deadline.
	// The Agent transport disables connection reuse, so retries get a fresh connection.
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 250 * time.Millisecond):
			}
		}
		partCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		resp, requestErr := client.Do(req.WithContext(partCtx))
		if requestErr != nil {
			cancel()
			err = requestErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel()
			err = fmt.Errorf("download binary failed (HTTP %d)", resp.StatusCode)
			if resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests {
				continue
			}
			return nil, err
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, length+1))
		resp.Body.Close()
		cancel()
		if readErr != nil {
			err = readErr
			continue
		}
		if int64(len(data)) > length {
			return nil, fmt.Errorf("binary size exceeds signed length")
		}
		if int64(len(data)) < length {
			err = io.ErrUnexpectedEOF
			continue
		}
		return data, nil
	}
	return nil, err
}

func downloadAndReplaceBinary(
	ctx context.Context,
	client *http.Client,
	downloadURL, token, exePath, expectedSHA256 string, expectedSize int64, expectedVersion string,
) (string, string, error) {
	if len(expectedSHA256) != 64 || expectedSize <= 0 || expectedSize > release.MaxSize {
		return "", "", fmt.Errorf("invalid signed asset")
	}
	dir := filepath.Dir(exePath)
	tmpFile, err := os.CreateTemp(dir, ".hostlens-upgrade-*.tmp")
	if err != nil {
		return "", "", fmt.Errorf("create temp binary in %s: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	downloadCtx, cancel := context.WithTimeout(ctx, UpgradeDownloadTimeout)
	err = downloadUpgrade(downloadCtx, client, downloadURL, token, tmpFile, expectedSize)
	cancel()
	closeErr := tmpFile.Close()
	if err != nil {
		return "", "", err
	}
	if closeErr != nil {
		return "", "", fmt.Errorf("close temp binary: %w", closeErr)
	}

	asset, err := release.Inspect(tmpPath)
	if err != nil {
		return "", "", err
	}
	actualSHA := asset.SHA256
	if exp := strings.ToLower(strings.TrimSpace(expectedSHA256)); exp != "" && actualSHA != exp {
		return "", "", fmt.Errorf("sha256 mismatch: expected %s, got %s", exp, actualSHA)
	}

	if asset.Size != expectedSize {
		return "", "", fmt.Errorf("binary size mismatch")
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", "", fmt.Errorf("chmod temp binary: %w", err)
	}

	// Smoke test the downloaded binary before swapping
	smokeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(smokeCtx, tmpPath, "-version").CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("binary smoke test (-version) failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	outStr := strings.TrimSpace(string(out))
	if !strings.Contains(strings.ToLower(outStr), "hostlens") {
		return "", "", fmt.Errorf("binary smoke test unexpected output: %q", outStr)
	}
	detectedVer := parseVersionOutput(outStr)
	if detectedVer != expectedVersion {
		return "", "", fmt.Errorf("版本与签名清单不一致")
	}

	// Best-effort backup of existing binary to <exePath>.bak
	if _, statErr := os.Stat(exePath); statErr == nil {
		if err := copyFileAtomic(exePath, exePath+".bak", 0o755); err != nil {
			return "", "", fmt.Errorf("backup current binary to %s.bak: %w", exePath, err)
		}
	}

	// Atomic replace (safe on Linux even while old binary is running)
	if err := os.Rename(tmpPath, exePath); err != nil {
		return "", "", fmt.Errorf("replace binary %s: %w", exePath, err)
	}
	cleanupTmp = false
	return actualSHA, detectedVer, nil
}

func parseVersionOutput(out string) string {
	// Expected format: "hostlens v0.3.0"
	fields := strings.Fields(out)
	for _, f := range fields {
		if strings.HasPrefix(f, "v") && len(f) > 1 {
			return strings.TrimPrefix(f, "v")
		}
	}
	return ""
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".hostlens-bak-*.tmp")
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

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
