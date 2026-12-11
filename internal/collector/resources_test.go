package collector

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseProcCgroup(t *testing.T) {
	v2 := "0::/system.slice/caddy.service\n"
	got := parseProcCgroup(v2)
	if got.v2Path != "/system.slice/caddy.service" {
		t.Fatalf("expected v2Path /system.slice/caddy.service, got %q", got.v2Path)
	}

	v1 := `12:memory:/system.slice/nginx.service
11:cpu,cpuacct:/system.slice/nginx.service
1:name=systemd:/system.slice/nginx.service
`
	got = parseProcCgroup(v1)
	if got.v1MemPath != "/system.slice/nginx.service" {
		t.Fatalf("expected v1MemPath /system.slice/nginx.service, got %q", got.v1MemPath)
	}
	if got.v1CPUPath != "/system.slice/nginx.service" {
		t.Fatalf("expected v1CPUPath /system.slice/nginx.service, got %q", got.v1CPUPath)
	}
}

func TestExtractSystemdService(t *testing.T) {
	cases := []struct {
		in      string
		wantSvc string
		wantSub string
	}{
		{"/system.slice/caddy.service", "caddy", "/system.slice/caddy.service"},
		{"/system.slice/system-postgresql.slice/postgresql@15-main.service", "postgresql@15-main", "/system.slice/system-postgresql.slice/postgresql@15-main.service"},
		{"/system.slice/docker-abc123.scope", "", ""},
		{"/user.slice/user-0.slice/user@0.service/app.slice/foo.scope", "", ""},
		{"/user.slice/user-1000.slice/user@1000.service/app.slice/mybot.service", "mybot", "/user.slice/user-1000.slice/user@1000.service/app.slice/mybot.service"},
		{"/", "", ""},
	}
	for _, tc := range cases {
		svc, sub := extractSystemdService(tc.in)
		if svc != tc.wantSvc || sub != tc.wantSub {
			t.Errorf("extractSystemdService(%q) = (%q, %q), want (%q, %q)", tc.in, svc, sub, tc.wantSvc, tc.wantSub)
		}
	}
}

func TestParseProcStatCPUNanos(t *testing.T) {
	// Fields: pid (comm with ) space) state ppid pgrp session tty_nr tpgid flags minflt cminflt majflt cmajflt utime stime
	line := "1234 (my (app) proc) S 1 1234 1234 0 -1 4194304 100 0 0 0 150 50 0 0 20 0 1 0 12345"
	ns, ok := parseProcStatCPUNanos(line)
	if !ok {
		t.Fatalf("expected ok=true")
	}
	// (150 + 50) ticks * 10_000_000 ns = 2_000_000_000 ns
	if ns != 2_000_000_000 {
		t.Fatalf("got %d, want 2000000000", ns)
	}
}

func TestCPUTracker(t *testing.T) {
	tr := newCPUTracker()
	t0 := time.Now()
	if got := tr.Sample("k1", 1_000_000_000, t0); got != nil {
		t.Fatalf("first sample should be nil, got %v", *got)
	}
	// +2s CPU time over 1s wall time -> 200.0% (2 cores saturated)
	got := tr.Sample("k1", 3_000_000_000, t0.Add(time.Second))
	if got == nil || *got != 200.0 {
		t.Fatalf("expected 200.0, got %v", got)
	}
	// Counter reset -> nil
	if reset := tr.Sample("k1", 100, t0.Add(2*time.Second)); reset != nil {
		t.Fatalf("expected nil on counter reset, got %v", *reset)
	}
}

func TestReadCgroupV2Files(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "memory.current"), []byte("300000000\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "memory.stat"), []byte("anon 100000000\ninactive_file 50000000\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "memory.max"), []byte("1073741824\n"), 0644)
	_ = os.WriteFile(filepath.Join(dir, "cpu.stat"), []byte("usage_usec 123456\nuser_usec 100000\n"), 0644)

	used, limit, ok := readCgroupV2Memory(dir, 4*1024*1024*1024)
	if !ok {
		t.Fatalf("readCgroupV2Memory failed")
	}
	if used != 250000000 {
		t.Fatalf("used = %d, want 250000000", used)
	}
	if limit != 1073741824 {
		t.Fatalf("limit = %d, want 1073741824", limit)
	}

	cpuNS, ok := readCgroupV2CPUNanos(dir)
	if !ok || cpuNS != 123456000 {
		t.Fatalf("cpuNS = %d (ok=%v), want 123456000", cpuNS, ok)
	}
}
