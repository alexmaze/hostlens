package collector

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

type CronJob struct {
	Source   string `json:"source"`
	Schedule string `json:"schedule"`
	User     string `json:"user,omitempty"`
	Command  string `json:"command"`
}

type SystemdTimer struct {
	Unit      string `json:"unit"`
	Activates string `json:"activates"`
	Next      string `json:"next"`
	Last      string `json:"last"`
}

type CronData struct {
	Jobs   []CronJob      `json:"jobs"`
	Timers []SystemdTimer `json:"timers"`
}

func CollectCron(ctx context.Context) CronData {
	return CronData{
		Jobs:   collectCronJobs(ctx),
		Timers: collectSystemdTimers(ctx),
	}
}

var userCrontabDirs = []string{
	"/var/spool/cron/crontabs", // Debian / Ubuntu
	"/var/spool/cron",          // RHEL / CentOS / Rocky / Alpine
}

func collectCronJobs(ctx context.Context) []CronJob {
	jobs := []CronJob{}
	seenUsers := map[string]bool{}

	// All users' crontabs in spool directories (requires root / crontab group)
	for _, dir := range userCrontabDirs {
		jobs = append(jobs, collectUserCrontabDir(dir, seenUsers)...)
	}

	// Fallback to current user's crontab if not already collected from spool
	curUser := currentUsername()
	if curUser == "" || !seenUsers[curUser] {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(cctx, "crontab", "-l").Output(); err == nil {
			source := "crontab (current user)"
			if curUser != "" {
				source = "crontab (" + curUser + ")"
			}
			parsed := parseCrontab(string(out), source, false)
			for i := range parsed {
				if curUser != "" {
					parsed[i].User = curUser
				}
			}
			jobs = append(jobs, parsed...)
		}
	}

	// /etc/crontab
	if raw, err := os.ReadFile("/etc/crontab"); err == nil {
		jobs = append(jobs, parseCrontab(string(raw), "/etc/crontab", true)...)
	}

	// /etc/cron.d/*
	if entries, err := os.ReadDir("/etc/cron.d"); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join("/etc/cron.d", e.Name())
			if raw, err := os.ReadFile(p); err == nil {
				jobs = append(jobs, parseCrontab(string(raw), p, true)...)
			}
		}
	}

	return jobs
}

func collectUserCrontabDir(dir string, seenUsers map[string]bool) []CronJob {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var jobs []CronJob
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "tmp.") {
			continue
		}
		if seenUsers[name] {
			continue
		}
		p := filepath.Join(dir, name)
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		seenUsers[name] = true
		parsed := parseCrontab(string(raw), p, false)
		for i := range parsed {
			parsed[i].User = name
		}
		jobs = append(jobs, parsed...)
	}
	return jobs
}

func currentUsername() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

func parseCrontab(content, source string, hasUserCol bool) []CronJob {
	var jobs []CronJob
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Skip env assignments like SHELL=/bin/sh
		if strings.Contains(line, "=") && !strings.HasPrefix(line, "@") && !strings.HasPrefix(line, "*") && (line[0] < '0' || line[0] > '9') {
			continue
		}
		fields := strings.Fields(line)
		if strings.HasPrefix(fields[0], "@") {
			minCols := 2
			if hasUserCol {
				minCols = 3
			}
			if len(fields) < minCols {
				continue
			}
			job := CronJob{Source: source, Schedule: fields[0]}
			if hasUserCol {
				job.User = fields[1]
				job.Command = strings.Join(fields[2:], " ")
			} else {
				job.Command = strings.Join(fields[1:], " ")
			}
			jobs = append(jobs, job)
			continue
		}

		minCols := 6
		if hasUserCol {
			minCols = 7
		}
		if len(fields) < minCols {
			continue
		}
		job := CronJob{
			Source:   source,
			Schedule: strings.Join(fields[:5], " "),
		}
		if hasUserCol {
			job.User = fields[5]
			job.Command = strings.Join(fields[6:], " ")
		} else {
			job.Command = strings.Join(fields[5:], " ")
		}
		jobs = append(jobs, job)
	}
	return jobs
}

func collectSystemdTimers(ctx context.Context) []SystemdTimer {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "list-timers", "--all", "--no-pager", "--no-legend").Output()
	if err != nil {
		return []SystemdTimer{}
	}

	timers := make([]SystemdTimer, 0)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Find .timer token to split reliably
		fields := strings.Fields(line)
		timerIdx := -1
		for i, f := range fields {
			if strings.HasSuffix(f, ".timer") {
				timerIdx = i
				break
			}
		}
		if timerIdx == -1 {
			continue
		}
		unit := fields[timerIdx]
		activates := ""
		if timerIdx+1 < len(fields) {
			activates = fields[timerIdx+1]
		}
		// Remaining prefix contains NEXT, LEFT, LAST, PASSED
		prefix := strings.Join(fields[:timerIdx], " ")
		nextStr, lastStr := parseTimerTimestamps(prefix)
		timers = append(timers, SystemdTimer{
			Unit:      unit,
			Activates: activates,
			Next:      nextStr,
			Last:      lastStr,
		})
	}
	return timers
}

func parseTimerTimestamps(prefix string) (string, string) {
	// Split on 2+ spaces if present, otherwise return raw prefix
	parts := strings.Split(prefix, "  ")
	var nonEmpty []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	if len(nonEmpty) >= 3 {
		return nonEmpty[0], nonEmpty[2]
	}
	if len(nonEmpty) >= 1 {
		return nonEmpty[0], ""
	}
	return prefix, ""
}
