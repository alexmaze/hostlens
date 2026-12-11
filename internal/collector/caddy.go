package collector

import (
	"os"
	"path/filepath"
	"strings"
)

type CaddyUpstream struct {
	Target  string `json:"target"`
	Host    string `json:"host"`
	Port    string `json:"port,omitempty"`
	Matcher string `json:"matcher,omitempty"`
}

type CaddySite struct {
	Domains      []string        `json:"domains"`
	Primary      string          `json:"primary"`
	Upstreams    []CaddyUpstream `json:"upstreams"`
	HasBasicAuth bool            `json:"has_basic_auth"`
	HasRespond   bool            `json:"has_respond"`
	RawBlock     string          `json:"raw_block"`
	SourceFile   string          `json:"source_file"`
	LineStart    int             `json:"line_start"`
	LineEnd      int             `json:"line_end"`
}

func ParseCaddyfile(path string) ([]CaddySite, error) {
	visited := make(map[string]bool)
	return parseCaddyRecursive(path, visited)
}

func parseCaddyRecursive(path string, visited map[string]bool) ([]CaddySite, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if visited[abs] {
		return nil, nil
	}
	visited[abs] = true

	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(raw), "\n")
	var sites []CaddySite
	baseDir := filepath.Dir(abs)

	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(stripCaddyComment(lines[i]))
		if line == "" {
			i++
			continue
		}

		// Handle top-level import (supports relative paths and Docker container /etc/caddy/* paths)
		if strings.HasPrefix(line, "import ") {
			pattern := strings.TrimSpace(strings.TrimPrefix(line, "import "))
			var matches []string
			if !filepath.IsAbs(pattern) {
				matches, _ = filepath.Glob(filepath.Join(baseDir, pattern))
			} else {
				matches, _ = filepath.Glob(pattern)
				if len(matches) == 0 && strings.HasPrefix(pattern, "/etc/caddy/") {
					rel := strings.TrimPrefix(pattern, "/etc/caddy/")
					matches, _ = filepath.Glob(filepath.Join(baseDir, rel))
				}
			}
			for _, m := range matches {
				sub, err := parseCaddyRecursive(m, visited)
				if err == nil {
					sites = append(sites, sub...)
				}
			}
			i++
			continue
		}

		// Global options block `{` or snippet `(name) {`
		if line == "{" || strings.HasPrefix(line, "(") {
			depth := countBraces(line)
			i++
			for i < len(lines) && depth > 0 {
				depth += countBraces(stripCaddyComment(lines[i]))
				i++
			}
			continue
		}

		// Site block: `example.com {` or `a.com, b.com {`
		if strings.HasSuffix(line, "{") {
			header := strings.TrimSpace(strings.TrimSuffix(line, "{"))
			startLine := i + 1
			depth := countBraces(line)
			blockLines := []string{lines[i]}
			i++
			for i < len(lines) && depth > 0 {
				blockLines = append(blockLines, lines[i])
				depth += countBraces(stripCaddyComment(lines[i]))
				i++
			}
			endLine := i

			domains := parseSiteHeader(header)
			if len(domains) == 0 {
				continue
			}

			site := CaddySite{
				Domains:    domains,
				Primary:    domains[0],
				Upstreams:  []CaddyUpstream{},
				RawBlock:   strings.Join(blockLines, "\n"),
				SourceFile: abs,
				LineStart:  startLine,
				LineEnd:    endLine,
			}
			extractSiteDirectives(&site, blockLines)
			sites = append(sites, site)
			continue
		}

		i++
	}

	return sites, nil
}

func parseSiteHeader(header string) []string {
	parts := strings.FieldsFunc(header, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func extractSiteDirectives(site *CaddySite, blockLines []string) {
	seenUpstream := make(map[string]bool)
	currentMatcher := ""
	matcherDefs := make(map[string]string)

	for _, rawLine := range blockLines {
		trimmed := strings.TrimSpace(stripCaddyComment(rawLine))
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}

		// Track named matchers like `@open path /v1/* /mcp/*`
		if strings.HasPrefix(fields[0], "@") {
			if len(fields) >= 2 && fields[1] != "{" {
				matcherDefs[fields[0]] = strings.Join(fields[1:], " ")
			} else {
				matcherDefs[fields[0]] = fields[0]
			}
			continue
		}

		if fields[0] == "handle" || fields[0] == "handle_path" {
			if len(fields) >= 2 && fields[1] != "{" {
				m := fields[1]
				if def, ok := matcherDefs[m]; ok {
					currentMatcher = m + " (" + def + ")"
				} else {
					currentMatcher = m
				}
			} else {
				currentMatcher = "default"
			}
			continue
		}

		if fields[0] == "basic_auth" || fields[0] == "basicauth" {
			site.HasBasicAuth = true
			continue
		}

		if fields[0] == "respond" {
			site.HasRespond = true
			continue
		}

		if fields[0] == "reverse_proxy" {
			// Skip optional matcher arg (starts with @ or /)
			idx := 1
			matcher := currentMatcher
			if idx < len(fields) && (strings.HasPrefix(fields[idx], "@") || strings.HasPrefix(fields[idx], "/")) {
				matcher = fields[idx]
				idx++
			}
			for ; idx < len(fields); idx++ {
				tok := fields[idx]
				if tok == "{" {
					break
				}
				if strings.HasPrefix(tok, "http://") || strings.HasPrefix(tok, "https://") || strings.Contains(tok, ":") {
					target := strings.TrimPrefix(strings.TrimPrefix(tok, "http://"), "https://")
					host, port := splitHostPortLoose(target)
					key := target + "|" + matcher
					if !seenUpstream[key] {
						seenUpstream[key] = true
						site.Upstreams = append(site.Upstreams, CaddyUpstream{
							Target:  target,
							Host:    host,
							Port:    port,
							Matcher: matcher,
						})
					}
				}
			}
		}
	}
}

func splitHostPortLoose(target string) (string, string) {
	// Strip path if any
	if slash := strings.Index(target, "/"); slash != -1 {
		target = target[:slash]
	}
	if idx := strings.LastIndex(target, ":"); idx != -1 {
		return target[:idx], target[idx+1:]
	}
	return target, ""
}

func stripCaddyComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		if line[i] == '"' {
			inQuote = !inQuote
		}
		if !inQuote && line[i] == '#' {
			return line[:i]
		}
	}
	return line
}

func countBraces(line string) int {
	delta := 0
	inQuote := false
	for i := 0; i < len(line); i++ {
		if line[i] == '"' {
			inQuote = !inQuote
		}
		if inQuote {
			continue
		}
		if line[i] == '{' {
			delta++
		} else if line[i] == '}' {
			delta--
		}
	}
	return delta
}
