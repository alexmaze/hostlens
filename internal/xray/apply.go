package xray

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

func (m *Manager) work(r record, q Request) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	progress := func(msg string) {
		r.Task.Message = msg
		r.Task.Steps = append(slices.Clone(r.Task.Steps), msg)
		m.mu.Lock()
		m.live = r.Task
		m.mu.Unlock()
	}
	err := m.apply(ctx, &r, q, progress)
	if err != nil {
		r.Task.Message = err.Error()
		if r.Pending != nil {
			cause := r.Task.Message
			progress("正在回滚")
			recovery, stop := context.WithTimeout(context.Background(), 2*time.Minute)
			if e := m.restore(recovery, *r.Pending); e != nil {
				r.Task.Message = cause + "，恢复失败，请检查服务和防火墙"
			} else {
				r.Current = r.Pending.Old
				r.Pending = nil
				r.Task.Message = cause + "，已恢复原状态"
			}
			stop()
		}
		r.Task.State = "failed"
	} else {
		r.Task.State = "success"
		r.Task.Message = "操作完成"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.save(r) == nil && r.Pending == nil {
		m.clean(r.Current)
		if r.Current == nil {
			_ = os.Remove(m.dir + "/traffic.json")
		}
	}
	m.busy = false
}

func (m *Manager) clean(cur *instance) {
	keep := map[string]bool{}
	if cur != nil {
		keep[cur.Current.Exe] = true
		for _, v := range cur.Backups {
			keep[v.Exe] = true
		}
	}
	files, _ := os.ReadDir(m.dir)
	for _, f := range files {
		if !keep[f.Name()] && m.validBinary(f.Name()) {
			_ = os.Remove(filepath.Join(m.dir, f.Name()))
		}
	}
}
func (m *Manager) apply(ctx context.Context, r *record, q Request, step func(string)) error {
	old := r.Current
	var next instance
	if old != nil {
		next = *old
	} else {
		next.ID = random(12)

	}
	next.Revision = random(12)
	n := &next.Current
	step("检查部署环境")
	if q.Action == "uninstall" {
		return m.commit(ctx, r, nil, step)
	}
	switch q.Action {
	case "rollback":
		if len(next.Backups) == 0 {
			return errors.New("没有可用备份")
		}
		*n = next.Backups[0]
		n.Rule = rule{}
	case "install", "config":
		n.Settings = q.Settings
	case "rotate":
		if e := next.Keys.rotate(q.Rotate); e != nil {
			return e
		}
	}
	if q.Action == "install" || q.Action == "config" || q.Action == "rollback" {
		addr, e := m.preflight(ctx, n.Settings, old)
		if e != nil {
			return e
		}
		if old == nil || old.Current.Settings.Target != n.Settings.Target || old.Current.Settings.SNI != n.Settings.SNI || q.Action == "rollback" || old.Current.Settings == n.Settings {
			n.Pinned = addr
		}
	}
	if q.Action == "install" || q.Action == "upgrade" {
		step("检查官方稳定版")
		if q.Action == "upgrade" && q.Version == LegacyVersion {
			return errors.New("请通过回滚恢复旧版本")
		}
		release, e := m.catalog.Resolve(ctx, runtime.GOARCH, q.Version)
		if e != nil {
			return e
		}
		if q.Version != "" && q.Version != release.Version {
			return errors.New("官方版本已更新，请重新检查")
		}
		if old != nil && release.Version == n.Version {
			return errors.New("已是当前稳定版")
		}
		step("下载并校验 Xray")
		b, e := m.fetch(ctx, release)
		if e != nil {
			return e
		}
		exe, e := extract(b, release)
		if e != nil {
			return e
		}
		n.Exe = hash(exe)
		n.Version = release.Version
		if exists(m.dir+"/"+n.Exe) && !m.validBinary(n.Exe) {
			return conflict
		}
		if atomicWrite(m.dir+"/"+n.Exe, exe, 0755) != nil {
			return errors.New("写入 Xray 程序失败")
		}
	}
	if old == nil {
		step("生成节点凭据")
		if e := next.Keys.rotate("all"); e != nil {
			return e
		}
	} else {
		if q.Action != "rotate" {
			prev := old.Current
			prev.Rule = rule{}
			next.Backups = append([]snapshot{prev}, old.Backups...)
			next.Backups = next.Backups[:min(3, len(next.Backups))]
		}
	}
	step("验证 Xray 配置")
	if err := m.test(ctx, next); err != nil {
		return err
	}
	n.Rule = rule{}
	if n.Settings.Firewall {
		if old != nil && old.Current.Settings.Firewall && old.Current.Settings.Port == n.Settings.Port {
			n.Rule = old.Current.Rule
		} else {
			if !m.firewallAllowed {
				return errors.New("未授权防火墙管理")
			}
			v, e := m.prepareRule(ctx, n.Settings.Port, next.ID)
			if e != nil {
				return e
			}
			n.Rule = v
		}
	}
	return m.commit(ctx, r, &next, step)
}
func (m *Manager) test(ctx context.Context, i instance) error {
	s := i.Current
	path := m.dir + "/" + s.Exe
	if !m.validBinary(s.Exe) {
		return errors.New("Xray 二进制校验失败")
	}
	tmp := m.dir + "/candidate.json"
	if atomicWrite(tmp, render(s.Settings, i.Keys, s.Pinned), 0600) != nil {
		return errors.New("写入候选配置失败")
	}
	defer os.Remove(tmp)
	if _, e := m.run(ctx, path, "run", "-test", "-config", tmp); e != nil {
		return errors.New("Xray 配置校验失败")
	}
	return nil
}
func owned(i *instance) rule {
	if i != nil {
		return i.Current.Rule
	}
	return rule{}
}
func (m *Manager) commit(ctx context.Context, r *record, next *instance, step func(string)) error {
	old := r.Current
	info, e := m.check(ctx, old)
	if e != nil || info.Status == "external" || info.Status == "conflict" {
		return conflict
	}
	a, b := owned(old), owned(next)
	if a != b && !m.firewallAllowed {
		return errors.New("变更已有端口规则需要 xray_firewall 授权")
	}
	r.Pending = &journal{old, next, info.Active == "active"}
	if e = m.save(*r); e != nil {
		r.Pending = nil
		return e
	}
	if a != b && b.Kind != "" {
		step("放行主机 TCP 端口")
		if e = m.changeRule(ctx, b, true); e != nil {
			return e
		}
	}
	step("应用 systemd 服务")
	if e = m.activate(ctx, next, old, old == nil || r.Pending.Running, step); e != nil {
		return e
	}
	if a != b && a.Kind != "" {
		step("清理旧端口规则")
		if e = m.changeRule(ctx, a, false); e != nil {
			return e
		}
	}
	r.Current = next
	r.Pending = nil
	return nil
}
func (m *Manager) restore(ctx context.Context, j journal) error {
	a, b := owned(j.Old), owned(j.Next)
	if a != b && !m.firewallAllowed {
		return errFirewall
	}
	if !m.knownFiles(j.Old, j.Next) || j.Old != nil && !m.validBinary(j.Old.Current.Exe) {
		return conflict
	}
	if a != b {
		if e := m.changeRule(ctx, a, true); e != nil {
			return e
		}
	}
	e := m.activate(ctx, j.Old, j.Next, j.Running, func(string) {})
	if a != b {
		e = errors.Join(e, m.changeRule(ctx, b, false))
	}
	return e
}
func (m *Manager) knownFiles(a, b *instance) bool {
	u, c := !exists(m.unit), !exists(m.dir+"/config.json")
	for _, i := range []*instance{a, b} {
		if i == nil {
			continue
		}
		u = u || same(m.unit, m.unitData(i.Current))
		c = c || same(m.dir+"/config.json", render(i.Current.Settings, i.Keys, i.Current.Pinned))
	}
	return u && c
}
func (m *Manager) activate(ctx context.Context, next, old *instance, running bool, step func(string)) error {
	ctl := func(action string) error {
		args := []string{action}
		if action != "daemon-reload" {
			args = append(args, "xray.service")
		}
		if _, err := m.run(ctx, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s 失败", action)
		}
		return nil
	}
	config := m.dir + "/config.json"
	if !m.knownFiles(next, old) {
		return conflict
	}
	if next == nil {
		if exists(m.unit) {
			if e := ctl("disable"); e != nil {
				return e
			}
			if e := ctl("stop"); e != nil {
				return e
			}
			if os.Remove(m.unit) != nil {
				return errors.New("删除托管单元失败")
			}
		}
		if exists(config) && os.Remove(config) != nil {
			return errors.New("删除托管配置失败")
		}
		return ctl("daemon-reload")
	}
	s := next.Current
	body := render(s.Settings, next.Keys, s.Pinned)
	unit := m.unitData(s)
	changed := !same(config, body) || !same(m.unit, unit) || old == nil
	if changed {
		if atomicWrite(config, body, 0600) != nil || atomicWrite(m.unit, unit, 0644) != nil {
			return errors.New("写入 Xray 配置或服务单元失败")
		}
		if e := ctl("daemon-reload"); e != nil {
			return e
		}
	}
	op := "disable"
	if s.Settings.Enabled {
		op = "enable"
	}
	if e := ctl(op); e != nil {
		return e
	}
	if changed {
		if e := ctl("restart"); e != nil {
			return e
		}
		step("检查服务和本机 VLESS 连接")
		if _, e := m.run(ctx, "systemctl", "is-active", "xray.service"); e != nil {
			return errors.New("服务未正常启动")
		}
		if e := m.health(ctx, m.dir+"/"+s.Exe, s, next.Keys); e != nil {
			return e
		}
		if !running {
			return ctl("stop")
		}
	}
	return nil
}
