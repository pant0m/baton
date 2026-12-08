package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestNormalizeIssueDoneChecks(t *testing.T) {
	t.Parallel()
	earlier := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := earlier.Add(time.Hour)
	previous := []IssueDoneCheck{
		{Name: "unit", Command: "go test ./...", TimeoutSeconds: 120, SetAt: earlier},
		{Name: "lint", Command: "make lint", TimeoutSeconds: 60, SetAt: earlier},
	}
	got, err := normalizeIssueDoneChecks([]protocol.VerificationCheck{
		{Name: " unit ", Command: " go test ./... ", TimeoutSeconds: 300},
		{Name: "lint", Command: "make lint-all"},
		{Name: "e2e", Command: "make e2e"},
	}, previous, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []IssueDoneCheck{
		{Name: "unit", Command: "go test ./...", TimeoutSeconds: 300, SetAt: earlier},
		{Name: "lint", Command: "make lint-all", TimeoutSeconds: 120, SetAt: now},
		{Name: "e2e", Command: "make e2e", TimeoutSeconds: 120, SetAt: now},
	}
	if len(got) != len(want) {
		t.Fatalf("checks = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("check %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	cleared, err := normalizeIssueDoneChecks([]protocol.VerificationCheck{}, previous, now)
	if err != nil || cleared != nil {
		t.Fatalf("clear = %+v, %v", cleared, err)
	}

	invalid := map[string][]protocol.VerificationCheck{
		"too many":       {{Name: "a", Command: "a"}, {Name: "b", Command: "b"}, {Name: "c", Command: "c"}, {Name: "d", Command: "d"}},
		"duplicate name": {{Name: "a", Command: "a"}, {Name: "a", Command: "b"}},
		"empty command":  {{Name: "a", Command: " "}},
		"line break":     {{Name: "a", Command: "a\nb"}},
		"long name":      {{Name: strings.Repeat("n", 65), Command: "a"}},
		"short timeout":  {{Name: "a", Command: "a", TimeoutSeconds: 4}},
		"long timeout":   {{Name: "a", Command: "a", TimeoutSeconds: 601}},
		"condition":      {{Name: "a", Command: "a", When: "on_code_change"}},
		"colon in name":  {{Name: "build:abc", Command: "echo ok"}},
	}
	for name, checks := range invalid {
		_, err := normalizeIssueDoneChecks(checks, nil, now)
		var validation ErrValidation
		if !errors.As(err, &validation) || validation.Field != "done_checks" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestIssueDoneCheckStatuses(t *testing.T) {
	t.Parallel()
	setAt := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	checks := []IssueDoneCheck{
		{Name: "unit", Command: "go test", TimeoutSeconds: 120, SetAt: setAt},
		{Name: "lint", Command: "make lint", TimeoutSeconds: 120, SetAt: setAt},
		{Name: "docs", Command: "make docs", TimeoutSeconds: 120, SetAt: setAt.Add(2 * time.Hour)},
	}
	issueResult := func(name string, passed bool, attempt int, baseline bool) protocol.VerificationCheckResult {
		exit := 0
		if !passed {
			exit = 1
		}
		return protocol.VerificationCheckResult{Name: name, Passed: passed, ExitCode: exit, Attempt: attempt, Source: protocol.VerificationSourceIssue, Baseline: baseline}
	}
	first, second := uuid.New(), uuid.New()
	baselineRun := doneCheckRun{ID: first, ClaimedAt: setAt.Add(time.Minute), Results: []protocol.VerificationCheckResult{
		issueResult("unit", false, 0, true),
		issueResult("lint", true, 0, true),
		issueResult("docs", true, 0, true),
		issueResult("unit", false, 1, false),
		issueResult("lint", true, 1, false),
	}}
	latestRun := doneCheckRun{ID: second, ClaimedAt: setAt.Add(time.Hour), Results: []protocol.VerificationCheckResult{
		// A project check with the same name is not the issue's check.
		{Name: "unit", Passed: false, ExitCode: 2, Attempt: 2},
		issueResult("unit", false, 1, false),
		issueResult("unit", true, 2, false),
		issueResult("docs", false, 1, false),
	}}
	got := issueDoneCheckStatuses(checks, []doneCheckRun{latestRun, baselineRun}, &baselineRun)
	if len(got) != 3 {
		t.Fatalf("statuses = %+v", got)
	}
	if got[0].Latest == nil || !got[0].Latest.Passed || got[0].Latest.RunID != second || got[0].PassedAtBaseline {
		t.Fatalf("unit = %+v", got[0])
	}
	if got[1].Latest == nil || !got[1].Latest.Passed || got[1].Latest.RunID != first || !got[1].PassedAtBaseline {
		t.Fatalf("lint = %+v", got[1])
	}
	// docs was set after both runs were claimed, so their results ran another command.
	if got[2].Latest != nil || got[2].PassedAtBaseline {
		t.Fatalf("docs = %+v", got[2])
	}
}

func TestCountRunVerificationSkipsBaseline(t *testing.T) {
	t.Parallel()
	passed, total := countRunVerification([]byte(`[{"name":"unit","passed":true,"source":"issue","baseline":true},{"name":"unit","passed":false,"source":"issue"},{"name":"lint","passed":true}]`))
	if passed != 1 || total != 2 {
		t.Fatalf("passed=%d total=%d", passed, total)
	}
}
