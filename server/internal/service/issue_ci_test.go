package service_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestIssueCIStatusAndAutoFixLoop(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Fix flaky auth check"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: f.agent},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Complete the initial assign run and verify FinishRun persists pr_url.
	runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(runs) != 1 {
		t.Fatalf("initial runs = %v, %v", runs, err)
	}
	bundle := f.mustClaim(t, runs[0].ID)
	initialPR := "https://github.com/acme/repo/pull/10"
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		Outcome:    "completed",
		BranchName: "baton/runner/bat-1",
		PRURL:      initialPR,
	}); err != nil {
		t.Fatalf("FinishRun with PRURL: %v", err)
	}
	storedRun, err := f.runs.Get(ctx, f.ws, bundle.Run.ID)
	if err != nil || storedRun.PrUrl != initialPR {
		t.Fatalf("stored pr_url = %q, %v, want %q", storedRun.PrUrl, err, initialPR)
	}

	// Validation errors.
	if _, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{Status: "pending"}); err == nil {
		t.Fatal("expected validation error for invalid status")
	}
	if _, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{
		Status: "passed", PRURL: "javascript:alert(1)",
	}); err == nil {
		t.Fatal("expected validation error for non-HTTP PR URL")
	}

	// Passing CI updates pr_url on latest run, posts comment, and does NOT trigger a run.
	updatedPR := "https://github.com/acme/repo/pull/11"
	passRes, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{
		Status:    "passed",
		CheckName: "lint",
		Summary:   "All checks green",
		PRURL:     updatedPR,
	})
	if err != nil {
		t.Fatalf("ReportCIStatus passed: %v", err)
	}
	if passRes.CommentID == uuid.Nil || passRes.TriggeredRunID != nil || passRes.CIFixAttempt != 0 || passRes.LimitReached {
		t.Fatalf("passed CI result = %+v", passRes)
	}
	storedRun, err = f.runs.Get(ctx, f.ws, bundle.Run.ID)
	if err != nil || storedRun.PrUrl != updatedPR {
		t.Fatalf("updated pr_url = %q, %v, want %q", storedRun.PrUrl, err, updatedPR)
	}

	// Failing CI auto-fix loop: max 3 attempts, then limit_reached = true!
	// Each report fails differently, so the loop runs to the cap.
	for attempt := 1; attempt <= 3; attempt++ {
		res, err := f.issues.ReportCIStatus(ctx, f.ws, issue.ID.String(), f.actor, service.ReportIssueCIInput{
			Status:    "failed",
			CheckName: "unit-tests",
			Summary:   strings.Repeat("case ", attempt) + strings.Repeat("\nFAIL TestAuth", 700), // also exercises truncation
		})
		if err != nil {
			t.Fatalf("attempt %d ReportCIStatus: %v", attempt, err)
		}
		if res.TriggeredRunID == nil || res.CIFixAttempt != attempt || res.LimitReached || res.SameFailure {
			t.Fatalf("attempt %d result = %+v, want triggered run, attempt=%d, limit_reached=false", attempt, res, attempt)
		}

		// While the ci_fix run is still queued/active, another failure report must NOT enqueue a duplicate run.
		dupRes, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{
			Status:    "failed",
			CheckName: "e2e-tests",
			Summary:   "Concurrent check failed too",
		})
		if err != nil {
			t.Fatalf("concurrent CI report: %v", err)
		}
		if dupRes.TriggeredRunID != nil || dupRes.LimitReached {
			t.Fatalf("expected no duplicate ci_fix while unfinished run exists, got %+v", dupRes)
		}

		fixBundle := f.mustClaim(t, *res.TriggeredRunID)
		if fixBundle.Run.TriggerKind != "ci_fix" || len(fixBundle.Inputs) == 0 || !strings.Contains(fixBundle.Inputs[0].Body, "unit-tests") {
			t.Fatalf("claimed ci_fix bundle = %+v", fixBundle)
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, fixBundle.Run.ID, protocol.FinishRunRequest{
			RuntimeID:  f.claim.RuntimeID,
			Generation: f.claim.Generation,
			Outcome:    "completed",
		}); err != nil {
			t.Fatalf("finish ci_fix %d: %v", attempt, err)
		}
	}

	// 4th failure must stop at limit_reached == true without triggering another run!
	fourth, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{
		Status:    "failed",
		CheckName: "unit-tests",
		Summary:   "Still failing after 3 attempts",
	})
	if err != nil {
		t.Fatalf("4th ReportCIStatus: %v", err)
	}
	if fourth.TriggeredRunID != nil || fourth.CIFixAttempt != 3 || !fourth.LimitReached {
		t.Fatalf("4th CI result = %+v, want nil run, attempt=3, limit_reached=true", fourth)
	}
}

