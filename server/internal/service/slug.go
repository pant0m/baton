package service

import (
	"regexp"
	"strings"
)

var (
	slugPattern        = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	issuePrefixPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	nonPrefixChars     = regexp.MustCompile(`[^a-zA-Z0-9]`)
)

func ValidSlug(s string) bool {
	_, reserved := ReservedSlugs[s]
	return len(s) >= 2 && len(s) <= 40 && !reserved && slugPattern.MatchString(s)
}

func ValidIssuePrefix(p string) bool {
	return issuePrefixPattern.MatchString(p)
}

func DeriveIssuePrefix(slug string) string {
	prefix := strings.TrimLeft(nonPrefixChars.ReplaceAllString(slug, ""), "0123456789")
	if len(prefix) < 2 {
		return "BAT"
	}
	return strings.ToUpper(prefix[:min(len(prefix), 3)])
}
