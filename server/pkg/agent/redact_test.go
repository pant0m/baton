package agent

import (
	"strings"
	"testing"
)

func TestRedactStreamAtEveryBoundary(t *testing.T) {
	secrets := []string{
		"a-long-managed-secret-" + strings.Repeat("s", 64),
		"bat_" + strings.Repeat("a", 40),
		"bat_run_" + strings.Repeat("3", 40),
		"pi-key-密码",
		"abcd",
	}
	r := NewRedactor(secrets[0], secrets[3], secrets[4], "1", "")
	for _, secret := range secrets {
		input := "unicode 🧪 " + strings.Repeat("left ", 20) + secret + " 1 " + strings.Repeat("right ", 20)
		want := strings.ReplaceAll(input, secret, "[REDACTED]")
		if got := r.RedactString(input); got != want {
			t.Fatalf("literal redaction = %q, want %q", got, want)
		}
		for boundary := 0; boundary <= len(input); boundary++ {
			stream := r.Stream()
			got := stream.Write(input[:boundary]) + stream.Write(input[boundary:]) + stream.Flush()
			if got != want {
				t.Fatalf("cut %d: %q, want %q", boundary, got, want)
			}
		}
	}
}

func TestRedactOverlappingCredentials(t *testing.T) {
	tokenBody := "run_" + strings.Repeat("a", 40)
	r := NewRedactor("key-", "key-long", "key-long", "\x00key", "bat_run_bbbb", tokenBody+"/secret")
	input := "left \x00 key-long \x00key bat_run_" + strings.Repeat("b", 40) + " bat_" + tokenBody + "/secret right"
	want := "left \x00 [REDACTED] [REDACTED] [REDACTED] [REDACTED] right"
	if got := r.RedactString(input); got != want {
		t.Fatalf("redaction = %q, want %q", got, want)
	}
	for boundary := 0; boundary <= len(input); boundary++ {
		stream := r.Stream()
		if got := stream.Write(input[:boundary]) + stream.Write(input[boundary:]) + stream.Flush(); got != want {
			t.Fatalf("cut %d: %q, want %q", boundary, got, want)
		}
	}
}

func TestRedactContinuousOverlap(t *testing.T) {
	token := "bat_" + strings.Repeat("a", 40)
	r := NewRedactor("aaaabat_")
	stream := r.Stream()
	var got strings.Builder
	for range 100 {
		got.WriteString(stream.Write(token))
		if len(stream.tail) > r.tail {
			t.Fatal("overlapping credentials grew the stream tail")
		}
	}
	got.WriteString(stream.Flush())
	if got.String() != "[REDACTED]" {
		t.Fatalf("unexpected redaction for overlapping credentials: %q", got.String())
	}
}

func TestClassifyFailure(t *testing.T) {
	for _, message := range []string{
		"HTTP 401", "status 403", "invalid API key", "expired credentials", "billing quota",
		"unknown model", "invalid model", "invalid args",
	} {
		if ClassifyFailure(message) != FailurePermanent {
			t.Errorf("%q must be permanent", message)
		}
	}
	for _, message := range []string{
		"signal: killed", "EOF", "network error", "504 upstream timeout", "429 overloaded",
	} {
		if ClassifyFailure(message) != FailureTransient {
			t.Errorf("%q must be transient", message)
		}
	}
	if got := ClassifyFailureCode(`401: {"message":"The API Key appears to be invalid or may have expired","type":"invalid_authentication_error"}`); got != FailureCodeAuthFailed {
		t.Errorf("ClassifyFailureCode(401) = %q, want %q", got, FailureCodeAuthFailed)
	}
	if got := ClassifyFailureCode("insufficient credits / billing quota exceeded"); got != FailureCodeQuotaExceeded {
		t.Errorf("ClassifyFailureCode(quota) = %q, want %q", got, FailureCodeQuotaExceeded)
	}
	if got := ClassifyFailureCode("unknown model foo"); got != FailureCodeModelUnavailable {
		t.Errorf("ClassifyFailureCode(unknown model) = %q, want %q", got, FailureCodeModelUnavailable)
	}
}

func TestProviderConcurrencyLimitOverridesHTTP403(t *testing.T) {
	msg := "HTTP 403 Forbidden: You've reached your concurrent request limit"
	if got := ClassifyFailure(msg); got != FailureTransient {
		t.Errorf("kind = %s", got)
	}
	if got := ClassifyFailureCode(msg); got != "rate_limited" {
		t.Errorf("code = %s", got)
	}
}

func TestProviderFailurePrecedence(t *testing.T) {
	for msg, want := range map[string]string{
		"HTTP 401 Unauthorized: invalid API key for rate limits endpoint": FailureCodeAuthFailed,
		"rate limit 429": FailureCodeRateLimited, // e2e/support/fake-pi.mjs
		`403: {"type":"invalid_authentication_error"}`: FailureCodeAuthFailed,
		`{"status_code":429}`:                          FailureCodeRateLimited,
		"429":                                          "",
		"failed to parse line 429":                     "",
		"HTTP 403: maximum number of concurrent requests reached":          FailureCodeRateLimited,
		"HTTP 403 Forbidden: You've reached your concurrent request limit": FailureCodeRateLimited,
		`401: {"type":"invalid_authentication_error"}`:                     FailureCodeAuthFailed,
		`HTTP 403: {"type":"rate_limit_error"}`:                            FailureCodeRateLimited,
		"HTTP 429: billing quota exhausted":                                FailureCodeRateLimited,
	} {
		if got := ClassifyFailureCode(msg); got != want {
			t.Errorf("%s: got %q, want %q", msg, got, want)
		}
	}
}

func TestCodexUsageLimitExceededWithTrailingTransportStderr(t *testing.T) {
	for _, msg := range []string{
		`{"code":"usageLimitExceeded","message":"You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at Dec 9th, 2026 1:41 PM."}: ` +
			"\x1b[2m2026-12-02T17:41:00.000000Z\x1b[0m \x1b[31mERROR\x1b[0m rmcp::transport::worker: worker quit with fatal: Transport channel closed, when Client(HttpRequest(http://127.0.0.1:8080/api/mcp))",
		`{"code":"usageLimitExceeded","message":"try again at Dec 9th, 2026 1:41 PM."}: ` +
			"\x1b[31mERROR\x1b[0m rmcp::transport::worker: worker quit with fatal: Transport channel closed, when Client(HttpRequest(http://127.0.0.1:8080/api/mcp))",
	} {
		if got := ClassifyFailure(msg); got != FailurePermanent {
			t.Fatalf("ClassifyFailure(%q) = %q, want %q", msg, got, FailurePermanent)
		}
		if got := ClassifyFailureCode(msg); got != FailureCodeQuotaExceeded {
			t.Fatalf("ClassifyFailureCode(%q) = %q, want %q", msg, got, FailureCodeQuotaExceeded)
		}
	}
}
