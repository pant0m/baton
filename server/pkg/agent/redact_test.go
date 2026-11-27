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
}
