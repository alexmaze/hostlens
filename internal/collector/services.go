package collector

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ListeningPort struct {
	Proto          string   `json:"proto"`
	Address        string   `json:"address"`
	Port           int      `json:"port"`
	Process        string   `json:"process"`
	PID            int      `json:"pid"`
	Cmdline        string   `json:"cmdline,omitempty"`
	Cwd            string   `json:"cwd,omitempty"`
	SystemdService string   `json:"systemd_service,omitempty"`
	MemBytes       uint64   `json:"mem_bytes,omitempty"`
	CPUPercent     *float64 `json:"cpu_percent,omitempty"`
}

type SystemdService struct {
	Name        string   `json:"name"`
	LoadState   string   `json:"load_state"`
	ActiveState string   `json:"active_state"`
	SubState    string   `json:"sub_state"`
	Description string   `json:"description"`
	MemBytes    uint64   `json:"mem_bytes,omitempty"`
	CPUPercent  *float64 `json:"cpu_percent,omitempty"`
}

type PM2Process struct {
	Name     string  `json:"name"`
	PMID     int     `json:"pm_id"`
	PID      int     `json:"pid"`
	Status   string  `json:"status"`
	CPU      float64 `json:"cpu"`
	Memory   uint64  `json:"memory"`
	Restarts int     `json:"restarts"`
	Cwd      string  `json:"cwd,omitempty"`
	Script   string  `json:"script,omitempty"`
}

type HostServicesData struct {
	ListeningPorts []ListeningPort  `json:"listening_ports"`
	Systemd        []SystemdService `json:"systemd"`
	PM2            []PM2Process     `json:"pm2"`
}

var (
	ssProcRe = regexp.MustCompile(`"([^"]+)",pid=(\d+)`)
)

func CollectHostServices(ctx context.Context) HostServicesData {
	ports := collectListeningPortsWithOpts(ctx, true)
	systemd := collectSystemdServices(ctx)
	pm2 := collectPM2(ctx)

	enrichHostServicesMetrics(ctx, ports, systemd)

	return HostServicesData{
		ListeningPorts: ports,
		Systemd:        systemd,
		PM2:            pm2,
	}
}

func collectListeningPorts(ctx context.Context) []ListeningPort {
	return collectListeningPortsWithOpts(ctx, false)
}

func collectListeningPortsWithOpts(ctx context.Context, deferCPU bool) []ListeningPort {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "ss", "-tulpnH").Output()
	if err != nil {
		return []ListeningPort{}
	}

	hostMemTotal := readHostMemTotalBytes()
	now := time.Now()

	type cachedUsage struct {
		systemdSvc string
		memBytes   uint64
		cpuPct     *float64
	}
	pidCache := make(map[int]cachedUsage)
	keySampled := make(map[string]*float64)

	seen := make(map[string]bool)
	var ports []ListeningPort
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		proto := fields[0]
		localAddr := fields[4]
		addr, portStr := splitSSAddrPort(localAddr)
		portNum, err := strconv.Atoi(portStr)
		if err != nil {
			continue
		}

		procName := ""
		pid := 0
		if len(fields) >= 7 {
			rest := strings.Join(fields[6:], " ")
			if m := ssProcRe.FindStringSubmatch(rest); len(m) == 3 {
				procName = m[1]
				pid, _ = strconv.Atoi(m[2])
			}
		}

		key := proto + "|" + addr + "|" + portStr + "|" + strconv.Itoa(pid)
		if seen[key] {
			continue
		}
		seen[key] = true

		lp := ListeningPort{
			Proto:   proto,
			Address: addr,
			Port:    portNum,
			Process: procName,
			PID:     pid,
		}
		if pid > 0 {
			lp.Cmdline = readProcCmdline(pid)
			lp.Cwd = readProcCwd(pid)

			if cached, ok := pidCache[pid]; ok {
				lp.SystemdService = cached.systemdSvc
				lp.MemBytes = cached.memBytes
				lp.CPUPercent = cached.cpuPct
			} else {
				svc, cgKey, memUsed, memOK, cpuNS, cpuOK := readServiceOrProcUsage(pid, hostMemTotal)
				var u cachedUsage
				u.systemdSvc = svc
				if memOK {
					u.memBytes = memUsed
				}
				if !deferCPU && cpuOK && cgKey != "" {
					if pct, already := keySampled[cgKey]; already {
						u.cpuPct = pct
					} else {
						pct = defaultCPUTracker.Sample(cgKey, cpuNS, now)
						keySampled[cgKey] = pct
						u.cpuPct = pct
					}
				}
				pidCache[pid] = u
				lp.SystemdService = u.systemdSvc
				lp.MemBytes = u.memBytes
				lp.CPUPercent = u.cpuPct
			}
		}
		ports = append(ports, lp)
	}

	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Port != ports[j].Port {
			return ports[i].Port < ports[j].Port
		}
		return ports[i].Proto < ports[j].Proto
	})
	return ports
}

