// Package buildinfo holds the build version and semantic version comparison
// shared by the server, command line, and execution daemon.
package buildinfo

import (
	"strconv"
	"strings"
)

// Version and Commit may be overridden at link time via -ldflags -X.
var (
	Version = "0.1.0"
	Commit  = ""
)

// DefaultGitHubRepo is the upstream repository checked for public releases.
const DefaultGitHubRepo = "pant0m/baton"

type semver struct {
	major      int
	minor      int
	patch      int
	prerelease string
}

// CleanVersion strips surrounding whitespace and an optional leading "v"/"V".
func CleanVersion(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') {
		v = v[1:]
	}
	return v
}

func parseSemver(raw string) (semver, bool) {
	v := CleanVersion(raw)
	if v == "" {
		return semver{}, false
	}
	if plus := strings.IndexByte(v, '+'); plus >= 0 {
		v = v[:plus]
	}
	var pre string
	if dash := strings.IndexByte(v, '-'); dash >= 0 {
		pre = v[dash+1:]
		if pre == "" {
			return semver{}, false
		}
		v = v[:dash]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	nums := make([]int, 3)
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return semver{}, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return semver{}, false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2], prerelease: pre}, true
}

// CompareVersions compares two semantic versions (with or without a leading "v").
// It returns (-1, true) when a < b, (0, true) when a == b, (1, true) when a > b,
// and (0, false) if either string is not a valid semantic version.
func CompareVersions(a, b string) (int, bool) {
	va, okA := parseSemver(a)
	vb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	if va.major != vb.major {
		return cmpInt(va.major, vb.major), true
	}
	if va.minor != vb.minor {
		return cmpInt(va.minor, vb.minor), true
	}
	if va.patch != vb.patch {
		return cmpInt(va.patch, vb.patch), true
	}
	switch {
	case va.prerelease == "" && vb.prerelease == "":
		return 0, true
	case va.prerelease == "":
		return 1, true
	case vb.prerelease == "":
		return -1, true
	default:
		return comparePrerelease(va.prerelease, vb.prerelease), true
	}
}

// IsNewer reports whether candidate is a strictly newer semantic version than current.
func IsNewer(candidate, current string) bool {
	cmp, ok := CompareVersions(candidate, current)
	return ok && cmp > 0
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na != nb {
				return cmpInt(na, nb)
			}
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if pa[i] != pb[i] {
				if pa[i] < pb[i] {
					return -1
				}
				return 1
			}
		}
	}
	return cmpInt(len(pa), len(pb))
}
