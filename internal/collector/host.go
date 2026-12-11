package collector

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DiskInfo struct {
	MountPoint  string  `json:"mount_point"`
	TotalBytes  uint64  `json:"total_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	UsedPercent float64 `json:"used_percent"`
}

type HostInfo struct {
	Hostname      string     `json:"hostname"`
	OS            string     `json:"os"`
	Kernel        string     `json:"kernel"`
	Arch          string     `json:"arch"`
	CPUCores      int        `json:"cpu_cores"`
	CPUPercent    float64    `json:"cpu_percent"`
	MemTotalBytes uint64     `json:"mem_total_bytes"`
	MemUsedBytes  uint64     `json:"mem_used_bytes"`
	MemPercent    float64    `json:"mem_percent"`
	SwapTotal     uint64     `json:"swap_total_bytes"`
	SwapUsed      uint64     `json:"swap_used_bytes"`
	Load1         float64    `json:"load1"`
	Load5         float64    `json:"load5"`
	Load15        float64    `json:"load15"`
	UptimeSeconds float64    `json:"uptime_seconds"`
	Disks         []DiskInfo `json:"disks"`
	LocalIPs      []string   `json:"local_ips"`
	PublicIP      string     `json:"public_ip"`
	Timestamp     string     `json:"timestamp"`
}

type HostCollector struct {
	publicIPURL string
	mu          sync.Mutex
	prevTotal   uint64
	prevIdle    uint64
	hasPrevCPU  bool
	pubIP       string
	pubIPAt     time.Time
}

func NewHostCollector(publicIPURL string) *HostCollector {
	hc := &HostCollector{publicIPURL: publicIPURL}
	// Prime CPU counters
	if total, idle, ok := readCPUStat(); ok {
		hc.prevTotal = total
		hc.prevIdle = idle
		hc.hasPrevCPU = true
	}
	return hc
}

func (h *HostCollector) Collect(ctx context.Context) HostInfo {
	hostname, _ := os.Hostname()
	info := HostInfo{
		Hostname:  hostname,
		OS:        readOSPrettyName(),
		Kernel:    readKernelVersion(),
		Arch:      runtime.GOARCH,
		CPUCores:  runtime.NumCPU(),
		LocalIPs:  readLocalIPs(),
		Disks:     readDisks(),
		Timestamp: time.Now().Format(time.RFC3339),
	}

	info.CPUPercent = h.sampleCPU()
	info.MemTotalBytes, info.MemUsedBytes, info.MemPercent, info.SwapTotal, info.SwapUsed = readMemInfo()
	info.Load1, info.Load5, info.Load15 = readLoadAvg()
	info.UptimeSeconds = readUptime()
	info.PublicIP = h.getPublicIP(ctx)

	return info
}

func (h *HostCollector) sampleCPU() float64 {
	total, idle, ok := readCPUStat()
	if !ok {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasPrevCPU {
		h.prevTotal = total
		h.prevIdle = idle
		h.hasPrevCPU = true
		return 0
	}
	dt := float64(total - h.prevTotal)
	di := float64(idle - h.prevIdle)
	h.prevTotal = total
	h.prevIdle = idle
	if dt <= 0 {
		return 0
	}
	pct := (1.0 - di/dt) * 100.0
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func readCPUStat() (total uint64, idle uint64, ok bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i := 1; i < len(fields); i++ {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			continue
		}
		total += v
		if i == 4 || i == 5 { // idle + iowait
			idle += v
		}
	}
	return total, idle, true
}

func readMemInfo() (total, used uint64, pct float64, swapTotal, swapUsed uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return
	}
	defer f.Close()
	vals := make(map[string]uint64)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) >= 2 {
			key := strings.TrimSuffix(parts[0], ":")
			v, _ := strconv.ParseUint(parts[1], 10, 64)
			vals[key] = v * 1024
		}
	}
	total = vals["MemTotal"]
	avail := vals["MemAvailable"]
	if avail == 0 {
		avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	if total > avail {
		used = total - avail
	}
	if total > 0 {
		pct = float64(used) / float64(total) * 100
	}
	swapTotal = vals["SwapTotal"]
	if swapTotal > vals["SwapFree"] {
		swapUsed = swapTotal - vals["SwapFree"]
	}
	return
}

func readLoadAvg() (l1, l5, l15 float64) {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return
	}
	fields := strings.Fields(string(raw))
	if len(fields) >= 3 {
		l1, _ = strconv.ParseFloat(fields[0], 64)
		l5, _ = strconv.ParseFloat(fields[1], 64)
		l15, _ = strconv.ParseFloat(fields[2], 64)
	}
	return
}

func readUptime() float64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) >= 1 {
		v, _ := strconv.ParseFloat(fields[0], 64)
		return v
	}
	return 0
}

func readDisks() []DiskInfo {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return nil
	}
	total := st.Blocks * uint64(st.Bsize)
	avail := st.Bavail * uint64(st.Bsize)
	used := uint64(0)
	if total > avail {
		used = total - avail
	}
	pct := 0.0
	if total > 0 {
		pct = float64(used) / float64(total) * 100
	}
	return []DiskInfo{{
		MountPoint:  "/",
		TotalBytes:  total,
		UsedBytes:   used,
		UsedPercent: pct,
	}}
}

func readLocalIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	ips := make([]string, 0)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.HasPrefix(iface.Name, "veth") || strings.HasPrefix(iface.Name, "br-") || iface.Name == "docker0" {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				ips = append(ips, ipnet.IP.String())
			}
		}
	}
	return ips
}

func (h *HostCollector) getPublicIP(ctx context.Context) string {
	h.mu.Lock()
	if h.pubIP != "" && time.Since(h.pubIPAt) < 15*time.Minute {
		ip := h.pubIP
		h.mu.Unlock()
		return ip
	}
	h.mu.Unlock()

	if h.publicIPURL == "" {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, h.publicIPURL, nil)
	if err != nil {
		return h.pubIP
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return h.pubIP
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return h.pubIP
	}
	ip := strings.TrimSpace(string(body))
	if net.ParseIP(ip) != nil {
		h.mu.Lock()
		h.pubIP = ip
		h.pubIPAt = time.Now()
		h.mu.Unlock()
		return ip
	}
	return h.pubIP
}

func readOSPrettyName() string {
	raw, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

func readKernelVersion() string {
	raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
