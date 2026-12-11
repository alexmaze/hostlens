package terminal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type dockerExecCreateReq struct {
	AttachStdin  bool     `json:"AttachStdin"`
	AttachStdout bool     `json:"AttachStdout"`
	AttachStderr bool     `json:"AttachStderr"`
	Tty          bool     `json:"Tty"`
	Cmd          []string `json:"Cmd"`
	Env          []string `json:"Env,omitempty"`
	WorkingDir   string   `json:"WorkingDir,omitempty"`
}

type dockerExecCreateResp struct {
	ID string `json:"Id"`
}

type dockerExecSession struct {
	socketPath string
	execID     string
	conn       net.Conn
	br         *bufio.Reader
	client     *http.Client
	closeOnce  sync.Once
}

func buildContainerCmd(requestedShell string) []string {
	sh := strings.TrimSpace(requestedShell)
	if sh != "" {
		// Split simple command or pass directly as executable
		fields := strings.Fields(sh)
		if len(fields) > 0 {
			return fields
		}
	}
	return []string{
		"/bin/sh",
		"-c",
		"if command -v bash >/dev/null 2>&1; then exec bash; elif command -v ash >/dev/null 2>&1; then exec ash; else exec sh; fi",
	}
}

func newUnixHTTPClient(socketPath string) *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		},
	}
}

func (m *Manager) openDockerExec(ctx context.Context, opts OpenOptions) (Session, error) {
	cid := strings.TrimSpace(opts.ContainerID)
	if cid == "" {
		return nil, fmt.Errorf("%w: container_id 不能为空", ErrInvalidParams)
	}
	if m.dockerSocket == "" {
		return nil, errors.New("未配置 docker_socket，无法进入容器终端")
	}

	httpCli := newUnixHTTPClient(m.dockerSocket)

	// 1. Create exec instance
	createBody, err := json.Marshal(dockerExecCreateReq{
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          true,
		Cmd:          buildContainerCmd(opts.Shell),
		Env:          []string{"TERM=xterm-256color", "COLORTERM=truecolor"},
		WorkingDir:   strings.TrimSpace(opts.Cwd),
	})
	if err != nil {
		return nil, err
	}

	createURL := fmt.Sprintf("http://docker/containers/%s/exec", url.PathEscape(cid))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, createURL, bytes.NewReader(createBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 Docker Engine 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("创建容器终端失败 (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var created dockerExecCreateResp
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
		return nil, fmt.Errorf("解析 Docker exec ID 失败")
	}

	// 2. Hijack connection via POST /exec/{id}/start with Upgrade: tcp
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", m.dockerSocket)
	if err != nil {
		return nil, fmt.Errorf("连接 Docker socket 失败: %w", err)
	}

	startPayload := `{"Detach":false,"Tty":true}`
	startReq := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s",
		url.PathEscape(created.ID),
		len(startPayload),
		startPayload,
	)
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, startReq); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("启动容器终端失败: %w", err)
	}
	_ = conn.SetWriteDeadline(time.Time{})

	br := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	httpResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("读取容器终端握手响应失败: %w", err)
	}
	if httpResp.StatusCode != http.StatusSwitchingProtocols && httpResp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(httpResp.Body, 512))
		_ = httpResp.Body.Close()
		_ = conn.Close()
		return nil, fmt.Errorf("启动容器终端被拒绝 (HTTP %d): %s", httpResp.StatusCode, strings.TrimSpace(string(msg)))
	}

	sess := &dockerExecSession{
		socketPath: m.dockerSocket,
		execID:     created.ID,
		conn:       conn,
		br:         br,
		client:     httpCli,
	}

	// 3. Apply initial TTY dimensions (best-effort)
	_ = sess.Resize(opts.Cols, opts.Rows)
	return sess, nil
}

func (s *dockerExecSession) Read(p []byte) (int, error) {
	return s.br.Read(p)
}

func (s *dockerExecSession) Write(p []byte) (int, error) {
	return s.conn.Write(p)
}

func (s *dockerExecSession) Resize(cols, rows uint16) error {
	cols, rows = clampSize(cols, rows)
	resizeURL := fmt.Sprintf("http://docker/exec/%s/resize?h=%d&w=%d", url.PathEscape(s.execID), rows, cols)
	req, err := http.NewRequest(http.MethodPost, resizeURL, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("resize failed: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *dockerExecSession) Close() error {
	var err error
	s.closeOnce.Do(func() {
		err = s.conn.Close()
	})
	return err
}
