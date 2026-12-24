package xray

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type command func(context.Context, string, ...string) (string, error)

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "SYSTEMD_PAGER=")
	b, err := cmd.Output()
	if err != nil {
		return "", errors.New(name + " 执行失败")
	}
	return strings.TrimSpace(string(b)), nil
}

type rule struct{ Kind, Zone, Spec, Owner string }

func (m *Manager) firewall(ctx context.Context) (string, string) {
	u, _ := m.run(ctx, "ufw", "status")
	f, _ := m.run(ctx, "firewall-cmd", "--state")
	enabled := strings.HasPrefix(u, "Status: active")
	if enabled && f != "running" {
		return "ufw", ""
	}
	if !enabled && f == "running" {
		z, e := m.run(ctx, "firewall-cmd", "--get-active-zones")
		zone := ""
		for line := range strings.SplitSeq(z, "\n") {
			if strings.TrimSpace(line) == "" || strings.HasPrefix(line, " ") {
				continue
			}
			if zone != "" {
				return "", ""
			}
			zone = strings.Fields(line)[0]
		}
		if e == nil && label.MatchString(zone) {
			return "firewalld", zone
		}
	}
	return "", ""
}

var errFirewall = errors.New("无法确认防火墙规则归属或操作失败，请检查主机防火墙")

func (m *Manager) prepareRule(ctx context.Context, port int, owner string) (rule, error) {
	kind, zone := m.firewall(ctx)
	r := rule{kind, zone, fmt.Sprintf("%d/tcp", port), "hostlens-" + owner}
	switch kind {
	case "ufw":
		status, e := m.run(ctx, "ufw", "status")
		if e != nil {
			return rule{}, errFirewall
		}
		for line := range strings.SplitSeq(status, "\n") {
			if strings.HasPrefix(line, r.Spec+" ") {
				if strings.Contains(line, "ALLOW") {
					return rule{}, nil
				}
				return rule{}, errFirewall
			}
		}
	case "firewalld":
		live, e := m.portPresent(ctx, r, false)
		if e != nil {
			return rule{}, e
		}
		permanent, e := m.portPresent(ctx, r, true)
		if e != nil {
			return rule{}, e
		}
		if live != permanent {
			return rule{}, errors.New("运行时与永久防火墙规则不一致，请手动放行")
		}
		if live {
			return rule{}, nil
		}
	default:
		return rule{}, errors.New("未识别唯一活动防火墙和区域，请手动放行")
	}
	return r, nil
}
func (m *Manager) portPresent(ctx context.Context, r rule, perm bool) (bool, error) {
	args := []string{"--zone=" + r.Zone, "--list-ports"}
	if perm {
		args = append(args, "--permanent")
	}
	out, e := m.run(ctx, "firewall-cmd", args...)
	if e != nil {
		return false, errFirewall
	}
	for _, p := range strings.Fields(out) {
		if p == r.Spec {
			return true, nil
		}
	}
	return false, nil
}
func (m *Manager) changeRule(ctx context.Context, r rule, add bool) error {
	if r.Kind == "" {
		return nil
	}
	kind, z := m.firewall(ctx)
	if kind != r.Kind || z != r.Zone {
		return errFirewall
	}
	if kind == "ufw" {
		status, e := m.run(ctx, "ufw", "status")
		if e != nil {
			return errFirewall
		}
		owned := false
		for line := range strings.SplitSeq(status, "\n") {
			if strings.HasPrefix(line, r.Spec+" ") {
				if !strings.HasSuffix(strings.TrimSpace(line), "# "+r.Owner) {
					return errFirewall
				}
				owned = true
			}
		}
		if owned == add {
			return nil
		}
		args := []string{"allow", r.Spec, "comment", r.Owner}
		if !add {
			args = append([]string{"--force", "delete"}, args...)
		}
		if _, e = m.run(ctx, "ufw", args...); e != nil {
			return errFirewall
		}
		return nil
	}
	op := "--add-port="
	if !add {
		op = "--remove-port="
	}
	for _, perm := range []bool{false, true} {
		has, e := m.portPresent(ctx, r, perm)
		if e != nil {
			return e
		}
		if has == add {
			continue
		}
		args := []string{"--zone=" + z, op + r.Spec}
		if perm {
			args = append(args, "--permanent")
		}
		if _, e = m.run(ctx, "firewall-cmd", args...); e != nil {
			return errFirewall
		}
	}
	return nil
}
