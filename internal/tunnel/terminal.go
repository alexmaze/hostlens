package tunnel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"hostlens/internal/terminal"
)

var ErrTerminalUnsupported = errors.New("该节点 Agent 版本过低，不支持终端功能，请先升级 Agent")

// RemoteTerminal implements terminal.Session over an AgentSession bidirectional stream.
type RemoteTerminal struct {
	sess      *AgentSession
	streamID  string
	pr        *io.PipeReader
	pw        *io.PipeWriter
	closeOnce sync.Once
	done      chan struct{}
}

// OpenTerminal opens an interactive PTY or Docker Exec terminal on a remote agent node.
func (h *Hub) OpenTerminal(ctx context.Context, nodeID string, params TerminalOpenParams) (terminal.Session, error) {
	sess, err := h.getSession(nodeID)
	if err != nil {
		return nil, err
	}
	if !sess.supportsTerminal.Load() {
		return nil, ErrTerminalUnsupported
	}

	id := h.nextID("term")
	ch := make(chan Envelope, 256)
	sess.addStream(id, ch)

	raw, err := json.Marshal(params)
	if err != nil {
		sess.removeStream(id)
		return nil, err
	}

	if err := sess.writeEnvelope(Envelope{
		Type:    TypeStreamOpen,
		ID:      id,
		Method:  MethodTerminalOpen,
		Payload: raw,
	}); err != nil {
		sess.removeStream(id)
		return nil, err
	}

	// Wait for initial "ready" frame or error close from agent
	openTimeout := time.NewTimer(15 * time.Second)
	defer openTimeout.Stop()

	select {
	case <-ctx.Done():
		sess.removeStream(id)
		_ = sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: id})
		return nil, ctx.Err()
	case <-sess.done:
		sess.removeStream(id)
		return nil, ErrSessionDone
	case <-openTimeout.C:
		sess.removeStream(id)
		_ = sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: id})
		return nil, errors.New("打开远程终端超时")
	case msg := <-ch:
		switch msg.Type {
		case TypeStreamClose:
			sess.removeStream(id)
			if msg.Error != "" {
				return nil, errors.New(msg.Error)
			}
			return nil, errors.New("远程终端已关闭")
		case TypeStreamData:
			var frame TerminalFrame
			if err := json.Unmarshal(msg.Payload, &frame); err != nil {
				sess.removeStream(id)
				_ = sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: id})
				return nil, errors.New("远程终端协议异常")
			}
			// If agent sent ready or immediate data, proceed
			pr, pw := io.Pipe()
			rt := &RemoteTerminal{
				sess:     sess,
				streamID: id,
				pr:       pr,
				pw:       pw,
				done:     make(chan struct{}),
			}
			if frame.Op == "data" && frame.Data != "" {
				if decoded, derr := base64.StdEncoding.DecodeString(frame.Data); derr == nil && len(decoded) > 0 {
					go func(first []byte) {
						_, _ = pw.Write(first)
						rt.pumpOutput(ch)
					}(decoded)
					return rt, nil
				}
			}
			go rt.pumpOutput(ch)
			return rt, nil
		default:
			sess.removeStream(id)
			_ = sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: id})
			return nil, errors.New("远程终端握手失败")
		}
	}
}

func (rt *RemoteTerminal) pumpOutput(ch chan Envelope) {
	defer func() {
		rt.sess.removeStream(rt.streamID)
		_ = rt.pw.Close()
	}()
	for {
		select {
		case <-rt.done:
			return
		case <-rt.sess.done:
			_ = rt.pw.CloseWithError(ErrSessionDone)
			return
		case msg := <-ch:
			switch msg.Type {
			case TypeStreamData:
				var frame TerminalFrame
				if json.Unmarshal(msg.Payload, &frame) == nil && frame.Op == "data" && frame.Data != "" {
					if decoded, err := base64.StdEncoding.DecodeString(frame.Data); err == nil && len(decoded) > 0 {
						if _, err := rt.pw.Write(decoded); err != nil {
							return
						}
					}
				}
			case TypeStreamClose:
				if msg.Error != "" {
					_ = rt.pw.CloseWithError(errors.New(msg.Error))
				} else {
					_ = rt.pw.Close()
				}
				return
			}
		}
	}
}

