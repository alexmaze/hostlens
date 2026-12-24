package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type LocalNodeConfig struct {
	Enabled *bool  `yaml:"enabled"`
	ID      string `yaml:"id"`
	Name    string `yaml:"name"`
	Group   string `yaml:"group"`
}

func (l LocalNodeConfig) IsEnabled() bool {
	if l.Enabled == nil {
		return true
	}
	return *l.Enabled
}

type AgentConfig struct {
	HubURL             string `yaml:"hub_url"`
	Token              string `yaml:"token,omitempty"`
	TokenFile          string `yaml:"token_file,omitempty"`
	CAFile             string `yaml:"ca_file,omitempty"`
	HeartbeatSeconds   int    `yaml:"heartbeat_seconds"`
	SnapshotSeconds    int    `yaml:"snapshot_seconds"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify"`
}

type AuthConfig struct {
	Username     string `yaml:"username"`
	PasswordHash string `yaml:"password_hash"`
}

type FileManagerConfig struct {
	AllowedRoots []string `yaml:"allowed_roots,omitempty"`
	MaxUploadMB  int      `yaml:"max_upload_mb,omitempty"`
}

type TerminalConfig struct {
	Enabled            *bool  `yaml:"enabled,omitempty"`
	Shell              string `yaml:"shell,omitempty"`
	IdleTimeoutMinutes int    `yaml:"idle_timeout_minutes,omitempty"`
	MaxSessions        int    `yaml:"max_sessions,omitempty"`
}

type DNSConfig struct {
	Readonly       bool   `yaml:"readonly,omitempty"`
	RecordCacheTTL int    `yaml:"record_cache_ttl,omitempty"`
	AliyunQPS      int    `yaml:"aliyun_qps,omitempty"`
	TencentQPS     int    `yaml:"tencent_qps,omitempty"`
	MasterKey      string `yaml:"master_key,omitempty"`
}

const DefaultReleaseRepo = "alexmaze/hostlens"

type ReleaseConfig struct {
	Repo        string `yaml:"repo,omitempty"`
	GitHubToken string `yaml:"github_token,omitempty"`
	ProxyURL    string `yaml:"proxy_url,omitempty"`
}

func (r ReleaseConfig) EffectiveRepo() string {
	repo := strings.Trim(strings.TrimSpace(r.Repo), "/")
	if repo == "" {
		return DefaultReleaseRepo
	}
	return repo
}

