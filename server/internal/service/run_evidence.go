package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"baton/server/internal/locale"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const maxFailedChangedFiles = 200

const (
	RunEvidenceChecked      = "checked"
	RunEvidenceSelfReported = "self_reported"
	RunEvidenceNoChange     = "no_change"
	RunEvidenceCheckFailed  = "check_failed"
)

// isolatedWorkspaceStrategies are the executor workspaces created for one run,
// where an empty diff reliably means the run changed nothing.
var isolatedWorkspaceStrategies = map[string]bool{
	"repo_worktree":   true,
	"local_worktree":  true,
	"docker_worktree": true,
}

type RunEvidenceInput struct {
	Chat           bool
	Status         string
	FailureMessage string
	Verification   []protocol.VerificationCheckResult
	// BaselinePassedIssueChecks names issue done checks that already passed at
	// their baseline on an earlier run while their definition stayed the same.
	BaselinePassedIssueChecks map[string]bool
	// IsolatedWorkdir reports that the run worked in its own worktree.
	IsolatedWorkdir bool
	// Produced reports a code change, a comment or a deliverable from the run.
	Produced bool
}

type verificationCheckKey struct {
	source string
	name   string
}

// RunEvidenceLevel reports what backs a finished issue run and how many
// distinct command checks passed on their latest attempt. It never changes the
// run's outcome.
func RunEvidenceLevel(in RunEvidenceInput) (string, int) {
	if in.Chat {
		return "", 0
	}
	switch in.Status {
	case "failed":
		if isCheckFailureMessage(in.FailureMessage) {
			return RunEvidenceCheckFailed, 0
		}
		return "", 0
	case "completed":
	default:
		return "", 0
	}
	if in.IsolatedWorkdir && !in.Produced {
		return RunEvidenceNoChange, 0
	}
	if passed := passedCheckCount(in.Verification, in.BaselinePassedIssueChecks); passed > 0 {
		return RunEvidenceChecked, passed
	}
	return RunEvidenceSelfReported, 0
}

func isCheckFailureMessage(message string) bool {
	return message == runVerificationFailed || message == runVerificationRepeated
}

func passedCheckCount(results []protocol.VerificationCheckResult, baselinePassedIssue map[string]bool) int {
	latest := make(map[verificationCheckKey]protocol.VerificationCheckResult, len(results))
	var baselinePassed map[verificationCheckKey]bool
	for _, r := range results {
		key := verificationCheckKey{source: r.Source, name: r.Name}
		// A check that already passed before the work started proves nothing about the work.
		if r.Baseline {
			if r.Passed {
				if baselinePassed == nil {
					baselinePassed = make(map[verificationCheckKey]bool)
				}
				baselinePassed[key] = true
			}
			continue
		}
		if prev, ok := latest[key]; !ok || r.Attempt >= prev.Attempt {
			latest[key] = r
		}
	}
	count := 0
	for key, r := range latest {
		if !r.Passed {
			continue
		}
		if baselinePassed[key] || (key.source == protocol.VerificationSourceIssue && baselinePassedIssue[key.name]) {
			continue
		}
		count++
	}
	return count
}

func hasPassedIssueDoneCheck(results []protocol.VerificationCheckResult) bool {
	for _, r := range results {
		if !r.Baseline && r.Source == protocol.VerificationSourceIssue && r.Passed {
			return true
		}
	}
	return false
}

