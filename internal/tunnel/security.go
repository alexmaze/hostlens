package tunnel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hostlens/internal/config"
	"hostlens/internal/terminal"
	"hostlens/internal/xray"
	"os"
)

const (
	CapPolicy       = "policy_v1"
	MethodPolicyGet = "hostlens.policy.get"
	MethodPolicyPut = "hostlens.policy.put"
	CapSecure       = "verified_tls_v1"
	CapSigned       = "signed_upgrade_v1"
	CapRotate       = "rotate_v1"
	MethodRotate    = "credential.prepare"
)

func NewCredential() (string, string) {
	var b [32]byte
	rand.Read(b[:])
	raw := "hl_" + hex.EncodeToString(b[:])
	return raw, CredentialHash(raw)
}
func CredentialHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Reuse a prepared secret until the Hub accepts it. A failed prepare never
// overwrites the last working credential.
func (a *Agent) prepareRotation() (string, error) {
	if a.cfg.FilePath == "" {
		return "", errors.New("需要配置文件")
	}
	a.rotation.Lock()
	defer a.rotation.Unlock()
	path := a.cfg.LocalFile("agent.token.next")
	if b, err := os.ReadFile(path); err == nil {
		return CredentialHash(string(b)), nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	raw, digest := NewCredential()
	return digest, config.WritePrivate(path, []byte(raw))
}

func (a *Agent) capabilities() []string {
	p := a.permissions
	caps := []string{CapAdaptiveReport, CapSecure, CapSigned}
	if a.cfg.FilePath != "" {
		caps = append(caps, CapRotate, CapPolicy)
	}
	add := func(allowed bool, name string) {
		if allowed {
			caps = append(caps, name)
		}
	}
	add(p.Monitoring || p.XrayControl, CapXray)
	add(p.XrayControl, "xray_control")
	caps = append(caps, "xray_policy_v1")
	add(p.XrayManage, xray.Capability)
	add(p.XrayManage && p.XrayFirewall, "xray_firewall")
	add(p.FileRead, CapFileManager)
	add(p.FileWrite, "file_write")
	add(p.SelfUpgrade, CapSelfUpgrade)
	add(p.ConfigRead, CapHostLensConfig)
	add(p.ConfigWrite, "config_write")
	add((p.HostTerminal || p.DockerTerminal) && a.term.Enabled(), CapTerminal)
	add(p.HostTerminal && a.term.Enabled(), "host_terminal")
	add(p.DockerTerminal && a.term.Enabled(), "docker_terminal")
	add(p.SubscriptionRelay, CapSubscription)
	add(p.ContainerLogs, "container_logs")
	return caps
}

func (a *Agent) allows(e Envelope) bool {
	p := a.permissions
	switch e.Method {
	case MethodPolicyPut:
		return a.cfg.FilePath != "" && a.policy.Active().AllowWebEdit
	case MethodPolicyGet, MethodRotate:
		return a.cfg.FilePath != ""
	case MethodHostInfo, MethodHostServices, MethodHostCron, MethodSnapshotRefresh:
		return p.Monitoring
	case MethodConfigRead, MethodHostLensConfigGet:
		return p.ConfigRead
	case MethodHostLensConfigPut:
		return p.ConfigWrite
	case MethodAgentUpgrade:
		return p.SelfUpgrade
	case MethodFilesList, MethodFilesRead, MethodFilesDownloadMeta, MethodFilesTransferDownload:
		return p.FileRead
	case MethodFilesWrite, MethodFilesMkdir, MethodFilesTouch, MethodFilesRename, MethodFilesMove, MethodFilesCopy, MethodFilesDelete, MethodFilesChmod, MethodFilesExtract, MethodFilesTransferUpload:
		return p.FileWrite
	case MethodContainerLogs:
		return p.ContainerLogs
	case methodSubscription:
		return p.SubscriptionRelay
	case xray.Method:
		return p.XrayManage
	case MethodXray:
		var req XrayRequest
		return json.Unmarshal(e.Payload, &req) == nil && ((req.Action == "status" && p.Monitoring) || p.XrayControl)
	case MethodTerminalOpen:
		var req TerminalOpenParams
		if json.Unmarshal(e.Payload, &req) != nil {
			return false
		}
		return ((req.Kind == "" || req.Kind == terminal.KindHost) && p.HostTerminal) || (req.Kind == terminal.KindContainer && p.DockerTerminal)
	}
	return false
}
