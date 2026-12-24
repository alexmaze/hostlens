package server

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// authFailLimiter tracks failed authentication attempts per client IP
// and temporarily blocks IPs that exceed maxFailures within window.
type authFailLimiter struct {
	mu            sync.Mutex
	entries       map[string]*failEntry
	window        time.Duration
	blockDuration time.Duration
	maxFailures   int
	maxEntries    int
	lastSweep     time.Time
	nowFunc       func() time.Time
}

type failEntry struct {
	count        int
	windowEnd    time.Time
	blockedUntil time.Time
	lastSeen     time.Time
}

func newAuthFailLimiter(maxFailures int, window, blockDuration time.Duration) *authFailLimiter {
	return &authFailLimiter{
		entries:       make(map[string]*failEntry),
		window:        window,
		blockDuration: blockDuration,
		maxFailures:   maxFailures,
		maxEntries:    10000,
		lastSweep:     time.Now(),
		nowFunc:       time.Now,
	}
}

// Allow reports whether ip is currently allowed to attempt authentication.
// If blocked, it returns false and the remaining retry-after duration.
func (l *authFailLimiter) Allow(ip string) (bool, time.Duration) {
	now := l.nowFunc()
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.entries[ip]
	if !ok {
		return true, 0
	}
	if now.Before(e.blockedUntil) {
		return false, e.blockedUntil.Sub(now)
	}
	return true, 0
}

// RecordFailure records a failed auth attempt for ip.
func (l *authFailLimiter) RecordFailure(ip string) {
	now := l.nowFunc()
	l.mu.Lock()
	defer l.mu.Unlock()

	l.maybeSweepLocked(now)

	e, ok := l.entries[ip]
	if !ok {
		if len(l.entries) >= l.maxEntries {
			l.sweepLocked(now)
			// If still at capacity under heavy unique-IP flood, drop expired/oldest entries.
			if len(l.entries) >= l.maxEntries {
				l.evictSomeLocked()
			}
		}
		e = &failEntry{windowEnd: now.Add(l.window)}
		l.entries[ip] = e
	}

	if !now.Before(e.windowEnd) {
		e.count = 0
		e.windowEnd = now.Add(l.window)
	}
	e.count++
	e.lastSeen = now
	if e.count >= l.maxFailures {
		e.blockedUntil = now.Add(l.blockDuration)
	}
}

// RecordSuccess clears failure history for ip after a successful authentication.
func (l *authFailLimiter) RecordSuccess(ip string) {
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}

func (l *authFailLimiter) maybeSweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute && len(l.entries) < 2048 {
		return
	}
	l.sweepLocked(now)
}

func (l *authFailLimiter) sweepLocked(now time.Time) {
	for ip, e := range l.entries {
		if !now.Before(e.windowEnd) && !now.Before(e.blockedUntil) {
			delete(l.entries, ip)
		}
	}
	l.lastSweep = now
}

func (l *authFailLimiter) evictSomeLocked() {
	// Drop up to 10% of entries to keep memory bounded.
	target := l.maxEntries / 10
	if target < 1 {
		target = 1
	}
	removed := 0
	for ip := range l.entries {
		delete(l.entries, ip)
		removed++
		if removed >= target {
			break
		}
	}
}

// trustedProxyMatcher checks whether a TCP peer RemoteAddr belongs to a configured trusted proxy CIDR/IP.
type trustedProxyMatcher struct {
	nets []*net.IPNet
	ips  []net.IP
}

func newTrustedProxyMatcher(entries []string) *trustedProxyMatcher {
	if len(entries) == 0 {
		entries = []string{"127.0.0.0/8", "::1/128"}
	}
	m := &trustedProxyMatcher{}
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			if _, ipNet, err := net.ParseCIDR(s); err == nil {
				m.nets = append(m.nets, ipNet)
			}
		} else if ip := net.ParseIP(s); ip != nil {
			m.ips = append(m.ips, ip)
		}
	}
	return m
}

func (m *trustedProxyMatcher) IsTrustedRemote(remoteAddr string) bool {
	if m == nil {
		return false
	}
	host := parseIPOrHost(remoteAddr)
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, allowed := range m.ips {
		if allowed.Equal(ip) {
			return true
		}
	}
	for _, n := range m.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

var defaultTrustedProxies = newTrustedProxyMatcher(nil)

// clientIP extracts the client IP from reverse-proxy headers ONLY when r.RemoteAddr
// comes from a trusted proxy; otherwise it returns the TCP peer IP to prevent spoofing.
func clientIP(r *http.Request) string {
	return clientIPWithProxies(r, defaultTrustedProxies)
}

func clientIPWithProxies(r *http.Request, proxies *trustedProxyMatcher) string {
	if proxies != nil && proxies.IsTrustedRemote(r.RemoteAddr) {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if ip := parseIPOrHost(xri); net.ParseIP(ip) != nil {
				return ip
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := parseIPOrHost(first); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	if ip := parseIPOrHost(r.RemoteAddr); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

func isSecureRequestWithProxies(r *http.Request, proxies *trustedProxyMatcher) bool {
	if r.TLS != nil {
		return true
	}
	if proxies != nil && proxies.IsTrustedRemote(r.RemoteAddr) {
		proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if strings.EqualFold(proto, "https") {
			return true
		}
	}
	return false
}

func parseIPOrHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	if parsed := net.ParseIP(raw); parsed != nil {
		return parsed.String()
	}
	return raw
}
