package xray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const (
	Capability = "xray_manage_v1"
	Method     = "xray.manage"
	root       = "/var/lib/hostlens-xray"
	unitPath   = "/etc/systemd/system/xray.service"
)

type Request struct {
	TaskID   string   `json:"taskId"`
	Action   string   `json:"action"`
	Settings Settings `json:"settings"`
	Rotate   string   `json:"rotate"`
	Publish  bool     `json:"publish"`
	Revision string   `json:"revision"`
	Version  string   `json:"version"`
}
type Task struct {
	ID      string   `json:"id"`
	Action  string   `json:"action"`
	State   string   `json:"state"`
	Message string   `json:"message"`
	Steps   []string `json:"steps"`
}
type Info struct {
	Traffic         *Traffic `json:"traffic,omitempty"`
	SupportsTraffic bool     `json:"supportsTraffic"`
	Status          string   `json:"status"`
	Active          string   `json:"active"`
	Since           string   `json:"since"`
	Settings        Settings `json:"settings"`
	Version         string   `json:"version"`
	Revision        string   `json:"revision"`
	Firewall        string   `json:"firewall"`
	CanFirewall     bool     `json:"canFirewall"`
	Backups         int      `json:"backups"`
	Task            Task     `json:"task"`
	Logs            string   `json:"logs,omitempty"`
	Port            int      `json:"port,omitempty"`
	Pending         bool     `json:"pending,omitempty"`
}

// Client credentials only cross the authenticated Agent tunnel for share/sync.
type Result struct {
	Info     Info
	Link     string
	Instance string
}
type snapshot struct {
	Settings             Settings
	Version, Exe, Pinned string
	Rule                 rule
}
type instance struct {
	Current      snapshot
	Keys         credentials
	ID, Revision string
	Backups      []snapshot
}
type journal struct {
	Old     *instance
	Next    *instance
	Running bool
}
type record struct {
	Owner   string
	Current *instance
	Task    Task
	Pending *journal
}
type Manager struct {
	mu              sync.Mutex
	busy            bool
	live            Task
	dir, unit       string
	run             command
	target          func(context.Context, Settings) (string, error)
	health          func(context.Context, string, snapshot, credentials) error
	fetch           Fetch
	catalog         *Catalog
	firewallAllowed bool
	environment     func() error
	external        func() bool
}

func New(fetch Fetch, c *Catalog, fw bool) *Manager {
	return &Manager{environment: checkEnvironment, external: externalInstallation, dir: root, unit: unitPath, run: run, target: verifyTarget, health: probe, fetch: fetch, catalog: c, firewallAllowed: fw}
}
func (m *Manager) LockControl() bool {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return false
	}
	return true
}
func (m *Manager) UnlockControl() { m.mu.Unlock() }
func atomicWrite(path string, b []byte, mode os.FileMode) error {
	d := filepath.Dir(path)
	f, e := os.CreateTemp(d, ".hostlens-xray-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Chmod(mode)
	}
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	dir, e := os.Open(d)
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}

var conflict = errors.New("检测到外部安装或托管文件已被修改，已阻止覆盖")
var busyError = errors.New("该服务器已有 Xray 操作，请等待完成")

