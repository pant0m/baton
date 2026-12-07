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

	FailureCodeModelUnavailable         = "model_unavailable"
	FailureCodeThinkingLevelUnsupported = "thinking_level_unsupported"
	FailureCodeModelUnresponsive        = "model_unresponsive"
	FailureCodeContextExhausted         = "context_exhausted"
	FailureCodeContentFiltered          = "content_filtered"
)

// FailureKindForCode is permanent for the model and content failures, and "" for other codes.
// Starting the same run again does not change a model, a full context window or a refused prompt.
func FailureKindForCode(code string) string {
	switch code {
	case FailureCodeModelUnavailable, FailureCodeThinkingLevelUnsupported,
		FailureCodeModelUnresponsive, FailureCodeContextExhausted, FailureCodeContentFiltered:
		return FailurePermanent
	}
	return ""
}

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
	if code == "" {
		code = classifyNamed(strings.ToLower(message))
	}
	return code
}

// namedFailures holds texts the CLIs, or the providers they quote, print for failures that a
// retry does not fix. Provider codes (authentication, quota, rate limits) are checked first.
var namedFailures = []struct {
	code  string
	parts []string
}{
	{FailureCodeModelUnavailable, []string{
		"invalid model", "unknown model", "model not found", "model_not_found", "model not available", "no models available",
		"issue with the selected model", "model is not supported when using",
	}},
	{FailureCodeModelUnresponsive, []string{"retry_deadline", "did not answer within", "model did not respond"}},
	{FailureCodeContextExhausted, []string{
		"prompt is too long", "exceed context limit", "context_length_exceeded", "maximum context length",
		"exceeds the context window", "out of room in the model's context window", "exceeds the maximum number of tokens allowed",
	}},
	{FailureCodeContentFiltered, []string{
		"content filtering policy", "content_filter", "content_policy_violation", "violate our usage policy", "blocked due to safety",
	}},
}

func classifyNamed(lower string) string {
	// A provider that answers with a server error is failing itself; that is temporary whatever
	// its message says.
	if i := strings.IndexByte(lower, '{'); i >= 0 && (i == 0 || strings.HasSuffix(strings.TrimSpace(lower[:i]), ":")) {
		var e ProviderError
		if json.NewDecoder(strings.NewReader(lower[i:])).Decode(&e) == nil && (e.Status >= 500 || e.StatusCode >= 500) {
			return ""
		}
	}
	for _, named := range namedFailures {
		for _, part := range named.parts {
			if strings.Contains(lower, part) {
				return named.code
			}
		}
	}
	if strings.Contains(lower, "model") && strings.Contains(lower, "does not exist or you do not have access") {
		return FailureCodeModelUnavailable
	}
	return ""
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
	if kind := FailureKindForCode(classifyNamed(message)); kind != "" {
		return kind
	}
	if provider {
		return FailureTransient
	}
	for _, part := range []string{
		"invalid argument", "invalid args",
		"unknown option", "unrecognized option", "unknown flag", "invalid flag",
	} {
		if strings.Contains(message, part) {
			return FailurePermanent
		}
	}
	return FailureTransient
}