func (r ReleaseConfig) EffectiveGitHubToken() string {
	if t := strings.TrimSpace(r.GitHubToken); t != "" {
		return t
	}
	if t := strings.TrimSpace(os.Getenv("HOSTLENS_GITHUB_TOKEN")); t != "" {
		return t
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func (r ReleaseConfig) EffectiveProxyURL() string {
	return strings.TrimRight(strings.TrimSpace(r.ProxyURL), "/")
}

func (d DNSConfig) EffectiveRecordCacheTTL() int {
	if d.RecordCacheTTL <= 0 {
		return 120
	}
	return d.RecordCacheTTL
}

func (d DNSConfig) EffectiveAliyunQPS() int {
	if d.AliyunQPS <= 0 {
		return 5
	}
	return d.AliyunQPS
}

func (d DNSConfig) EffectiveTencentQPS() int {
	if d.TencentQPS <= 0 {
		return 10
	}
	return d.TencentQPS
}

func (t TerminalConfig) IsEnabled() bool {
	if t.Enabled == nil {
		return true
	}
	return *t.Enabled
}

func (t TerminalConfig) EffectiveIdleTimeoutMinutes() int {
	if t.IdleTimeoutMinutes <= 0 {
		return 30
	}
	return t.IdleTimeoutMinutes
}

func (t TerminalConfig) EffectiveMaxSessions() int {
	if t.MaxSessions <= 0 {
		return 16
	}
	return t.MaxSessions
}

type Config struct {
	ReleaseKeys    string            `yaml:"-"`
	FilePath       string            `yaml:"-"`
	Mode           string            `yaml:"mode"` // hub | agent
	Listen         string            `yaml:"listen"`
	DataDir        string            `yaml:"data_dir"`
	PublicURL      string            `yaml:"public_url"`
	TrustedProxies []string          `yaml:"trusted_proxies,omitempty"`
	BinariesDir    string            `yaml:"binaries_dir"`
	DockerSocket   string            `yaml:"docker_socket"`
	Caddyfile      string            `yaml:"caddyfile"`
	ScanDirs       []string          `yaml:"scan_dirs"`
	MetaFile       string            `yaml:"meta_file"`
	PublicIPURL    string            `yaml:"public_ip_url"`
	LocalNode      LocalNodeConfig   `yaml:"local_node"`
	Agent          AgentConfig       `yaml:"agent"`
	Auth           AuthConfig        `yaml:"auth"`
	FileManager    FileManagerConfig `yaml:"file_manager,omitempty"`
	Terminal       TerminalConfig    `yaml:"terminal,omitempty"`
	DNS            DNSConfig         `yaml:"dns,omitempty"`
	Release        ReleaseConfig     `yaml:"release,omitempty"`
}

var DefaultTrustedProxies = []string{
	"127.0.0.0/8",
	"::1/128",
}

func Default() *Config {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "local"
	}
	enabled := true
	return &Config{
		Mode:         "hub",
		Listen:       "0.0.0.0:3083",
		DataDir:      "",
		BinariesDir:  "./dist-bins",
		DockerSocket: "/var/run/docker.sock",
		Caddyfile:    "/etc/caddy/Caddyfile",
		ScanDirs:     []string{"/srv", "/opt/apps"},
		MetaFile:     "./data/meta.json",
		PublicIPURL:  "https://api.ipify.org",
		LocalNode: LocalNodeConfig{
			Enabled: &enabled,
			ID:      "local",
			Name:    hostname,
			Group:   "default",
		},
		Agent: AgentConfig{
			HeartbeatSeconds: 5,
			SnapshotSeconds:  30,
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := Default()
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			cfg.FilePath = abs
		} else {
			cfg.FilePath = path
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, err
			}
		} else if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, err
		}
	}

	if cfg.Mode == "" {
		cfg.Mode = "hub"
	}
	if cfg.Listen == "" {
		cfg.Listen = "0.0.0.0:3083"
	}
	if cfg.DockerSocket == "" {
		cfg.DockerSocket = "/var/run/docker.sock"
	}
	if cfg.LocalNode.ID == "" {
		cfg.LocalNode.ID = "local"
	}
	if cfg.LocalNode.Name == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			cfg.LocalNode.Name = h
		} else {
			cfg.LocalNode.Name = "local"
		}
	}
	if cfg.LocalNode.Group == "" {
		cfg.LocalNode.Group = "default"
	}
	if cfg.Agent.HeartbeatSeconds <= 0 {
		cfg.Agent.HeartbeatSeconds = 5
	}
	if cfg.Agent.SnapshotSeconds <= 0 {
		cfg.Agent.SnapshotSeconds = 30
	}

	if cfg.MetaFile != "" {
		if abs, err := filepath.Abs(cfg.MetaFile); err == nil {
			cfg.MetaFile = abs
		}
	}
	if cfg.DataDir == "" {
		if cfg.MetaFile != "" {
			cfg.DataDir = filepath.Dir(cfg.MetaFile)
		} else {
			cfg.DataDir = "./data"
		}
	}
	if abs, err := filepath.Abs(cfg.DataDir); err == nil {
		cfg.DataDir = abs
	}
	if cfg.MetaFile == "" {
		cfg.MetaFile = filepath.Join(cfg.DataDir, "meta.json")
	}
	if cfg.BinariesDir != "" {
		if abs, err := filepath.Abs(cfg.BinariesDir); err == nil {
			cfg.BinariesDir = abs
		}
	}
	if cfg.Mode == "agent" {
		if _, err := cfg.Agent.TLSConfig(); err != nil {
			return nil, err
		}
	}
	if cfg.PublicURL != "" {
		if _, err := SecureURL(cfg.PublicURL, false); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

const maxConfigBytes = 256 * 1024

// ReadRawOrMarshal reads the raw YAML file at path. If the file does not exist
// and fallback is non-nil, it marshals fallback as YAML.
func ReadRawOrMarshal(path string, fallback *Config) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("config file path is empty")
	}
	data, err := os.ReadFile(path)
	if err == nil {
		return string(data), nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	if fallback == nil {
		return "", err
	}
	out, merr := yaml.Marshal(fallback)
	if merr != nil {
		return "", merr
	}
	return string(out), nil
}

