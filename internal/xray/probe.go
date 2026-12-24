package xray

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Use a short-lived loopback-only client with a fixed TLS destination. Neither
// the client UUID nor the server's private key is put on the command line.
func probe(ctx context.Context, exe string, s snapshot, k credentials) error {
	errProbe := errors.New("本机 VLESS 协议检查失败")
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return errProbe
	}
	address := listener.Addr().String()
	port := listener.Addr().(*net.TCPAddr).Port
	host, p, _ := net.SplitHostPort(s.Pinned)
	targetPort, _ := strconv.Atoi(p)
	client := object{
		"inbounds": []object{{"listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door", "settings": object{"address": host, "port": targetPort, "network": "tcp"}}},
		"outbounds": []object{{"protocol": "vless", "settings": object{"address": "127.0.0.1", "port": s.Settings.Port, "id": k.UUID, "flow": "xtls-rprx-vision", "encryption": "none"},
			"streamSettings": object{"network": "raw", "security": "reality", "realitySettings": object{"fingerprint": "chrome", "serverName": s.Settings.SNI, "password": k.public(), "shortId": k.ShortID}}}},
	}
	b, _ := json.Marshal(client)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "run", "-config", "stdin:")
	cmd.Stdin = bytes.NewReader(b)
	listener.Close()
	if cmd.Start() != nil {
		return errProbe
	}
	defer func() { cancel(); cmd.Wait() }()
	dial := tls.Dialer{Config: &tls.Config{ServerName: s.Settings.SNI, MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}}
	for ctx.Err() == nil {
		time.Sleep(300 * time.Millisecond)
		c, err := dial.DialContext(ctx, "tcp", address)
		if err == nil {
			c.Close()
			return nil
		}
	}
	return errProbe
}

var sensitive = regexp.MustCompile(`(?i)(?:[a-z]+://|/sub/)\S+|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}|[a-z0-9_-]{32,}|(?:[0-9]{1,3}\.){3}[0-9]{1,3}|(?:[a-f0-9]{1,4}:){3,}[a-f0-9:]+|[a-f0-9:]*::[a-f0-9:]+`)

func redact(log string, k credentials) string {
	for _, secret := range []string{k.UUID, k.ShortID, k.Private, k.public()} {
		if secret != "" {
			log = strings.ReplaceAll(log, secret, "[已隐藏]")
		}
	}
	return sensitive.ReplaceAllString(log, "[已隐藏]")
}
