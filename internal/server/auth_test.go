package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"hostlens/internal/auth"
	"hostlens/internal/config"
	"hostlens/internal/meta"
	"hostlens/internal/node"
)

func newAuthTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.MetaFile = filepath.Join(dir, "meta.json")
	enabled := false
	cfg.LocalNode.Enabled = &enabled

	metaStore, err := meta.NewStore(cfg.MetaFile, "local")
	if err != nil {
		t.Fatalf("meta.NewStore: %v", err)
	}
	nodeStore, err := node.NewStore(dir)
	if err != nil {
		t.Fatalf("node.NewStore: %v", err)
	}
	srv := New(cfg, metaStore, nodeStore)
	t.Cleanup(srv.Close)
	return srv, srv.Handler()
}

func doJSONReq(h http.Handler, method, path string, body any, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "172.18.0.2:45678"
	req.Host = "hostlens.example.com"
	req.Header.Set("X-Real-IP", "203.0.113.50")
	req.Header.Set("X-Forwarded-Proto", "https")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWebAuthFailClosedAndFullTOTPFlow(t *testing.T) {
	srv, h := newAuthTestServer(t)

	// 1. Fail-closed before initialization
	res := doJSONReq(h, http.MethodGet, "/api/nodes", nil, nil, nil)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 before init, got %d (%s)", res.Code, res.Body.String())
	}
	if res.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected X-Frame-Options DENY, got %q", res.Header().Get("X-Frame-Options"))
	}

	// 2. Initialize admin via store (same as CLI)
	if err := srv.auth.InitAdmin("admin", "MyStrongPass123!", false); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}

	// Unauthenticated request -> 401
	res = doJSONReq(h, http.MethodGet, "/api/nodes", nil, nil, nil)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", res.Code)
	}

	// 3. CSRF rejection on cross-origin POST
	res = doJSONReq(h, http.MethodPost, "/api/auth/login",
		map[string]any{"username": "admin", "password": "MyStrongPass123!"},
		nil,
		map[string]string{"Origin": "https://evil.example.com"},
	)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-origin POST, got %d", res.Code)
	}

	// 4. Step 1: Login with password -> setup_totp
	res = doJSONReq(h, http.MethodPost, "/api/auth/login",
		map[string]any{"username": "admin", "password": "MyStrongPass123!", "remember_me": true},
		nil,
		map[string]string{"Origin": "https://hostlens.example.com"},
	)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d: %s", res.Code, res.Body.String())
	}
	var loginResp struct {
		Next string `json:"next"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &loginResp)
	if loginResp.Next != "setup_totp" {
		t.Fatalf("expected next=setup_totp, got %q", loginResp.Next)
	}
	pendingCookies := res.Result().Cookies()

	// 5. Step 2a: Fetch TOTP setup secret
	res = doJSONReq(h, http.MethodGet, "/api/auth/totp/setup", nil, pendingCookies, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on totp setup, got %d: %s", res.Code, res.Body.String())
	}
	var setupResp struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &setupResp)
	if setupResp.Secret == "" {
		t.Fatal("expected non-empty totp secret")
	}

	// 6. Confirm TOTP setup -> receives session cookie + 10 recovery codes
	code, _ := auth.GenerateTOTPCode(setupResp.Secret, time.Now().Unix()/30)
	res = doJSONReq(h, http.MethodPost, "/api/auth/totp/confirm",
		map[string]any{"code": code},
		pendingCookies,
		map[string]string{"Origin": "https://hostlens.example.com"},
	)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on totp confirm, got %d: %s", res.Code, res.Body.String())
	}
	var confirmResp struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &confirmResp)
	if len(confirmResp.RecoveryCodes) != 10 {
		t.Fatalf("expected 10 recovery codes, got %d", len(confirmResp.RecoveryCodes))
	}
	sessionCookies := res.Result().Cookies()

	// 7. Authenticated request to /api/nodes succeeds!
	res = doJSONReq(h, http.MethodGet, "/api/nodes", nil, sessionCookies, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/nodes with session, got %d: %s", res.Code, res.Body.String())
	}

	// Step-up grants are bound to the current session, action and node.
	if r := doJSONReq(h, "POST", "/api/nodes/demo/upgrade", nil, sessionCookies, nil); r.Code != 428 {
		t.Fatal(r.Code)
	}
	nextCode, _ := auth.GenerateTOTPCode(setupResp.Secret, time.Now().Unix()/30+1)
	target := map[string]string{"action": "upgrade", "target": "demo", "code": nextCode}
	if r := doJSONReq(h, "POST", "/api/auth/step-up", target, sessionCookies, nil); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := doJSONReq(h, "POST", "/api/nodes/demo/upgrade", nil, sessionCookies, nil); r.Code != 404 {
		t.Fatal(r.Code)
	}
	if r := doJSONReq(h, "POST", "/api/nodes/other/upgrade", nil, sessionCookies, nil); r.Code != 428 {
		t.Fatal(r.Code)
	}
	if r := doJSONReq(h, "DELETE", "/api/nodes/demo", nil, sessionCookies, nil); r.Code != 428 {
		t.Fatal(r.Code)
	}
	target["action"] = "delete"
	if r := doJSONReq(h, "POST", "/api/auth/step-up", target, sessionCookies, nil); r.Code != 403 {
		t.Fatal("reused TOTP", r.Code)
	}
	if r := doJSONReq(h, "PUT", "/api/nodes/demo/policy", nil, sessionCookies, nil); r.Code != 428 || !bytes.Contains(r.Body.Bytes(), []byte(`"action":"policy"`)) {
		t.Fatal("policy requires a dedicated grant", r.Code, r.Body)
	}
	// 8. Logout invalidates session
	res = doJSONReq(h, http.MethodPost, "/api/auth/logout", nil, sessionCookies, map[string]string{"Origin": "https://hostlens.example.com"})
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d", res.Code)
	}
	res = doJSONReq(h, http.MethodGet, "/api/nodes", nil, sessionCookies, nil)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", res.Code)
	}
}

func TestWebLoginBruteForceAndUntrustedProxyIP(t *testing.T) {
	srv, h := newAuthTestServer(t)
	if err := srv.auth.InitAdmin("admin", "MyStrongPass123!", false); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}

	// Untrusted public RemoteAddr trying to spoof X-Real-IP on each attempt must still be rate limited!
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`))
		req.RemoteAddr = "198.51.100.99:55555" // NOT in trusted_proxies
		req.Host = "hostlens.example.com"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Real-IP", "203.0.113."+string(rune('1'+i))) // spoofed header!
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}

	// 6th attempt from same untrusted RemoteAddr must be blocked with 429 even with new spoofed X-Real-IP
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"MyStrongPass123!"}`))
	req.RemoteAddr = "198.51.100.99:55556"
	req.Host = "hostlens.example.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Real-IP", "203.0.113.200")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 5 failed attempts from untrusted peer, got %d", rec.Code)
	}
}
