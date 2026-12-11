package collector

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cgroupRoot     = "/sys/fs/cgroup"
	linuxClockTick = 100 // standard USER_HZ on Linux
)

// cpuSample records a cumulative CPU usage reading in nanoseconds at a timestamp.
type cpuSample struct {
	usageNS uint64
	at      time.Time
}

// cpuTracker computes single-core-100% CPU usage deltas between consecutive readings.
type cpuTracker struct {
	mu      sync.Mutex
	samples map[string]cpuSample
	lastGC  time.Time
}

var defaultCPUTracker = newCPUTracker()

func newCPUTracker() *cpuTracker {
	return &cpuTracker{
		samples: make(map[string]cpuSample),
		lastGC:  time.Now(),
	}
}

// HasRecentBaseline reports whether key has a baseline sample within maxAge.
func (t *cpuTracker) HasRecentBaseline(key string, now time.Time, maxAge time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	prev, ok := t.samples[key]
	if !ok {
		return false
	}
	age := now.Sub(prev.at)
	return age >= 0 && age <= maxAge
}

// Prime records a baseline sample without returning a percentage (only if no recent baseline exists).
func (t *cpuTracker) Prime(key string, usageNS uint64, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.samples[key] = cpuSample{usageNS: usageNS, at: now}
}

// Sample records usageNS at now and returns single-core-100% CPU usage if a valid prior sample exists.
func (t *cpuTracker) Sample(key string, usageNS uint64, now time.Time) *float64 {
	t.mu.Lock()
	defer t.mu.Unlock()

	prev, ok := t.samples[key]
	t.samples[key] = cpuSample{usageNS: usageNS, at: now}

	// Periodically prune stale entries to avoid unbounded growth.
	if now.Sub(t.lastGC) > 5*time.Minute {
		for k, s := range t.samples {
			if now.Sub(s.at) > 10*time.Minute {
				delete(t.samples, k)
			}
		}
		t.lastGC = now
	}

	if !ok {
		return nil
	}
	dt := now.Sub(prev.at)
	if dt <= 0 || dt > 5*time.Minute || usageNS < prev.usageNS {
		return nil
	}
	pct := float64(usageNS-prev.usageNS) / float64(dt.Nanoseconds()) * 100.0
	if pct < 0 {
		pct = 0
	}
	pct = math.Round(pct*10) / 10
	return &pct
}

// procCgroupInfo holds parsed cgroup paths from /proc/<pid>/cgroup.
type procCgroupInfo struct {
	v2Path    string
	v1MemPath string
	v1CPUPath string
}

func readProcCgroup(pid int) procCgroupInfo {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return procCgroupInfo{}
	}
	return parseProcCgroup(string(raw))
}

func parseProcCgroup(content string) procCgroupInfo {
	var info procCgroupInfo
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		hierID, ctrls, path := parts[0], parts[1], parts[2]
		if hierID == "0" && ctrls == "" {
			info.v2Path = path
			continue
		}
		for _, c := range strings.Split(ctrls, ",") {
			switch c {
			case "memory":
				info.v1MemPath = path
			case "cpuacct":
				info.v1CPUPath = path
			}
		}
	}
	return info
}

// extractSystemdService extracts the systemd service name (without ".service") and
// its cgroup subpath from a cgroup path. Returns ("", "") for non-service paths or user@.service.
func extractSystemdService(cgPath string) (serviceName string, serviceSubpath string) {
	if cgPath == "" || cgPath == "/" {
		return "", ""
	}
	segs := strings.Split(strings.TrimPrefix(cgPath, "/"), "/")
	for i := len(segs) - 1; i >= 0; i-- {
		seg := segs[i]
		if !strings.HasSuffix(seg, ".service") {
			continue
		}
		// Skip user@<uid>.service (login session manager, not an application service).
		if strings.HasPrefix(seg, "user@") {
			continue
		}
		name := strings.TrimSuffix(seg, ".service")
		subpath := "/" + strings.Join(segs[:i+1], "/")
		return name, subpath
	}
	return "", ""
}

// cgroupV2Dir resolves a cgroup v2 relative path under /sys/fs/cgroup.
func cgroupV2Dir(subpath string) string {
	if subpath == "" || subpath == "/" {
		return ""
	}
	return filepath.Join(cgroupRoot, strings.TrimPrefix(subpath, "/"))
}

