package subhub

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// Manual node lists may be combined. Treat unbound, full Clash profiles
// like remote subscriptions so their nodes stay isolated.
func (s source) airport() bool {
	return s.Remote || (!s.Managed && s.NodeID == "" && len(s.Groups) > 0)
}

// Only enforce the new selection policy on writes. Existing all-source and
// enhanced subscriptions keep their original behaviour until explicitly edited.
func (st state) validateSelection(d DeviceInfo) error {
	if len(d.Sources) == 0 {
		return errors.New("请选择一家机场或至少一个个人节点")
	}
	if d.BaseID != "" {
		return errors.New("新订阅不支持机场配置增强，请单独选择机场或个人节点")
	}
	if len(d.Sources) > 1 {
		for _, src := range st.Sources {
			if src.airport() && slices.Contains(d.Sources, src.ID) {
				return errors.New("机场订阅只能选择一个来源，多个个人节点可以合并")
			}
		}
	}
	return nil
}

// Enhanced subscriptions retain the trusted upstream profile. Only append
// additional nodes to the explicitly selected groups.
func (d DeviceInfo) enhance(sources []source) (Subscription, error) {
	base, err := (DeviceInfo{Sources: []string{d.BaseID}}).originalSource(sources)
	if err != nil || !base.Enabled {
		return Subscription{}, ErrEmpty
	}
	doc, err := document(base.Body)
	if err != nil || len(values(doc["proxies"])) == 0 || len(values(doc["rules"])) == 0 {
		return Subscription{}, errors.New("增强模式需要带节点、策略组及分流规则的 Clash YAML")
	}
	used := map[string]bool{"DIRECT": true, "REJECT": true}
	nodes := values(doc["proxies"])
	for _, v := range nodes {
		used[field(object(v), "name")] = true
	}
	groups := map[string]proxy{}
	for _, v := range values(doc["proxy-groups"]) {
		g := object(v)
		name := field(g, "name")
		used[name] = true
		groups[name] = g
	}
	if len(d.Targets) == 0 || len(d.Targets) > 128 {
		return Subscription{}, errors.New("请选择要追加节点的策略组")
	}
	var extra []any
	for _, p := range aggregate(sources, d.Sources) {
		name := field(p, "name")
		if used[name] {
			return Subscription{}, errors.New("追加的节点与原配置重名")
		}
		extra = append(extra, name)
		nodes = append(nodes, p)
	}
	if len(extra) == 0 {
		return Subscription{}, ErrEmpty
	}
	doc["proxies"] = nodes
	if d.ExtraGroup != "" {
		if !validName(d.ExtraGroup) || used[d.ExtraGroup] || strings.Contains(d.ExtraGroup, ",") {
			return Subscription{}, errors.New("新增策略组名称无效或已存在")
		}
		doc["proxy-groups"] = append(values(doc["proxy-groups"]), proxy{"name": d.ExtraGroup, "type": "select", "proxies": extra})
		used[d.ExtraGroup] = true
		extra = []any{d.ExtraGroup}
	}
	seen := map[string]bool{}
	for _, name := range d.Targets {
		if seen[name] {
			continue
		}
		seen[name] = true
		g := groups[name]
		if g == nil {
			return Subscription{}, fmt.Errorf("原配置缺少策略组「%s」", name)
		}
		g["proxies"] = append(values(g["proxies"]), extra...)
	}
	if strings.TrimSpace(d.ExtraRules) != "" {
		var rules []any
		for _, line := range strings.Split(d.ExtraRules, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.Split(line, ",")
			if parts[len(parts)-1] == "no-resolve" {
				parts = parts[:len(parts)-1]
			}
			if len(parts) < 3 || !used[parts[len(parts)-1]] {
				return Subscription{}, errors.New("追加规则需要匹配条件和原配置中的目标")
			}
			rules = append(rules, line)
		}
		doc["rules"] = append(rules, values(doc["rules"])...)
	}
	b, e := encodeProfile(doc)
	return Subscription{Body: b, UserInfo: base.UserInfo}, e
}

