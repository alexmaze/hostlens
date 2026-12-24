package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExtractClientPublicIP(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		want       string
	}{
		{
			name:       "direct public remote addr",
			remoteAddr: "203.0.113.19:54321",
			want:       "203.0.113.19",
		},
		{
			name:       "behind caddy with x-real-ip and xff",
			remoteAddr: "172.18.0.2:41234",
			headers: map[string]string{
				"X-Real-IP":       "203.0.113.19",
				"X-Forwarded-For": "203.0.113.19",
			},
			want: "203.0.113.19",
		},
		{
			name:       "do not assume an arbitrary forwarded hop is trusted",
			remoteAddr: "127.0.0.1:12345",
			headers: map[string]string{
				"X-Forwarded-For": "10.0.0.1, 203.0.113.19, 172.18.0.2",
			},
			want: "",
		},
		{
			name:       "untrusted CF header ignored",
			remoteAddr: "172.18.0.2:41234",
			headers: map[string]string{
				"CF-Connecting-IP": "203.0.113.19",
				"X-Real-IP":        "198.51.100.52",
			},
			want: "198.51.100.52",
		},
		{
			name:       "ipv4-mapped ipv6 normalized",
			remoteAddr: "[::ffff:203.0.113.19]:44321",
			want:       "203.0.113.19",
		},
		{
			name:       "private only returns empty",
			remoteAddr: "172.18.0.2:41234",
			headers: map[string]string{
				"X-Real-IP": "192.168.1.10",
			},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/agent/ws", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			got := parsePublicIP(clientIPWithProxies(req, newTrustedProxyMatcher([]string{"172.18.0.2", "127.0.0.1"})))
			if got != tc.want {
				t.Fatalf("extractClientPublicIP() = %q, want %q", got, tc.want)
			}
		})
	}
}