func (rt *RemoteTerminal) Read(p []byte) (int, error) {
	return rt.pr.Read(p)
}

func (rt *RemoteTerminal) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	raw, err := json.Marshal(TerminalFrame{
		Op:   "data",
		Data: base64.StdEncoding.EncodeToString(p),
	})
	if err != nil {
		return 0, err
	}
	if err := rt.sess.writeEnvelope(Envelope{
		Type:    TypeStreamData,
		ID:      rt.streamID,
		Payload: raw,
	}); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (rt *RemoteTerminal) Resize(cols, rows uint16) error {
	raw, err := json.Marshal(TerminalFrame{
		Op:   "resize",
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		return err
	}
	return rt.sess.writeEnvelope(Envelope{
		Type:    TypeStreamData,
		ID:      rt.streamID,
		Payload: raw,
	})
}

func (rt *RemoteTerminal) Close() error {
	rt.closeOnce.Do(func() {
		close(rt.done)
		rt.sess.removeStream(rt.streamID)
		_ = rt.sess.writeEnvelope(Envelope{Type: TypeStreamClose, ID: rt.streamID})
		_ = rt.pr.Close()
		_ = rt.pw.Close()
	})
	return nil
}

func (a *Agent) handleTerminalStream(ctx context.Context, env Envelope, inCh <-chan Envelope, send func(Envelope) error) {
	var params TerminalOpenParams
	if err := json.Unmarshal(env.Payload, &params); err != nil {
		_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: "invalid terminal params"})
		return
	}

	sess, err := a.term.Open(ctx, terminal.OpenOptions{
		Kind:        params.Kind,
		ContainerID: params.ContainerID,
		Cwd:         params.Cwd,
		Shell:       params.Shell,
		Cols:        params.Cols,
		Rows:        params.Rows,
	})
	if err != nil {
		_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: err.Error()})
		return
	}
	defer sess.Close()

	// Notify Hub that terminal is ready
	readyRaw, _ := json.Marshal(TerminalFrame{Op: "ready"})
	if err := send(Envelope{Type: TypeStreamData, ID: env.ID, Payload: readyRaw}); err != nil {
		return
	}

	// Read stdin / resize frames from Hub
	go func() {
		defer sess.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-inCh:
				if !ok {
					return
				}
				var frame TerminalFrame
				if json.Unmarshal(msg.Payload, &frame) != nil {
					continue
				}
				switch frame.Op {
				case "data":
					if frame.Data != "" {
						if decoded, derr := base64.StdEncoding.DecodeString(frame.Data); derr == nil && len(decoded) > 0 {
							if _, werr := sess.Write(decoded); werr != nil {
								return
							}
						}
					}
				case "resize":
					_ = sess.Resize(frame.Cols, frame.Rows)
				}
			}
		}
	}()

	// Stream PTY/Exec stdout -> Hub
	buf := make([]byte, 4096)
	var streamErr string
	for {
		n, rerr := sess.Read(buf)
		if n > 0 {
			raw, _ := json.Marshal(TerminalFrame{
				Op:   "data",
				Data: base64.StdEncoding.EncodeToString(buf[:n]),
			})
			if serr := send(Envelope{Type: TypeStreamData, ID: env.ID, Payload: raw}); serr != nil {
				return
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) && ctx.Err() == nil {
				// Linux PTY returns EIO when slave exits; treat as clean EOF
				if !isBenignPTYEOF(rerr) {
					streamErr = rerr.Error()
				}
			}
			break
		}
	}
	_ = send(Envelope{Type: TypeStreamClose, ID: env.ID, Error: streamErr})
}

func isBenignPTYEOF(err error) bool {
	if err == nil {
		return true
	}
	msg := err.Error()
	return msg == "EOF" ||
		msg == "read /dev/ptmx: input/output error" ||
		msg == "use of closed network connection"
}
