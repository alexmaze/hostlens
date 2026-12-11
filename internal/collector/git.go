package collector

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type GitInfo struct {
	IsRepo        bool   `json:"is_repo"`
	Branch        string `json:"branch,omitempty"`
	CommitHash    string `json:"commit_hash,omitempty"`
	CommitMessage string `json:"commit_message,omitempty"`
	CommitDate    string `json:"commit_date,omitempty"`
	RemoteURL     string `json:"remote_url,omitempty"`
	DirtyCount    int    `json:"dirty_count"`
}

type ConfigFileRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

var interestingConfigNames = []string{
	"docker-compose.yaml",
	"docker-compose.yml",
	"compose.yaml",
	"compose.yml",
	".env",
	".env.local",
	".env.production",
	"Dockerfile",
	"Caddyfile",
	"config.yaml",
	"config.yml",
	"config.json",
	"package.json",
	"go.mod",
	"pyproject.toml",
	"Makefile",
}

func InspectGit(ctx context.Context, dir string) *GitInfo {
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return nil
	}

	gctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	info := &GitInfo{IsRepo: true}

	if out, err := runGit(gctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = strings.TrimSpace(out)
	}
	if out, err := runGit(gctx, dir, "log", "-1", "--format=%h%x1f%s%x1f%cr"); err == nil {
		parts := strings.Split(strings.TrimSpace(out), "\x1f")
		if len(parts) >= 1 {
			info.CommitHash = parts[0]
		}
		if len(parts) >= 2 {
			info.CommitMessage = parts[1]
		}
		if len(parts) >= 3 {
			info.CommitDate = parts[2]
		}
	}
	if out, err := runGit(gctx, dir, "remote", "get-url", "origin"); err == nil {
		info.RemoteURL = strings.TrimSpace(out)
	}
	if out, err := runGit(gctx, dir, "status", "--porcelain"); err == nil {
		trimmed := strings.TrimSpace(out)
		if trimmed != "" {
			info.DirtyCount = len(strings.Split(trimmed, "\n"))
		}
	}
	return info
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{"-c", "safe.directory=*"}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

func ListProjectConfigFiles(dir string, extraFiles []string) []ConfigFileRef {
	seen := make(map[string]bool)
	refs := make([]ConfigFileRef, 0)

	addFile := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil || seen[abs] {
			return
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() {
			return
		}
		seen[abs] = true
		label := filepath.Base(abs)
		if dir != "" {
			if rel, err := filepath.Rel(dir, abs); err == nil && !strings.HasPrefix(rel, "..") {
				label = rel
			}
		}
		refs = append(refs, ConfigFileRef{
			Name: label,
			Path: abs,
			Size: st.Size(),
		})
	}

	for _, f := range extraFiles {
		addFile(f)
	}
	if dir != "" {
		for _, name := range interestingConfigNames {
			addFile(filepath.Join(dir, name))
		}
	}
	return refs
}

func ScanWorkspaceDirs(scanDirs []string) []string {
	seen := make(map[string]bool)
	var dirs []string

	isProjectDir := func(p string) bool {
		checks := []string{".git", "docker-compose.yaml", "docker-compose.yml", "compose.yaml", "compose.yml", "package.json", "go.mod", "pyproject.toml"}
		for _, c := range checks {
			if _, err := os.Stat(filepath.Join(p, c)); err == nil {
				return true
			}
		}
		return false
	}

	for _, root := range scanDirs {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		st, err := os.Stat(absRoot)
		if err != nil || !st.IsDir() {
			continue
		}
		if isProjectDir(absRoot) && !seen[absRoot] {
			seen[absRoot] = true
			dirs = append(dirs, absRoot)
		}
		entries, err := os.ReadDir(absRoot)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			sub := filepath.Join(absRoot, e.Name())
			if isProjectDir(sub) && !seen[sub] {
				seen[sub] = true
				dirs = append(dirs, sub)
			}
		}
	}
	sort.Strings(dirs)
	return dirs
}
