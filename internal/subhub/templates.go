package subhub

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type TemplateInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Builtin  bool   `json:"builtin,omitempty"`
	Revision int    `json:"revision"`
	Updated  int64  `json:"updated"`
}
type Version struct {
	TemplateInfo
	YAML string `json:"yaml"`
}
type Template struct {
	Version
	History []Version `json:"history,omitempty"`
}

var builtins = presets()

func presets() []Template {
	var out []Template
	for i, id := range []string{"basic", "smart", "priority"} {
		doc := profileDocument(nil, false)
		delete(doc, "proxies")
		groups := doc["proxy-groups"].([]proxy)
		for _, g := range groups {
			g["x-nodes"] = "all"
		}
		if id == "priority" {
			groups[1]["type"] = "fallback"
			groups[1]["x-nodes"] = "self-first"
			delete(groups[1], "tolerance")
			groups[1]["name"] = "自建优先"
			groups[0]["proxies"] = []string{"自建优先"}
		}
		if id == "smart" {
			sets := proxy{}
			rules := doc["rules"].([]string)
			rules = rules[:len(rules)-1]
			for _, key := range []string{"openai", "anthropic", "github", "youtube", "google", "telegram", "cn"} {
				sets[key] = proxy{"type": "http", "behavior": "domain", "format": "mrs", "interval": 86400, "url": "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/" + key + ".mrs"}
				target := "节点选择"
				if key == "cn" {
					target = "DIRECT"
				}
				rules = append(rules, "RULE-SET,"+key+","+target)
			}
			doc["rule-providers"] = sets
			doc["rules"] = append(rules, "GEOIP,CN,DIRECT,no-resolve", "MATCH,节点选择")
		}
		b, _ := encodeProfile(doc)
		out = append(out, Template{Version: Version{TemplateInfo: TemplateInfo{ID: id, Name: []string{"基础配置", "智能分流", "自建优先"}[i], Builtin: true, Revision: 1}, YAML: string(b)}})
	}
	return out
}
func (st state) template(id string) (Template, error) {
	for _, list := range [][]Template{builtins, st.Templates} {
		for _, t := range list {
			if t.ID == id {
				return t, nil
			}
		}
	}
	return Template{}, ErrMissing
}
func (s *Service) Template(id string) (Template, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.template(id)
}
func (s *Service) SaveTemplate(id string, in Version) (string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !validName(in.Name) {
		return "", errors.New("请填写有效的模板名称")
	}
	if _, err := readTemplate(in.YAML); err != nil {
		return "", err
	}
	err := s.change(func(st *state) error {
		t := Template{Version: Version{TemplateInfo: TemplateInfo{ID: id, Name: in.Name, Updated: time.Now().Unix(), Revision: 1}, YAML: in.YAML}}
		for _, list := range [][]Template{builtins, st.Templates} {
			for _, v := range list {
				if v.Name == t.Name && v.ID != id {
					return errors.New("模板名称已存在")
				}
			}
		}
		if id == "" {
			t.ID = token(12)
			id = t.ID
			st.Templates = append(st.Templates, t)
			return nil
		}
		for i, old := range st.Templates {
			if old.ID != id {
				continue
			}
			if old.Revision != in.Revision {
				return errors.New("模板已更新，请重新打开编辑器")
			}
			t.Revision = old.Revision + 1
			t.History = append([]Version{old.Version}, old.History[:min(4, len(old.History))]...)
			st.Templates[i] = t
			for _, d := range st.Devices {
				if d.TemplateID == id && len(aggregate(st.Sources, d.Sources)) > 0 {
					if _, err := st.render(d.DeviceInfo); err != nil {
						return fmt.Errorf("设备「%s」无法应用模板，%w", d.Name, err)
					}
				}
			}
			return nil
		}
		return ErrMissing
	})
	return id, err
}
func (s *Service) RemoveTemplate(id string) error {
	return s.change(func(st *state) error {
		for _, d := range st.Devices {
			if d.TemplateID == id {
				return fmt.Errorf("设备「%s」仍在使用此模板", d.Name)
			}
		}
		for i, t := range st.Templates {
			if t.ID == id {
				st.Templates = slices.Delete(st.Templates, i, i+1)
				return nil
			}
		}
		return ErrMissing
	})
}

