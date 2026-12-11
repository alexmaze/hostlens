package collector

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type PortMapping struct {
	IP          string `json:"ip,omitempty"`
	PrivatePort int    `json:"private_port"`
	PublicPort  int    `json:"public_port,omitempty"`
	Type        string `json:"type"`
}

type MountInfo struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

type NetworkInfo struct {
	Name       string   `json:"name"`
	IPAddress  string   `json:"ip_address"`
	Aliases    []string `json:"aliases,omitempty"`
	Gateway    string   `json:"gateway,omitempty"`
}

type ContainerInfo struct {
	ID             string            `json:"id"`
	ShortID        string            `json:"short_id"`
	Name           string            `json:"name"`
	Image          string            `json:"image"`
	State          string            `json:"state"`
	Status         string            `json:"status"`
	Health         string            `json:"health,omitempty"`
	Created        int64             `json:"created"`
	StartedAt      string            `json:"started_at,omitempty"`
	RestartCount   int               `json:"restart_count"`
	RestartPolicy  string            `json:"restart_policy,omitempty"`
	ComposeProject string            `json:"compose_project,omitempty"`
	ComposeService string            `json:"compose_service,omitempty"`
	WorkDir        string            `json:"work_dir,omitempty"`
	ConfigFiles    []string          `json:"config_files,omitempty"`
	Ports          []PortMapping     `json:"ports"`
	Mounts         []MountInfo       `json:"mounts"`
	Networks       []NetworkInfo     `json:"networks"`
	Env            []string          `json:"env"`
	Labels         map[string]string `json:"labels"`
	Command        string            `json:"command,omitempty"`
	TTY            bool              `json:"tty"`
	MemBytes       uint64            `json:"mem_bytes,omitempty"`
	MemLimit       uint64            `json:"mem_limit,omitempty"`
	CPUPercent     *float64          `json:"cpu_percent,omitempty"`
	NodeID         string            `json:"node_id,omitempty"`
	NodeName       string            `json:"node_name,omitempty"`
}

type DockerCollector struct {
	socketPath string
	client     *http.Client
	streamCli  *http.Client
}

func NewDockerCollector(socketPath string) *DockerCollector {
	dialer := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socketPath)
	}
	return &DockerCollector{
		socketPath: socketPath,
		client: &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				DialContext: dialer,
			},
		},
		streamCli: &http.Client{
			Transport: &http.Transport{
				DialContext: dialer,
			},
		},
	}
}

type dockerListEntry struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	Command string            `json:"Command"`
	Created int64             `json:"Created"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Ports   []struct {
		IP          string `json:"IP"`
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	Labels map[string]string `json:"Labels"`
}

type dockerInspectResp struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status    string `json:"Status"`
		Pid       int    `json:"Pid"`
		StartedAt string `json:"StartedAt"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
		Tty    bool              `json:"Tty"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string   `json:"IPAddress"`
			Gateway   string   `json:"Gateway"`
			Aliases   []string `json:"Aliases"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (d *DockerCollector) ListContainers(ctx context.Context) ([]ContainerInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker list returned status %d", resp.StatusCode)
	}

	var raw []dockerListEntry
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}

	results := make([]ContainerInfo, len(raw))
	hostMemTotal := readHostMemTotalBytes()
	statsSem := make(chan struct{}, 4) // bound fallback Docker stats concurrency
	var wg sync.WaitGroup
	for i, item := range raw {
		wg.Add(1)
		go func(idx int, entry dockerListEntry) {
			defer wg.Done()
			name := ""
			if len(entry.Names) > 0 {
				name = strings.TrimPrefix(entry.Names[0], "/")
			}
			shortID := entry.ID
			if len(shortID) > 12 {
				shortID = shortID[:12]
			}

			ports := make([]PortMapping, 0, len(entry.Ports))
			for _, p := range entry.Ports {
				ports = append(ports, PortMapping{
					IP:          p.IP,
					PrivatePort: p.PrivatePort,
					PublicPort:  p.PublicPort,
					Type:        p.Type,
				})
			}

			ci := ContainerInfo{
				ID:             entry.ID,
				ShortID:        shortID,
				Name:           name,
				Image:          entry.Image,
				State:          entry.State,
				Status:         entry.Status,
				Created:        entry.Created,
				ComposeProject: entry.Labels["com.docker.compose.project"],
				ComposeService: entry.Labels["com.docker.compose.service"],
				WorkDir:        entry.Labels["com.docker.compose.project.working_dir"],
				Ports:          ports,
				Mounts:         []MountInfo{},
				Networks:       []NetworkInfo{},
				Env:            []string{},
				Labels:         entry.Labels,
				Command:        entry.Command,
			}
			if cf := entry.Labels["com.docker.compose.project.config_files"]; cf != "" {
				for _, f := range strings.Split(cf, ",") {
					f = strings.TrimSpace(f)
					if f != "" {
						ci.ConfigFiles = append(ci.ConfigFiles, f)
					}
				}
			}

			var containerPid int
			if insp, err := d.inspect(ctx, entry.ID); err == nil {
				containerPid = insp.State.Pid
				ci.RestartCount = insp.RestartCount
				ci.StartedAt = insp.State.StartedAt
				ci.RestartPolicy = insp.HostConfig.RestartPolicy.Name
				ci.TTY = insp.Config.Tty
				if insp.State.Health != nil {
					ci.Health = insp.State.Health.Status
				}
				if insp.Config.Env != nil {
					ci.Env = insp.Config.Env
				}
				for _, m := range insp.Mounts {
					ci.Mounts = append(ci.Mounts, MountInfo{
						Type:        m.Type,
						Source:      m.Source,
						Destination: m.Destination,
						RW:          m.RW,
					})
				}
				for netName, n := range insp.NetworkSettings.Networks {
					ci.Networks = append(ci.Networks, NetworkInfo{
						Name:      netName,
						IPAddress: n.IPAddress,
						Gateway:   n.Gateway,
						Aliases:   n.Aliases,
					})
				}
				sort.Slice(ci.Networks, func(a, b int) bool {
					return ci.Networks[a].Name < ci.Networks[b].Name
				})
			}

			// Collect memory & CPU for running containers: prefer zero-overhead host cgroup read,
			// fall back to Docker one-shot stats API only if cgroup is unavailable.
			if entry.State == "running" {
				now := time.Now()
				var memOK, cpuOK bool
				var cpuNS uint64
				if containerPid > 0 {
					var memUsed, memLimit uint64
					memUsed, memLimit, memOK, cpuNS, cpuOK = readPIDCgroupUsage(containerPid, hostMemTotal)
					if memOK {
						ci.MemBytes = memUsed
						ci.MemLimit = memLimit
					}
					if cpuOK {
						ci.CPUPercent = defaultCPUTracker.Sample("container:"+entry.ID, cpuNS, now)
					}
				}
				if !memOK {
					statsSem <- struct{}{}
					memUsed, memLimit, sMemOK, sCPUNS, sCPUOK := d.oneShotStats(ctx, entry.ID, hostMemTotal)
					<-statsSem
					if sMemOK {
						ci.MemBytes = memUsed
						ci.MemLimit = memLimit
					}
					if sCPUOK && !cpuOK {
						ci.CPUPercent = defaultCPUTracker.Sample("container:"+entry.ID, sCPUNS, time.Now())
					}
				}
			}

			results[idx] = ci
		}(i, item)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		if results[i].State != results[j].State {
			if results[i].State == "running" {
				return true
			}
			if results[j].State == "running" {
				return false
			}
		}
		return results[i].Name < results[j].Name
	})
	return results, nil
}

