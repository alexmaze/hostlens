package dns

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
)

func NewID(prefix string) string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func NormalizeIP(raw string) (ip string, version int, ok bool) {
	s := strings.TrimSpace(raw)
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return "", 0, false
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.Is4() {
		return addr.String(), 4, true
	}
	return addr.String(), 6, true
}

func InferIPScope(raw string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "PUBLIC"
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
		return "PRIVATE"
	}
	return "PUBLIC"
}

func NormalizeFQDN(raw string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

func NormalizeRecordName(name string) string {
	s := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if s == "" || s == "@" {
		return "@"
	}
	return s
}

func FQDNOf(zoneName, recordName string) string {
	z := NormalizeFQDN(zoneName)
	n := NormalizeRecordName(recordName)
	if n == "@" {
		return z
	}
	return n + "." + z
}

func IsWithinZone(fqdn, zoneName string) bool {
	f := NormalizeFQDN(fqdn)
	z := NormalizeFQDN(zoneName)
	return f == z || strings.HasSuffix(f, "."+z)
}

func RelativeName(fqdn, zoneName string) string {
	f := NormalizeFQDN(fqdn)
	z := NormalizeFQDN(zoneName)
	if f == z {
		return "@"
	}
	if strings.HasSuffix(f, "."+z) {
		return strings.TrimSuffix(f, "."+z)
	}
	return f
}

func IsHostBindableType(recordType string) bool {
	t := strings.ToUpper(strings.TrimSpace(recordType))
	return t == "A" || t == "AAAA"
}

func ExpectedIPVersion(recordType string) int {
	switch strings.ToUpper(strings.TrimSpace(recordType)) {
	case "A":
		return 4
	case "AAAA":
		return 6
	default:
		return 0
	}
}

type HostImportRow struct {
	Line      int      `json:"line"`
	Name      string   `json:"name"`
	IPs       []string `json:"ips"`
	Tags      []string `json:"tags"`
	Remark    string   `json:"remark,omitempty"`
	Action    string   `json:"action"` // create | update | error
	Error     string   `json:"error,omitempty"`
}

// ParseHostImportText parses lines like:
//   web-01 1.2.3.4,2408::1 tag1,tag2 备注说明
//   web-02, 5.6.7.8
func ParseHostImportText(text string) []HostImportRow {
	lines := strings.Split(text, "\n")
	var rows []HostImportRow
	for idx, raw := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Split by whitespace or tab; also allow "name,ip"
		var parts []string
		if strings.ContainsAny(trimmed, " \t") {
			parts = strings.Fields(trimmed)
		} else if strings.Contains(trimmed, ",") {
			parts = strings.Split(trimmed, ",")
		} else {
			parts = []string{trimmed}
		}

		if len(parts) < 2 {
			rows = append(rows, HostImportRow{
				Line:   lineNum,
				Name:   strings.TrimSpace(parts[0]),
				Action: "error",
				Error:  "至少需要「主机名 IP」两列",
			})
			continue
		}
		name := strings.TrimSpace(strings.TrimRight(parts[0], ","))
		if name == "" {
			rows = append(rows, HostImportRow{
				Line:   lineNum,
				Action: "error",
				Error:  "主机名不能为空",
			})
			continue
		}

		// Collect IPs from parts[1] (comma-separated) or subsequent tokens that parse as IP
		var ips []string
		seenIP := make(map[string]bool)
		var invalidTokens []string
		i := 1
		for _, tok := range strings.Split(parts[1], ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if norm, _, ok := NormalizeIP(tok); ok {
				if !seenIP[norm] {
					seenIP[norm] = true
					ips = append(ips, norm)
				}
			} else {
				invalidTokens = append(invalidTokens, tok)
			}
		}
		i = 2
		for i < len(parts) {
			if norm, _, ok := NormalizeIP(strings.TrimRight(parts[i], ",")); ok {
				if !seenIP[norm] {
					seenIP[norm] = true
					ips = append(ips, norm)
				}
				i++
			} else {
				break
			}
		}

		if len(ips) == 0 || len(invalidTokens) > 0 {
			errMsg := "未识别到合法 IP"
			if len(invalidTokens) > 0 {
				errMsg = fmt.Sprintf("非法 IP: %s", strings.Join(invalidTokens, ", "))
			}
			rows = append(rows, HostImportRow{
				Line:   lineNum,
				Name:   name,
				Action: "error",
				Error:  errMsg,
			})
			continue
		}

		var tags []string
		var remark string
		if i < len(parts) {
			rest := parts[i:]
			if strings.HasPrefix(rest[0], "#") || strings.Contains(rest[0], ",") {
				for _, t := range strings.Split(strings.TrimPrefix(rest[0], "#"), ",") {
					t = strings.TrimSpace(t)
					if t != "" {
						tags = append(tags, t)
					}
				}
				if len(rest) > 1 {
					remark = strings.Join(rest[1:], " ")
				}
			} else {
				remark = strings.Join(rest, " ")
			}
		}
		if tags == nil {
			tags = []string{}
		}
		rows = append(rows, HostImportRow{
			Line:   lineNum,
			Name:   name,
			IPs:    ips,
			Tags:   tags,
			Remark: remark,
			Action: "create",
		})
	}
	return rows
}
