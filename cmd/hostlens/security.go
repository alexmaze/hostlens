package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"
	"gopkg.in/yaml.v3"
	"hostlens/internal/config"
	"hostlens/internal/release"
	"hostlens/internal/tunnel"
	"hostlens/internal/version"
)

func verifyRelease(args []string) error {
	if len(args) != 2 {
		return errors.New("verify-release DIR VERSION")
	}
	dir := args[0]
	return release.CheckDirectory(dir, strings.TrimPrefix(args[1], "v"), version.Version)
}

func readEnrollment() (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "一次性注册码: ")
		code, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(code)), err
	}
	s := bufio.NewScanner(os.Stdin)
	if !s.Scan() {
		return "", errors.New("missing enrollment code")
	}
	return strings.TrimSpace(s.Text()), nil
}

func enroll(c *config.Config, code string) error {
	if !strings.HasPrefix(code, "hle_") || len(code) != 68 {
		return errors.New("invalid enrollment code")
	}
	u, err := config.SecureURL(c.Agent.HubURL, false)
	if err != nil {
		return err
	}
	client, err := c.Agent.Client()
	if err != nil {
		return err
	}
	client.Timeout = 30 * time.Second
	if err = os.MkdirAll(filepath.Dir(c.FilePath), 0700); err != nil {
		return err
	}
	if _, err = c.LoadPolicy(); err != nil {
		return err
	}
	if _, err = os.Stat(c.FilePath); err == nil && c.Mode != "agent" {
		return errors.New("refusing to overwrite Hub config")
	}
	c.Mode = "agent"
	c.Agent.Token = ""
	c.Agent.TokenFile = "agent.token"
	// Keep the staged token on an ambiguous network failure. Offline enrollment
	// is only performed after revoking the previous credential.
	raw, digest := tunnel.NewCredential()
	path := c.LocalFile("agent.token.enrolling")
	if err = config.WritePrivate(path, []byte(raw)); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"token_hash": digest})
	req, err := http.NewRequest("POST", strings.TrimRight(u.String(), "/")+"/api/agent/enroll", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+code)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("注册失败 HTTP %d", resp.StatusCode)
	}
	var result struct {
		ID string `json:"node_id"`
	}
	if json.NewDecoder(resp.Body).Decode(&result) != nil || result.ID == "" {
		return errors.New("invalid enrollment response")
	}
	if err = os.Rename(path, c.LocalFile("agent.token")); err != nil {
		return err
	}
	if err = os.Remove(c.LocalFile("agent.token.next")); err != nil && !os.IsNotExist(err) {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return config.WritePrivate(c.FilePath, data)
}

func enableService(c *config.Config) error {
	if c.FilePath != "/etc/hostlens/agent.yaml" {
		return nil
	}
	const unit = `[Unit]
Description=HostLens Agent
After=network-online.target
Wants=network-online.target
[Service]
ExecStart=/usr/local/bin/hostlens -mode agent -config /etc/hostlens/agent.yaml
Restart=always
RestartSec=3
UMask=0077
[Install]
WantedBy=multi-user.target
`
	path := "/etc/systemd/system/hostlens-agent.service"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err = config.WritePrivate(path, []byte(unit)); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "hostlens-agent"}, {"restart", "hostlens-agent"}} {
		if err := exec.Command("systemctl", args...).Run(); err != nil {
			return err
		}
	}
	return nil
}

// migrateAgent is deliberately a local-only command for existing installations.
func migrateAgent(c *config.Config) error {
	if c.Mode != "agent" || c.Agent.HubURL == "" {
		return errors.New("expected existing agent")
	}
	raw, err := c.AgentToken()
	if err != nil {
		return err
	}
	// Only an old inline-token installation had implicit administration
	// rights. Reinstalling a new agent must preserve its read-only defaults.
	if c.Agent.Token == "" {
		_, err = c.LoadPolicy()
		return err
	}
	path := c.LocalFile("policy.yaml")
	if _, err = os.Lstat(path); os.IsNotExist(err) {
		roots := c.FileManager.AllowedRoots
		if len(roots) == 0 {
			roots = c.ScanDirs
		}
		if err = c.CheckRoots(roots); err != nil {
			return err
		}
		if len(roots) == 0 {
			return errors.New("请指定现有节点授权目录")
		}
		policy := config.Policy{AllowedRoots: roots, Permissions: config.Permissions{
			Monitoring: true, ContainerLogs: true, FileRead: true, FileWrite: true,
			HostTerminal: c.Terminal.IsEnabled(), DockerTerminal: c.Terminal.IsEnabled(),
			ConfigRead: true, ConfigWrite: true, SelfUpgrade: true, XrayControl: true, SubscriptionRelay: true,
		}}
		data, err := yaml.Marshal(policy)
		if err != nil {
			return err
		}
		if err = config.WritePrivate(path, data); err != nil {
			return err
		}
	}
	if _, err = c.LoadPolicy(); err != nil {
		return err
	}
	if err = config.WritePrivate(c.LocalFile("agent.token"), []byte(raw)); err != nil {
		return err
	}
	c.Agent.Token = ""
	c.Agent.TokenFile = "agent.token"
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return config.WriteRawFileAtomic(c.FilePath, string(data))
}
