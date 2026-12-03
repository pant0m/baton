package agent

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const (
	FailureTransient         = "transient"
	FailurePermanent         = "permanent"
	FailureCodeRateLimited   = "rate_limited"
	FailureCodeAuthFailed    = "auth_failed"
	FailureCodeQuotaExceeded = "quota_exceeded"
)

var providerStatus = regexp.MustCompile(`(?i)(?:^|\b(?:http(?:/\d(?:\.\d)?)?|status(?: code)?|error|rate limit)[:=]?\s+)(401|403|429)(?:\s|:|$)`)

// ProviderError is the diagnostic subset retained from structured CLI errors.
type ProviderError struct {
	Status     int    `json:"status,omitempty"`
	StatusCode int    `json:"status_code,omitempty"`
	Code       string `json:"code,omitempty"`
	Type       string `json:"type,omitempty"`
	Message    string `json:"message,omitempty"`
}

func ClassifyFailureCode(message string) string {
	code, _ := classifyProvider(message)
	return code
}

func classifyProvider(message string) (string, bool) {
	var e ProviderError
	lower := strings.ToLower(strings.TrimSpace(message))
	status := 0
	prefix := lower
	if i := strings.IndexByte(lower, '{'); i >= 0 && (i == 0 || strings.HasSuffix(strings.TrimSpace(lower[:i]), ":")) {
		prefix = lower[:i]
		_ = json.NewDecoder(strings.NewReader(lower[i:])).Decode(&e)
		for _, code := range []string{e.Code, e.Type} {
			switch code {
			case "invalid_authentication_error", "invalid_api_key", "authentication_error", "permission_denied":
				return FailureCodeAuthFailed, true
			case "insufficient_quota", "billing_hard_limit_reached", "usagelimitexceeded", "usage_limit_exceeded":
				return FailureCodeQuotaExceeded, true
			case "rate_limit_error", "rate_limit_exceeded", "rate_limited", "too_many_requests", "concurrency_limit_exceeded":
				return FailureCodeRateLimited, true
			}
		}
		status = e.StatusCode
		if status == 0 {
			status = e.Status
		}
	}
	if status == 0 && prefix != "429" {
		if match := providerStatus.FindStringSubmatch(prefix); match != nil {
			status, _ = strconv.Atoi(match[1])
		}
	}
	switch status {
	case 401:
		return FailureCodeAuthFailed, true
	case 429:
		return FailureCodeRateLimited, true
	case 403:
		// Older CLIs emit a complete provider diagnostic as one plain string.
		if e.Code == "" && e.Type == "" && e.Status == 0 && e.StatusCode == 0 && providerConcurrencyMessage(lower) {
			return FailureCodeRateLimited, true
		}
		return FailureCodeAuthFailed, true
	}
	if e.Code != "" || e.Type != "" || e.Status != 0 || e.StatusCode != 0 {
		return "", true
	}
	if providerConcurrencyMessage(lower) || lower == "too many requests" || lower == "rate limit exceeded" {
		return FailureCodeRateLimited, true
	}
	for _, part := range []string{"invalid api key", "incorrect api key", "missing api key", "expired credentials", "token expired", "not logged in", "unauthorized", "invalid credentials"} {
		if strings.Contains(lower, part) {
			return FailureCodeAuthFailed, true
		}
	}
	for _, part := range []string{"billing quota", "insufficient credits", "insufficient quota", "quota exceeded", "quota exhausted", "usage limit exceeded", "you've hit your usage limit", "you’ve hit your usage limit"} {
		if strings.Contains(lower, part) {
			return FailureCodeQuotaExceeded, true
		}
	}
	return "", false
}

func providerConcurrencyMessage(message string) bool {
	_, detail, ok := strings.Cut(message, ":")
	if ok {
		message = strings.TrimSpace(detail)
	}
	switch message {
	case "concurrency limit reached", "you've reached your concurrent request limit", "maximum number of concurrent requests reached":
		return true
	}
	return false
}

// ClassifyFailure treats unknown process and stream failures as retryable.
func ClassifyFailure(message string) string {
	message = strings.ToLower(message)
	code, provider := classifyProvider(message)
	switch code {
	case FailureCodeRateLimited:
		return FailureTransient
	case FailureCodeAuthFailed, FailureCodeQuotaExceeded:
		return FailurePermanent
	}
	if provider {
		return FailureTransient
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
