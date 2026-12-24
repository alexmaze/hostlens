package xray

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const Releases = "https://github.com/XTLS/Xray-core/releases"
const maxZip = 64 << 20

type Release struct {
	Version string `json:"version"`
	Digest  string `json:"digest"`
	Arch    string `json:"arch"`
}

var versionTag = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,2}\.[0-9]{1,3}$`)
var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var assets = map[string]string{"amd64": "Xray-linux-64.zip", "arm64": "Xray-linux-arm64-v8a.zip"}

func hash(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func (r Release) valid() bool {
	return assets[r.Arch] != "" && versionTag.MatchString(r.Version) && hashPattern.MatchString(r.Digest)
}

var github = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	h := r.URL.Hostname()
	if len(via) > 5 || r.URL.Scheme != "https" || !(h == "github.com" || strings.HasSuffix(h, ".githubusercontent.com")) {
		return errors.New("非法下载重定向")
	}
	return nil
}}

type Catalog struct {
	mu      sync.Mutex
	latest  map[string]Release
	expires time.Time
}

func (c *Catalog) Latest(ctx context.Context, arch string) (Release, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.latest[arch]; ok && time.Now().Before(c.expires) {
		return r, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/XTLS/Xray-core/releases/latest", nil)
	resp, err := github.Do(req)
	if err != nil {
		return Release{}, errors.New("无法连接 GitHub 检查 Xray 版本")
	}
	defer resp.Body.Close()
	var data struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&data) != nil || data.Draft || data.Prerelease {
		return Release{}, errors.New("获取 Xray 官方稳定版失败，检查网络或 GitHub 限流")
	}
	c.latest = map[string]Release{}
	for _, a := range data.Assets {
		for platform, name := range assets {
			if name == a.Name && strings.HasPrefix(a.Digest, "sha256:") {
				r := Release{data.Tag, strings.TrimPrefix(a.Digest, "sha256:"), platform}
				if r.valid() {
					c.latest[platform] = r
				}
			}
		}
	}
	c.expires = time.Now().Add(10 * time.Minute)
	if r, ok := c.latest[arch]; ok {
		return r, nil
	}
	return Release{}, errors.New("不支持的平台或缺少官方 SHA256")
}

type Fetch func(context.Context, Release) ([]byte, error)

func ReadPackage(resp *http.Response, r Release) ([]byte, error) {
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("下载 Xray 安装包失败")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxZip+1))
	if e != nil || len(b) > maxZip || hash(b) != r.Digest {
		return nil, errors.New("安装包不完整或 SHA256 不符")
	}
	return b, nil
}
func Cache(dir string) Fetch {
	var mu sync.Mutex
	return func(ctx context.Context, r Release) ([]byte, error) {
		if !r.valid() {
			return nil, errors.New("无效的 Xray 发行版本")
		}
		mu.Lock()
		defer mu.Unlock()
		path := filepath.Join(dir, r.Version+"-"+r.Arch+"-"+r.Digest+".zip")
		if b, err := os.ReadFile(path); err == nil && hash(b) == r.Digest {
			return b, nil
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", Releases+"/download/"+r.Version+"/"+assets[r.Arch], nil)
		resp, err := github.Do(req)
		if err != nil {
			return nil, errors.New("无法下载官方 Xray 安装包")
		}
		b, err := ReadPackage(resp, r)
		if err != nil {
			return nil, err
		}
		if os.MkdirAll(dir, 0700) == nil {
			_ = atomicWrite(path, b, 0600)
		}
		return b, nil
	}
}

func extract(b []byte, r Release) ([]byte, error) {
	if !r.valid() || hash(b) != r.Digest {
		return nil, errors.New("Xray 安装包校验失败")
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err == nil {
		for _, f := range z.File {
			if f.Name != "xray" || !f.Mode().IsRegular() || f.UncompressedSize64 > 128<<20 {
				continue
			}
			rc, e := f.Open()
			if e != nil {
				break
			}
			defer rc.Close()
			exe, e := io.ReadAll(io.LimitReader(rc, (128<<20)+1))
			if e == nil && len(exe) > 0 && len(exe) <= 128<<20 {
				return exe, nil
			}
		}
	}
	return nil, errors.New("Xray 压缩包无有效程序")
}

// LegacyVersion is available only by explicit request. An empty version selects the latest stable release.
const LegacyVersion = "v26.3.27"

func (c *Catalog) Resolve(ctx context.Context, arch, version string) (Release, error) {
	if version == LegacyVersion {
		r := Release{Version: version, Arch: arch}
		switch arch {
		case "amd64":
			r.Digest = "23cd9af937744d97776ee35ecad4972cf4b2109d1e0fe6be9930467608f7c8ae"
		case "arm64":
			r.Digest = "4d30283ae614e3057f730f67cd088a42be6fdf91f8639d82cb69e48cde80413c"
		default:
			return Release{}, errors.New("不支持的平台")
		}
		return r, nil
	}
	return c.Latest(ctx, arch)
}
