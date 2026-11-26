package service

import (
	"regexp"
	"strconv"
	"strings"
)

const maxStatusKeyLength = 32

var statusKeySeparators = regexp.MustCompile(`[^a-z0-9]+`)

func statusKeyBase(name string) string {
	base := strings.Trim(statusKeySeparators.ReplaceAllString(strings.ToLower(name), "_"), "_")
	return strings.TrimRight(base[:min(len(base), maxStatusKeyLength)], "_")
}

// DeriveStatusKey returns an unused key, or an empty string when the name has
// no ASCII letters or digits. The caller supplies the category for that fallback.
func DeriveStatusKey(name string, taken func(string) bool) string {
	base := statusKeyBase(name)
	if base == "" || !taken(base) {
		return base
	}
	for n := 2; ; n++ {
		suffix := "_" + strconv.Itoa(n)
		key := strings.TrimRight(base[:min(len(base), maxStatusKeyLength-len(suffix))], "_") + suffix
		if !taken(key) {
			return key
		}
	}
}
