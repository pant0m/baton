package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
	// IsolatedWorkdir reports that the run worked in its own worktree.
	IsolatedWorkdir bool
	// Produced reports a code change, a comment or a deliverable from the run.
	Produced bool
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
	if passed := passedCheckCount(in.Verification); passed > 0 {
		return RunEvidenceChecked, passed
	}
	return RunEvidenceSelfReported, 0
}

func isCheckFailureMessage(message string) bool {
	return message == runVerificationFailed || message == runVerificationRepeated
}

func passedCheckCount(results []protocol.VerificationCheckResult) int {
	latest := make(map[string]protocol.VerificationCheckResult, len(results))
	for _, r := range results {
		if prev, ok := latest[r.Name]; !ok || r.Attempt >= prev.Attempt {
			latest[r.Name] = r
		}
	}
	count := 0
	for _, r := range latest {
		if r.Passed {
			count++
		}
	}
	return count
}

// recordRunEvidence stores the evidence level inside the finish transaction,
// after the run's terminal state and verification results are saved.
func recordRunEvidence(ctx context.Context, q *db.Queries, run db.Run, req protocol.FinishRunRequest, now time.Time) (db.Run, error) {
	in := RunEvidenceInput{Chat: run.ChatID.Valid, Status: run.Status, FailureMessage: run.FailureMessage, Verification: req.Verification}
	if run.Status == "completed" {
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
