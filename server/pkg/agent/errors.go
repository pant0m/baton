package agent

import (
	"regexp"
	"strings"
)

const (
	FailureTransient         = "transient"
	FailurePermanent         = "permanent"
	FailureCodeRateLimited   = "rate_limited"
	FailureCodeAuthFailed    = "auth_failed"
	FailureCodeQuotaExceeded = "quota_exceeded"
)

var providerStatus = regexp.MustCompile(`(?:\bhttp(?:/\d(?:\.\d)?)?\s+|\bstatus(?: code)?[:=]?\s+|"(?:status|status_code|statuscode)"\s*:\s*)(401|403|429)\b`)
var limitCode = regexp.MustCompile(`"(?:type|code)"\s*:\s*"(?:rate_limit_error|rate_limit_exceeded|rate_limited|too_many_requests)"`)

// ClassifyFailureCode maps well-known CLI failure text to a safe,
// non-secret structured failure code suitable for UI display.
func ClassifyFailureCode(message string) string {
	lower := strings.ToLower(message)
	status := ""
	if match := providerStatus.FindStringSubmatch(lower); match != nil {
		status = match[1]
	} else if prefix, _, ok := strings.Cut(strings.TrimSpace(lower), ":"); ok {
		status = prefix
	}
	if status == "401" {
		return FailureCodeAuthFailed
	}
	confirmedLimit := limitCode.MatchString(lower) || strings.Contains(lower, "reached your concurrent request limit") ||
		strings.Contains(lower, "maximum number of concurrent requests reached") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "rate limit exceeded")
	if confirmedLimit {
		return FailureCodeRateLimited
	}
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
	if status == "403" {
		return FailureCodeAuthFailed
	}
	for _, part := range []string{
		"quota", "billing", "insufficient credits",
	} {
		if strings.Contains(lower, part) {
			return FailureCodeQuotaExceeded
		}
	}
	if status == "429" || strings.TrimSpace(lower) == "rate limit 429" {
		return FailureCodeRateLimited
	}
	return ""
}

// ClassifyFailure treats unknown process and stream failures as retryable.
func ClassifyFailure(message string) string {
	message = strings.ToLower(message)
	switch ClassifyFailureCode(message) {
	case FailureCodeRateLimited:
		return FailureTransient
	case FailureCodeAuthFailed, FailureCodeQuotaExceeded:
		return FailurePermanent
	}
	for _, part := range []string{
		"invalid model", "unknown model",
		"model not found", "no models available", "invalid argument", "invalid args",
		"unknown option", "unrecognized option", "unknown flag", "invalid flag",
	} {
		if strings.Contains(message, part) {
			return FailurePermanent
		}
	}
	return FailureTransient
}