func (d *DockerCollector) inspect(ctx context.Context, id string) (*dockerInspectResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+id+"/json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("inspect returned %d", resp.StatusCode)
	}
	var out dockerInspectResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

type dockerStatsResp struct {
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
}

func (d *DockerCollector) oneShotStats(ctx context.Context, id string, hostMemTotal uint64) (memUsed uint64, memLimit uint64, memOK bool, cpuNS uint64, cpuOK bool) {
	sctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, "http://docker/containers/"+id+"/stats?stream=0&one-shot=true", nil)
	if err != nil {
		return
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var st dockerStatsResp
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return
	}
	if st.MemoryStats.Usage > 0 {
		cache := st.MemoryStats.Stats["inactive_file"]
		if cache == 0 {
			cache = st.MemoryStats.Stats["total_inactive_file"]
		}
		if st.MemoryStats.Usage > cache {
			memUsed = st.MemoryStats.Usage - cache
		} else {
			memUsed = st.MemoryStats.Usage
		}
		if st.MemoryStats.Limit > 0 && (hostMemTotal == 0 || st.MemoryStats.Limit < hostMemTotal) {
			memLimit = st.MemoryStats.Limit
		}
		memOK = true
	}
	if st.CPUStats.CPUUsage.TotalUsage > 0 {
		cpuNS = st.CPUStats.CPUUsage.TotalUsage
		cpuOK = true
	}
	return
}

func (d *DockerCollector) StreamLogs(ctx context.Context, id string, tail string, follow bool, onLine func(stream string, line string)) error {
	if tail == "" {
		tail = "200"
	}
	insp, err := d.inspect(ctx, id)
	if err != nil {
		return err
	}

	followFlag := "0"
	if follow {
		followFlag = "1"
	}
	url := fmt.Sprintf("http://docker/containers/%s/logs?stdout=1&stderr=1&timestamps=1&tail=%s&follow=%s", id, tail, followFlag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := d.streamCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("docker logs status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	if insp.Config.Tty {
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			onLine("stdout", scanner.Text())
		}
		return scanner.Err()
	}

	// Demultiplex Docker 8-byte framed stream: [stream_type(1), 0, 0, 0, size(4 big-endian)]
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(resp.Body, hdr); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF || ctx.Err() != nil {
				return nil
			}
			return err
		}
		stream := "stdout"
		if hdr[0] == 2 {
			stream = "stderr"
		}
		size := binary.BigEndian.Uint32(hdr[4:8])
		if size == 0 {
			continue
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(resp.Body, payload); err != nil {
			if err == io.EOF || ctx.Err() != nil {
				return nil
			}
			return err
		}
		text := strings.TrimRight(string(payload), "\r\n")
		for _, line := range strings.Split(text, "\n") {
			onLine(stream, strings.TrimRight(line, "\r"))
		}
	}
}