// enrichHostServicesMetrics fills memory & CPU for systemd services and CPU for listening ports.
// If any active item lacks a recent CPU baseline, it performs a single 200ms short delta sample.
func enrichHostServicesMetrics(ctx context.Context, ports []ListeningPort, systemd []SystemdService) {
	hostMemTotal := readHostMemTotalBytes()
	v2Dirs, v1MemDirs, v1CPUDirs := indexSystemdCgroupDirs()
	now := time.Now()
	const freshMaxAge = 60 * time.Second

	type pendingTarget struct {
		key      string
		v2Dir    string
		v1CPUDir string
		pid      int
		readCPU  func() (uint64, bool)
	}

	// Track unique keys needing a 200ms short sample
	pending := make(map[string]*pendingTarget)
	// Store computed CPU results per key so ports & systemd sharing the same unit reuse it
	cpuByKey := make(map[string]*float64)

	// 1. Populate systemd memory & check CPU baselines
	systemdKeys := make([]string, len(systemd))
	for i := range systemd {
		s := &systemd[i]
		if s.ActiveState != "active" {
			continue
		}
		key := "systemd:" + s.Name
		systemdKeys[i] = key

		var cpuNS uint64
		var cpuOK bool
		if dir, ok := v2Dirs[s.Name]; ok {
			if mem, _, mOK := readCgroupV2Memory(dir, hostMemTotal); mOK {
				s.MemBytes = mem
			} else if mem, mOK := readCgroupProcsRSS(dir); mOK {
				s.MemBytes = mem
			}
			cpuNS, cpuOK = readCgroupV2CPUNanos(dir)
			if cpuOK {
				if defaultCPUTracker.HasRecentBaseline(key, now, freshMaxAge) {
					cpuByKey[key] = defaultCPUTracker.Sample(key, cpuNS, now)
				} else {
					defaultCPUTracker.Prime(key, cpuNS, now)
					d := dir
					pending[key] = &pendingTarget{
						key:     key,
						v2Dir:   d,
						readCPU: func() (uint64, bool) { return readCgroupV2CPUNanos(d) },
					}
				}
			}
		} else {
			if mDir, ok := v1MemDirs[s.Name]; ok {
				if mem, _, mOK := readCgroupV1Memory(mDir, hostMemTotal); mOK {
					s.MemBytes = mem
				} else if mem, mOK := readCgroupProcsRSS(mDir); mOK {
					s.MemBytes = mem
				}
			}
			if cDir, ok := v1CPUDirs[s.Name]; ok {
				cpuNS, cpuOK = readCgroupV1CPUNanos(cDir)
				if cpuOK {
					if defaultCPUTracker.HasRecentBaseline(key, now, freshMaxAge) {
						cpuByKey[key] = defaultCPUTracker.Sample(key, cpuNS, now)
					} else {
						defaultCPUTracker.Prime(key, cpuNS, now)
						d := cDir
						pending[key] = &pendingTarget{
							key:      key,
							v1CPUDir: d,
							readCPU:  func() (uint64, bool) { return readCgroupV1CPUNanos(d) },
						}
					}
				}
			}
		}
	}

	// 2. Check CPU baselines for listening ports
	portKeys := make([]string, len(ports))
	for i := range ports {
		p := &ports[i]
		if p.PID <= 0 {
			continue
		}
		var key string
		if p.SystemdService != "" {
			key = "systemd:" + p.SystemdService
		} else {
			key = "pid:" + strconv.Itoa(p.PID)
		}
		portKeys[i] = key

		if _, done := cpuByKey[key]; done {
			continue
		}
		if _, queued := pending[key]; queued {
			continue
		}

		pid := p.PID
		_, _, _, _, cpuNS, cpuOK := readServiceOrProcUsage(pid, hostMemTotal)
		if !cpuOK {
			continue
		}
		if defaultCPUTracker.HasRecentBaseline(key, now, freshMaxAge) {
			cpuByKey[key] = defaultCPUTracker.Sample(key, cpuNS, now)
		} else {
			defaultCPUTracker.Prime(key, cpuNS, now)
			pending[key] = &pendingTarget{
				key: key,
				pid: pid,
				readCPU: func() (uint64, bool) {
					_, _, _, _, ns, ok := readServiceOrProcUsage(pid, hostMemTotal)
					return ns, ok
				},
			}
		}
	}

	// 3. If any active target lacked a baseline, do a single 200ms short sample
	if len(pending) > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
			now2 := time.Now()
			for key, target := range pending {
				if ns, ok := target.readCPU(); ok {
					cpuByKey[key] = defaultCPUTracker.Sample(key, ns, now2)
				}
			}
		}
	}

	// 4. Assign computed CPU percentages back
	for i := range systemd {
		if k := systemdKeys[i]; k != "" {
			systemd[i].CPUPercent = cpuByKey[k]
		}
	}
	for i := range ports {
		if k := portKeys[i]; k != "" {
			ports[i].CPUPercent = cpuByKey[k]
		}
	}
}

