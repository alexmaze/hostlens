// Package subhub aggregates proxy sources for HostLens device subscriptions.
package subhub

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type proxy = map[string]any

var linkStart = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)
var uuidPattern = regexp.MustCompile("(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")
var protocols = strings.Fields("vless vmess ss ssr trojan hysteria2 hysteria tuic http socks5 anytls")

func decode64(s string) string {
	s = strings.NewReplacer("-", "+", "_", "/", "\r", "", "\n", "").Replace(s)
	b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return ""
	}
	return string(b)
}

func parseLink(line string) proxy {
	u, err := url.Parse(line)
	if err != nil || u.User == nil || u.Hostname() == "" {
		return nil
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil
	}
	name := u.Fragment
	if name == "" {
		name = u.Hostname()
	}
	p := proxy{"name": name, "type": u.Scheme, "server": u.Hostname(), "port": u.Port(), "udp": true}
	id := u.User.Username()
	switch u.Scheme {
	case "vless", "trojan":
		if u.Scheme == "vless" {
			p["uuid"] = id
			switch q.Get("security") {
			case "", "none":
			case "tls", "reality":
				p["tls"] = true
			default:
				return nil
			}
			if flow := q.Get("flow"); flow != "" {
				p["flow"] = flow
			}
			if enc := q.Get("encryption"); enc != "" && enc != "none" {
				p["encryption"] = enc
			}
		} else {
			p["password"] = id
		}
		if sni := q.Get("sni"); sni != "" {
			if u.Scheme == "vless" {
				p["servername"] = sni
			} else {
				p["sni"] = sni
			}
		}
		if fp := q.Get("fp"); fp != "" {
			p["client-fingerprint"] = fp
		}
		if q.Get("security") == "reality" {
			if u.Scheme != "vless" || q.Get("sni") == "" {
				return nil
			}
			p["reality-opts"] = proxy{"public-key": q.Get("pbk"), "short-id": q.Get("sid")}
			if p["client-fingerprint"] == nil {
				p["client-fingerprint"] = "chrome"
			}
		}
		if alpn := q.Get("alpn"); alpn != "" {
			p["alpn"] = strings.Split(alpn, ",")
		}
		switch net := q.Get("type"); net {
		case "", "raw", "tcp":
			p["network"] = "tcp"
		case "ws":
			p["network"] = net
			ws := proxy{"path": q.Get("path")}
			if host := q.Get("host"); host != "" {
				ws["headers"] = proxy{"Host": host}
			}
			p["ws-opts"] = ws
		case "grpc":
			p["network"] = net
			p["grpc-opts"] = proxy{"grpc-service-name": q.Get("serviceName")}
		default:
			return nil
		}
	case "ss":
		if q.Get("plugin") != "" {
			return nil
		}
		password, ok := u.User.Password()
		if !ok {
			id, password, ok = strings.Cut(decode64(id), ":")
		}
		if !ok {
			return nil
		}
		p["cipher"], p["password"] = id, password
	case "hy2", "hysteria2":
		p["type"], p["password"] = "hysteria2", id
		for _, k := range []string{"sni", "obfs", "obfs-password"} {
			if q.Get(k) != "" {
				p[k] = q.Get(k)
			}
		}
	default:
		return nil
	}
	return p
}

func field(p proxy, k string) string { v, _ := p[k].(string); return v }

// Accept only outbound proxies. Upstream listeners, DNS, routing and scripts
// never become part of a generated profile.
func normalize(p proxy) bool {
	proto := field(p, "type")
	if !slices.Contains(protocols, proto) || strings.TrimSpace(field(p, "server")) == "" || strings.TrimSpace(field(p, "name")) == "" {
		return false
	}
	port, err := strconv.Atoi(fmt.Sprint(p["port"]))
	if err != nil || port < 1 || port > 65535 {
		return false
	}
	p["port"] = port
	switch proto {
	case "vless", "vmess":
		if !uuidPattern.MatchString(field(p, "uuid")) {
			return false
		}
		if f := field(p, "flow"); f != "" && f != "xtls-rprx-vision" {
			return false
		}
		if v, ok := p["reality-opts"]; ok {
			opts, _ := v.(proxy)
			sid, err := hex.DecodeString(field(opts, "short-id"))
			if len(decode64(field(opts, "public-key"))) != 32 || err != nil || len(sid) > 8 || p["tls"] != true {
				return false
			}
		}
	case "ss", "ssr":
		if field(p, "cipher") == "" || field(p, "password") == "" {
			return false
		}
	case "trojan", "hysteria2", "anytls":
		if field(p, "password") == "" {
			return false
		}
	}
	for _, key := range []string{"dialer-proxy", "interface-name", "routing-mark", "certificate", "private-key", "ca", "ca-str"} {
		delete(p, key)
	}
	return true
}

