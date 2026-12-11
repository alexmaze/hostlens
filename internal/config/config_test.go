package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateYAML_Hub(t *testing.T) {
	validHub := `
listen: "0.0.0.0:3083"
docker_socket: "/var/run/docker.sock"
caddyfile: "/etc/caddy/Caddyfile"
scan_dirs:
  - "/nonexistent/dir"
public_ip_url: "https://api.ipify.org"
`
	if _, err := ValidateYAML(validHub, "hub"); err != nil {
		t.Fatalf("expected valid hub yaml, got error: %v", err)
	}

	cases := []struct {
		name string
		yaml string
	}{
		{"empty", "   \n  "},
		{"unknown field", "listen: '0.0.0.0:3083'\nscan_dir:\n  - /tmp\n"},
		{"switch mode to agent", "mode: agent\nlisten: '0.0.0.0:3083'\n"},
		{"invalid listen", "listen: 'not-a-host-port'\n"},
		{"invalid listen port", "listen: '0.0.0.0:99999'\n"},
		{"invalid public_url", "public_url: 'ftp://example.com'\n"},
		{"invalid public_ip_url", "public_ip_url: 'not-a-url'\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateYAML(tc.yaml, "hub"); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestValidateYAML_Agent(t *testing.T) {
	validAgent := `
mode: "agent"
docker_socket: "/var/run/docker.sock"
caddyfile: "/etc/caddy/Caddyfile"
scan_dirs:
  - "/root/workspace"
agent:
  hub_url: "https://hub.example.com"
  token: "hl_secret"
  heartbeat_seconds: 5
  snapshot_seconds: 30
`
	if _, err := ValidateYAML(validAgent, "agent"); err != nil {
		t.Fatalf("expected valid agent yaml, got error: %v", err)
	}

	cases := []struct {
		name string
		yaml string
	}{
		{"switch mode to hub", "mode: hub\nagent:\n  hub_url: https://a.com\n  token: abc\n"},
		{"missing hub_url", "mode: agent\nagent:\n  token: abc\n"},
		{"bad hub_url scheme", "mode: agent\nagent:\n  hub_url: ftp://a.com\n  token: abc\n"},
		{"missing token", "mode: agent\nagent:\n  hub_url: https://a.com\n"},
		{"negative heartbeat", "mode: agent\nagent:\n  hub_url: https://a.com\n  token: abc\n  heartbeat_seconds: -1\n"},
		{"unknown field", "mode: agent\nfoo_bar: 1\nagent:\n  hub_url: https://a.com\n  token: abc\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateYAML(tc.yaml, "agent"); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestWriteRawFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.yaml")

	original := "mode: agent\n# comment\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	updated := "mode: agent\n# updated\n"
	if err := WriteRawFileAtomic(path, updated); err != nil {
		t.Fatalf("WriteRawFileAtomic failed: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != updated {
		t.Fatalf("content mismatch: got %q, want %q", string(got), updated)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perm mismatch: got %o, want 0600", info.Mode().Perm())
	}

	bak, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("expected backup file: %v", err)
	}
	if string(bak) != original {
		t.Fatalf("backup mismatch: got %q, want %q", string(bak), original)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".hostlens-cfg-") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}
