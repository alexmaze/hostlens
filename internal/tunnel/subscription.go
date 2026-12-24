package tunnel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"time"

	"hostlens/internal/subhub"
)

const (
	CapSubscription    = "subscription_tls"
	methodSubscription = "subscription.tls"
	subscriptionChunk  = 32 << 10
)

func verifiedTunnel(conn net.Conn) bool {
	t, ok := conn.(*tls.Conn)
	return ok && len(t.ConnectionState().VerifiedChains) > 0
}

// DialSubscription runs only as the transport of a Hub-originated HTTPS request.
// The agent receives the destination host:port and TLS records, never the URL.
// The supplied context spans the entire fetch, not just the TCP handshake.
func (h *Hub) DialSubscription(ctx context.Context, nodeID, addr string) (net.Conn, error) {
	s, err := h.getSession(nodeID)
	if err != nil {
		return nil, subhub.ErrRelayOffline
	}
	if !s.supportsSubscription.Load() {
		return nil, subhub.ErrRelayUnsupported
	}
	id := h.nextID("sub")
	frames := make(chan Envelope, 256)
	s.addStream(id, frames)
	cleanup := func() {
		s.removeStream(id)
		_ = s.writeEnvelope(Envelope{Type: TypeStreamClose, ID: id})
	}
	payload, _ := json.Marshal(addr)
	if err = s.writeEnvelope(Envelope{Type: TypeStreamOpen, Method: methodSubscription, ID: id, Payload: payload}); err != nil {
		s.removeStream(id)
		return nil, subhub.ErrRelayOffline
	}
	select {
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	case <-s.done:
		s.removeStream(id)
		return nil, subhub.ErrRelayOffline
	case first := <-frames:
		if first.Type != TypeStreamData || first.Status != 200 {
			cleanup()
			return nil, subhub.ErrRelayDial
		}
	}
	client, pipe := net.Pipe()
	go func() {
		defer cleanup()
		bridgeSubscription(ctx, s.done, pipe, id, frames, s.writeEnvelope, 128<<10, 8<<20)
	}()
	return client, nil
}

type subscriptionDialer func(context.Context, string, string) (net.Conn, error)

func serveSubscription(ctx context.Context, env Envelope, in <-chan Envelope, send func(Envelope) error, dial subscriptionDialer) {
	defer func() { _ = send(Envelope{Type: TypeStreamClose, ID: env.ID}) }()
	var addr string
	if len(env.Payload) > 1024 || json.Unmarshal(env.Payload, &addr) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return
	}
	if err = send(Envelope{Type: TypeStreamData, ID: env.ID, Status: 200}); err != nil {
		conn.Close()
		return
	}
	bridgeSubscription(ctx, nil, conn, env.ID, in, send, 8<<20, 128<<10)
}

// Both ends close on cancellation, disconnect, malformed data or exhaustion
// of a byte budget. The outer TLS limits include handshake and record overhead.
func bridgeSubscription(ctx context.Context, disconnected <-chan struct{}, conn net.Conn, id string, in <-chan Envelope, send func(Envelope) error, outLimit, inLimit int) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer conn.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-disconnected:
				return
			case msg := <-in:
				if msg.Type != TypeStreamData || len(msg.Payload) > 2*subscriptionChunk {
					return
				}
				var chunk []byte
				if json.Unmarshal(msg.Payload, &chunk) != nil || len(chunk) == 0 || len(chunk) > subscriptionChunk || len(chunk) > inLimit {
					return
				}
				inLimit -= len(chunk)
				if _, err := conn.Write(chunk); err != nil {
					return
				}
			}
		}
	}()
	buf := make([]byte, subscriptionChunk)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			outLimit -= n
			if outLimit < 0 {
				return
			}
			raw, _ := json.Marshal(buf[:n])
			if send(Envelope{Type: TypeStreamData, ID: id, Payload: raw}) != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
