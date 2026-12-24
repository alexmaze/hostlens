package collector

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"hostlens/internal/config"
	"hostlens/internal/meta"
)

type DomainRoute struct {
	Domains       []string        `json:"domains"`
	Primary       string          `json:"primary"`
	Upstreams     []CaddyUpstream `json:"upstreams"`
	HasBasicAuth  bool            `json:"has_basic_auth"`
	HasRespond    bool            `json:"has_respond"`
	RawBlock      string          `json:"raw_block"`
	SourceFile    string          `json:"source_file"`
	LineStart     int             `json:"line_start"`
	LineEnd       int             `json:"line_end"`
	ProjectID     string          `json:"project_id,omitempty"`
	ProjectName   string          `json:"project_name,omitempty"`
	TargetSummary string          `json:"target_summary,omitempty"`
	Status        string          `json:"status"` // up | down | static | unknown
	NodeID        string          `json:"node_id,omitempty"`
	NodeName      string          `json:"node_name,omitempty"`
}

type ProjectSummary struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Kind        string           `json:"kind"`   // compose | container | host | workspace
	Status      string           `json:"status"` // running | partial | stopped | idle
	WorkDir     string           `json:"work_dir,omitempty"`
	ConfigFiles []ConfigFileRef  `json:"config_files"`
	Git         *GitInfo         `json:"git,omitempty"`
	Containers  []ContainerInfo  `json:"containers"`
	Domains     []DomainRoute    `json:"domains"`
	HostPorts   []ListeningPort  `json:"host_ports"`
	MemBytes    uint64           `json:"mem_bytes,omitempty"`
	CPUPercent  *float64         `json:"cpu_percent,omitempty"`
	Meta        meta.ProjectMeta `json:"meta"`
	NodeID      string           `json:"node_id,omitempty"`
	NodeName    string           `json:"node_name,omitempty"`
}

type ConfigFileContent struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
}

// ReadWhitelistedConfigFile reads a file only if its absolute path is in allowedFiles.
func ReadWhitelistedConfigFile(cfg *config.Config, reqPath string, allowedFiles map[string]bool) (*ConfigFileContent, int, error) {
	if reqPath == "" {
		return nil, 400, fmt.Errorf("missing path parameter")
	}
	abs, err := filepath.Abs(reqPath)
	if err != nil {
		return nil, 400, fmt.Errorf("invalid path")
	}
	if !allowedFiles[abs] {
		return nil, 403, fmt.Errorf("file is not in discovered config whitelist")
	}
	// A discovered config may be inside HostLens itself or be a link to
	// private state. Apply the same protected paths as the file manager.
	if cfg.CheckRoots([]string{abs}) != nil || strings.TrimSpace(abs) != abs {
		return nil, 403, fmt.Errorf("protected config path")
	}
	before, err := os.Lstat(abs)
	if err != nil || !before.Mode().IsRegular() {
		return nil, 403, fmt.Errorf("regular file required")
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, 404, err
	}
	defer f.Close()
	if after, err := f.Stat(); err != nil || !os.SameFile(before, after) {
		return nil, 403, fmt.Errorf("config file changed")
	}

	const maxBytes = 512 * 1024
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, 500, err
	}
	truncated := false
	if len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	return &ConfigFileContent{
		Path:      abs,
		Name:      filepath.Base(abs),
		Content:   string(data),
		Truncated: truncated,
	}, 200, nil
}

type Snapshot struct {
	Projects     []ProjectSummary `json:"projects"`
	Domains      []DomainRoute    `json:"domains"`
	Containers   []ContainerInfo  `json:"containers"`
	AllowedFiles map[string]bool  `json:"-"`
}

type Aggregator struct {
	cfg    *config.Config
	docker *DockerCollector
	meta   *meta.Store
}

func NewAggregator(cfg *config.Config, docker *DockerCollector, metaStore *meta.Store) *Aggregator {
	return &Aggregator{
		cfg:    cfg,
		docker: docker,
		meta:   metaStore,
	}
}

