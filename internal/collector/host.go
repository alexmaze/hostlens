package collector

import (
	"bufio"
	"context"
	"io"
	"math"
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

type DiskIOStats struct {
	ReadBytesPerSec  uint64 `json:"read_bytes_per_sec"`
	WriteBytesPerSec uint64 `json:"write_bytes_per_sec"`
}

type NetIOStats struct {
	RxBytesPerSec uint64 `json:"rx_bytes_per_sec"`
	TxBytesPerSec uint64 `json:"tx_bytes_per_sec"`
}

type HostInfo struct {
	Hostname      string       `json:"hostname"`
	OS            string       `json:"os"`
	Kernel        string       `json:"kernel"`
	Arch          string       `json:"arch"`
	CPUCores      int          `json:"cpu_cores"`
	CPUPercent    float64      `json:"cpu_percent"`
	MemTotalBytes uint64       `json:"mem_total_bytes"`
	MemUsedBytes  uint64       `json:"mem_used_bytes"`
	MemPercent    float64      `json:"mem_percent"`
	SwapTotal     uint64       `json:"swap_total_bytes"`
	SwapUsed      uint64       `json:"swap_used_bytes"`
	Load1         float64      `json:"load1"`
	Load5         float64      `json:"load5"`
	Load15        float64      `json:"load15"`
	UptimeSeconds float64      `json:"uptime_seconds"`
	Disks         []DiskInfo   `json:"disks"`
	DiskIO        *DiskIOStats `json:"disk_io,omitempty"`
	NetIO         *NetIOStats  `json:"net_io,omitempty"`
	LocalIPs      []string     `json:"local_ips"`
	PublicIP      string       `json:"public_ip"`
	Timestamp     string       `json:"timestamp"`
}

type HostCollector struct {
	publicIPURL string
	mu          sync.Mutex
	prevTotal   uint64
	prevIdle    uint64
	hasPrevCPU  bool

	prevDiskRead  uint64
	prevDiskWrite uint64
	prevDiskAt    time.Time
	hasPrevDisk   bool

	prevNetRx  uint64
	prevNetTx  uint64
	prevNetAt  time.Time
	hasPrevNet bool

	pubIP   string
	pubIPAt time.Time
}

func NewHostCollector(publicIPURL string) *HostCollector {
	hc := &HostCollector{publicIPURL: publicIPURL}
	now := time.Now()
	// Prime CPU, disk IO, and network counters
	if total, idle, ok := readCPUStat(); ok {
		hc.prevTotal = total
		hc.prevIdle = idle
		hc.hasPrevCPU = true
	}
	if r, w, ok := readDiskIOBytes(); ok {
		hc.prevDiskRead = r
		hc.prevDiskWrite = w
		hc.prevDiskAt = now
		hc.hasPrevDisk = true
	}
	if rx, tx, ok := readNetIOBytes(); ok {
		hc.prevNetRx = rx
		hc.prevNetTx = tx
		hc.prevNetAt = now
		hc.hasPrevNet = true
	}
	return hc
}

func (h *HostCollector) Collect(ctx context.Context) HostInfo {
	now := time.Now()
	hostname, _ := os.Hostname()
	info := HostInfo{
		Hostname:  hostname,
		OS:        readOSPrettyName(),
		Kernel:    readKernelVersion(),
		Arch:      runtime.GOARCH,
		CPUCores:  runtime.NumCPU(),
		LocalIPs:  readLocalIPs(),
		Disks:     readDisks(),
		Timestamp: now.Format(time.RFC3339),
	}

	info.CPUPercent = h.sampleCPU()
	info.DiskIO = h.sampleDiskIO(now)
	info.NetIO = h.sampleNetIO(now)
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

const (
	diskSectorBytes  = 512
	minRateSampleGap = 100 * time.Millisecond
)

func (h *HostCollector) sampleDiskIO(now time.Time) *DiskIOStats {
	readBytes, writeBytes, ok := readDiskIOBytes()
	if !ok {
		return nil
	}
	return h.computeDiskIORate(readBytes, writeBytes, now)
}

func (h *HostCollector) computeDiskIORate(readBytes, writeBytes uint64, now time.Time) *DiskIOStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasPrevDisk {
		h.prevDiskRead = readBytes
		h.prevDiskWrite = writeBytes
		h.prevDiskAt = now
		h.hasPrevDisk = true
		return nil
	}
	dt := now.Sub(h.prevDiskAt)
	if dt < minRateSampleGap {
		return nil
	}
	var dr, dw uint64
	if readBytes >= h.prevDiskRead {
		dr = readBytes - h.prevDiskRead
	}
	if writeBytes >= h.prevDiskWrite {
		dw = writeBytes - h.prevDiskWrite
	}
	h.prevDiskRead = readBytes
	h.prevDiskWrite = writeBytes
	h.prevDiskAt = now

	sec := dt.Seconds()
	return &DiskIOStats{
		ReadBytesPerSec:  uint64(math.Round(float64(dr) / sec)),
		WriteBytesPerSec: uint64(math.Round(float64(dw) / sec)),
	}
}

func (h *HostCollector) sampleNetIO(now time.Time) *NetIOStats {
	rxBytes, txBytes, ok := readNetIOBytes()
	if !ok {
		return nil
	}
	return h.computeNetIORate(rxBytes, txBytes, now)
}

func (h *HostCollector) computeNetIORate(rxBytes, txBytes uint64, now time.Time) *NetIOStats {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasPrevNet {
		h.prevNetRx = rxBytes
		h.prevNetTx = txBytes
		h.prevNetAt = now
		h.hasPrevNet = true
		return nil
	}
	dt := now.Sub(h.prevNetAt)
	if dt < minRateSampleGap {
		return nil
	}
	var drx, dtx uint64
	if rxBytes >= h.prevNetRx {
		drx = rxBytes - h.prevNetRx
	}
	if txBytes >= h.prevNetTx {
		dtx = txBytes - h.prevNetTx
	}
	h.prevNetRx = rxBytes
	h.prevNetTx = txBytes
	h.prevNetAt = now

	sec := dt.Seconds()
	return &NetIOStats{
		RxBytesPerSec: uint64(math.Round(float64(drx) / sec)),
		TxBytesPerSec: uint64(math.Round(float64(dtx) / sec)),
	}
}

func readDiskIOBytes() (readBytes uint64, writeBytes uint64, ok bool) {
	raw, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return 0, 0, false
	}
	return parseDiskStats(string(raw), listSysBlockDevices())
}