func (st state) render(d DeviceInfo) (Subscription, error) {
	if d.BaseID != "" {
		return d.enhance(st.Sources)
	}
	if d.TemplateID == "" {
		return d.render(st.Sources)
	}
	t, e := st.template(d.TemplateID)
	if e != nil {
		return Subscription{}, e
	}
	return renderYAML(st.Sources, d.Sources, t.YAML)
}
func renderYAML(sources []source, ids []string, raw string) (Subscription, error) {
	doc, e := readTemplate(raw)
	if e != nil {
		return Subscription{}, e
	}
	origin := map[string]SourceInfo{}
	nodes := collect(sources, ids, origin)
	if len(nodes) == 0 {
		return Subscription{}, ErrEmpty
	}
	return applyTemplate(doc, nodes, origin)
}
func (st state) validateDevice(d DeviceInfo) error {
	if len(d.ExtraRules) > 64<<10 || d.BaseID == "" && (d.ExtraRules != "" || d.ExtraGroup != "" || len(d.Targets) != 0) {
		return errors.New("增强参数无效")
	}
	if (d.Original || d.Provider) && (d.BaseID != "" || d.TemplateID != "") || d.BaseID != "" && (d.TemplateID != "" || len(d.Sources) == 0 || slices.Contains(d.Sources, d.BaseID)) {
		return errors.New("订阅格式与模板或来源不兼容")
	}
	if d.Original {
		_, err := d.originalSource(st.Sources)
		return err
	}
	for _, id := range d.Sources {
		if !slices.ContainsFunc(st.Sources, func(v source) bool { return v.ID == id }) {
			return errors.New("所选来源不存在")
		}
	}
	return nil
}

func (s *Service) Preview(d DeviceInfo, raw string) (string, error) {
	s.mu.RLock()
	st := s.data
	s.mu.RUnlock()
	var sub Subscription
	var err error
	if raw != "" {
		sub, err = renderYAML(st.Sources, d.Sources, raw)
	} else {
		if err = st.validateDevice(d); err == nil {
			sub, err = st.render(d)
		}
	}
	return string(sub.Body), err
}
func (s *Service) Original(id string) (string, error) {
	src, e := s.get(id)
	if e != nil || len(src.Body) == 0 {
		return "", ErrMissing
	}
	return string(src.Body), nil
}

type Pull struct {
	At     int64  `json:"at"`
	Config string `json:"config"`
}

func (sub Subscription) signature() string {
	h := sha256.New()
	h.Write(sub.Body)
	h.Write([]byte{0})
	h.Write([]byte(sub.UserInfo))
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Keep frequent, bounded access metadata separate from the credential store.
// Use a derived key so rotated links cannot inherit an old access history.
func pullKey(d device) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(d.Token))) }
func (s *Service) recordPull(d device, sub Subscription) {
	p := Pull{time.Now().Unix(), sub.signature()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.data.Devices, func(v device) bool { return v.Token == d.Token }) {
		return
	}
	key := pullKey(d)
	old := s.pulls[key]
	if len(old) > 0 && old[0] == p {
		return
	}
	s.pulls[key] = append([]Pull{p}, old[:min(19, len(old))]...)
	s.savePulls()
}
func (s *Service) savePulls() {
	b, _ := json.Marshal(s.pulls)
	path := s.path + ".pulls"
	if os.WriteFile(path+".tmp", b, 0600) != nil || os.Rename(path+".tmp", path) != nil {
		// A failed telemetry write should not interrupt a subscription download.
		return
	}
}

func groupNames(body []byte) []string {
	if len(body) == 0 {
		return nil
	}
	doc, e := document(body)
	if e != nil {
		return nil
	}
	var names []string
	for _, v := range values(doc["proxy-groups"]) {
		if name := field(object(v), "name"); validName(name) {
			names = append(names, name)
		}
	}
	return names
}

func (s *Service) Pause(id string, paused bool) error {
	return s.change(func(st *state) error {
		for i, d := range st.Devices {
			if d.ID == id {
				st.Devices[i].Paused = paused
				return nil
			}
		}
		return ErrMissing
	})
}
