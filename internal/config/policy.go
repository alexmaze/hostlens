package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

type PolicyView struct {
	Path            string `json:"path"`
	Exists          bool   `json:"exists"`
	Editable        bool   `json:"editable"`
	TerminalEnabled bool   `json:"terminal_enabled"`
	Revision        string `json:"revision"`
	ActiveRevision  string `json:"active_revision"`
	Policy          Policy `json:"policy"`
	Active          Policy `json:"active"`
}

// PolicyUpdate contains only changes. The local authorization flag isn't a
// permission and can never be assigned through this interface.
type PolicyUpdate struct {
	Revision     string           `json:"revision"`
	Permissions  map[string]*bool `json:"permissions"`
	AllowedRoots *[]string        `json:"allowed_roots,omitempty"`
}

type PolicyResult struct {
	Revision string   `json:"revision"`
	Changes  []string `json:"changes"`
}

func DecodePolicyUpdate(r io.Reader) (PolicyUpdate, error) {
	var req PolicyUpdate
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Revision == "" {
		return req, errors.New("策略参数无效，请刷新后重试")
	}
	return req, nil
}

func defaultPolicy() Policy {
	return Policy{Permissions: Permissions{Monitoring: true, ContainerLogs: true}}
}

func (c *Config) parsePolicy(data []byte) (Policy, error) {
	p := defaultPolicy()
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&p); err != nil || d.Decode(new(any)) != io.EOF {
		return p, errors.New("policy.yaml 格式或字段无效，请在本机检查单个 YAML 文档")
	}
	if (p.Permissions.FileRead || p.Permissions.FileWrite) && len(p.AllowedRoots) == 0 {
		return p, errors.New("策略启用文件操作时必须明确 allowed_roots")
	}
	return p, c.CheckRoots(p.AllowedRoots)
}

func (c *Config) readPolicy() (Policy, []byte, error) {
	p := defaultPolicy()
	if c.FilePath == "" {
		return p, nil, nil
	}
	path := c.LocalFile("policy.yaml")
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return p, nil, nil
	}
	if err != nil {
		return p, nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
		return p, nil, errors.New("不安全的 policy.yaml 权限，请在本机设为 0600 的普通文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return p, nil, err
	}
	defer f.Close()
	if opened, e := f.Stat(); e != nil || !os.SameFile(st, opened) {
		return p, nil, errors.New("policy.yaml 已变化，请重新读取")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return p, nil, err
	}
	if len(data) > maxConfigBytes {
		return p, nil, errors.New("policy.yaml 超过 256 KB")
	}
	p, err = c.parsePolicy(data)
	return p, data, err
}

func (c *Config) LoadPolicy() (Policy, error) {
	p, _, err := c.readPolicy()
	return p, err
}

