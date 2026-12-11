package terminal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"hostlens/internal/config"
)

func TestManagerDisabled(t *testing.T) {
	disabled := false
	mgr := NewManager(config.TerminalConfig{Enabled: &disabled}, "")
	_, err := mgr.Open(context.Background(), OpenOptions{Kind: KindHost})
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled, got %v", err)
	}
}

func TestHostPTYAndMaxSessions(t *testing.T) {
	mgr := NewManager(config.TerminalConfig{MaxSessions: 1}, "")
	sess, err := mgr.Open(context.Background(), OpenOptions{
		Kind: KindHost,
		Cols: 80,
		Rows: 24,
	})
	if err != nil {
		t.Fatalf("open host pty failed: %v", err)
	}
	defer sess.Close()

	if mgr.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount=1, got %d", mgr.ActiveCount())
	}

	// Second session should hit max sessions limit
	if _, err := mgr.Open(context.Background(), OpenOptions{Kind: KindHost}); !errors.Is(err, ErrTooManySessions) {
		t.Fatalf("expected ErrTooManySessions, got %v", err)
	}

	if err := sess.Resize(100, 30); err != nil {
		t.Fatalf("resize failed: %v", err)
	}

	if _, err := sess.Write([]byte("echo HOSTLENS_PTY_OK\n")); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	outCh := make(chan string, 1)
	go func() {
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := sess.Read(buf)
			if n > 0 {
				sb.Write(buf[:n])
				if strings.Contains(sb.String(), "HOSTLENS_PTY_OK") {
					outCh <- sb.String()
					return
				}
			}
			if rerr != nil {
				outCh <- sb.String()
				return
			}
		}
	}()

	select {
	case out := <-outCh:
		if !strings.Contains(out, "HOSTLENS_PTY_OK") {
			t.Fatalf("expected output to contain HOSTLENS_PTY_OK, got %q", out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PTY output")
	}

	if err := sess.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after close, got %d", mgr.ActiveCount())
	}
}