func TestIssueCIStatusWithSquadAssigneeLockOrder(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	mode := "leader_dispatch"
	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("CI Squad"),
		Mode:          &mode,
		LeaderAgentID: &f.agent,
	})
	if err != nil {
		t.Fatal(err)
	}

	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Squad CI task"),
		StatusKey: &status,
	})
	if err != nil {
		t.Fatal(err)
	}
	assignIssueToSquad(t, f, issue.ID, squad.ID)

	res, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{
		Status:    "failed",
		CheckName: "build",
		Summary:   "compile error",
		PRURL:     "https://github.com/acme/repo/pull/99",
	})
	if err != nil {
		t.Fatalf("ReportCIStatus squad: %v", err)
	}
	if res.TriggeredRunID == nil || res.CIFixAttempt != 1 || res.LimitReached {
		t.Fatalf("squad CI result = %+v", res)
	}
	run, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: *res.TriggeredRunID})
	if err != nil {
		t.Fatal(err)
	}
	if run.TriggerKind != "ci_fix" || run.AgentID != f.agent || run.SquadID.Bytes != squad.ID {
		t.Fatalf("triggered squad ci_fix run = %+v", run)
	}
}

func TestAgentGuardrailFieldsAndPublicFailureCodes(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	// Default agent has nil budgets and DoomLoopProtection = true.
	def, err := f.agents.Get(ctx, f.ws, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	if def.MaxRunTokens != nil || def.MaxRunCostUSD != nil || !def.DoomLoopProtection {
		t.Fatalf("default agent guardrails = %+v", def)
	}

	// Reject negative and NaN/Inf values.
	for _, in := range []service.AgentInput{
		{MaxRunTokens: new(int64(-1))},
		{MaxRunCostUSD: new(-0.01)},
		{MaxRunCostUSD: new(math.NaN())},
		{MaxRunCostUSD: new(math.Inf(1))},
	} {
		var vErr service.ErrValidation
		if _, err := f.agents.Update(ctx, f.ws, f.agent, in); !errors.As(err, &vErr) {
			t.Fatalf("expected ErrValidation for %+v, got %v", in, err)
		}
	}

	// Set positive budgets and disable doom_loop_protection.
	tokens := int64(250_000)
	cost := 1.75
	dlp := false
	updated, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{
		MaxRunTokens:       &tokens,
		MaxRunCostUSD:      &cost,
		DoomLoopProtection: &dlp,
	})
	if err != nil {
		t.Fatalf("update guardrails: %v", err)
	}
	if updated.MaxRunTokens == nil || *updated.MaxRunTokens != tokens ||
		updated.MaxRunCostUSD == nil || *updated.MaxRunCostUSD != cost || updated.DoomLoopProtection {
		t.Fatalf("updated guardrails = %+v", updated)
	}

	// Verify execution bundle carries MaxRunTokens, MaxRunCostUSD, and DoomLoopProtection.
	issue := f.createRunIssue(t, "in_progress")
	runID := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, runID)
	if bundle.Agent.MaxRunTokens == nil || *bundle.Agent.MaxRunTokens != tokens ||
		bundle.Agent.MaxRunCostUSD == nil || *bundle.Agent.MaxRunCostUSD != cost || bundle.Agent.DoomLoopProtection {
		t.Fatalf("bundle agent guardrails = %+v", bundle.Agent)
	}

	// Clear budgets via explicit 0 and Clear* flags.
	zeroTokens := int64(0)
	cleared, err := f.agents.Update(ctx, f.ws, f.agent, service.AgentInput{
		MaxRunTokens:       &zeroTokens,
		ClearMaxRunCostUSD: true,
		DoomLoopProtection: new(true),
	})
	if err != nil {
		t.Fatalf("clear guardrails: %v", err)
	}
	if cleared.MaxRunTokens != nil || cleared.MaxRunCostUSD != nil || !cleared.DoomLoopProtection {
		t.Fatalf("cleared guardrails = %+v", cleared)
	}

	// Verify failure codes are preserved in stored and public messages.
	for code, wantMsg := range map[string]string{
		"invalid_path":             "run failed (local directory is outside the daemon browse root, unavailable, or changed)",
		"machine_mismatch":         "run failed (local directory belongs to another machine)",
		"repository_auth_required": "run failed (repository access requires a token)",
		"invalid_repository":       "run failed (repository URL or ref is not allowed)",
		"incompatible_worktree":    "run failed (existing issue worktree does not match the selected repository)",
		"invalid_ref":              "run failed (repository ref does not identify a commit)",
		"run_budget_exceeded":      "run failed (single-run budget exceeded)",
		"run_doom_loop":            "run failed (doom-loop detected: repeated tool calls)",
		"ship_secret_detected":     "run failed (potential secret detected in diff; push blocked)",
	} {
		iss := f.createRunIssue(t, "in_progress")
		rID := f.seedRun(t, iss.ID)
		b := f.mustClaim(t, rID)
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, protocol.FinishRunRequest{
			RuntimeID:   f.claim.RuntimeID,
			Generation:  f.claim.Generation,
			Outcome:     "failed",
			FailureKind: "permanent",
			FailureCode: code,
		}); err != nil {
			t.Fatalf("FinishRun(%s): %v", code, err)
		}
		saved, err := f.runs.Get(ctx, f.ws, b.Run.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := service.PublicRunFailureMessage(saved.Status, saved.FailureKind, saved.FailureMessage)
		if saved.FailureMessage != wantMsg || got != wantMsg {
			t.Fatalf("FailureCode %s -> stored=%q public=%q, want %q", code, saved.FailureMessage, got, wantMsg)
		}
	}
}

