package subhub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var restricted = []netip.Prefix{
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"),
}

// PublicIP checks whether an address is suitable for a public network target.
func PublicIP(ip netip.Addr) bool { return allowed(ip) }

func allowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range restricted {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// DialPublic connects to a validated IP, including after redirects. Do not inherit
// proxy settings or send subscription credentials to a plaintext endpoint.
func DialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !allowed(ip) {
			continue
		}
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("无法连接公网订阅源")
}

type RelayDial func(ctx context.Context, nodeID, address string) (net.Conn, error)

var (
	ErrRelayOffline     = errors.New("拉取服务器离线或未接入，未切换到本机")
	ErrRelayUnsupported = errors.New("请升级拉取服务器的 Agent 并启用验证证书的 WSS 连接")
	ErrRelayDial        = errors.New("拉取服务器无法连接订阅站点，请检查公网地址和网络")
)

func (s *Service) fetchSource(ctx context.Context, raw, via string) (Subscription, error) {
	if via == "" {
		return s.download(ctx, raw)
	}
	if s.relay == nil {
		return Subscription{}, ErrRelayUnsupported
	}
	// Keep TLS, redirects, cookies and the URL on the Hub. A separate
	// transport per request prevents connection reuse across exits.
	ctx, cancel := context.WithTimeout(ctx, upstream.Timeout)
	defer cancel()
	client := *upstream
	tr := upstream.Transport.(*http.Transport).Clone()
	tr.DialContext = func(_ context.Context, _, address string) (net.Conn, error) {
		return s.relay(ctx, via, address)
	}
	client.Transport = tr
	return fetchWithClient(ctx, raw, &client)
}

var upstream = &http.Client{
	Timeout:   20 * time.Second,
	Transport: &http.Transport{DialContext: DialPublic, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("拒绝重定向")
		}
		return nil
	},
}

// Use the subscription format identifier from Mihomo v1.19.35.
const subscriptionUA = "clash.meta/v1.19.35"

func fetch(ctx context.Context, raw string) (Subscription, error) {
	return fetchWithClient(ctx, raw, upstream)
}

func fetchWithClient(ctx context.Context, raw string, client *http.Client) (Subscription, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || strings.ContainsAny(raw, "\r\n") {
		return Subscription{}, errors.New("请填写公网 HTTPS 订阅地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return Subscription{}, errors.New("订阅地址无效")
	}
	req.Header.Set("User-Agent", subscriptionUA)
	resp, err := client.Do(req)
	if err != nil {
		// Client errors can contain the full subscription URL.
		for _, cause := range []error{ErrRelayOffline, ErrRelayUnsupported, ErrRelayDial} {
			if errors.Is(err, cause) {
				log.Printf("[subhub] stage=relay reason=%s", cause)
				return Subscription{}, cause
			}
		}
		log.Printf("[subhub] stage=fetch reason=transport timeout=%t", errors.Is(err, context.DeadlineExceeded))
		return Subscription{}, errors.New("拉取失败，请检查公网地址、证书或网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		reason, hint := "http_status", ""
		if resp.StatusCode == http.StatusForbidden {
			switch {
			case strings.EqualFold(resp.Header.Get("Cf-Mitigated"), "challenge"):
				reason, hint = "challenge", "上游要求网页验证，请向服务商获取可直接下载的订阅地址"
			case resp.Header.Get("WWW-Authenticate") != "":
				reason, hint = "authentication", "上游要求额外认证，请使用服务商提供的客户端订阅链接"
			default:
				reason, hint = "forbidden", "上游拒绝了 Hub 的请求。请检查原链接能否在客户端直接更新，以及服务商是否允许服务器端拉取"
			}
			hint = "，" + hint
		}
		// Never log response bodies, free-form headers, redirected URLs or credentials.
		log.Printf("[subhub] stage=fetch status=%d reason=%s redirected=%t", resp.StatusCode, reason, resp.Request != nil && resp.Request.Response != nil)
		return Subscription{}, fmt.Errorf("上游返回 HTTP %d%s", resp.StatusCode, hint)
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit {
		log.Print("[subhub] stage=fetch reason=read_or_size_limit")
		return Subscription{}, errors.New("读取失败或订阅超过 4 MiB")
	}
	// Keep only quota and expiry metadata. In particular, do not relay
	// cookies, provider URLs or upstream update schedules to devices.
	return Subscription{Body: b, UserInfo: resp.Header.Get("Subscription-Userinfo")}, nil
}
