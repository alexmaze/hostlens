package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Build-time metadata, overridable via -ldflags.
var (
	Version   = "0.4.0-dev"
	Commit    = "unknown"
	BuildTime = "unknown"
)

// FullString returns a human-readable version line compatible with
// tunnel.parseVersionOutput (which extracts the "v<Version>" token).
func FullString() string {
	parts := make([]string, 0, 2)
	if Commit != "" && Commit != "unknown" {
		parts = append(parts, "commit "+Commit)
	}
	if BuildTime != "" && BuildTime != "unknown" {
		parts = append(parts, "built "+BuildTime)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("hostlens v%s", strings.TrimPrefix(Version, "v"))
	}
	return fmt.Sprintf("hostlens v%s (%s)", strings.TrimPrefix(Version, "v"), strings.Join(parts, ", "))
}

type semver struct {
	major int
	minor int
	patch int
	pre   string
	valid bool
}

func parseSemVer(raw string) semver {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	pre := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return semver{}
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return semver{}
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return semver{}
	}
	patch := 0
	if len(parts) == 3 {
		p, err := strconv.Atoi(parts[2])
		if err != nil || p < 0 {
			return semver{}
		}
		patch = p
	}
	return semver{
		major: maj,
		minor: min,
		patch: patch,
		pre:   pre,
		valid: true,
	}
}

// CompareSemVer compares two SemVer strings (with optional leading 'v').
// Returns -1 if a < b, 0 if a == b, +1 if a > b.
// Release versions are greater than pre-release versions of the same major.minor.patch
// (e.g., 0.5.0 > 0.5.0-dev.abc1234).
func CompareSemVer(a, b string) int {
	sa := parseSemVer(a)
	sb := parseSemVer(b)
	if !sa.valid || !sb.valid {
		na := strings.TrimPrefix(strings.TrimSpace(a), "v")
		nb := strings.TrimPrefix(strings.TrimSpace(b), "v")
		if na == nb {
			return 0
		}
		if sa.valid && !sb.valid {
			return 1
		}
		if !sa.valid && sb.valid {
			return -1
		}
		if na < nb {
			return -1
		}
		return 1
	}

	if sa.major != sb.major {
		if sa.major < sb.major {
			return -1
		}
		return 1
	}
	if sa.minor != sb.minor {
		if sa.minor < sb.minor {
			return -1
		}
		return 1
	}
	if sa.patch != sb.patch {
		if sa.patch < sb.patch {
			return -1
		}
		return 1
	}
	if sa.pre == sb.pre {
		return 0
	}
	if sa.pre == "" {
		return 1
	}
	if sb.pre == "" {
		return -1
	}
	if sa.pre < sb.pre {
		return -1
	}
	return 1
}

// IsNewer returns true if candidate is strictly newer than current.
func IsNewer(candidate, current string) bool {
	if strings.TrimSpace(candidate) == "" {
		return false
	}
	return CompareSemVer(candidate, current) > 0
}
