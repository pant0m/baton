package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const maxIssueDoneChecks = 3

var (
	// ErrGuestDoneChecksForbidden refuses a guest's change to an issue's done checks.
	ErrGuestDoneChecksForbidden = errors.New("guests cannot change done checks")
	// ErrOwnDoneChecksForbidden refuses a run's change to the done checks of the issue it works on.
	ErrOwnDoneChecksForbidden = errors.New("a run cannot change the done checks of the issue it works on")
)

// IssueDoneCheck is one stored done check. SetAt changes only when the name or
// command changes, so results from runs claimed earlier ran another command.
type IssueDoneCheck struct {
	Name           string    `json:"name"`
	Command        string    `json:"command"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	SetAt          time.Time `json:"set_at"`
}

type IssueDoneCheckResult struct {
	RunID    uuid.UUID `json:"run_id"`
	Passed   bool      `json:"passed"`
	ExitCode int       `json:"exit_code"`
}

type IssueDoneCheckStatus struct {
	IssueDoneCheck
	Latest *IssueDoneCheckResult `json:"latest,omitempty"`
	// PassedAtBaseline means the check already passed before the agent started.
	PassedAtBaseline bool `json:"passed_at_baseline"`
}

// normalizeIssueDoneChecks validates done checks with the project check rules.
// An empty list clears them and returns nil.
func normalizeIssueDoneChecks(in []protocol.VerificationCheck, previous []IssueDoneCheck, now time.Time) ([]IssueDoneCheck, error) {
	if len(in) > maxIssueDoneChecks {
		return nil, ErrValidation{Field: "done_checks", Message: "an issue can have at most 3 done checks"}
	}
	if len(in) == 0 {
		return nil, nil
	}
	for _, check := range in {
		if strings.Contains(check.Name, ":") {
			return nil, ErrValidation{Field: "done_checks", Message: "done check name must not contain ':'"}
		}
		if check.When != "" {
			return nil, ErrValidation{Field: "done_checks", Message: "done checks always run"}
		}
	}
	encoded, err := validateAndEncodeVerificationPolicy(&protocol.VerificationPolicy{Checks: in})
	if err != nil {
		var validation ErrValidation
		if errors.As(err, &validation) {
			validation.Field = "done_checks"
			return nil, validation
		}
		return nil, err
	}
	var policy protocol.VerificationPolicy
	if err := json.Unmarshal(encoded, &policy); err != nil {
		return nil, fmt.Errorf("decode done checks: %w", err)
	}
	now = now.UTC().Truncate(time.Microsecond)
	out := make([]IssueDoneCheck, 0, len(policy.Checks))
	for _, check := range policy.Checks {
		for _, kept := range out {
			if kept.Name == check.Name {
				return nil, ErrValidation{Field: "done_checks", Message: "done check names must be unique"}
			}
		}
		next := IssueDoneCheck{Name: check.Name, Command: check.Command, TimeoutSeconds: check.TimeoutSeconds, SetAt: now}
		for _, old := range previous {
			if old.Name == check.Name && old.Command == check.Command {
				next.SetAt = old.SetAt
			}
		}
		out = append(out, next)
	}
	return out, nil
}

func decodeIssueDoneChecks(raw []byte) []IssueDoneCheck {
	if len(raw) == 0 {
		return nil
	}
	var checks []IssueDoneCheck
	if err := json.Unmarshal(raw, &checks); err != nil {
		return nil
	}
	return checks
}

func encodeIssueDoneChecks(checks []IssueDoneCheck) ([]byte, error) {
	if len(checks) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(checks)
	if err != nil {
		return nil, fmt.Errorf("encode done checks: %w", err)
	}
	return encoded, nil
}

// issueDoneCheckBundle returns the checks the executor runs for an issue.
func issueDoneCheckBundle(checks []IssueDoneCheck, baselinePassed map[string]bool) []protocol.VerificationCheck {
	if len(checks) == 0 {
		return nil
	}
	out := make([]protocol.VerificationCheck, 0, len(checks))
	for _, check := range checks {
		out = append(out, protocol.VerificationCheck{
			Name:             check.Name,
			Command:          check.Command,
			TimeoutSeconds:   check.TimeoutSeconds,
			When:             "always",
			PassedAtBaseline: baselinePassed[check.Name],
		})
	}
	return out
}

func baselinePassedIssueChecks(checks []IssueDoneCheck, baseline *doneCheckRun) map[string]bool {
	if baseline == nil || len(checks) == 0 {
		return nil
	}
	var passed map[string]bool
	for _, check := range checks {
		if baseline.ClaimedAt.Before(check.SetAt) {
			continue
		}
		for _, result := range baseline.Results {
			if result.Source == protocol.VerificationSourceIssue && result.Baseline && result.Name == check.Name && result.Passed {
				if passed == nil {
					passed = make(map[string]bool)
				}
				passed[check.Name] = true
			}
		}
	}
	return passed
}

func loadIssueDoneCheckBaselineRun(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID) (*doneCheckRun, error) {
	b, err := q.GetIssueDoneCheckBaselineRun(ctx, db.GetIssueDoneCheckBaselineRunParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issueID)})
	switch {
	case err == nil:
		return new(newDoneCheckRun(b.ID, b.ClaimedAt.Time, b.VerificationResults)), nil
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	default:
		return nil, fmt.Errorf("read done check baseline: %w", err)
	}
}

func loadBaselinePassedIssueChecks(ctx context.Context, q *db.Queries, issue db.Issue) (map[string]bool, error) {
	checks := decodeIssueDoneChecks(issue.DoneChecks)
	if len(checks) == 0 {
		return nil, nil
	}
	baseline, err := loadIssueDoneCheckBaselineRun(ctx, q, issue.WorkspaceID, issue.ID)
	if err != nil {
		return nil, err
	}
	return baselinePassedIssueChecks(checks, baseline), nil
}

// BaselinePassedDoneChecks names the issue done checks that already passed
// before the issue's work started, on this run or an earlier one, so the run
// page leaves them out of its passed count the way the evidence header does.
func (s *RunService) BaselinePassedDoneChecks(ctx context.Context, run db.Run) (map[string]bool, error) {
	if !run.IssueID.Valid || run.ChatID.Valid || len(run.VerificationResults) == 0 {
		return nil, nil
	}
	var results []protocol.VerificationCheckResult
	if err := json.Unmarshal(run.VerificationResults, &results); err != nil {
		return nil, nil
	}
	if !slices.ContainsFunc(results, func(r protocol.VerificationCheckResult) bool { return r.Source == protocol.VerificationSourceIssue }) {
		return nil, nil
	}
	issue, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: run.WorkspaceID, ID: run.IssueID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read issue for baseline-passed checks: %w", err)
	}
	return loadBaselinePassedIssueChecks(ctx, s.queries, issue)
}

// checkDoneChecksWriter refuses guests, and runs writing the done checks of the
// issue they work on. issueID is uuid.Nil for a new issue.
func checkDoneChecksWriter(ctx context.Context, issueID uuid.UUID) error {
	if viewerIsGuest(ctx) {
		return ErrGuestDoneChecksForbidden
	}
	if run, ok := RunPrincipalFrom(ctx); ok && issueID != uuid.Nil && run.IssueID == issueID {
		return ErrOwnDoneChecksForbidden
	}
	return nil
}

type doneCheckRun struct {
	ID        uuid.UUID
	ClaimedAt time.Time
	Results   []protocol.VerificationCheckResult
}

// issueDoneCheckStatuses pairs each check with its latest result. runs are the
// issue's runs with done check results, newest first.
func issueDoneCheckStatuses(checks []IssueDoneCheck, runs []doneCheckRun, baseline *doneCheckRun) []IssueDoneCheckStatus {
	baselinePassed := baselinePassedIssueChecks(checks, baseline)
	out := make([]IssueDoneCheckStatus, 0, len(checks))
	for _, check := range checks {
		status := IssueDoneCheckStatus{IssueDoneCheck: check, PassedAtBaseline: baselinePassed[check.Name]}
		for _, run := range runs {
			if run.ClaimedAt.Before(check.SetAt) {
				continue
			}
			for _, result := range run.Results {
				if result.Source == protocol.VerificationSourceIssue && !result.Baseline && result.Name == check.Name {
					status.Latest = &IssueDoneCheckResult{RunID: run.ID, Passed: result.Passed, ExitCode: result.ExitCode}
				}
			}
			if status.Latest != nil {
				break
			}
		}
		out = append(out, status)
	}
	return out
}

// IssueDoneCheckStatuses reads the issue's done checks with their latest results.
func IssueDoneCheckStatuses(ctx context.Context, q *db.Queries, row db.Issue) ([]IssueDoneCheckStatus, error) {
	checks := decodeIssueDoneChecks(row.DoneChecks)
	if len(checks) == 0 {
		return []IssueDoneCheckStatus{}, nil
	}
	rows, err := q.ListIssueDoneCheckRuns(ctx, db.ListIssueDoneCheckRunsParams{WorkspaceID: row.WorkspaceID, IssueID: pgconv.UUID(row.ID)})
	if err != nil {
		return nil, fmt.Errorf("read done check runs: %w", err)
	}
	runs := make([]doneCheckRun, 0, len(rows))
	for _, r := range rows {
		runs = append(runs, newDoneCheckRun(r.ID, r.ClaimedAt.Time, r.VerificationResults))
	}
	baseline, err := loadIssueDoneCheckBaselineRun(ctx, q, row.WorkspaceID, row.ID)
	if err != nil {
		return nil, err
	}
	return issueDoneCheckStatuses(checks, runs, baseline), nil
}

func newDoneCheckRun(id uuid.UUID, claimedAt time.Time, raw []byte) doneCheckRun {
	run := doneCheckRun{ID: id, ClaimedAt: claimedAt}
	_ = json.Unmarshal(raw, &run.Results)
	return run
}

// IssueDoneCheckDefinitions returns the issue's done checks without results.
func IssueDoneCheckDefinitions(row db.Issue) []IssueDoneCheckStatus {
	return issueDoneCheckStatuses(decodeIssueDoneChecks(row.DoneChecks), nil, nil)
}

// attachIssueDoneChecks adds the issue's done checks to a claim bundle. The
// baseline is taken only before any run of the issue started, because a later
// worktree may already hold earlier work.
func attachIssueDoneChecks(ctx context.Context, q *db.Queries, out *protocol.RunExecutionBundle, issue db.Issue, runID uuid.UUID) error {
	checks := decodeIssueDoneChecks(issue.DoneChecks)
	if len(checks) == 0 {
		return nil
	}
	started, err := q.IssueHasOtherStartedRun(ctx, db.IssueHasOtherStartedRunParams{WorkspaceID: issue.WorkspaceID, IssueID: pgconv.UUID(issue.ID), RunID: runID})
	if err != nil {
		return fmt.Errorf("read earlier issue runs: %w", err)
	}
	var baseline *doneCheckRun
	if started {
		baseline, err = loadIssueDoneCheckBaselineRun(ctx, q, issue.WorkspaceID, issue.ID)
		if err != nil {
			return err
		}
	}
	out.DoneChecks = issueDoneCheckBundle(checks, baselinePassedIssueChecks(checks, baseline))
	out.DoneCheckBaseline = !started
	return nil
}
