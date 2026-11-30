package agent

import (
	"regexp"
	"strings"
)

const (
	FailureTransient         = "transient"
	FailurePermanent         = "permanent"
	FailureCodeAuthFailed    = "auth_failed"
	FailureCodeQuotaExceeded = "quota_exceeded"
)

var permanentStatus = regexp.MustCompile(`\b(?:401|403)\b`)

// ClassifyFailureCode maps well-known permanent CLI failure text to a safe,
// non-secret structured failure code suitable for UI display.
func ClassifyFailureCode(message string) string {
	lower := strings.ToLower(message)
	for _, part := range []string{
		"authentication", "authorization", "unauthenticated", "unauthorized", "forbidden",
		"invalid api key", "incorrect api key", "no api key", "missing api key",
		"expired credentials", "credentials expired", "invalid credentials", "token expired",
		"not logged in", "oauth session expired",
	} {
		if strings.Contains(lower, part) {
			return FailureCodeAuthFailed
		}
	}
	if permanentStatus.MatchString(lower) {
		return FailureCodeAuthFailed
	}
	for _, part := range []string{
		"quota", "billing", "insufficient credits",
	} {
		if strings.Contains(lower, part) {
			return FailureCodeQuotaExceeded
		}
	}
	return ""
}

// ClassifyFailure treats unknown process and stream failures as retryable.
func ClassifyFailure(message string) string {
	message = strings.ToLower(message)
	for _, part := range []string{
		"authentication", "authorization", "unauthenticated", "unauthorized", "forbidden",
		"invalid api key", "incorrect api key", "no api key", "missing api key",
		"expired credentials", "credentials expired", "invalid credentials", "token expired",
		"quota", "billing", "insufficient credits", "invalid model", "unknown model",
		"model not found", "no models available", "invalid argument", "invalid args",
		"unknown option", "unrecognized option", "unknown flag", "invalid flag",
	} {
		if strings.Contains(message, part) {
			return FailurePermanent
		}
	}
	if permanentStatus.MatchString(message) {
		return FailurePermanent
	}
	return FailureTransient
}
