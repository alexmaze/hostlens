package subhub

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"hostlens/internal/dns"
)

type SourceInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Remote      bool   `json:"remote"`
	NodeID      string `json:"nodeId"`
	FetchNodeID string `json:"fetchNodeId"`
	Enabled     bool   `json:"enabled"`
	Updated     int64  `json:"updated"`
	Error       string `json:"error,omitempty"`
	Skipped     int    `json:"skipped"`
	Managed     bool   `json:"managed,omitempty"`
	Removed     bool   `json:"removed,omitempty"`
}

// Subscription keeps the response body and usage metadata from one successful
// fetch together. Preserve the Original field name in encrypted v0.7.4 stores.
type Subscription struct {
	Body     []byte `json:"Original,omitempty"`
	UserInfo string `json:",omitempty"`
}

type source struct {
	SourceInfo
	Subscription
	URL      string
	Nodes    []proxy
	Revision uint64
	Instance string
}
type DeviceInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Sources  []string `json:"sources"`
	Provider bool     `json:"provider"`
	Original bool     `json:"original"`
}
type device struct {
	DeviceInfo
	Token string
}
type state struct {
	Tasks   map[string]ManagedTask
	Sources []source
	Devices []device
}

type Service struct {
	mu       sync.RWMutex
	data     state
	path     string
	box      *dns.SecretBox
	relay    RelayDial
	download func(context.Context, string) (Subscription, error)
	lastUsed map[string]int64
}

const aad = "hostlens/subhub/1"

var ErrMissing = errors.New("记录不存在")
var ErrEmpty = errors.New("没有启用的节点")
var errSave = errors.New("无法保存订阅，请检查数据目录")

func New(dataDir string) (*Service, error) {
	return NewWithRelay(dataDir, nil)
}

func NewWithRelay(dataDir string, relay RelayDial) (*Service, error) {
	dir := filepath.Join(dataDir, "subhub")
	box, err := dns.LoadFileSecretBox(dir)
	if err != nil {
		return nil, err
	}
	s := &Service{box: box, relay: relay, path: filepath.Join(dir, "store.json"), download: fetch, lastUsed: make(map[string]int64)}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var sealed dns.SealedSecret
	if err = json.Unmarshal(b, &sealed); err != nil {
		return nil, err
	}
	raw, err := box.Decrypt(sealed, aad)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &s.data); err != nil {
		return nil, err
	}
	return s, nil
}