// cgroupV1Dir resolves a cgroup v1 controller path under /sys/fs/cgroup/<controller>.
func cgroupV1Dir(controller, subpath string) string {
	if subpath == "" || subpath == "/" {
		return ""
	}
	cand := filepath.Join(cgroupRoot, controller, strings.TrimPrefix(subpath, "/"))
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	if controller == "cpuacct" {
		alt := filepath.Join(cgroupRoot, "cpu,cpuacct", strings.TrimPrefix(subpath, "/"))
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	return ""
}

// readCgroupV2Memory reads working-set memory (memory.current - inactive_file) and limit from a cgroup v2 dir.
func readCgroupV2Memory(dir string, hostMemTotal uint64) (used uint64, limit uint64, ok bool) {
	if dir == "" {
		return 0, 0, false
	}
	current, ok := readUint64File(filepath.Join(dir, "memory.current"))
	if !ok {
		return 0, 0, false
	}
	inactiveFile := readKeyedUint64(filepath.Join(dir, "memory.stat"), "inactive_file")
	if current > inactiveFile {
		used = current - inactiveFile
	} else {
		used = current
	}
	if maxVal, hasMax := readUint64File(filepath.Join(dir, "memory.max")); hasMax {
		if maxVal > 0 && (hostMemTotal == 0 || maxVal < hostMemTotal) {
			limit = maxVal
		}
	}
	return used, limit, true
}

// readCgroupV1Memory reads working-set memory (memory.usage_in_bytes - total_inactive_file) and limit from a cgroup v1 dir.
func readCgroupV1Memory(dir string, hostMemTotal uint64) (used uint64, limit uint64, ok bool) {
	if dir == "" {
		return 0, 0, false
	}
	current, ok := readUint64File(filepath.Join(dir, "memory.usage_in_bytes"))
	if !ok {
		return 0, 0, false
	}
	inactiveFile := readKeyedUint64(filepath.Join(dir, "memory.stat"), "total_inactive_file")
	if inactiveFile == 0 {
		inactiveFile = readKeyedUint64(filepath.Join(dir, "memory.stat"), "inactive_file")
	}
	if current > inactiveFile {
		used = current - inactiveFile
	} else {
		used = current
	}
	if maxVal, hasMax := readUint64File(filepath.Join(dir, "memory.limit_in_bytes")); hasMax {
		// Linux cgroup v1 uses ~PAGE_COUNTER_MAX (~9e18) when unlimited.
		const unlimitedThreshold = uint64(1) << 50
		if maxVal > 0 && maxVal < unlimitedThreshold && (hostMemTotal == 0 || maxVal < hostMemTotal) {
			limit = maxVal
		}
	}
	return used, limit, true
}

// readCgroupV2CPUNanos reads cumulative CPU usage in nanoseconds from cgroup v2 cpu.stat.
func readCgroupV2CPUNanos(dir string) (uint64, bool) {
	if dir == "" {
		return 0, false
	}
	usec, ok := readKeyedUint64Ok(filepath.Join(dir, "cpu.stat"), "usage_usec")
	if !ok {
		return 0, false
	}
	return usec * 1000, true
}

// readCgroupV1CPUNanos reads cumulative CPU usage in nanoseconds from cgroup v1 cpuacct.usage.
func readCgroupV1CPUNanos(dir string) (uint64, bool) {
	if dir == "" {
		return 0, false
	}
	return readUint64File(filepath.Join(dir, "cpuacct.usage"))
}

// readCgroupProcsRSS sums VmRSS of all PIDs listed in cgroup.procs inside dir.
func readCgroupProcsRSS(dir string) (uint64, bool) {
	if dir == "" {
		return 0, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return 0, false
	}
	var total uint64
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pid, err := strconv.Atoi(line)
		if err != nil || pid <= 0 {
			continue
		}
		if rss, ok := readProcRSS(pid); ok {
			total += rss
			found = true
		}
	}
	return total, found
}

// readProcRSS reads VmRSS in bytes from /proc/<pid>/status.
func readProcRSS(pid int) (uint64, bool) {
	f, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, err := strconv.ParseUint(fields[1], 10, 64)
				if err == nil {
					return kb * 1024, true
				}
			}
			break
		}
	}
	return 0, false
}

// readProcCPUNanos reads cumulative user+system CPU time in nanoseconds from /proc/<pid>/stat.
func readProcCPUNanos(pid int) (uint64, bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	return parseProcStatCPUNanos(string(raw))
}

func parseProcStatCPUNanos(content string) (uint64, bool) {
	// The comm field is wrapped in parentheses and may contain spaces or ')'.
	idx := strings.LastIndex(content, ")")
	if idx == -1 || idx+2 >= len(content) {
		return 0, false
	}
	fields := strings.Fields(content[idx+2:])
	// After ") ", field[0] is state (field 3 overall).
	// utime is field 14 overall -> fields[11]; stime is field 15 overall -> fields[12].
	if len(fields) < 13 {
		return 0, false
	}
	utime, err1 := strconv.ParseUint(fields[11], 10, 64)
	stime, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	ticks := utime + stime
	return ticks * (1_000_000_000 / linuxClockTick), true
}

// readPIDCgroupUsage reads memory & CPU usage for a PID's cgroup (used for Docker containers).
func readPIDCgroupUsage(pid int, hostMemTotal uint64) (memUsed uint64, memLimit uint64, memOK bool, cpuNS uint64, cpuOK bool) {
	cg := readProcCgroup(pid)
	if cg.v2Path != "" {
		dir := cgroupV2Dir(cg.v2Path)
		memUsed, memLimit, memOK = readCgroupV2Memory(dir, hostMemTotal)
		cpuNS, cpuOK = readCgroupV2CPUNanos(dir)
		return
	}
	if cg.v1MemPath != "" {
		memDir := cgroupV1Dir("memory", cg.v1MemPath)
		memUsed, memLimit, memOK = readCgroupV1Memory(memDir, hostMemTotal)
	}
	if cg.v1CPUPath != "" {
		cpuDir := cgroupV1Dir("cpuacct", cg.v1CPUPath)
		cpuNS, cpuOK = readCgroupV1CPUNanos(cpuDir)
	}
	return
}