func (m *Manager) save(v record) error {
	b, _ := json.Marshal(v)
	if atomicWrite(m.dir+"/state.json", b, 0600) != nil {
		return errors.New("无法保存 Xray 任务状态")
	}
	return nil
}
func (m *Manager) load() (record, error) {
	var r record
	st, e := os.Lstat(m.dir)
	if os.IsNotExist(e) {
		return r, nil
	}
	if e != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 || !ownedFile(st) {
		return r, conflict
	}
	statePath := m.dir + "/state.json"
	st, e = os.Lstat(statePath)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || !ownedFile(st) {
		return r, conflict
	}
	b, e := os.ReadFile(statePath)
	if e != nil || json.Unmarshal(b, &r) != nil || r.Owner != "HostLens/v1" {
		return r, conflict
	}
	return r, nil
}
func (m *Manager) unitData(s snapshot) []byte {
	accounting := ""
	if s.Settings.Accounting {
		accounting = "IPAccounting=yes\n"
	}
	return []byte(fmt.Sprintf(`# HostLens managed Xray
[Unit]
Description=HostLens Xray
After=network-online.target
Wants=network-online.target

[Service]
%sDynamicUser=yes
User=hostlens-xray
LoadCredential=config.json:%s/config.json
ExecStart=%s/%s run -config %%d/config.json
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`, accounting, m.dir, m.dir, s.Exe))
}
func ownedFile(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Geteuid()
}
func (m *Manager) validBinary(exe string) bool {
	if !hashPattern.MatchString(exe) {
		return false
	}
	path := filepath.Join(m.dir, exe)
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || !ownedFile(st) || st.Size() > 128<<20 {
		return false
	}
	b, e := os.ReadFile(path)
	return e == nil && hash(b) == exe
}
func same(path string, want []byte) bool {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || !ownedFile(st) {
		return false
	}
	b, e := os.ReadFile(path)
	return e == nil && bytes.Equal(b, want)
}
func exists(path string) bool { _, err := os.Lstat(path); return !os.IsNotExist(err) }
func (m *Manager) check(ctx context.Context, cur *instance) (Info, error) {
	out, e := m.run(ctx, "systemctl", "show", "--property=LoadState,ActiveState,ActiveEnterTimestamp,FragmentPath,DropInPaths", "xray.service")
	if e != nil {
		return Info{}, errors.New("无法查询 systemd，请检查系统环境")
	}
	fields := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		k, v, _ := strings.Cut(line, "=")
		fields[k] = v
	}
	info := Info{SupportsTraffic: true, Status: "empty", Active: fields["ActiveState"], Since: fields["ActiveEnterTimestamp"], CanFirewall: m.firewallAllowed}
	if cur == nil {
		if fields["LoadState"] != "not-found" || exists(m.unit) || exists(m.dir+"/config.json") || m.external() || exists(m.unit+".d") {
			info.Status = "external"
		}
		return info, nil
	}
	s := cur.Current
	info.Status = "managed"
	info.Settings = s.Settings
	info.Version = s.Version
	info.Revision = cur.Revision
	info.Backups = len(cur.Backups)
	if fields["LoadState"] != "loaded" || fields["FragmentPath"] != m.unit || fields["DropInPaths"] != "" || !m.validBinary(s.Exe) || !same(m.unit, m.unitData(s)) || !same(m.dir+"/config.json", render(s.Settings, cur.Keys, s.Pinned)) {
		info.Status = "conflict"
	}
	return info, nil
}
func checkEnvironment() error {
	if runtime.GOOS != "linux" || assets[runtime.GOARCH] == "" || os.Geteuid() != 0 {
		return errors.New("需要 Linux amd64/arm64 和 root 管理权限")
	}
	var version int
	output, e := exec.Command("systemctl", "--version").Output()
	if e != nil {
		return errors.New("无法读取 systemd 版本")
	}
	if _, e = fmt.Sscanf(string(output), "systemd %d", &version); e != nil || version < 247 {
		return errors.New("托管服务需要支持 LoadCredential 的 systemd 247 或更高版本")
	}
	return nil
}
func externalInstallation() bool {
	if _, e := exec.LookPath("xray"); e == nil {
		return true
	}
	for _, p := range []string{"/usr/local/etc/xray", "/etc/xray", "/usr/local/bin/xray", "/usr/bin/xray", "/usr/local/share/xray", "/etc/systemd/system/xray@.service", "/etc/systemd/system/multi-user.target.wants/xray.service"} {
		if exists(p) {
			return true
		}
	}
	procs, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, path := range procs {
		if name, e := os.ReadFile(path); e == nil && strings.TrimSpace(string(name)) == "xray" {
			return true
		}
	}
	return false
}
func free(port int) bool {
	l, e := net.Listen("tcp", ":"+strconv.Itoa(port))
	if e != nil {
		return false
	}
	l.Close()
	return true
}
func suggest() int {
	for _, p := range []int{443, 8443, 2053, 2083, 2087, 2096} {
		if free(p) {
			return p
		}
	}
	l, e := net.Listen("tcp", ":0")
	if e != nil {
		return 0
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func (m *Manager) preflight(ctx context.Context, s Settings, old *instance) (string, error) {
	if e := m.environment(); e != nil {
		return "", e
	}
	if e := s.validate(); e != nil {
		return "", e
	}
	if (old == nil || old.Current.Settings.Port != s.Port) && !free(s.Port) {
		return "", fmt.Errorf("端口已占用，可尝试 %d", suggest())
	}
	if old != nil && old.Current.Rule.Kind != "" && (!s.Firewall || old.Current.Settings.Port != s.Port) && !m.firewallAllowed {
		return "", errors.New("变更已有端口规则需要 xray_firewall 授权")
	}
	if s.Firewall && (old == nil || !old.Current.Settings.Firewall || old.Current.Settings.Port != s.Port) {
		if !m.firewallAllowed {
			return "", errors.New("未授权 xray_firewall")
		}
		if _, e := m.prepareRule(ctx, s.Port, "probe"); e != nil {
			return "", e
		}
	}
	return m.target(ctx, s)
}

func (m *Manager) Execute(ctx context.Context, q Request) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res Result
	if m.busy {
		if q.Action == "info" || q.Action == "task" {
			res.Info = Info{Status: "busy", Task: m.live}
			return res, nil
		}
		return res, busyError
	}
	r, e := m.load()
	if e != nil {
		return res, e
	}
	if r.Task.State == "running" || r.Pending != nil {
		if err := m.environment(); err != nil {
			return res, err
		}
		if r.Pending != nil {
			if err := m.restore(ctx, *r.Pending); err != nil {
				return res, errors.New("任务中断，自动恢复失败，请检查托管文件和防火墙")
			}
			r.Pending = nil
		}
		r.Task.State = "failed"
		r.Task.Message = "上次任务中断，已恢复原状态"
		if e = m.save(r); e != nil {
			return res, e
		}
		m.clean(r.Current)
		_ = os.Remove(m.dir + "/candidate.json")
	}
	if q.Action == "task" {
		res.Info.Task = r.Task
		return res, nil
	}
	info, e := m.check(ctx, r.Current)
	if e != nil {
		return res, e
	}
	info.Task = r.Task
	res.Info = info
	if r.Current != nil {
		res.Instance = r.Current.ID

	}
	switch q.Action {
	case "info":
		if info.Status == "managed" && info.Settings.Accounting {
			data := m.readTraffic(r.Current.ID)
			if data.At != 0 {
				res.Info.Traffic = &data.Traffic
			}
		}
		return res, nil
	case "probe":
		if info.Status != "managed" || info.Active != "active" {
			return res, errors.New("需要运行中的托管服务")
		}
		if _, e = m.target(ctx, info.Settings); e != nil {
			return res, e
		}
		return res, m.health(ctx, m.dir+"/"+r.Current.Current.Exe, r.Current.Current, r.Current.Keys)
	case "suggest", "preflight":
		if info.Status != "empty" && info.Status != "managed" {
			return res, conflict
		}
		if m.firewallAllowed {
			res.Info.Firewall, _ = m.firewall(ctx)
		}
		if q.Action == "suggest" {
			res.Info.Port = suggest()
			return res, nil
		}
		_, e = m.preflight(ctx, q.Settings, r.Current)
		return res, e
	case "share", "sync":
		if info.Status == "managed" {
			res.Link = info.Settings.link(r.Current.Keys)
			return res, nil
		}
		if q.Action == "sync" && r.Current == nil && r.Task.Action == "uninstall" && r.Task.State == "success" {
			return res, nil
		}
		return res, conflict
	case "logs":
		if info.Status != "managed" && info.Status != "conflict" {
			return res, conflict
		}
		lines, err := m.run(ctx, "journalctl", "-u", "xray.service", "-n", "200", "--no-pager", "-o", "short-iso", "--truncate-newline")
		if err != nil {
			return res, errors.New("读取 Xray 服务日志失败")
		}
		res.Info.Logs = redact(lines, r.Current.Keys)
		return res, nil
	case "install":
		if info.Status != "empty" {
			return res, conflict
		}
	case "rotate", "upgrade", "rollback", "config", "uninstall":
		if info.Status != "managed" {
			return res, conflict
		}
		if q.Revision == "" || q.Revision != info.Revision {
			return res, errors.New("配置已变化，请刷新")
		}
	default:
		return res, errors.New("不支持的 Xray 操作")
	}
	if err := m.environment(); err != nil {
		return res, err
	}
	if r.Owner == "" {
		if os.Mkdir(m.dir, 0755) != nil || os.Chmod(m.dir, 0755) != nil {
			return res, errors.New("无法创建托管目录")
		}
		r.Owner = "HostLens/v1"
	}
	if q.TaskID == "" {
		q.TaskID = random(12)
	}
	r.Task = Task{ID: q.TaskID, Action: q.Action, State: "running", Message: "正在检查环境"}
	if e = m.save(r); e != nil {
		return res, e
	}
	m.busy = true
	m.live = r.Task
	res.Info.Task = r.Task
	go m.work(r, q)
	return res, nil
}
