package dns

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var reValidDomain = regexp.MustCompile(`^(?:[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?\.)+[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?$`)

func NormalizeCheckTarget(raw string) (string, string) {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if domain == "" {
		return "", "域名为空，无法测试"
	}
	if strings.HasPrefix(domain, "*.") {
		return "", "通配符域名无法直接测试"
	}
	if domain == "localhost" || strings.HasSuffix(domain, ".localhost") {
		return "", "本地域名无法测试"
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return "", "IP 地址无法作为域名测试"
	}
	if len(domain) > 253 || !reValidDomain.MatchString(domain) {
		return "", "域名格式不合法，无法测试"
	}
	u, err := url.Parse("https://" + domain + "/")
	if err != nil || u.Hostname() != domain || u.Port() != "" || u.User != nil || u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", "域名格式不合法，无法测试"
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil {
		return "", "IP 地址无法作为域名测试"
	}
	return domain, ""
}

func classifyHTTPSError(err error) (HttpsCheckState, string) {
	if errors.Is(err, context.DeadlineExceeded) {
		return HttpsStateTimeout, "连接超时"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return HttpsStateTimeout, "连接超时"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return HttpsStateDNSError, "域名解析失败"
	}
	var certErr x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &unknownAuth) {
		return HttpsStateTLSError, "HTTPS 证书或 TLS 握手失败"
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "no such host") || strings.Contains(low, "lookup "):
		return HttpsStateDNSError, "域名解析失败"
	case strings.Contains(low, "tls:") || strings.Contains(low, "x509:") || strings.Contains(low, "certificate"):
		return HttpsStateTLSError, "HTTPS 证书或 TLS 握手失败"
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return HttpsStateTimeout, "连接超时"
	case strings.Contains(low, "connection refused"):
		return HttpsStateNetworkError, "连接被拒绝"
	case strings.Contains(low, "connection reset"):
		return HttpsStateNetworkError, "连接被重置"
	default:
		return HttpsStateNetworkError, "无法建立 HTTPS 连接"
	}
}

func CheckHTTPSDomain(ctx context.Context, rawDomain string, timeout time.Duration) HttpsCheckResult {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	domain, errMsg := NormalizeCheckTarget(rawDomain)
	now := time.Now().UTC().Format(time.RFC3339)
	if errMsg != "" {
		return HttpsCheckResult{
			Domain:    strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawDomain)), "."),
			State:     HttpsStateInvalid,
			OK:        false,
			Error:     errMsg,
			ElapsedMs: 0,
			CheckedAt: now,
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := &http.Client{
		Timeout: timeout,
	}
	targetURL := "https://" + domain + "/"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return HttpsCheckResult{
			Domain:    domain,
			State:     HttpsStateInvalid,
			OK:        false,
			Error:     "构造请求失败",
			CheckedAt: now,
		}
	}
	req.Header.Set("User-Agent", "hostlens-dns-https-check/1.0")
	req.Header.Set("Accept", "*/*")

	started := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(started).Milliseconds()
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		state, msg := classifyHTTPSError(err)
		if state == HttpsStateTimeout {
			msg = fmt.Sprintf("超过 %d ms 未响应", timeout.Milliseconds())
		}
		return HttpsCheckResult{
			Domain:    domain,
			State:     state,
			OK:        false,
			Error:     msg,
			ElapsedMs: elapsed,
			CheckedAt: checkedAt,
		}
	}
	defer resp.Body.Close()

	finalURL := targetURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return HttpsCheckResult{
			Domain:     domain,
			State:      HttpsStateOK,
			OK:         true,
			HTTPStatus: resp.StatusCode,
			FinalURL:   finalURL,
			ElapsedMs:  elapsed,
			CheckedAt:  checkedAt,
		}
	}
	return HttpsCheckResult{
		Domain:     domain,
		State:      HttpsStateHTTPError,
		OK:         false,
		HTTPStatus: resp.StatusCode,
		FinalURL:   finalURL,
		Error:      fmt.Sprintf("HTTPS 返回 HTTP %d", resp.StatusCode),
		ElapsedMs:  elapsed,
		CheckedAt:  checkedAt,
	}
}