func parse(raw string) ([]proxy, int, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if !strings.Contains(raw, ":") {
		raw = decode64(raw)
	}
	var inputs []proxy
	for strings.HasPrefix(raw, "#") {
		_, rest, _ := strings.Cut(raw, "\n")
		raw = strings.TrimSpace(rest)
	}
	if linkStart.MatchString(raw) {
		for line := range strings.SplitSeq(raw, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				inputs = append(inputs, parseLink(line))
				if len(inputs) > 3000 {
					break
				}
			}
		}
	} else {
		var doc struct {
			Proxies []proxy `yaml:"proxies"`
		}
		if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
			return nil, 0, errors.New("无法解析订阅，请使用 Clash YAML 或支持的分享链接")
		}
		inputs = doc.Proxies
	}
	if len(inputs) > 3000 {
		return nil, 0, errors.New("单个来源最多 3000 个节点")
	}
	var out []proxy
	for _, p := range inputs {
		if normalize(p) {
			if _, err := json.Marshal(p); err == nil {
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return nil, 0, errors.New("没有有效节点，请检查订阅格式、协议、UUID 和 Reality 参数")
	}
	return out, len(inputs) - len(out), nil
}

func aggregate(sources []source, ids []string) []proxy {
	return collect(sources, ids, nil)
}

// Origin is kept outside the proxy so it cannot leak into a client profile.
func collect(sources []source, ids []string, origin map[string]SourceInfo) []proxy {
	var nodes []proxy
	seen := map[[32]byte]bool{}
	names := map[string]bool{}
	for _, s := range sources {
		if !s.Enabled || len(ids) > 0 && !slices.Contains(ids, s.ID) {
			continue
		}
		for _, p := range s.Nodes {
			item := maps.Clone(p)
			// Apply Mihomo defaults before deduplication, including for nodes
			// already in the encrypted store. Nested options are shared.
			if opts, ok := p["reality-opts"].(proxy); ok && opts != nil && field(p, "type") == "vless" {
				if _, set := opts["support-x25519mlkem768"]; !set {
					opts = maps.Clone(opts)
					opts["support-x25519mlkem768"] = true
					item["reality-opts"] = opts
				}
			}
			delete(item, "name")
			raw, _ := json.Marshal(item)
			key := sha256.Sum256(raw)
			if seen[key] {
				continue
			}
			seen[key] = true
			base := s.Name + " · " + field(p, "name")
			name := base
			for i := 2; names[name]; i++ {
				name = fmt.Sprintf("%s (%d)", base, i)
			}
			names[name] = true
			item["name"] = name
			if origin != nil {
				origin[name] = s.SourceInfo
			}
			nodes = append(nodes, item)
		}
	}
	return nodes
}

func profile(nodes []proxy, provider bool) ([]byte, error) {
	return encodeProfile(profileDocument(nodes, provider))
}
func profileDocument(nodes []proxy, provider bool) proxy {
	doc := proxy{"proxies": nodes}
	if !provider {
		names := make([]string, 0, len(nodes))
		for _, p := range nodes {
			names = append(names, field(p, "name"))
		}
		doc["mode"] = "rule"
		doc["mixed-port"] = 7890
		doc["allow-lan"] = false
		doc["proxy-groups"] = []proxy{
			{"name": "节点选择", "type": "select", "proxies": append([]string{"自动选择"}, names...)},
			{"name": "自动选择", "type": "url-test", "url": "https://www.gstatic.com/generate_204", "interval": 300, "tolerance": 50, "proxies": names},
		}
		doc["rules"] = []string{
			"DOMAIN-SUFFIX,local,DIRECT",
			"DOMAIN,localhost,DIRECT",
			"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
			"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
			"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
			"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
			"IP-CIDR,169.254.0.0/16,DIRECT,no-resolve",
			"IP-CIDR6,::1/128,DIRECT,no-resolve",
			"IP-CIDR6,fc00::/7,DIRECT,no-resolve",
			"IP-CIDR6,fe80::/10,DIRECT,no-resolve",
			"MATCH,节点选择",
		}
	}
	return doc
}
func encodeProfile(doc proxy) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}
