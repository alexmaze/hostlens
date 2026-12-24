package tunnel

import (
	"encoding/json"
	"hostlens/internal/release"
)

// Message types exchanged between Hub and Agent over WebSocket.
const (
	TypeHello       = "hello"
	TypeHost        = "host"
	TypeSnapshot    = "snapshot"
	TypeReq         = "req"
	TypeRes         = "res"
	TypeStreamOpen  = "stream_open"
	TypeStreamData  = "stream_data"
	TypeStreamClose = "stream_close"
	TypeReportMode  = "report_mode"
)

// RPC methods supported in Phase 1 (extensible for Phase 2 actions).
const (
	MethodHostInfo              = "host.info"
	MethodHostServices          = "host.services"
	MethodHostCron              = "host.cron"
	MethodConfigRead            = "config.read"
	MethodSnapshotRefresh       = "snapshot.refresh"
	MethodContainerLogs         = "container.logs"
	MethodAgentUpgrade          = "agent.upgrade"
	MethodHostLensConfigGet     = "hostlens.config.get"
	MethodHostLensConfigPut     = "hostlens.config.put"
	MethodFilesList             = "files.list"
	MethodFilesRead             = "files.read"
	MethodFilesWrite            = "files.write"
	MethodFilesMkdir            = "files.mkdir"
	MethodFilesTouch            = "files.touch"
	MethodFilesRename           = "files.rename"
	MethodFilesMove             = "files.move"
	MethodFilesCopy             = "files.copy"
	MethodFilesDelete           = "files.delete"
	MethodFilesChmod            = "files.chmod"
	MethodFilesExtract          = "files.extract"
	MethodFilesDownloadMeta     = "files.download_meta"
	MethodFilesTransferDownload = "files.transfer.download"
	MethodFilesTransferUpload   = "files.transfer.upload"
	MethodTerminalOpen          = "terminal.open"
)

// Agent capability identifiers advertised in HelloPayload.
const (
	CapSelfUpgrade    = "self_upgrade"
	CapHostLensConfig = "hostlens_config"
	CapFileManager    = "file_manager"
	CapAdaptiveReport = "adaptive_report"
	CapTerminal       = "terminal"
)

type Envelope struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Error   string          `json:"error,omitempty"`
	Status  int             `json:"status,omitempty"`
}

type HelloPayload struct {
	Version      string   `json:"version"`
	BinarySHA256 string   `json:"binary_sha256,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	OS           string   `json:"os"`
	Arch         string   `json:"arch"`
	Hostname     string   `json:"hostname"`
}

type ReportModePayload struct {
	Active bool `json:"active"`
	Wake   bool `json:"wake,omitempty"`
}

type AgentUpgradeParams struct {
	Proof          release.Proof `json:"proof"`
	TargetVersion  string        `json:"target_version"`
	ExpectedSHA256 string        `json:"expected_sha256"`
}

type AgentUpgradeResult struct {
	Status     string `json:"status"`
	OldVersion string `json:"old_version"`
	NewVersion string `json:"new_version"`
	SHA256     string `json:"sha256"`
	BinaryPath string `json:"binary_path"`
}

type ConfigReadParams struct {
	Path string `json:"path"`
}

type HostLensConfigPayload struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type HostLensConfigUpdateParams struct {
	Content string `json:"content"`
}

type HostLensConfigUpdateResult struct {
	Path       string `json:"path"`
	Restarting bool   `json:"restarting"`
}

type ContainerLogsParams struct {
	ContainerID string `json:"container_id"`
	Tail        string `json:"tail"`
	Follow      bool   `json:"follow"`
}

type LogFrame struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

type FilesPathParams struct {
	Path string `json:"path"`
	Mode string `json:"mode,omitempty"`
}

type FilesWriteParams struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type FilesRenameParams struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
}

type FilesBatchDestParams struct {
	Paths   []string `json:"paths"`
	DestDir string   `json:"dest_dir"`
}

type FilesDeleteParams struct {
	Paths []string `json:"paths"`
}

type FilesChmodParams struct {
	Paths     []string `json:"paths"`
	Mode      string   `json:"mode"`
	Recursive bool     `json:"recursive"`
}

type FilesExtractParams struct {
	ArchivePath string `json:"archive_path"`
	DestDir     string `json:"dest_dir"`
}

type FilesDownloadParams struct {
	Paths      []string `json:"paths"`
	Format     string   `json:"format,omitempty"`
	TransferID string   `json:"transfer_id,omitempty"`
}

type FilesUploadTransferParams struct {
	TransferID string `json:"transfer_id"`
	Dir        string `json:"dir"`
	RelPath    string `json:"rel_path"`
}

type TerminalOpenParams struct {
	Kind        string `json:"kind"` // "host" | "container"
	ContainerID string `json:"container_id,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	Shell       string `json:"shell,omitempty"`
	Cols        uint16 `json:"cols,omitempty"`
	Rows        uint16 `json:"rows,omitempty"`
}

type TerminalFrame struct {
	Op   string `json:"op"`             // "ready" | "data" | "resize"
	Data string `json:"data,omitempty"` // base64-encoded payload for "data"
	Cols uint16 `json:"cols,omitempty"` // for "resize"
	Rows uint16 `json:"rows,omitempty"` // for "resize"
}