func TestIssueCIFixStopsOnTheSameFailureTwice(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	f.issues.Runs.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Fix the build"), StatusKey: new("in_progress"),
		SetAssignee: true, Assignee: &service.Actor{Type: service.ActorAgent, ID: f.agent},
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier})
	if err != nil || len(runs) != 1 {
		t.Fatalf("initial runs = %v, %v", runs, err)
	}
	f.mustClaim(t, runs[0].ID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runs[0].ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	report := func(summary string) service.ReportIssueCIResult {
		t.Helper()
		res, err := f.issues.ReportCIStatus(ctx, f.ws, issue.Identifier, f.actor, service.ReportIssueCIInput{Status: "failed", CheckName: "unit-tests", Summary: summary})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	first := report("2026-12-06T10:00:01Z /home/alice/work/repo/auth_test.go:12: want 200, got 500 (1.20s)")
	if first.TriggeredRunID == nil {
		t.Fatalf("first failure = %+v, want a fix run", first)
	}
	f.mustClaim(t, *first.TriggeredRunID)
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, *first.TriggeredRunID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	second := report("2026-12-06T11:42:09Z /builds/7/repo/auth_test.go:12: want 200, got 500 (0.98s)")
	if second.TriggeredRunID != nil || !second.SameFailure || second.LimitReached || second.CIFixAttempt != 1 {
		t.Fatalf("same failure again = %+v, want no fix run and same_failure", second)
	}
	inbox, err := f.issues.Runs.Inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, item := range inbox.Items {
		if item.Kind == "run_failed" && strings.Contains(item.Body, "同样的检查失败连续出现了两次") &&
			strings.Contains(item.Body, "unit-tests") && strings.Contains(item.Body, "期望：通过") && strings.Contains(item.Body, "want 200, got 500") {
			found = true
		}
	}
	if !found {
		t.Fatalf("inbox = %+v, want a repeated failure notice", inbox.Items)
	}

	third := report("FAIL TestLogin: want 302, got 200")
	if third.TriggeredRunID == nil || third.SameFailure {
		t.Fatalf("a different failure = %+v, want a fix run", third)
	}
}