func document(raw []byte) (proxy, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc proxy
	if dec.Decode(&doc) != nil || doc == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("请提供单份有效的 YAML 配置")
	}
	return doc, nil
}
func values(v any) []any { a, _ := v.([]any); return a }
func object(v any) proxy { m, _ := v.(proxy); return m }
func readTemplate(raw string) (proxy, error) {
	if len(raw) > 256<<10 {
		return nil, errors.New("模板不能超过 256 KiB")
	}
	doc, err := document([]byte(raw))
	if err != nil {
		return nil, err
	}
	if _, ok := doc["proxies"]; ok || doc["proxy-providers"] != nil {
		return nil, errors.New("模板不能包含固定节点或节点提供者，请在设备中选择订阅来源")
	}
	if v, ok := doc["mixed-port"]; ok {
		if port, ok := v.(int); !ok || port < 1 || port > 65535 {
			return nil, errors.New("mixed-port 必须是 1 到 65535 的整数")
		}
	}
	if raw, ok := doc["dns"]; ok {
		dns := object(raw)
		if dns == nil {
			return nil, errors.New("DNS 配置无效")
		}
		if dns["enable"] == true && len(values(dns["nameserver"])) == 0 {
			return nil, errors.New("启用 DNS 时需要配置默认 DNS 地址")
		}
	}
	groups := values(doc["proxy-groups"])
	if len(groups) == 0 || len(groups) > 64 {
		return nil, errors.New("需要 1–64 个策略组")
	}
	known := map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true}
	refs := map[string][]string{}
	for _, v := range groups {
		g := object(v)
		name := field(g, "name")
		if !validName(name) || known[name] || strings.Contains(name, ",") || !slices.Contains([]string{"select", "fallback", "url-test", "load-balance"}, field(g, "type")) {
			return nil, errors.New("策略组名称重复、无效或类型不受支持")
		}
		known[name] = true
		for _, k := range []string{"x-nodes", "x-include", "x-exclude"} {
			if val, ok := g[k]; ok {
				if _, ok := val.(string); !ok {
					return nil, errors.New("节点来源和匹配表达式需为字符串")
				}
			}
		}
		if g["proxies"] != nil && values(g["proxies"]) == nil {
			return nil, errors.New("策略组成员需为列表")
		}
		scope := field(g, "x-nodes")
		if !slices.Contains([]string{"", "none", "all", "self", "remote", "self-first"}, scope) && !strings.HasPrefix(scope, "source:") {
			return nil, errors.New("无效的节点来源")
		}
		for _, k := range []string{"x-include", "x-exclude"} {
			if _, err := regexp.Compile(field(g, k)); err != nil {
				return nil, errors.New("节点匹配正则表达式无效")
			}
		}
		for _, r := range values(g["proxies"]) {
			nameRef, _ := r.(string)
			refs[name] = append(refs[name], nameRef)
		}
		if scope == "none" && len(refs[name]) == 0 {
			return nil, errors.New("不匹配节点的策略组需要选择成员")
		}
	}
	visited := map[string]bool{}
	var valid func(string) bool
	valid = func(name string) bool {
		if !known[name] {
			return false
		}
		if ok, seen := visited[name]; seen {
			return ok
		}
		visited[name] = false
		for _, ref := range refs[name] {
			if !valid(ref) {
				return false
			}
		}
		visited[name] = true
		return true
	}
	for name := range refs {
		if !valid(name) {
			return nil, errors.New("策略组引用不存在或存在循环")
		}
	}
	sets := object(doc["rule-providers"])
	if doc["rule-providers"] != nil && sets == nil {
		return nil, errors.New("规则集格式错误")
	}
	for key, v := range sets {
		p := object(v)
		u, e := url.Parse(field(p, "url"))
		behavior, format := field(p, "behavior"), field(p, "format")
		if !validName(key) || strings.Contains(key, ",") || field(p, "type") != "http" || e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !slices.Contains([]string{"domain", "ipcidr", "classical"}, behavior) || !slices.Contains([]string{"", "mrs", "text", "yaml"}, format) || format == "mrs" && behavior == "classical" {
			return nil, errors.New("请检查规则集 HTTPS 地址、格式和匹配类型")
		}
		if interval, ok := p["interval"].(int); !ok || interval < 60 {
			return nil, errors.New("规则集更新周期至少 60 秒")
		}
	}
	rules := values(doc["rules"])
	if len(rules) == 0 {
		return nil, errors.New("需要分流规则和最后的 MATCH 规则")
	}
	for i, v := range rules {
		line, _ := v.(string)
		parts := strings.Split(line, ",")
		if parts[len(parts)-1] == "no-resolve" {
			parts = parts[:len(parts)-1]
		}
		if len(parts) < 2 || parts[0] == "" || parts[0] == "MATCH" && len(parts) != 2 || (parts[0] == "MATCH") != (i == len(rules)-1) || parts[0] != "MATCH" && len(parts) < 3 || !known[parts[len(parts)-1]] || parts[0] == "RULE-SET" && sets[parts[1]] == nil {
			return nil, fmt.Errorf("第 %d 条分流规则无效，请检查目标、规则集及结尾 MATCH", i+1)
		}
	}
	return doc, nil
}

func applyTemplate(doc proxy, nodes []proxy, origin map[string]SourceInfo) (Subscription, error) {
	doc["proxies"] = nodes
	for _, v := range values(doc["proxy-groups"]) {
		g := object(v)
		scope := field(g, "x-nodes")
		inc, _ := regexp.Compile(field(g, "x-include"))
		exc, _ := regexp.Compile(field(g, "x-exclude"))
		members := values(g["proxies"])
		var other []any
		for _, n := range nodes {
			name := field(n, "name")
			if name == field(g, "name") {
				return Subscription{}, errors.New("节点与策略组重名")
			}
			src := origin[name]
			self := src.Managed || src.NodeID != ""
			if scope == "none" || scope == "self" && !self || scope == "remote" && !src.Remote || strings.HasPrefix(scope, "source:") && scope != "source:"+src.ID || !inc.MatchString(name) || exc.String() != "" && exc.MatchString(name) {
				continue
			}
			if scope == "self-first" && !self {
				other = append(other, name)
			} else {
				members = append(members, name)
			}
		}
		members = append(members, other...)
		if len(members) == 0 {
			return Subscription{}, fmt.Errorf("策略组「%s」没有可用成员", field(g, "name"))
		}
		g["proxies"] = members
		for _, key := range []string{"x-nodes", "x-include", "x-exclude"} {
			delete(g, key)
		}
	}
	b, err := encodeProfile(doc)
	return Subscription{Body: b}, err
}
