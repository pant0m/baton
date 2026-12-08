package cli

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"pgregory.net/rapid"
)

// TestPBTCLIExitCodeContract verifies the stable CLI exit code contract across
// arbitrary APIError statuses/codes and arbitrarily nested error wrapping chains.
func TestPBTCLIExitCodeContract(t *testing.T) {
	t.Parallel()
	if got := ExitCode(nil); got != ExitOK {
		t.Fatalf("ExitCode(nil) = %d, want %d", got, ExitOK)
	}

	rapid.Check(t, func(t *rapid.T) {
		status := rapid.IntRange(400, 599).Draw(t, "status")
		code := rapid.SampledFrom([]string{
			"", "validation", "unauthorized", "forbidden", "not_found", "conflict", "rate_limited", "internal",
		}).Draw(t, "code")
		apiErr := &APIError{Status: status, Code: code, Message: "synthetic"}

		got := ExitCode(apiErr)
		if got < ExitOK || got > ExitNotFound {
			t.Fatalf("ExitCode(%+v) = %d out of contract range [0..4]", apiErr, got)
		}
		switch {
		case status == http.StatusBadRequest || code == "validation":
			if got != ExitUsage {
				t.Fatalf("status=%d code=%q -> %d, want ExitUsage(%d)", status, code, got, ExitUsage)
			}
		case status == http.StatusUnauthorized || status == http.StatusForbidden || code == "unauthorized" || code == "forbidden":
			if got != ExitAuth {
				t.Fatalf("status=%d code=%q -> %d, want ExitAuth(%d)", status, code, got, ExitAuth)
			}
		case status == http.StatusNotFound || code == "not_found":
			if got != ExitNotFound {
				t.Fatalf("status=%d code=%q -> %d, want ExitNotFound(%d)", status, code, got, ExitNotFound)
			}
		default:
			if got != ExitGeneral {
				t.Fatalf("status=%d code=%q -> %d, want ExitGeneral(%d)", status, code, got, ExitGeneral)
			}
		}

		// Outermost classified error always wins over any wrapped inner error.
		outerKind := rapid.SampledFrom([]int{ExitUsage, ExitAuth, ExitNotFound}).Draw(t, "outerKind")
		var wrapped error
		switch outerKind {
		case ExitUsage:
			wrapped = UsageError{fmt.Errorf("wrap: %w", apiErr)}
		case ExitAuth:
			wrapped = AuthError{fmt.Errorf("wrap: %w", apiErr)}
		case ExitNotFound:
			wrapped = NotFoundError{fmt.Errorf("wrap: %w", apiErr)}
		}
		// Further plain fmt.Errorf wrapping preserves outer classification.
		deep := fmt.Errorf("outer: %w", errors.Join(wrapped, errors.New("secondary")))
		if gotOuter := ExitCode(deep); gotOuter != outerKind {
			t.Fatalf("ExitCode(deep wrapped %d) = %d, want %d", outerKind, gotOuter, outerKind)
		}
	})
}