// readServiceOrProcUsage resolves a listening process's systemd service (if any) and reads
// either the whole systemd service's cgroup usage or the single process's RSS/CPU usage.
func readServiceOrProcUsage(pid int, hostMemTotal uint64) (systemdSvc string, cgroupKey string, memUsed uint64, memOK bool, cpuNS uint64, cpuOK bool) {
	cg := readProcCgroup(pid)
	if cg.v2Path != "" {
		if svc, subpath := extractSystemdService(cg.v2Path); svc != "" {
			dir := cgroupV2Dir(subpath)
			systemdSvc = svc
			cgroupKey = "systemd:" + svc
			memUsed, _, memOK = readCgroupV2Memory(dir, hostMemTotal)
			if !memOK {
				memUsed, memOK = readCgroupProcsRSS(dir)
			}
			cpuNS, cpuOK = readCgroupV2CPUNanos(dir)
			return
		}
	} else {
		path := cg.v1MemPath
		if path == "" {
			path = cg.v1CPUPath
		}
		if svc, subpath := extractSystemdService(path); svc != "" {
			systemdSvc = svc
			cgroupKey = "systemd:" + svc
			if cg.v1MemPath != "" {
				memDir := cgroupV1Dir("memory", subpath)
				memUsed, _, memOK = readCgroupV1Memory(memDir, hostMemTotal)
				if !memOK {
					memUsed, memOK = readCgroupProcsRSS(memDir)
				}
			}
			if cg.v1CPUPath != "" {
				cpuDir := cgroupV1Dir("cpuacct", subpath)
				cpuNS, cpuOK = readCgroupV1CPUNanos(cpuDir)
			}
			if !memOK {
				memUsed, memOK = readProcRSS(pid)
			}
			if !cpuOK {
				cpuNS, cpuOK = readProcCPUNanos(pid)
			}
			return
		}
	}

	// Non-systemd process: fallback to single-process VmRSS and /proc/<pid>/stat CPU.
	cgroupKey = "pid:" + strconv.Itoa(pid)
	memUsed, memOK = readProcRSS(pid)
	cpuNS, cpuOK = readProcCPUNanos(pid)
	return
}

// indexSystemdCgroupDirs scans /sys/fs/cgroup/system.slice (depth 2) and returns
// a map from service name (without ".service") to its cgroup directory.
func indexSystemdCgroupDirs() (v2Dirs map[string]string, v1MemDirs map[string]string, v1CPUDirs map[string]string) {
	v2Dirs = make(map[string]string)
	v1MemDirs = make(map[string]string)
	v1CPUDirs = make(map[string]string)

	scanSlice := func(root string, dst map[string]string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			full := filepath.Join(root, name)
			if strings.HasSuffix(name, ".service") {
				dst[strings.TrimSuffix(name, ".service")] = full
			} else if strings.HasSuffix(name, ".slice") {
				// Scan one level deeper for instanced services (e.g., system-postgresql.slice/postgresql@15.service).
				subEntries, err := os.ReadDir(full)
				if err != nil {
					continue
				}
				for _, se := range subEntries {
					if se.IsDir() && strings.HasSuffix(se.Name(), ".service") {
						dst[strings.TrimSuffix(se.Name(), ".service")] = filepath.Join(full, se.Name())
					}
				}
			}
		}
	}

	if _, err := os.Stat(filepath.Join(cgroupRoot, "cgroup.controllers")); err == nil {
		scanSlice(filepath.Join(cgroupRoot, "system.slice"), v2Dirs)
	} else {
		scanSlice(filepath.Join(cgroupRoot, "memory", "system.slice"), v1MemDirs)
		if _, err := os.Stat(filepath.Join(cgroupRoot, "cpuacct", "system.slice")); err == nil {
			scanSlice(filepath.Join(cgroupRoot, "cpuacct", "system.slice"), v1CPUDirs)
		} else {
			scanSlice(filepath.Join(cgroupRoot, "cpu,cpuacct", "system.slice"), v1CPUDirs)
		}
	}
	return
}

// readHostMemTotalBytes returns the host's total physical memory in bytes from /proc/meminfo.
func readHostMemTotalBytes() uint64 {
	total, _, _, _, _ := readMemInfo()
	return total
}

func readUint64File(path string) (uint64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "max" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readKeyedUint64(path, key string) uint64 {
	v, _ := readKeyedUint64Ok(path, key)
	return v
}

func readKeyedUint64Ok(path, key string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == key {
			v, err := strconv.ParseUint(fields[1], 10, 64)
			if err == nil {
				return v, true
			}
			return 0, false
		}
	}
	return 0, false
}