func policyRevision(raw []byte) string {
	if raw == nil {
		return "default"
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// PolicyManager keeps the startup snapshot separate from the file being edited.
type PolicyManager struct {
	cfg        *Config
	local      bool
	active     Policy
	revision   string
	mu         sync.Mutex
	restarting bool
}

func NewPolicyManager(cfg *Config, local bool) (*PolicyManager, error) {
	p, b, err := cfg.readPolicy()
	m := &PolicyManager{cfg: cfg, local: local}
	if err == nil {
		m.active = p
		m.revision = policyRevision(b)
	}
	return m, err
}

func (m *PolicyManager) Active() Policy { return m.active }

func (m *PolicyManager) View() (PolicyView, error) {
	p, b, err := m.cfg.readPolicy()
	if err != nil {
		return PolicyView{}, err
	}
	return PolicyView{
		Path:            m.cfg.LocalFile("policy.yaml"),
		Exists:          b != nil,
		Editable:        p.AllowWebEdit && m.active.AllowWebEdit,
		TerminalEnabled: m.cfg.Terminal.IsEnabled(),
		Revision:        policyRevision(b),
		ActiveRevision:  m.revision,
		Policy:          p,
		Active:          m.active,
	}, nil
}

// Save rechecks local authorization even when the Hub already checked the UI state.
func (m *PolicyManager) Save(req PolicyUpdate) (PolicyResult, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result PolicyResult
	p, b, err := m.cfg.readPolicy()
	if err != nil {
		return result, 409, err
	}
	if !m.active.AllowWebEdit || !p.AllowWebEdit {
		return result, 403, errors.New("请在目标机 policy.yaml 顶层设置 allow_web_edit: true 并重启服务")
	}
	if m.restarting || req.Revision != policyRevision(b) {
		return result, 409, errors.New("策略已变化，请刷新后重新编辑")
	}
	if m.local {
		if req.AllowedRoots != nil {
			return result, 403, errors.New("Hub 不支持编辑授权目录")
		}
		for k := range req.Permissions {
			if k != "xray_manage" && k != "xray_firewall" {
				return result, 403, errors.New("Hub 只允许编辑 Xray 管理和防火墙权限")
			}
		}
	}
	updated, changes, err := m.cfg.patchPolicy(b, p, req)
	if err != nil {
		return result, 400, err
	}
	path := m.cfg.LocalFile("policy.yaml")
	if err = WritePrivate(path+".bak", b); err != nil {
		return result, 500, fmt.Errorf("备份策略失败: %w", err)
	}
	_, latest, err := m.cfg.readPolicy()
	if err != nil || !bytes.Equal(latest, b) {
		return result, 409, errors.New("策略已变化，请刷新后重新编辑")
	}
	if err = WritePrivate(path, updated); err != nil {
		return result, 500, fmt.Errorf("写入策略失败: %w", err)
	}
	m.restarting = true
	return PolicyResult{Revision: policyRevision(updated), Changes: changes}, 200, nil
}

// Patch the original syntax tree so untouched fields, comments and the
// local-only authorization survive a form submission.
func (c *Config) patchPolicy(b []byte, p Policy, req PolicyUpdate) ([]byte, []string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("策略格式不支持在线编辑")
	}
	root := doc.Content[0]
	var changes []string
	for name, value := range req.Permissions {
		fieldValue := p.Permissions.editableField(name)
		if fieldValue == nil || value == nil {
			return nil, nil, errors.New("权限字段或开关无效")
		}
		if *value == *fieldValue {
			continue
		}
		*fieldValue = *value
		section := policyField(root, "permissions")
		if section.Kind == 0 || section.Tag == "!!null" {
			section.Kind = yaml.MappingNode
			section.Tag = "!!map"
			section.Value = ""
		}
		if section.Kind != yaml.MappingNode {
			return nil, nil, errors.New("请在本机展开 permissions 引用")
		}
		field := policyField(section, name)
		field.Kind = yaml.ScalarNode
		field.Tag = "!!bool"
		field.Value = fmt.Sprint(*value)
		field.Style = 0
		changes = append(changes, name+"="+field.Value)
	}
	if req.AllowedRoots != nil && !slices.Equal(p.AllowedRoots, *req.AllowedRoots) {
		roots := *req.AllowedRoots
		seen := map[string]bool{}
		for _, r := range roots {
			if strings.TrimSpace(r) != r || strings.ContainsAny(r, "\r\n\x00") || slices.Contains(strings.Split(r, "/"), "..") || seen[filepath.Clean(r)] {
				return nil, nil, errors.New("授权目录包含首尾空白、换行、上级路径或重复项")
			}
			seen[filepath.Clean(r)] = true
		}
		retained := 0
		for _, r := range p.AllowedRoots {
			if seen[filepath.Clean(r)] {
				retained++
				delete(seen, filepath.Clean(r))
			}
		}
		changes = append(changes, fmt.Sprintf("allowed_roots=+%d/-%d", len(roots)-retained, len(p.AllowedRoots)-retained))
		p.AllowedRoots = roots
		field := policyField(root, "allowed_roots")
		var next yaml.Node
		if err := next.Encode(roots); err != nil {
			return nil, nil, err
		}
		previous := make(map[string]*yaml.Node)
		for _, old := range field.Content {
			if old.Kind == yaml.ScalarNode {
				previous[old.Value] = old
			}
		}
		for i, r := range roots {
			if old := previous[r]; old != nil {
				next.Content[i] = old
			}
		}
		field.Kind, field.Tag, field.Content, field.Value = next.Kind, next.Tag, next.Content, ""
	}
	if len(changes) == 0 {
		return nil, nil, errors.New("策略没有变化")
	}
	sort.Strings(changes)
	data, err := yaml.Marshal(&doc)
	if err != nil || len(data) > maxConfigBytes {
		return nil, nil, errors.New("无法生成策略或超过 256 KB")
	}
	verified, err := c.parsePolicy(data)
	if err != nil {
		return nil, nil, err
	}
	if verified.Permissions != p.Permissions || verified.AllowWebEdit != p.AllowWebEdit || !slices.Equal(verified.AllowedRoots, p.AllowedRoots) {
		return nil, nil, errors.New("策略存在关联字段，请在本机编辑")
	}
	return data, changes, nil
}

func policyField(parent *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	child := &yaml.Node{}
	parent.Content = append(parent.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, child)
	return child
}

// Explicit allowlist: future local-only permissions must not silently become editable.
func (p *Permissions) editableField(name string) *bool {
	switch name {
	case "monitoring":
		return &p.Monitoring
	case "container_logs":
		return &p.ContainerLogs
	case "file_read":
		return &p.FileRead
	case "file_write":
		return &p.FileWrite
	case "host_terminal":
		return &p.HostTerminal
	case "docker_terminal":
		return &p.DockerTerminal
	case "config_read":
		return &p.ConfigRead
	case "config_write":
		return &p.ConfigWrite
	case "self_upgrade":
		return &p.SelfUpgrade
	case "xray_control":
		return &p.XrayControl
	case "xray_manage":
		return &p.XrayManage
	case "xray_firewall":
		return &p.XrayFirewall
	case "subscription_relay":
		return &p.SubscriptionRelay
	}
	return nil
}
