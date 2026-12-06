package service_test

import (
	"errors"
	"testing"
	"time"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestIssueDoneChecksPermissionsBundleAndResults(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	agent := service.Actor{Type: service.ActorAgent, ID: f.agent}
	checks := []protocol.VerificationCheck{{Name: "unit", Command: "make test"}, {Name: "lint", Command: "make lint", TimeoutSeconds: 30}}

	guest := addPhase3Member(t, f, "done-check-guest@example.test", service.RoleGuest)
	guestCtx := service.WithViewer(service.WithMemberActor(t.Context(), guest), guest, service.RoleGuest)
	if _, err := f.issues.Create(guestCtx, f.ws, service.Actor{Type: service.ActorMember, ID: guest}, service.IssueInput{
		Title: new("Guest checks"), DoneChecks: &checks,
	}); !errors.Is(err, service.ErrGuestDoneChecksForbidden) {
		t.Fatalf("guest create = %v", err)
	}

	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Checked")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO project_members(workspace_id,project_id,user_id,added_by) VALUES($1,$2,$3,$4)", f.ws, project.ID, guest, f.owner); err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Checked work"), Assignee: &agent, SetAssignee: true, DoneChecks: &checks, ProjectID: new(pgconv.UUID(project.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := issue.DoneCheckStatuses; len(got) != 2 || got[0].Name != "unit" || got[0].TimeoutSeconds != 120 || got[1].TimeoutSeconds != 30 {
		t.Fatalf("created done checks = %+v", got)
	}
	if _, err := f.issues.Update(guestCtx, f.ws, issue.Identifier, service.IssueInput{DoneChecks: &[]protocol.VerificationCheck{}}); !errors.Is(err, service.ErrGuestDoneChecksForbidden) {
		t.Fatalf("guest update = %v", err)
	}

	bundle := f.claimCollaborationRun(t)
	if bundle.Issue.ID != issue.ID || len(bundle.DoneChecks) != 2 || bundle.DoneChecks[1].Command != "make lint" || !bundle.DoneCheckBaseline {
		t.Fatalf("bundle done checks = %+v, baseline %t", bundle.DoneChecks, bundle.DoneCheckBaseline)
	}
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(t.Context(), principal, bundle.RunToken)
	if _, err := f.issues.Update(runCtx, f.ws, issue.Identifier, service.IssueInput{DoneChecks: &[]protocol.VerificationCheck{}}); !errors.Is(err, service.ErrOwnDoneChecksForbidden) {
		t.Fatalf("own issue update = %v", err)
	}
	other, err := f.issues.Create(runCtx, f.ws, agent, service.IssueInput{Title: new("Follow-up"), DoneChecks: &checks})
	if err != nil || len(other.DoneCheckStatuses) != 2 {
		t.Fatalf("run-created issue = %+v, %v", other.DoneCheckStatuses, err)
	}

	issueResult := func(name string, passed bool, attempt int, baseline bool) protocol.VerificationCheckResult {
		exit := 0
		if !passed {
			exit = 1
		}
		return protocol.VerificationCheckResult{Name: name, Passed: passed, ExitCode: exit, Attempt: attempt, Source: protocol.VerificationSourceIssue, Baseline: baseline}
	}
	bad := f.finishRequest("completed", "")
	bad.Verification = []protocol.VerificationCheckResult{{Name: "unit", Source: "plugin"}}
	var validation service.ErrValidation
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, bundle.Run.ID, bad); !errors.As(err, &validation) || validation.Field != "verification" {
		t.Fatalf("unknown source = %v", err)
	}
	req := f.finishRequest("completed", "")
	req.Verification = []protocol.VerificationCheckResult{
		issueResult("unit", false, 0, true),
		issueResult("lint", true, 0, true),
		{Name: "unit", Passed: true, Attempt: 1},
		issueResult("unit", true, 1, false),
		issueResult("lint", true, 1, false),
	}
	if _, err := f.runs.FinishRun(t.Context(), f.ws, f.owner, bundle.Run.ID, req); err != nil {
		t.Fatal(err)
	}
	detail, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	got := detail.DoneCheckStatuses
	if len(got) != 2 || got[0].Latest == nil || !got[0].Latest.Passed || got[0].Latest.RunID != bundle.Run.ID || got[0].PassedAtBaseline ||
		got[1].Latest == nil || !got[1].PassedAtBaseline {
		t.Fatalf("done check statuses = %+v", got)
	}

	// A changed command starts that check afresh; the unchanged check keeps its results.
	later := service.NewIssueService(f.pool, f.q, func() time.Time { return statusNow.Add(time.Hour) }, f.statuses, nil)
	updated, err := later.Update(ctx, f.ws, issue.Identifier, service.IssueInput{DoneChecks: &[]protocol.VerificationCheck{
		{Name: "unit", Command: "make test"}, {Name: "lint", Command: "make lint-strict"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got = updated.DoneCheckStatuses
	if len(got) != 2 || got[0].Latest == nil || got[1].Latest != nil || got[1].PassedAtBaseline {
		t.Fatalf("updated statuses = %+v", got)
	}

	next := f.mustClaim(t, f.seedRun(t, issue.ID))
	if len(next.DoneChecks) != 2 || next.DoneCheckBaseline {
		t.Fatalf("second run done checks = %+v, baseline %t", next.DoneChecks, next.DoneCheckBaseline)
	}

	cleared, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{DoneChecks: &[]protocol.VerificationCheck{}})
	if err != nil || len(cleared.DoneCheckStatuses) != 0 || cleared.Issue.DoneChecks != nil {
		t.Fatalf("cleared = %+v, %v", cleared.DoneCheckStatuses, err)
	}
}
