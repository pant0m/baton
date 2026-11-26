package service

import (
	"slices"
	"strings"

	"baton/server/internal/config"
)

func SignupAllowed(cfg config.Config, email string) bool {
	if slices.Contains(cfg.AllowedEmails, email) {
		return true
	}
	_, domain, hasDomain := strings.Cut(email, "@")
	if hasDomain && slices.Contains(cfg.AllowedEmailDomains, domain) {
		return true
	}
	return len(cfg.AllowedEmails) == 0 && len(cfg.AllowedEmailDomains) == 0 && cfg.AllowSignup
}