func (a *Aggregator) Build(ctx context.Context) Snapshot {
	var (
		containers []ContainerInfo
		caddySites []CaddySite
		hostPorts  []ListeningPort
		scanDirs   []string
		wg         sync.WaitGroup
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		if c, err := a.docker.ListContainers(ctx); err == nil {
			containers = c
		}
	}()
	go func() {
		defer wg.Done()
		if a.cfg.Caddyfile != "" {
			if s, err := ParseCaddyfile(a.cfg.Caddyfile); err == nil {
				caddySites = s
			}
		}
	}()
	go func() {
		defer wg.Done()
		hostPorts = collectListeningPorts(ctx)
	}()
	go func() {
		defer wg.Done()
		scanDirs = ScanWorkspaceDirs(a.cfg.ScanDirs)
	}()
	wg.Wait()

	// Auto-discover Caddyfile from running Caddy Docker containers or /etc/caddy/Caddyfile
	// when the configured caddyfile path does not exist on this host.
	caddyfilePath := a.cfg.Caddyfile
	if len(caddySites) == 0 {
		if detected := discoverCaddyfile(containers); detected != "" && detected != caddyfilePath {
			if s, err := ParseCaddyfile(detected); err == nil {
				caddySites = s
				caddyfilePath = detected
			}
		}
	}

	var allMeta map[string]meta.ProjectMeta
	if a.meta != nil {
		allMeta = a.meta.All()
	} else {
		allMeta = make(map[string]meta.ProjectMeta)
	}
	projectsMap := make(map[string]*ProjectSummary)
	dirToProjID := make(map[string]string)

	// 1. Group containers into Compose projects or standalone containers
	for _, c := range containers {
		var projID, projName, kind string
		if c.ComposeProject != "" {
			projID = "compose:" + c.ComposeProject
			projName = c.ComposeProject
			kind = "compose"
		} else {
			projID = "container:" + c.Name
			projName = c.Name
			kind = "container"
		}

		p, ok := projectsMap[projID]
		if !ok {
			p = &ProjectSummary{
				ID:          projID,
				Name:        projName,
				Kind:        kind,
				WorkDir:     c.WorkDir,
				ConfigFiles: []ConfigFileRef{},
				Containers:  []ContainerInfo{},
				Domains:     []DomainRoute{},
				HostPorts:   []ListeningPort{},
				Meta:        allMeta[projID],
			}
			projectsMap[projID] = p
		}
		if p.WorkDir == "" && c.WorkDir != "" {
			p.WorkDir = c.WorkDir
		}
		p.Containers = append(p.Containers, c)
	}

	// Build container lookup index for Caddy matching (name, compose service, aliases)
	containerByHost := make(map[string]ContainerInfo)
	containerProjID := make(map[string]string)
	for _, p := range projectsMap {
		if p.WorkDir != "" {
			if abs, err := filepath.Abs(p.WorkDir); err == nil {
				dirToProjID[abs] = p.ID
			}
		}
		for _, c := range p.Containers {
			containerProjID[c.ID] = p.ID
			containerByHost[strings.ToLower(c.Name)] = c
			if c.ComposeService != "" {
				containerByHost[strings.ToLower(c.ComposeService)] = c
				if c.ComposeProject != "" {
					containerByHost[strings.ToLower(c.ComposeProject+"-"+c.ComposeService)] = c
				}
			}
			for _, n := range c.Networks {
				for _, alias := range n.Aliases {
					if alias != "" && alias != c.ShortID {
						containerByHost[strings.ToLower(alias)] = c
					}
				}
			}
		}
	}

	// Index host listening ports by port number
	portToHostProc := make(map[int]ListeningPort)
	for _, lp := range hostPorts {
		if _, exists := portToHostProc[lp.Port]; !exists || lp.Process != "" {
			portToHostProc[lp.Port] = lp
		}
	}

	// 2. Match Caddy sites to Docker containers or Host listening ports
	domains := make([]DomainRoute, 0, len(caddySites))
	for _, site := range caddySites {
		dr := DomainRoute{
			Domains:      site.Domains,
			Primary:      site.Primary,
			Upstreams:    site.Upstreams,
			HasBasicAuth: site.HasBasicAuth,
			HasRespond:   site.HasRespond,
			RawBlock:     site.RawBlock,
			SourceFile:   site.SourceFile,
			LineStart:    site.LineStart,
			LineEnd:      site.LineEnd,
			Status:       "unknown",
		}

		if len(site.Upstreams) == 0 && site.HasRespond {
			dr.Status = "static"
			dr.TargetSummary = "static respond"
		}

		matched := false
		for _, up := range site.Upstreams {
			hostLower := strings.ToLower(up.Host)
			// Try container match
			if c, ok := containerByHost[hostLower]; ok {
				pid := containerProjID[c.ID]
				dr.ProjectID = pid
				dr.ProjectName = projectsMap[pid].Name
				dr.TargetSummary = up.Target + " (" + c.Name + ")"
				if c.State == "running" {
					dr.Status = "up"
				} else {
					dr.Status = "down"
				}
				projectsMap[pid].Domains = append(projectsMap[pid].Domains, dr)
				matched = true
				break
			}

			// Try host gateway / localhost port match (e.g. 172.18.0.1:3080, 127.0.0.1:8001)
			if isHostTarget(up.Host) && up.Port != "" {
				portNum, err := strconv.Atoi(up.Port)
				if err == nil {
					if lp, ok := portToHostProc[portNum]; ok {
						dr.Status = "up"
						dr.TargetSummary = up.Target + " (" + lp.Process + ")"

						// Check if this host process's cwd matches an existing project (skip generic / or /root)
						var pid string
						isSpecificCwd := lp.Cwd != "" && lp.Cwd != "/" && lp.Cwd != "/root" && lp.Cwd != "/home"
						if isSpecificCwd {
							if abs, err := filepath.Abs(lp.Cwd); err == nil {
								pid = dirToProjID[abs]
							}
						}
						if pid == "" {
							// Create a host-native project entry for this Caddy-exposed service
							name := deriveHostServiceName(site.Primary, lp)
							pid = "host:" + name
							if _, exists := projectsMap[pid]; !exists {
								workDir := ""
								if isSpecificCwd {
									workDir = lp.Cwd
								}
								projectsMap[pid] = &ProjectSummary{
									ID:          pid,
									Name:        name,
									Kind:        "host",
									Status:      "running",
									WorkDir:     workDir,
									ConfigFiles: []ConfigFileRef{},
									Containers:  []ContainerInfo{},
									Domains:     []DomainRoute{},
									HostPorts:   []ListeningPort{},
									Meta:        allMeta[pid],
								}
								if isSpecificCwd {
									if abs, err := filepath.Abs(lp.Cwd); err == nil {
										dirToProjID[abs] = pid
									}
								}
							}
						}
						dr.ProjectID = pid
						dr.ProjectName = projectsMap[pid].Name
						projectsMap[pid].Domains = append(projectsMap[pid].Domains, dr)
						projectsMap[pid].HostPorts = appendPortUnique(projectsMap[pid].HostPorts, lp)
						matched = true
						break
					} else {
						dr.Status = "down"
						dr.TargetSummary = up.Target + " (not listening)"
					}
				}
			}
		}

		if !matched && len(site.Upstreams) > 0 && dr.TargetSummary == "" {
			dr.TargetSummary = site.Upstreams[0].Target
		}
		domains = append(domains, dr)
	}

	// 3. Add scanned workspace directories that aren't already represented
	for _, dir := range scanDirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if _, exists := dirToProjID[abs]; exists {
			continue
		}
		name := filepath.Base(abs)
		pid := "workspace:" + name
		if _, exists := projectsMap[pid]; exists {
			pid = "workspace:" + abs
		}
		projectsMap[pid] = &ProjectSummary{
			ID:          pid,
			Name:        name,
			Kind:        "workspace",
			Status:      "idle",
			WorkDir:     abs,
			ConfigFiles: []ConfigFileRef{},
			Containers:  []ContainerInfo{},
			Domains:     []DomainRoute{},
			HostPorts:   []ListeningPort{},
			Meta:        allMeta[pid],
		}
		dirToProjID[abs] = pid
	}

	// 4. Enrich each project with Git info, config files, and computed status
	allowedFiles := make(map[string]bool)
	if caddyfilePath != "" {
		if abs, err := filepath.Abs(caddyfilePath); err == nil {
			allowedFiles[abs] = true
		}
	}
	for _, d := range domains {
		if d.SourceFile != "" {
			allowedFiles[d.SourceFile] = true
		}
	}

	projects := make([]*ProjectSummary, 0, len(projectsMap))
	for _, p := range projectsMap {
		projects = append(projects, p)
	}

	var enrichWG sync.WaitGroup
	var allowMu sync.Mutex
	for _, p := range projects {
		enrichWG.Add(1)
		go func(proj *ProjectSummary) {
			defer enrichWG.Done()

			// Compute status for container/compose projects
			if len(proj.Containers) > 0 {
				running := 0
				for _, c := range proj.Containers {
					if c.State == "running" {
						running++
					}
				}
				if running == len(proj.Containers) {
					proj.Status = "running"
				} else if running > 0 {
					proj.Status = "partial"
				} else {
					proj.Status = "stopped"
				}
			}

			// Aggregate memory & CPU across running containers and deduplicated host/systemd services
			var totalMem uint64
			var totalCPU float64
			hasCPU := false
			for _, c := range proj.Containers {
				if c.State != "running" {
					continue
				}
				totalMem += c.MemBytes
				if c.CPUPercent != nil {
					totalCPU += *c.CPUPercent
					hasCPU = true
				}
			}
			seenHostRes := make(map[string]bool)
			for _, hp := range proj.HostPorts {
				var resKey string
				if hp.SystemdService != "" {
					resKey = "systemd:" + hp.SystemdService
				} else if hp.PID > 0 {
					resKey = "pid:" + strconv.Itoa(hp.PID)
				} else {
					continue
				}
				if seenHostRes[resKey] {
					continue
				}
				seenHostRes[resKey] = true
				totalMem += hp.MemBytes
				if hp.CPUPercent != nil {
					totalCPU += *hp.CPUPercent
					hasCPU = true
				}
			}
			proj.MemBytes = totalMem
			if hasCPU {
				rounded := math.Round(totalCPU*10) / 10
				proj.CPUPercent = &rounded
			}

			// Collect extra config files from compose labels
			var extraFiles []string
			for _, c := range proj.Containers {
				extraFiles = append(extraFiles, c.ConfigFiles...)
			}
			proj.ConfigFiles = ListProjectConfigFiles(proj.WorkDir, extraFiles)
			proj.Git = InspectGit(ctx, proj.WorkDir)

			allowMu.Lock()
			for _, cf := range proj.ConfigFiles {
				allowedFiles[cf.Path] = true
			}
			allowMu.Unlock()
		}(p)
	}
	enrichWG.Wait()

	// Sort projects: running first, then partial, then stopped, then idle; within same status by name
	statusRank := map[string]int{"running": 0, "partial": 1, "stopped": 2, "idle": 3}
	sort.Slice(projects, func(i, j int) bool {
		ri, rj := statusRank[projects[i].Status], statusRank[projects[j].Status]
		if ri != rj {
			return ri < rj
		}
		if len(projects[i].Domains) != len(projects[j].Domains) {
			return len(projects[i].Domains) > len(projects[j].Domains)
		}
		return projects[i].Name < projects[j].Name
	})

	outProjects := make([]ProjectSummary, len(projects))
	for i, p := range projects {
		outProjects[i] = *p
	}

	return Snapshot{
		Projects:     outProjects,
		Domains:      domains,
		Containers:   containers,
		AllowedFiles: allowedFiles,
	}
}

