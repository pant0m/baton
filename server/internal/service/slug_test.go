package service_test

import (
	"strings"
	"testing"

	"baton/server/internal/service"
)

func TestValidSlug(t *testing.T) {
	t.Parallel()
	for _, slug := range []string{"ab", "acme-inc", "a1", "123", strings.Repeat("a", 40)} {
		if !service.ValidSlug(slug) {
			t.Errorf("ValidSlug(%q) = false, want true", slug)
		}
	}
	for _, slug := range []string{"a", "-ab", "ab-", "a--b", "Acme", "ac me", "团队", strings.Repeat("a", 41), "login", "api"} {
		if service.ValidSlug(slug) {
			t.Errorf("ValidSlug(%q) = true, want false", slug)
		}
	}
}

func TestValidIssuePrefix(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"AB", "ACM", "A123456789"} {
		if !service.ValidIssuePrefix(prefix) {
			t.Errorf("ValidIssuePrefix(%q) = false, want true", prefix)
		}
	}
	for _, prefix := range []string{"", "A", "1AB", "abc", "ABCDEFGHIJK", "A-B"} {
		if service.ValidIssuePrefix(prefix) {
			t.Errorf("ValidIssuePrefix(%q) = true, want false", prefix)
		}
	}
}

func TestDeriveIssuePrefix(t *testing.T) {
	t.Parallel()
	for slug, want := range map[string]string{
		"acme-inc": "ACM",
		"go":       "GO",
		"42-labs":  "LAB",
		"123":      "BAT",
		"a":        "BAT",
		"1-a-23":   "A23",
		"12-a":     "BAT",
	} {
		if got := service.DeriveIssuePrefix(slug); got != want {
			t.Errorf("DeriveIssuePrefix(%q) = %q, want %q", slug, got, want)
		}
	}
}