// Source nodes and device filters are immutable once published. Commit the
// replacement slices only after the encrypted snapshot is safely on disk.
func (s *Service) change(fn func(*state) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := state{Sources: slices.Clone(s.data.Sources), Devices: slices.Clone(s.data.Devices), Tasks: maps.Clone(s.data.Tasks)}
	if err := fn(&next); err != nil {
		return err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return errSave
	}
	if len(raw) > 32<<20 {
		return errors.New("订阅数据超过 32 MiB")
	}
	sealed, err := s.box.Encrypt(string(raw), aad)
	if err != nil {
		return errSave
	}
	b, err := json.Marshal(sealed)
	if err != nil {
		return errSave
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".pending-*")
	if err != nil {
		return errSave
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Rename(f.Name(), s.path) != nil {
		return errSave
	}
	s.data = next
	return nil
}

func token(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

type ProxyInfo struct {
	Name string `json:"name"`
	Type string `json:"type"`
}
type SourceView struct {
	SourceInfo
	Nodes       []ProxyInfo `json:"nodes"`
	HasOriginal bool        `json:"hasOriginal"`
}
type DeviceView struct {
	DeviceInfo
	LastUsed int64 `json:"lastUsed"`
	Count    int   `json:"count"`
}
type View struct {
	Sources []SourceView `json:"sources"`
	Devices []DeviceView `json:"devices"`
	Count   int          `json:"count"`
}

func (s *Service) View() View {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := View{Sources: []SourceView{}, Devices: []DeviceView{}, Count: len(aggregate(s.data.Sources, nil))}
	for _, src := range s.data.Sources {
		sv := SourceView{SourceInfo: src.SourceInfo, Nodes: []ProxyInfo{}, HasOriginal: len(src.Body) > 0}
		for _, p := range src.Nodes {
			sv.Nodes = append(sv.Nodes, ProxyInfo{field(p, "name"), field(p, "type")})
		}
		v.Sources = append(v.Sources, sv)
	}
	for _, d := range s.data.Devices {
		count := v.Count
		if d.Original {
			count = 0
			if src, err := d.originalSource(s.data.Sources); err == nil && src.Enabled {
				count = len(src.Nodes)
			}
		} else if len(d.Sources) > 0 {
			count = len(aggregate(s.data.Sources, d.Sources))
		}
		v.Devices = append(v.Devices, DeviceView{d.DeviceInfo, s.lastUsed[d.ID], count})
	}
	return v
}

func (s *Service) get(id string) (source, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, v := range s.data.Sources {
		if v.ID == id {
			return v, nil
		}
	}
	return source{}, ErrMissing
}

type SourceInput struct {
	Name        string  `json:"name"`
	NodeID      string  `json:"nodeId"`
	FetchNodeID *string `json:"fetchNodeId"`
	Content     string  `json:"content"`
	Enabled     bool    `json:"enabled"`
}

func validName(n string) bool { return n != "" && len(n) <= 120 && !strings.ContainsAny(n, "\r\n\x00") }

func (s *Service) SaveSource(ctx context.Context, id string, in SourceInput) (err error) {
	stage := "validate"
	defer func() {
		if err != nil {
			log.Printf("[subhub] operation=import stage=%s result=failed", stage)
		} else {
			log.Print("[subhub] operation=import result=ok")
		}
	}()
	in.Name = strings.TrimSpace(in.Name)
	if !validName(in.Name) {
		return errors.New("请填写有效的来源名称")
	}
	src := source{SourceInfo: SourceInfo{ID: token(12)}}
	if id != "" {
		old, err := s.get(id)
		if err != nil {
			return err
		}
		if old.Managed && (old.Removed || in.Content != "" || in.FetchNodeID != nil || old.Name != in.Name || old.NodeID != in.NodeID) {
			return errors.New("托管来源仅可在 Xray 服务中修改")
		}
		src = old
	}
	src.Name, src.NodeID, src.Enabled = in.Name, in.NodeID, in.Enabled
	raw := strings.TrimSpace(in.Content)
	// A missing field (including old clients and pause/resume) preserves
	// the current route. An explicit empty value selects Hub direct.
	if in.FetchNodeID != nil {
		src.FetchNodeID = *in.FetchNodeID
	}
	// Metadata edits never contact the provider, including a change of exit.
	reload := raw != "" && raw != src.URL
	if reload {
		src.Remote = strings.HasPrefix(raw, "https://")
		src.URL = ""
		content := Subscription{Body: []byte(in.Content)}
		if !src.Remote && in.FetchNodeID == nil {
			src.FetchNodeID = ""
		}
		if src.Remote && src.NodeID != "" {
			return errors.New("远程订阅请选择拉取服务器，不能关联 Xray 服务")
		}
		if src.Remote {
			src.URL = raw
			stage = "fetch"
			content, err = s.fetchSource(ctx, raw, src.FetchNodeID)
			if err != nil {
				return err
			}
		}
		stage = "parse"
		nodes, skipped, err := parse(string(content.Body))
		if err != nil {
			return err
		}
		src.Subscription = content
		src.Nodes, src.Skipped, src.Error = nodes, skipped, ""
		src.Updated = time.Now().Unix()
		src.Revision++
	}
	if !src.Remote && src.FetchNodeID != "" {
		return errors.New("仅 HTTPS 订阅地址支持选择拉取服务器")
	}
	if len(src.Nodes) == 0 {
		return errors.New("请提供订阅地址或节点")
	}
	stage = "validate_or_save"
	return s.change(func(st *state) error {
		for _, pending := range st.Tasks {
			if pending.Name == src.Name && !src.Managed {
				return errors.New("Xray 任务正在使用此来源名称")
			}
		}
		index := -1
		for i, v := range st.Sources {
			if v.ID != id && v.Name == src.Name {
				return errors.New("来源名称已存在")
			}
			if v.ID == id {
				if v.Managed && (v.Removed || v.Revision != src.Revision) {
					return errors.New("托管来源仅可在 Xray 服务中修改")
				}
				index = i
				if reload && v.Revision+1 != src.Revision {
					return errors.New("来源已更新，请刷新后重试")
				}
				if !reload {
					if in.FetchNodeID != nil && v.FetchNodeID != *in.FetchNodeID {
						v.FetchNodeID = *in.FetchNodeID
						v.Error = ""
						v.Revision++ // Reject any pending refresh from the old exit.
					}
					v.Name, v.NodeID, v.Enabled = src.Name, src.NodeID, src.Enabled
					src = v
				}
			}
		}
		if src.NodeID != "" && (src.Remote || slices.ContainsFunc(src.Nodes, func(p proxy) bool { return field(p, "type") != "vless" })) {
			return errors.New("服务器仅能关联手动导入的 VLESS 节点")
		}
		if id == "" {
			st.Sources = append(st.Sources, src)
		} else if index >= 0 {
			st.Sources[index] = src
		} else {
			return ErrMissing
		}
		return nil
	})
}

func (s *Service) Refresh(ctx context.Context, id string) error {
	src, err := s.get(id)
	if err != nil {
		return err
	}
	if !src.Remote {
		return errors.New("仅支持刷新远程订阅")
	}
	content, loadErr := s.fetchSource(ctx, src.URL, src.FetchNodeID)
	var nodes []proxy
	var skipped int
	if loadErr == nil {
		nodes, skipped, loadErr = parse(string(content.Body))
		if loadErr != nil {
			log.Print("[subhub] operation=refresh stage=parse result=failed")
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	err = s.change(func(st *state) error {
		for i := range st.Sources {
			v := &st.Sources[i]
			if v.ID != id || src.URL != v.URL || v.Revision != src.Revision {
				continue
			}
			if loadErr != nil {
				v.Error = loadErr.Error()
				return nil
			}
			v.Revision++
			v.Subscription = content
			v.Nodes, v.Skipped, v.Error, v.Updated = nodes, skipped, "", time.Now().Unix()
			return nil
		}
		return errors.New("来源已变更")
	})
	if err != nil {
		return err
	}
	return loadErr
}

func (s *Service) Remove(id string, isDevice bool) error {
	return s.change(func(st *state) error {
		if isDevice {
			for i, v := range st.Devices {
				if v.ID == id {
					st.Devices = slices.Delete(st.Devices, i, i+1)
					delete(s.lastUsed, id)
					return nil
				}
			}
		} else {
			for _, d := range st.Devices {
				if slices.Contains(d.Sources, id) {
					return fmt.Errorf("请先在设备「%s」中取消选择该来源", d.Name)
				}
			}
			for i, v := range st.Sources {
				if v.ID == id {
					if v.Managed && !v.Removed {
						return errors.New("请先卸载托管 Xray")
					}
					st.Sources = slices.Delete(st.Sources, i, i+1)
					return nil
				}
			}
		}
		return ErrMissing
	})
}

func (d DeviceInfo) originalSource(sources []source) (source, error) {
	if d.Provider || len(d.Sources) != 1 {
		return source{}, errors.New("原样分发只能选择一个来源，不能同时选择仅节点")
	}
	for _, src := range sources {
		if src.ID != d.Sources[0] {
			continue
		}
		if src.Managed {
			return source{}, errors.New("托管来源不支持原样分发")
		}
		if len(src.Body) == 0 {
			if src.Remote {
				return source{}, errors.New("尚未保存订阅原文，请先手动更新该来源")
			}
			return source{}, errors.New("尚未保存订阅原文，请编辑来源并重新粘贴内容")
		}
		return src, nil
	}
	return source{}, errors.New("所选来源不存在")
}

func (s *Service) SaveDevice(d DeviceInfo) (string, error) {
	d.Name = strings.TrimSpace(d.Name)
	if !validName(d.Name) {
		return "", errors.New("请填写有效的设备名称")
	}
	err := s.change(func(st *state) error {
		if d.Original {
			if _, err := d.originalSource(st.Sources); err != nil {
				return err
			}
		} else {
			for _, id := range d.Sources {
				if !slices.ContainsFunc(st.Sources, func(v source) bool { return v.ID == id }) {
					return errors.New("所选来源不存在")
				}
			}
		}
		if len(d.Sources) == 0 {
			d.Sources = []string{}
		}
		for _, v := range st.Devices {
			if v.ID != d.ID && v.Name == d.Name {
				return errors.New("设备名称已存在")
			}
		}
		if d.ID == "" {
			d.ID = token(12)
			st.Devices = append(st.Devices, device{d, token(32)})
			return nil
		}
		for i, v := range st.Devices {
			if v.ID == d.ID {
				st.Devices[i].DeviceInfo = d
				return nil
			}
		}
		return ErrMissing
	})
	return d.ID, err
}

func (s *Service) Link(id string, rotate bool) (string, error) {
	if rotate {
		err := s.change(func(st *state) error {
			for i, d := range st.Devices {
				if d.ID == id {
					st.Devices[i].Token = token(32)
					delete(s.lastUsed, id)
					return nil
				}
			}
			return ErrMissing
		})
		if err != nil {
			return "", err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, d := range s.data.Devices {
		if d.ID == id {
			return "/sub/" + d.Token, nil
		}
	}
	return "", ErrMissing
}

func (d DeviceInfo) render(sources []source) (Subscription, error) {
	if d.Original {
		src, err := d.originalSource(sources)
		if err != nil || !src.Enabled {
			return Subscription{}, ErrEmpty
		}
		src.Body = slices.Clone(src.Body)
		return src.Subscription, nil
	}
	nodes := aggregate(sources, d.Sources)
	if len(nodes) == 0 {
		return Subscription{}, ErrEmpty
	}
	body, err := profile(nodes, d.Provider)
	return Subscription{Body: body}, err
}

func (s *Service) Download(key string) (Subscription, error) {
	s.mu.RLock()
	snapshot := s.data
	s.mu.RUnlock()
	for _, d := range snapshot.Devices {
		if subtle.ConstantTimeCompare([]byte(d.Token), []byte(key)) != 1 {
			continue
		}
		sub, err := d.render(snapshot.Sources)
		if err != nil {
			return Subscription{}, err
		}
		s.mu.Lock()
		s.lastUsed[d.ID] = time.Now().Unix()
		s.mu.Unlock()
		return sub, nil
	}
	return Subscription{}, ErrMissing
}
