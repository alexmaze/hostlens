package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

func SecureURL(raw string, ws bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || strings.ContainsAny(raw, "'\r\n") || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && !(ws && u.Scheme == "wss")) {
		return nil, errors.New("需要 HTTPS 地址，禁止使用明文协议、用户信息、查询参数或片段")
	}
	return u, nil
}

func (a AgentConfig) TLSConfig() (*tls.Config, error) {
	if a.InsecureSkipVerify {
		return nil, errors.New("禁止 insecure_skip_verify，请配置 ca_file")
	}
	if _, err := SecureURL(a.HubURL, true); err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if a.CAFile != "" {
		pem, err := os.ReadFile(a.CAFile)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid CA file")
		}
	}
	return cfg, nil
}

func (a AgentConfig) Client() (*http.Client, error) {
	tc, err := a.TLSConfig()
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	tr.DisableKeepAlives = true
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func (c *Config) LocalFile(name string) string { return filepath.Join(filepath.Dir(c.FilePath), name) }

func (c *Config) AgentToken() (string, error) {
	if c.FilePath != "" {
		path := c.LocalFile("agent.token")
		st, err := os.Lstat(path)
		if err == nil {
			if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
				return "", errors.New("agent.token 必须为权限 0600 的普通文件")
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return "", err
			}
			if token := strings.TrimSpace(string(data)); token != "" {
				return token, nil
			}
			return "", errors.New("empty agent.token file")
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	if c.Agent.Token == "" {
		return "", errors.New("请先注册 Agent")
	}
	return c.Agent.Token, nil
}

// WritePrivate does not create a backup of a credential being replaced.
func WritePrivate(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".hostlens-private-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

type Permissions struct {
	Monitoring        bool `yaml:"monitoring"`
	ContainerLogs     bool `yaml:"container_logs"`
	FileRead          bool `yaml:"file_read"`
	FileWrite         bool `yaml:"file_write"`
	HostTerminal      bool `yaml:"host_terminal"`
	DockerTerminal    bool `yaml:"docker_terminal"`
	ConfigRead        bool `yaml:"config_read"`
	ConfigWrite       bool `yaml:"config_write"`
	SelfUpgrade       bool `yaml:"self_upgrade"`
	XrayControl       bool `yaml:"xray_control"`
	XrayManage        bool `yaml:"xray_manage"`
	XrayFirewall      bool `yaml:"xray_firewall"`
	SubscriptionRelay bool `yaml:"subscription_relay"`
}
type Policy struct {
	Permissions  Permissions `yaml:"permissions"`
	AllowedRoots []string    `yaml:"allowed_roots"`
}

func (c *Config) LoadPolicy() (Policy, error) {
	p := Policy{Permissions: Permissions{Monitoring: true, ContainerLogs: true}}
	if c.FilePath == "" {
		return p, nil
	}
	path := c.LocalFile("policy.yaml")
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
		return p, errors.New("不安全的 policy.yaml 权限")
	}
	f, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err = dec.Decode(&p); err != nil {
		return p, err
	}
	if (p.Permissions.FileRead || p.Permissions.FileWrite) && len(p.AllowedRoots) == 0 {
		return p, errors.New("策略启用文件操作时必须明确 allowed_roots")
	}
	return p, c.CheckRoots(p.AllowedRoots)
}

func (c *Config) CheckRoots(roots []string) error {
	protected := []string{"/etc/hostlens", "/var/lib/hostlens-xray", "/etc/systemd/system/xray.service", "/proc", "/sys", "/dev", "/run", "/usr/local/sbin/hostlens-verify", "/etc/systemd/system/hostlens-agent.service", "/etc/systemd/system/hostlens.service"}
	if c.FilePath != "" {
		protected = append(protected, filepath.Dir(c.FilePath))
	}
	if c.Mode != "agent" {
		protected = append(protected, c.DataDir, c.BinariesDir)
	}
	if c.Agent.CAFile != "" {
		protected = append(protected, c.Agent.CAFile)
	}
	if exe, err := os.Executable(); err == nil {
		protected = append(protected, exe)
	}
	for _, r := range roots {
		r = filepath.Clean(strings.TrimSpace(r))
		if !filepath.IsAbs(r) || r == "/" {
			return errors.New("必须指定安全的绝对目录")
		}
		for base := r; base != "/"; base = filepath.Dir(base) {
			if st, e := os.Lstat(base); e == nil && st.Mode()&os.ModeSymlink != 0 {
				return errors.New("授权根目录不能包含符号链接")
			} else if e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		for _, d := range protected {
			if d == "" {
				continue
			}
			d, _ = filepath.Abs(d)
			if strings.HasPrefix(r+"/", d+"/") || strings.HasPrefix(d+"/", r+"/") {
				return fmt.Errorf("授权目录 %s 与敏感路径重叠", r)
			}
		}
	}
	return nil
}

// Remote configuration editors never receive credentials. Only local changes
// may alter trust, permissions, executable paths or credential locations.
func (c *Config) EditorText() (string, error) {
	raw, err := ReadRawOrMarshal(c.FilePath, c)
	if err != nil {
		return "", err
	}
	return Redact(raw)
}
func Redact(raw string) (string, error) {
	var data map[string]any
	if err := yaml.Unmarshal([]byte(raw), &data); err != nil {
		return "", errors.New("invalid config")
	}
	for _, key := range []string{"auth", "release", "dns", "agent"} {
		if m, ok := data[key].(map[string]any); ok {
			if key == "agent" && m["token"] != nil {
				m["token_file"] = "agent.token"
			}
			for _, name := range []string{"password_hash", "github_token", "master_key", "token"} {
				delete(m, name)
			}
		}
	}
	out, err := yaml.Marshal(data)
	return string(out), err
}
func (c *Config) SaveEditor(content, mode string) error {
	raw, err := ReadRawOrMarshal(c.FilePath, c)
	if err != nil {
		return err
	}
	proposed, err := ValidateYAML(content, mode)
	if err != nil {
		return err
	}
	var old Config
	if err = yaml.Unmarshal([]byte(raw), &old); err != nil {
		return err
	}
	if proposed.Agent.Token != "" || proposed.Release.GitHubToken != "" || proposed.DNS.MasterKey != "" || proposed.Auth.PasswordHash != "" {
		return errors.New("密钥仅允许本机修改")
	}
	if old.Agent.Token != "" {
		proposed.Agent.TokenFile = old.Agent.TokenFile
	}
	proposed.Agent.Token = old.Agent.Token
	proposed.Release.GitHubToken = old.Release.GitHubToken
	proposed.DNS.MasterKey = old.DNS.MasterKey
	proposed.Auth.PasswordHash = old.Auth.PasswordHash
	// Only change collection intervals remotely on agents. Widening a scan
	// directory or changing a shell can bypass a local permission boundary.
	if mode == "agent" {
		old.Agent.HeartbeatSeconds = proposed.Agent.HeartbeatSeconds
		old.Agent.SnapshotSeconds = proposed.Agent.SnapshotSeconds
		if !reflect.DeepEqual(old, *proposed) {
			return errors.New("远程只允许调整采集间隔")
		}
	} else if !reflect.DeepEqual(old.TrustedProxies, proposed.TrustedProxies) ||
		old.PublicURL != proposed.PublicURL || !reflect.DeepEqual(old.FileManager.AllowedRoots, proposed.FileManager.AllowedRoots) ||
		old.BinariesDir != proposed.BinariesDir || old.DataDir != proposed.DataDir || old.Release != proposed.Release ||
		old.MetaFile != proposed.MetaFile || !reflect.DeepEqual(old.Terminal, proposed.Terminal) ||
		old.Agent != proposed.Agent || old.DockerSocket != proposed.DockerSocket || old.Caddyfile != proposed.Caddyfile ||
		(old.PublicURL != "" && (old.Listen != proposed.Listen || !reflect.DeepEqual(old.ScanDirs, proposed.ScanDirs))) {
		return errors.New("安全设置仅允许本机修改")
	}
	if old.Agent.Token != "" || old.Release.GitHubToken != "" || old.DNS.MasterKey != "" || old.Auth.PasswordHash != "" {
		b, err := yaml.Marshal(proposed)
		if err != nil {
			return err
		}
		content = string(b)
	}
	return WriteRawFileAtomic(c.FilePath, content)
}