func splitSSAddrPort(s string) (string, string) {
	// Strip interface suffix like %eth0 inside address
	idx := strings.LastIndex(s, ":")
	if idx == -1 {
		return s, ""
	}
	addr := strings.Trim(s[:idx], "[]")
	port := s[idx+1:]
	return addr, port
}

func readProcCmdline(pid int) string {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return ""
	}
	s := strings.ReplaceAll(string(raw), "\x00", " ")
	return strings.TrimSpace(s)
}

func readProcCwd(pid int) string {
	target, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
	if err != nil {
		return ""
	}
	return target
}

func collectSystemdServices(ctx context.Context) []SystemdService {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "list-units", "--type=service", "--all", "--no-pager", "--no-legend", "--plain").Output()
	if err != nil {
		return []SystemdService{}
	}

	var services []SystemdService
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		desc := ""
		if len(fields) > 4 {
			desc = strings.Join(fields[4:], " ")
		}
		services = append(services, SystemdService{
			Name:        strings.TrimSuffix(fields[0], ".service"),
			LoadState:   fields[1],
			ActiveState: fields[2],
			SubState:    fields[3],
			Description: desc,
		})
	}
	sort.Slice(services, func(i, j int) bool {
		if services[i].ActiveState != services[j].ActiveState {
			if services[i].ActiveState == "failed" {
				return true
			}
			if services[j].ActiveState == "failed" {
				return false
			}
			if services[i].ActiveState == "active" {
				return true
			}
			if services[j].ActiveState == "active" {
				return false
			}
		}
		return services[i].Name < services[j].Name
	})
	return services
}

func collectPM2(ctx context.Context) []PM2Process {
	if _, err := exec.LookPath("pm2"); err != nil {
		return []PM2Process{}
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "pm2", "jlist").Output()
	if err != nil {
		return []PM2Process{}
	}
	var raw []struct {
		Name    string `json:"name"`
		PMID    int    `json:"pm_id"`
		PID     int    `json:"pid"`
		Monit   struct {
			CPU    float64 `json:"cpu"`
			Memory uint64  `json:"memory"`
		} `json:"monit"`
		PM2Env struct {
			Status      string `json:"status"`
			RestartTime int    `json:"restart_time"`
			Cwd         string `json:"pm_cwd"`
			Script      string `json:"pm_exec_path"`
		} `json:"pm2_env"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return []PM2Process{}
	}
	procs := make([]PM2Process, 0, len(raw))
	for _, r := range raw {
		procs = append(procs, PM2Process{
			Name:     r.Name,
			PMID:     r.PMID,
			PID:      r.PID,
			Status:   r.PM2Env.Status,
			CPU:      r.Monit.CPU,
			Memory:   r.Monit.Memory,
			Restarts: r.PM2Env.RestartTime,
			Cwd:      r.PM2Env.Cwd,
			Script:   r.PM2Env.Script,
		})
	}
	return procs
}