// recordRunEvidence stores the evidence level inside the finish transaction,
// after the run's terminal state and verification results are saved.
func recordRunEvidence(ctx context.Context, q *db.Queries, issue db.Issue, run db.Run, req protocol.FinishRunRequest, now time.Time) (db.Run, error) {
	in := RunEvidenceInput{Chat: run.ChatID.Valid, Status: run.Status, FailureMessage: run.FailureMessage, Verification: req.Verification}
	if run.Status == "completed" {
		if hasPassedIssueDoneCheck(req.Verification) {
			baselinePassed, err := loadBaselinePassedIssueChecks(ctx, q, issue)
			if err != nil {
				return db.Run{}, err
			}
			in.BaselinePassedIssueChecks = baselinePassed
		}
		var receipt protocol.RunContextReceipt
		if json.Unmarshal(run.ContextReceipt, &receipt) == nil && receipt.DaemonAck != nil {
			in.IsolatedWorkdir = isolatedWorkspaceStrategies[receipt.DaemonAck.WorkspaceStrategy]
		}
		if in.IsolatedWorkdir {
			since := run.CreatedAt
			if run.ClaimedAt.Valid {
				since = run.ClaimedAt.Time
			}
			produced, err := q.RunProducedOutput(ctx, db.RunProducedOutputParams{
				WorkspaceID: run.WorkspaceID, RunID: run.ID, IssueID: run.IssueID.Bytes, AgentID: run.AgentID, Since: since,
			})
			if err != nil {
				return db.Run{}, fmt.Errorf("read run output for evidence: %w", err)
			}
			in.Produced = produced
		}
	}
	level, checks := RunEvidenceLevel(in)
	if level == "" {
		return run, nil
	}
	files := []string{}
	if level == RunEvidenceCheckFailed && len(req.ChangedFiles) > 0 {
		files = req.ChangedFiles
	}
	encoded, err := json.Marshal(files)
	if err != nil {
		return db.Run{}, fmt.Errorf("encode failed run files: %w", err)
	}
	saved, err := q.SetRunEvidence(ctx, db.SetRunEvidenceParams{
		Evidence: level, EvidenceChecks: int32(checks), FailedChangedFiles: encoded,
		UpdatedAt: now, WorkspaceID: run.WorkspaceID, ID: run.ID,
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("record run evidence: %w", err)
	}
	return saved, nil
}

const maxCarriedFailedChecks = 5

// loadPreviousRunFailure returns the failing checks of the issue's previous run
// when that run ended on a check failure.
func loadPreviousRunFailure(ctx context.Context, q *db.Queries, run db.Run) (*protocol.PreviousRunFailure, error) {
	if !run.IssueID.Valid || run.ChatID.Valid {
		return nil, nil
	}
	prev, err := q.GetPreviousIssueRun(ctx, db.GetPreviousIssueRunParams{
		WorkspaceID: run.WorkspaceID, IssueID: run.IssueID.Bytes, RunID: run.ID, CreatedAt: run.CreatedAt,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read previous issue run: %w", err)
	}
	if prev.Status != "failed" || !isCheckFailureMessage(prev.FailureMessage) {
		return nil, nil
	}
	var results []protocol.VerificationCheckResult
	if err := json.Unmarshal(prev.VerificationResults, &results); err != nil {
		return nil, nil
	}
	failing := lastFailingChecks(results)
	if len(failing) == 0 {
		return nil, nil
	}
	var files []string
	_ = json.Unmarshal(prev.FailedChangedFiles, &files)
	return &protocol.PreviousRunFailure{
		RunID: prev.ID, Repeated: prev.FailureMessage == runVerificationRepeated, Checks: failing, ChangedFiles: files,
	}, nil
}

// lastFailingChecks returns the failed results of the final verification attempt.
func lastFailingChecks(results []protocol.VerificationCheckResult) []protocol.VerificationCheckResult {
	last := 0
	for _, r := range results {
		if !r.Baseline {
			last = max(last, r.Attempt)
		}
	}
	var failing []protocol.VerificationCheckResult
	for _, r := range results {
		if !r.Baseline && r.Attempt == last && !r.Passed && len(failing) < maxCarriedFailedChecks {
			failing = append(failing, r)
		}
	}
	return failing
}

const maxRepeatedFailureOutputBytes = 240

// RepeatedFailureDetail names the check that failed the same way twice, with
// what it should have done and what it did.
type RepeatedFailureDetail struct {
	Check    string `json:"check"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
}

func repeatedRunFailureDetail(run db.Run) (RepeatedFailureDetail, bool) {
	if run.FailureMessage != runVerificationRepeated {
		return RepeatedFailureDetail{}, false
	}
	var results []protocol.VerificationCheckResult
	if err := json.Unmarshal(run.VerificationResults, &results); err != nil {
		return RepeatedFailureDetail{}, false
	}
	failing := lastFailingChecks(results)
	if len(failing) == 0 {
		return RepeatedFailureDetail{}, false
	}
	code := failing[0].ExitCode
	return RepeatedFailureDetail{Check: failing[0].Name, ExitCode: &code, Output: outputTail(failing[0].OutputSnippet)}, true
}

func outputTail(output string) string {
	output = strings.TrimSpace(output)
	if len(output) <= maxRepeatedFailureOutputBytes {
		return output
	}
	tail := output[len(output)-maxRepeatedFailureOutputBytes:]
	for len(tail) > 0 && !utf8.ValidString(tail) {
		tail = tail[1:]
	}
	return "…" + tail
}

func (d RepeatedFailureDetail) describe(preference string) string {
	var b strings.Builder
	if preference == locale.English {
		fmt.Fprintf(&b, "Check %s. Expected: pass", d.Check)
		if d.ExitCode != nil {
			fmt.Fprintf(&b, " (exit code 0). Actual: exit code %d.", *d.ExitCode)
		} else {
			b.WriteString(". Actual: failed.")
		}
	} else {
		fmt.Fprintf(&b, "检查 %s。期望：通过", d.Check)
		if d.ExitCode != nil {
			fmt.Fprintf(&b, "（退出码 0）。实际：退出码 %d。", *d.ExitCode)
		} else {
			b.WriteString("。实际：失败。")
		}
	}
	if d.Output != "" {
		b.WriteString("\n")
		b.WriteString(d.Output)
	}
	return b.String()
}
