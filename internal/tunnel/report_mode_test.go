package tunnel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"hostlens/internal/node"
)

func TestHubAdaptiveReportModeBroadcast(t *testing.T) {
	store, err := node.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if _, _, err := store.Create(node.CreateNodeReq{ID: "adaptive-node", Name: "Adaptive"}); err != nil {
		t.Fatalf("create adaptive node: %v", err)
	}
	if _, _, err := store.Create(node.CreateNodeReq{ID: "legacy-node", Name: "Legacy"}); err != nil {
		t.Fatalf("create legacy node: %v", err)
	}

	hub := NewHub(store)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nodeID := r.URL.Query().Get("id")
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		hub.ServeAgent(nodeID, conn, "127.0.0.1")
	}))
	defer srv.Close()

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Connect adaptive agent
	adaptiveConn, _, err := websocket.DefaultDialer.Dial(wsBase+"?id=adaptive-node", nil)
	if err != nil {
		t.Fatalf("dial adaptive: %v", err)
	}
	defer adaptiveConn.Close()

	helloAdaptive, _ := json.Marshal(HelloPayload{
		Version:      "0.4.0",
		Capabilities: []string{CapAdaptiveReport},
	})
	if err := adaptiveConn.WriteJSON(Envelope{Type: TypeHello, Payload: helloAdaptive}); err != nil {
		t.Fatalf("write adaptive hello: %v", err)
	}

	// Should immediately receive initial report_mode (Active: false)
	_ = adaptiveConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var env Envelope
	if err := adaptiveConn.ReadJSON(&env); err != nil {
		t.Fatalf("read initial report_mode: %v", err)
	}
	if env.Type != TypeReportMode {
		t.Fatalf("expected %s, got %s", TypeReportMode, env.Type)
	}
	var mode ReportModePayload
	if err := json.Unmarshal(env.Payload, &mode); err != nil {
		t.Fatalf("unmarshal mode: %v", err)
	}
	if mode.Active || mode.Wake {
		t.Fatalf("expected initial Active=false Wake=false, got %+v", mode)
	}

	// Connect legacy agent (no CapAdaptiveReport)
	legacyConn, _, err := websocket.DefaultDialer.Dial(wsBase+"?id=legacy-node", nil)
	if err != nil {
		t.Fatalf("dial legacy: %v", err)
	}
	defer legacyConn.Close()

	helloLegacy, _ := json.Marshal(HelloPayload{
		Version:      "0.3.0",
		Capabilities: []string{CapSelfUpgrade},
	})
	if err := legacyConn.WriteJSON(Envelope{Type: TypeHello, Payload: helloLegacy}); err != nil {
		t.Fatalf("write legacy hello: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	// Switch hub to active with wake=true
	hub.SetReportingActive(true, true)

	_ = adaptiveConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := adaptiveConn.ReadJSON(&env); err != nil {
		t.Fatalf("read wake report_mode: %v", err)
	}
	if err := json.Unmarshal(env.Payload, &mode); err != nil {
		t.Fatalf("unmarshal wake mode: %v", err)
	}
	if !mode.Active || !mode.Wake {
		t.Fatalf("expected Active=true Wake=true, got %+v", mode)
	}

	// Legacy agent should NOT receive report_mode
	_ = legacyConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	var legacyEnv Envelope
	if err := legacyConn.ReadJSON(&legacyEnv); err == nil {
		t.Fatalf("expected legacy agent not to receive report_mode, got %+v", legacyEnv)
	}

	// Cleanly disconnect before TempDir cleanup so store.SetOnline doesn't race with TempDir removal
	hub.Disconnect("adaptive-node")
	hub.Disconnect("legacy-node")
	_ = adaptiveConn.Close()
	_ = legacyConn.Close()
}
