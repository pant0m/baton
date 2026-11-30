package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"baton/server/internal/config"
	db "baton/server/pkg/db/generated"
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

func (s *AccountService) signupAllowed(ctx context.Context, q *db.Queries, email string, now time.Time) (bool, error) {
	if SignupAllowed(s.config, email) {
		return true, nil
	}
	pending, err := q.HasPendingWorkspaceInviteForEmail(ctx, db.HasPendingWorkspaceInviteForEmailParams{Email: email, Now: now})
	if err != nil {
		return false, fmt.Errorf("check pending workspace invites: %w", err)
	}
	return pending, nil
}