func isHostTarget(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "host.docker.internal" || strings.HasPrefix(host, "172.")
}

func deriveHostServiceName(primaryDomain string, lp ListeningPort) string {
	if lp.Cwd != "" && lp.Cwd != "/" && lp.Cwd != "/root" {
		base := filepath.Base(lp.Cwd)
		if base != "" && base != "." {
			return base
		}
	}
	if idx := strings.Index(primaryDomain, "."); idx > 0 {
		return primaryDomain[:idx]
	}
	if lp.Process != "" {
		return lp.Process
	}
	return "port-" + strconv.Itoa(lp.Port)
}

func appendPortUnique(list []ListeningPort, lp ListeningPort) []ListeningPort {
	for _, existing := range list {
		if existing.Port == lp.Port && existing.Proto == lp.Proto {
			return list
		}
	}
	return append(list, lp)
}

func discoverCaddyfile(containers []ContainerInfo) string {
	fileExists := func(p string) bool {
		if p == "" {
			return false
		}
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}

	// Check running Caddy containers first, then stopped ones.
	for _, wantRunning := range []bool{true, false} {
		for _, c := range containers {
			if (c.State == "running") != wantRunning {
				continue
			}
			nameLower := strings.ToLower(c.Name)
			imgLower := strings.ToLower(c.Image)
			if !strings.Contains(nameLower, "caddy") && !strings.Contains(imgLower, "caddy") {
				continue
			}
			for _, m := range c.Mounts {
				dst := strings.TrimRight(m.Destination, "/")
				if dst == "/etc/caddy/Caddyfile" || strings.HasSuffix(dst, "/Caddyfile") {
					if fileExists(m.Source) {
						return m.Source
					}
				}
				if dst == "/etc/caddy" {
					cand := filepath.Join(m.Source, "Caddyfile")
					if fileExists(cand) {
						return cand
					}
				}
			}
		}
	}

	if fileExists("/etc/caddy/Caddyfile") {
		return "/etc/caddy/Caddyfile"
	}
	return ""
}