func listSysBlockDevices() map[string]bool {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}
	res := make(map[string]bool, len(entries))
	for _, e := range entries {
		res[e.Name()] = true
	}
	return res
}

func isIncludedBlockDevice(name string, wholeDisks map[string]bool) bool {
	if name == "" {
		return false
	}
	// Exclude virtual, optical, device-mapper, and software-RAID devices to avoid
	// noise or double-counting against underlying disks.
	for _, prefix := range []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd", "nbd"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	// When /sys/block is available, only count top-level whole block devices (not partitions).
	if len(wholeDisks) > 0 {
		return wholeDisks[name]
	}
	// Fallback partition filter when /sys/block is unavailable.
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		if idx := strings.LastIndex(name, "p"); idx > 0 && idx < len(name)-1 {
			if _, err := strconv.Atoi(name[idx+1:]); err == nil {
				return false
			}
		}
		return true
	}
	last := name[len(name)-1]
	return last < '0' || last > '9'
}

func parseDiskStats(content string, wholeDisks map[string]bool) (readBytes uint64, writeBytes uint64, ok bool) {
	var totalReadSectors, totalWriteSectors uint64
	found := false
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		dev := fields[2]
		if !isIncludedBlockDevice(dev, wholeDisks) {
			continue
		}
		rSec, err1 := strconv.ParseUint(fields[5], 10, 64)
		wSec, err2 := strconv.ParseUint(fields[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		totalReadSectors += rSec
		totalWriteSectors += wSec
		found = true
	}
	if !found {
		return 0, 0, false
	}
	return totalReadSectors * diskSectorBytes, totalWriteSectors * diskSectorBytes, true
}

func readNetIOBytes() (rxBytes uint64, txBytes uint64, ok bool) {
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	return parseNetDev(string(raw))
}

func isIncludedNetInterface(name string) bool {
	if name == "" || name == "lo" || name == "docker0" {
		return false
	}
	for _, prefix := range []string{
		"veth", "br-", "virbr", "cni", "flannel", "cali",
		"kube-ipvs", "cilium", "podman", "tun", "tap", "tailscale", "wg",
	} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

func parseNetDev(content string) (rxBytes uint64, txBytes uint64, ok bool) {
	lines := strings.Split(content, "\n")
	found := false
	for i, line := range lines {
		if i < 2 {
			continue // skip 2 header lines
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		iface := strings.TrimSpace(parts[0])
		if !isIncludedNetInterface(iface) {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rxBytes += rx
		txBytes += tx
		found = true
	}
	return rxBytes, txBytes, found
}
