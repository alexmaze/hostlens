package tunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/node"
	"hostlens/internal/subhub"
)

// Exercise the real multiplexed Hub over WSS and the Agent relay against a
// separate HTTPS origin. Only this fixture permits a loopback origin.
func TestSubscriptionEncryptedRoundtrip(t *testing.T) {
	const secret = "private-token-must-stay-on-hub"
	content := bytes.Repeat([]byte("test-subscription-line"), 130000)
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != secret {
			w.WriteHeader(401)
			return
		}
		w.Write(content)
	}))
	defer origin.Close()
	store, err := node.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, code, err := store.Create(node.CreateNodeReq{ID: "relay", Name: "relay"}); err != nil {
		t.Fatal(err)
	} else if _, err := store.Enroll(code, CredentialHash("relay")); err != nil {
		t.Fatal(err)
	}
	hub := NewHub(store)
	if _, err = hub.DialSubscription(t.Context(), "relay", "example.org:443"); !errors.Is(err, subhub.ErrRelayOffline) {
		t.Fatal("offline relay accepted")
	}
	upgrader := websocket.Upgrader{}
	stopped := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		ws, e := upgrader.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		rec, _ := store.Get("relay")
		hub.ServeAuthenticated(rec, ws, "", func(string) {})
	}))
	defer server.Close()
	cfg := server.Client().Transport.(*http.Transport).TLSClientConfig
	ws, _, err := (&websocket.Dialer{TLSClientConfig: cfg}).Dial("wss"+strings.TrimPrefix(server.URL, "https"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ws.Close(); <-stopped }()
	if !verifiedTunnel(ws.NetConn()) || verifiedTunnel(&net.TCPConn{}) {
		t.Fatal("incorrect WSS detection")
	}
	if verifiedTunnel(tls.Client(&net.TCPConn{}, &tls.Config{})) {
		t.Fatal("unverified TLS accepted")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if _, err = hub.DialSubscription(ctx, "relay", "example.org:443"); !errors.Is(err, subhub.ErrRelayOffline) {
		t.Fatal("relay exposed before hello")
	}
	hello, _ := json.Marshal(HelloPayload{Capabilities: []string{CapSubscription, CapSigned, CapSecure}})
	if err = ws.WriteJSON(Envelope{Type: TypeHello, Payload: hello}); err != nil {
		t.Fatal(err)
	}
	for {
		if sess, err := hub.getSession("relay"); err == nil && sess.supportsSubscription.Load() {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(time.Millisecond)
	}
	var wire bytes.Buffer
	var relayWG sync.WaitGroup
	defer relayWG.Wait()
	relayCtx, stop := context.WithCancel(ctx)
	defer stop()
	frames := make(chan Envelope, 32)
	relayWG.Add(1)
	go func() {
		defer relayWG.Done()
		for {
			var env Envelope
			if ws.ReadJSON(&env) != nil {
				return
			}
			switch env.Type {
			case TypeStreamOpen:
				wire.Write(env.Payload)
				relayWG.Add(1)
				go func(open Envelope) {
					defer relayWG.Done()
					serveSubscription(relayCtx, open, frames, func(out Envelope) error { return ws.WriteJSON(out) }, func(ctx context.Context, network, addr string) (net.Conn, error) {
						if addr != origin.Listener.Addr().String() {
							return nil, errors.New("wrong address")
						}
						return (&net.Dialer{}).DialContext(ctx, network, addr)
					})
				}(env)
			case TypeStreamData:
				var b []byte
				_ = json.Unmarshal(env.Payload, &b)
				wire.Write(b)
				frames <- env
			case TypeStreamClose:
				return
			}
		}
	}()
	defer ws.Close()
	tr := origin.Client().Transport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true
	tr.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		return hub.DialSubscription(ctx, "relay", addr)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", origin.URL+"/private?token="+secret, nil)
	res, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || !bytes.Equal(content, b) {
		t.Fatal("incomplete TLS transfer", len(b), err)
	}
	cancel()
	ws.Close()
	relayWG.Wait()
	if wire.Len() == 0 || bytes.Contains(wire.Bytes(), []byte(secret)) || bytes.Contains(wire.Bytes(), []byte("/private")) {
		t.Fatal("URL exposed in tunnel")
	}
}

func TestSubscriptionDenyPrivateAndCancel(t *testing.T) {
	for _, addr := range []string{"localhost:443", "127.0.0.1:443", "169.254.169.254:80", "[::1]:8443", "10.1.0.3:443", "168.63.129.16:80"} {
		if c, e := subhub.DialPublic(t.Context(), "tcp", addr); e == nil {
			c.Close()
			t.Fatal("private destination allowed")
		}
	}
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		bridgeSubscription(ctx, nil, a, "id", make(chan Envelope), func(Envelope) error { return nil }, 1024, 1024)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay did not stop")
	}
}
