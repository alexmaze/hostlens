// Package xray manages a single, explicitly owned Xray instance per host.
package xray

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hostlens/internal/subhub"
)

type Settings struct {
	Accounting bool   `json:"accounting"`
	ResetDay   int    `json:"resetDay"`
	AlertGB    int    `json:"alertGB"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	Target     string `json:"target"`
	SNI        string `json:"sni"`
	Enabled    bool   `json:"enabled"`
	Firewall   bool   `json:"firewall"`
}

type credentials struct{ UUID, Private, ShortID string }

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
func (k *credentials) rotate(which string) error {
	switch which {
	case "all", "uuid", "reality", "shortId":
	default:
		return errors.New("请选择要重置的凭据")
	}
	if which == "all" || which == "uuid" {
		b := make([]byte, 16)
		rand.Read(b)
		b[6] = b[6]&15 | 64
		b[8] = b[8]&63 | 128
		k.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	if which == "all" || which == "reality" {
		p, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		k.Private = base64.RawURLEncoding.EncodeToString(p.Bytes())
	}
	if which == "all" || which == "shortId" {
		k.ShortID = random(8)
	}
	return nil
}

func (k credentials) public() string {
	b, _ := base64.RawURLEncoding.DecodeString(k.Private)
	key, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
}
func (s Settings) link(k credentials) string {
	q := url.Values{"type": {"tcp"}, "security": {"reality"}, "encryption": {"none"}, "flow": {"xtls-rprx-vision"}, "fp": {"chrome"}, "sni": {s.SNI}, "pbk": {k.public()}, "sid": {k.ShortID}}
	u := url.URL{Scheme: "vless", User: url.User(k.UUID), Host: net.JoinHostPort(s.Address, strconv.Itoa(s.Port)), RawQuery: q.Encode(), Fragment: s.Name}
	return u.String()
}

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func domain(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") || !strings.ContainsAny(name[strings.LastIndex(name, ".")+1:], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return false
	}
	for part := range strings.SplitSeq(name, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}
func (s Settings) validate() error {
	if s.ResetDay < 0 || s.ResetDay > 28 || s.AlertGB < 0 || s.AlertGB > 1000000 {
		return errors.New("流量重置日或预警额度无效")
	}
	ip, e := netip.ParseAddr(s.Address)
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Name) != s.Name || len(s.Name) > 120 || strings.ContainsAny(s.Name, "\r\n\x00") {
		return errors.New("节点名称无效")
	}
	if !(domain(s.Address) || e == nil && ip.Zone() == "" && subhub.PublicIP(ip)) {
		return errors.New("请填写公网 IP 或域名")
	}
	h, p, err := net.SplitHostPort(s.Target)
	port, _ := strconv.Atoi(p)
	if err != nil || !domain(h) || port < 1 || port > 65535 || p != strconv.Itoa(port) || !domain(s.SNI) {
		return errors.New("请输入目标域名:端口和有效的 SNI 域名")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("端口范围为 1–65535")
	}
	return nil
}

// Resolve and pin the verified public address. A later DNS change must not
// redirect unauthenticated REALITY fallback traffic into a private network.
func verifyTarget(ctx context.Context, s Settings) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	h, p, _ := net.SplitHostPort(s.Target)
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
	if err != nil || len(ips) == 0 {
		return "", errors.New("目标域名解析失败")
	}
	for _, ip := range ips {
		if !subhub.PublicIP(ip) {
			return "", errors.New("目标必须仅解析到公网地址")
		}
	}
	d := tls.Dialer{Config: &tls.Config{ServerName: s.SNI, MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}}
	for _, ip := range ips {
		addr := net.JoinHostPort(ip.String(), p)
		c, err := d.DialContext(ctx, "tcp", addr)
		if err == nil {
			c.Close()
			return addr, nil
		}
	}
	return "", errors.New("目标 TLS 1.3 或 SNI 证书检查失败，请更换站点")
}

type object = map[string]any

func render(s Settings, k credentials, pinned string) []byte {
	inbound := object{"listen": "::", "port": s.Port, "protocol": "vless",
		"settings": object{"clients": []object{{"id": k.UUID, "flow": "xtls-rprx-vision"}}, "decryption": "none"},
		"streamSettings": object{"network": "raw", "security": "reality", "realitySettings": object{
			"target": pinned, "serverNames": []string{s.SNI}, "privateKey": k.Private, "shortIds": []string{k.ShortID}}}}
	b, _ := json.MarshalIndent(object{"log": object{"loglevel": "warning", "access": "none"},
		"inbounds": []object{inbound}, "outbounds": []object{{"protocol": "freedom", "settings": object{"domainStrategy": "UseIP"}}, {"protocol": "blackhole", "tag": "block"}},
		"routing": object{"domainStrategy": "IPOnDemand", "rules": []object{{"type": "field", "ip": []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "168.63.129.16/32", "::1/128", "fc00::/7", "fe80::/10"}, "outboundTag": "block"}}}}, "", "  ")
	return b
}