// ValidateYAML strictly validates raw YAML against Config (disallowing unknown
// fields) and applies anti-lockout checks for the expected running mode ("hub" or "agent").
func ValidateYAML(content string, expectedMode string) (*Config, error) {
	if len(content) > maxConfigBytes {
		return nil, fmt.Errorf("配置文件过大（最大允许 %d KB）", maxConfigBytes/1024)
	}
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("配置文件内容不能为空")
	}

	var parsed Config
	dec := yaml.NewDecoder(strings.NewReader(content))
	dec.KnownFields(true)
	if err := dec.Decode(&parsed); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("配置文件内容不能为空")
		}
		return nil, fmt.Errorf("YAML 格式或字段校验失败: %w", err)
	}

	exp := strings.ToLower(strings.TrimSpace(expectedMode))
	if exp == "" {
		exp = "hub"
	}
	gotMode := strings.ToLower(strings.TrimSpace(parsed.Mode))

	switch exp {
	case "agent":
		if gotMode != "" && gotMode != "agent" {
			return nil, fmt.Errorf("不允许将 Agent 节点的 mode 修改为 %q", parsed.Mode)
		}
		hubURL := strings.TrimSpace(parsed.Agent.HubURL)
		if hubURL == "" {
			return nil, errors.New("Agent 模式下 agent.hub_url 不能为空")
		}
		if _, err := SecureURL(hubURL, true); err != nil {
			return nil, err
		}
		if parsed.Agent.InsecureSkipVerify {
			return nil, errors.New("禁止跳过证书校验")
		}
		if parsed.Agent.Token == "" && parsed.Agent.TokenFile != "agent.token" {
			return nil, errors.New("需要 agent.token_file: agent.token")
		}
		if parsed.Agent.HeartbeatSeconds < 0 {
			return nil, errors.New("agent.heartbeat_seconds 不能为负数")
		}
		if parsed.Agent.SnapshotSeconds < 0 {
			return nil, errors.New("agent.snapshot_seconds 不能为负数")
		}
	case "hub":
		if gotMode != "" && gotMode != "hub" {
			return nil, fmt.Errorf("不允许将 Hub 节点的 mode 修改为 %q", parsed.Mode)
		}
		if listen := strings.TrimSpace(parsed.Listen); listen != "" {
			_, portStr, err := net.SplitHostPort(listen)
			if err != nil {
				return nil, fmt.Errorf("listen 地址格式无效（应为 host:port）: %w", err)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 1 || port > 65535 {
				return nil, fmt.Errorf("listen 端口无效: %q", portStr)
			}
		}
		if pubURL := strings.TrimSpace(parsed.PublicURL); pubURL != "" {
			if _, err := SecureURL(pubURL, false); err != nil {
				return nil, fmt.Errorf("public_url 格式无效: %q", pubURL)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported expected mode: %q", expectedMode)
	}

	if ipURL := strings.TrimSpace(parsed.PublicIPURL); ipURL != "" {
		u, err := url.Parse(ipURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("public_ip_url 格式无效: %q", ipURL)
		}
	}
	if parsed.FileManager.MaxUploadMB < 0 {
		return nil, errors.New("file_manager.max_upload_mb 不能为负数")
	}
	if parsed.DNS.RecordCacheTTL < 0 {
		return nil, errors.New("dns.record_cache_ttl 不能为负数")
	}
	if parsed.DNS.AliyunQPS < 0 || parsed.DNS.TencentQPS < 0 {
		return nil, errors.New("dns QPS 配置不能为负数")
	}
	if proxyURL := strings.TrimSpace(parsed.Release.ProxyURL); proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("release.proxy_url 格式无效: %q", proxyURL)
		}
	}
	for _, rawProxy := range parsed.TrustedProxies {
		entry := strings.TrimSpace(rawProxy)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return nil, fmt.Errorf("trusted_proxies CIDR 格式无效: %q", entry)
			}
		} else if net.ParseIP(entry) == nil {
			return nil, fmt.Errorf("trusted_proxies IP 格式无效: %q", entry)
		}
	}

	return &parsed, nil
}

// WriteRawFileAtomic backs up the existing file to <path>.bak and atomically replaces
// <path> via a temp file in the same directory, using private permissions.
func WriteRawFileAtomic(path string, content string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("config file path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	perm := os.FileMode(0o600)
	if _, err := os.Stat(path); err == nil {
		if oldData, rerr := os.ReadFile(path); rerr == nil {
			if err := WritePrivate(path+".bak", oldData); err != nil {
				return err
			}
		}
	}

	tmp, err := os.CreateTemp(dir, ".hostlens-cfg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config file: %w", err)
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace config file: %w", err)
	}
	cleanup = false
	return nil
}
