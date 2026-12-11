package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
	"hostlens/internal/config"
)

const (
	KindHost      = "host"
	KindContainer = "container"
)

var (
	ErrDisabled        = errors.New("该节点已禁用终端功能（terminal.enabled: false）")
	ErrTooManySessions = errors.New("当前节点活跃终端会话数已达上限")
	ErrInvalidParams   = errors.New("终端参数无效")
)

type OpenOptions struct {
	Kind        string `json:"kind"` // "host" | "container"
	ContainerID string `json:"container_id,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	Shell       string `json:"shell,omitempty"`
	Cols        uint16 `json:"cols,omitempty"`
	Rows        uint16 `json:"rows,omitempty"`
}

type Session interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

type Manager struct {
	enabled      bool
	defaultShell string
	dockerSocket string
	maxSessions  int
	idleTimeout  time.Duration
	active       atomic.Int32
}

func NewManager(cfg config.TerminalConfig, dockerSocket string) *Manager {
	return &Manager{
		enabled:      cfg.IsEnabled(),
		defaultShell: strings.TrimSpace(cfg.Shell),
		dockerSocket: strings.TrimSpace(dockerSocket),
		maxSessions:  cfg.EffectiveMaxSessions(),
		idleTimeout:  time.Duration(cfg.EffectiveIdleTimeoutMinutes()) * time.Minute,
	}
}

func (m *Manager) Enabled() bool {
	return m != nil && m.enabled
}

func (m *Manager) IdleTimeout() time.Duration {
	if m == nil || m.idleTimeout <= 0 {
		return 30 * time.Minute
	}
	return m.idleTimeout
}

func (m *Manager) ActiveCount() int {
	if m == nil {
		return 0
	}
	return int(m.active.Load())
}

func clampSize(cols, rows uint16) (uint16, uint16) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if cols < 10 {
		cols = 10
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 4 {
		rows = 4
	}
	if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func (m *Manager) acquireSlot() error {
	for {
		cur := m.active.Load()
		if int(cur) >= m.maxSessions {
			return ErrTooManySessions
		}
		if m.active.CompareAndSwap(cur, cur+1) {
			return nil
		}
	}
}

func (m *Manager) releaseSlot() {
	m.active.Add(-1)
}

func (m *Manager) Open(ctx context.Context, opts OpenOptions) (Session, error) {
	if !m.Enabled() {
		return nil, ErrDisabled
	}

	kind := strings.ToLower(strings.TrimSpace(opts.Kind))
	if kind == "" {
		kind = KindHost
	}
	opts.Kind = kind
	opts.Cols, opts.Rows = clampSize(opts.Cols, opts.Rows)

	if err := m.acquireSlot(); err != nil {
		return nil, err
	}

	var (
		sess Session
		err  error
	)
	switch kind {
	case KindHost:
		sess, err = m.openHostPTY(opts)
	case KindContainer:
		sess, err = m.openDockerExec(ctx, opts)
	default:
		err = fmt.Errorf("%w: unsupported terminal kind %q", ErrInvalidParams, kind)
	}
	if err != nil {
		m.releaseSlot()
		return nil, err
	}

	return &trackedSession{
		Session: sess,
		onClose: m.releaseSlot,
	}, nil
}

type trackedSession struct {
	Session
	once    sync.Once
	onClose func()
}

func (t *trackedSession) Close() error {
	err := t.Session.Close()
	t.once.Do(func() {
		if t.onClose != nil {
			t.onClose()
		}
	})
	return err
}

func resolveHostShell(requested, configured string) string {
	candidates := []string{
		strings.TrimSpace(requested),
		strings.TrimSpace(configured),
		strings.TrimSpace(os.Getenv("SHELL")),
		"/bin/bash",
		"/bin/zsh",
		"/bin/sh",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		// Reject whitespace or shell metacharacters in requested shell path
		if strings.ContainsAny(c, " \t\r\n;|&$`<>") {
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return "/bin/sh"
}

func resolveHostCwd(requested string) string {
	req := strings.TrimSpace(requested)
	if req != "" {
		if info, err := os.Stat(req); err == nil {
			if info.IsDir() {
				return req
			}
			return filepath.Dir(req)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if info, err := os.Stat(home); err == nil && info.IsDir() {
			return home
		}
	}
	return "/"
}

func supportsLoginFlag(shellPath string) bool {
	base := filepath.Base(shellPath)
	switch base {
	case "bash", "zsh", "sh", "ash", "dash", "ksh", "fish":
		return true
	default:
		return false
	}
}

func buildHostEnv() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env)+4)
	hasLang := false
	hasHome := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "TERM=") || strings.HasPrefix(kv, "COLORTERM=") {
			continue
		}
		if strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_ALL=") {
			hasLang = true
		}
		if strings.HasPrefix(kv, "HOME=") && len(kv) > len("HOME=") {
			hasHome = true
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered, "TERM=xterm-256color", "COLORTERM=truecolor")
	if !hasLang {
		filtered = append(filtered, "LANG=C.UTF-8")
	}
	if !hasHome {
		if u, err := user.Current(); err == nil && u.HomeDir != "" {
			filtered = append(filtered, "HOME="+u.HomeDir)
		}
	}
	return filtered
}

type hostPTYSession struct {
	cmd   *exec.Cmd
	ptmx  *os.File
	close sync.Once
	done  chan struct{}
}

func (m *Manager) openHostPTY(opts OpenOptions) (Session, error) {
	shell := resolveHostShell(opts.Shell, m.defaultShell)
	var args []string
	if supportsLoginFlag(shell) {
		args = []string{"-l"}
	}

	cmd := exec.Command(shell, args...)
	cmd.Dir = resolveHostCwd(opts.Cwd)
	cmd.Env = buildHostEnv()

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: opts.Cols,
		Rows: opts.Rows,
	})
	if err != nil {
		return nil, fmt.Errorf("启动宿主机终端失败: %w", err)
	}

	s := &hostPTYSession{
		cmd:  cmd,
		ptmx: ptmx,
		done: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	return s, nil
}

func (s *hostPTYSession) Read(p []byte) (int, error) {
	return s.ptmx.Read(p)
}

func (s *hostPTYSession) Write(p []byte) (int, error) {
	return s.ptmx.Write(p)
}

func (s *hostPTYSession) Resize(cols, rows uint16) error {
	cols, rows = clampSize(cols, rows)
	return pty.Setsize(s.ptmx, &pty.Winsize{
		Cols: cols,
		Rows: rows,
	})
}

func (s *hostPTYSession) Close() error {
	var err error
	s.close.Do(func() {
		err = s.ptmx.Close()
		if s.cmd != nil && s.cmd.Process != nil {
			// Signal the session leader / process group gracefully first.
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
			_ = s.cmd.Process.Signal(syscall.SIGHUP)
			select {
			case <-s.done:
			case <-time.After(300 * time.Millisecond):
				_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
				_ = s.cmd.Process.Kill()
			}
		}
	})
	return err
}
