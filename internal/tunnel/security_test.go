package tunnel

import (
	"context"
	"hostlens/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPolicyAndVerifiedTransport(t *testing.T) {
	a := NewAgent(config.Default())
	for _, method := range []string{MethodTerminalOpen, MethodHostLensConfigPut, MethodAgentUpgrade, MethodFilesWrite, MethodFilesRead, MethodFilesTransferUpload, methodSubscription, "unknown"} {
		if a.allows(Envelope{Method: method}) {
			t.Fatalf("default allowed %s", method)
		}
	}
	if !a.allows(Envelope{Method: MethodHostInfo}) {
		t.Fatal("no monitoring")
	}
	a.permissions.DockerTerminal = true
	if a.allows(Envelope{Method: MethodTerminalOpen, Payload: []byte(`{"kind":"host"}`)}) {
		t.Fatal("host terminal allowed")
	}
	if !a.allows(Envelope{Method: MethodTerminalOpen, Payload: []byte(`{"kind":"container"}`)}) {
		t.Fatal("container terminal denied")
	}
	for _, addr := range []string{"ws://hub", "http://hub", "wss://hub?token=x", "https://admin@hub"} {
		if _, err := buildAgentWSURL(addr); err == nil {
			t.Error(addr)
		}
		if _, err := buildAgentTransferURL(addr, "id"); err == nil {
			t.Error(addr)
		}
		if _, err := buildAgentBinaryURL(addr, "linux", "amd64"); err == nil {
			t.Error(addr)
		}
	}
	bad := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unverified server received a request") }))
	defer bad.Close()
	a.cfg.Agent.HubURL = bad.URL
	a.cfg.Agent.Token = "test"
	ws, err := buildAgentWSURL(bad.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.connectAndServe(context.Background(), ws); err == nil {
		t.Fatal("accepted untrusted WSS")
	}
	client, err := a.cfg.Agent.Client()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Get(bad.URL); err == nil {
		t.Fatal("accepted untrusted HTTPS")
	}
	if client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("followed redirect")
	}
	a.cfg.Agent.InsecureSkipVerify = true
	if _, err = a.cfg.Agent.Client(); err == nil {
		t.Fatal("allowed insecure client")
	}
}
