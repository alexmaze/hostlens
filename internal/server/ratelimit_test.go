package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthFailLimiter(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	l := newAuthFailLimiter(3, time.Minute, 5*time.Minute)
	l.nowFunc = func() time.Time { return now }

	ipA := "203.0.113.10"
	ipB := "203.0.113.20"

	if ok, _ := l.Allow(ipA); !ok {
		t.Fatal("expected initial request to be allowed")
	}

	l.RecordFailure(ipA)
	l.RecordFailure(ipA)
	if ok, _ := l.Allow(ipA); !ok {
		t.Fatal("expected ipA to still be allowed below threshold")
	}

	// 3rd failure triggers block
	l.RecordFailure(ipA)
	if ok, retry := l.Allow(ipA); ok || retry != 5*time.Minute {
		t.Fatalf("expected ipA to be blocked for 5m, got ok=%v retry=%v", ok, retry)
	}

	// Other IP is unaffected
	if ok, _ := l.Allow(ipB); !ok {
		t.Fatal("expected ipB to be unaffected")
	}

	// Advance 4 minutes: still blocked with 1m left
	now = now.Add(4 * time.Minute)
	if ok, retry := l.Allow(ipA); ok || retry != time.Minute {
		t.Fatalf("expected ipA to remain blocked with 1m left, got ok=%v retry=%v", ok, retry)
	}

	// Advance past block duration: allowed again
	now = now.Add(time.Minute)
	if ok, _ := l.Allow(ipA); !ok {
		t.Fatal("expected ipA to be allowed after block expires")
	}

	// Success clears failure history
	l.RecordFailure(ipB)
	l.RecordFailure(ipB)
	l.RecordSuccess(ipB)
	l.RecordFailure(ipB)
	if ok, _ := l.Allow(ipB); !ok {
		t.Fatal("expected ipB to be allowed after success reset")
	}
}

func TestClientIP(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/agent/connect", nil)
	req.RemoteAddr = "172.18.0.2:54321"
	req.Header.Set("X-Real-IP", "198.51.100.7")
	req.Header.Set("X-Forwarded-For", "198.51.100.8, 172.18.0.2")

	if got := clientIP(req); got != "198.51.100.7" {
		t.Fatalf("expected X-Real-IP 198.51.100.7, got %q", got)
	}

	req.Header.Del("X-Real-IP")
	if got := clientIP(req); got != "198.51.100.8" {
		t.Fatalf("expected X-Forwarded-For 198.51.100.8, got %q", got)
	}

	req.Header.Del("X-Forwarded-For")
	if got := clientIP(req); got != "172.18.0.2" {
		t.Fatalf("expected RemoteAddr 172.18.0.2, got %q", got)
	}
}
