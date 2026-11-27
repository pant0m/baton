package service_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestLocalWorktreeCapabilityGatesAndBranchDelivery(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)

	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Local Repo")})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Default fixture runtime did NOT advertise local_worktree -> save-time gate rejects worktree mode.
	baseReg := runtimeInput()
	machineID := baseReg.MachineID
	dirPath := "/tmp/project-repo"
	worktreeMode := "worktree"
	inPlaceMode := "in_place"
	_, err = projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind: "local_directory",
		Ref:  service.ResourceRefInput{MachineID: &machineID, Path: &dirPath, Mode: &worktreeMode},
	})
	if !errors.Is(err, service.ErrWorktreeUnsupported) {
		t.Fatalf("save worktree without capability = %v, want ErrWorktreeUnsupported", err)
	}

	// Add as in_place first, then upgrade runtime to advertise local_worktree -> switching to worktree succeeds.
	res, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind: "local_directory",
		Ref:  service.ResourceRefInput{MachineID: &machineID, Path: &dirPath, Mode: &inPlaceMode},
	})
	if err != nil {
		t.Fatal(err)
	}

	upgradeIn := baseReg
	upgradeIn.BootID = uuid.New()
	upgradeIn.ExpectedGeneration = new(f.claim.Generation)
	upgradeIn.Runtimes = []service.RegisterRuntimeInput{{
		CLIKind: baseReg.Runtimes[0].CLIKind, CLIVersion: "1.6.1",
		Capabilities: protocol.RuntimeCapabilities{LocalWorktree: true},
	}}
	regCapable, err := runtimes.Register(ctx, f.ws, f.owner, upgradeIn)
	if err != nil {
		t.Fatal(err)
	}
	f.claim.Generation = regCapable.Runtimes[0].Generation

	if _, err := projects.UpdateResource(ctx, f.ws, project.ID, res.ID, service.UpdateProjectResourceInput{
		Ref: service.ResourceRefInput{Mode: &worktreeMode},
	}); err != nil {
		t.Fatalf("switch to worktree after capability upgrade: %v", err)
	}

	// 2. Claim succeeds on capable runtime, and FinishRun persists branch_name & leftover_ref.
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Worktree task"), ProjectID: &pgtype.UUID{Bytes: project.ID, Valid: true}, StatusKey: new("todo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runID := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, runID)
	if bundle.Run.ID != runID {
		t.Fatalf("claimed run = %s, want %s", bundle.Run.ID, runID)
	}
	finReq := f.finishRequest("completed", "")
	finReq.BranchName = "baton/reviewer/bat-1"
	finReq.LeftoverRef = "refs/baton/leftovers/baton/reviewer/bat-1/abc12345"
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, finReq); err != nil {
		t.Fatalf("finish with branch delivery: %v", err)
	}
	saved, err := f.runs.Get(ctx, f.ws, runID)
	if err != nil || saved.BranchName != finReq.BranchName || saved.LeftoverRef != finReq.LeftoverRef {
		t.Fatalf("saved delivery = (%q, %q), err=%v", saved.BranchName, saved.LeftoverRef, err)
	}

	// 3. Cancelled run still records branch_name when daemon reports finalized partial work.
	runCancelID := f.seedRun(t, issue.ID)
	f.mustClaim(t, runCancelID)
	if _, err := f.runs.CancelRun(ctx, f.ws, runCancelID); err != nil {
		t.Fatal(err)
	}
	cancelFin := f.finishRequest("cancelled", "")
	cancelFin.BranchName = "baton/reviewer/bat-1"
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runCancelID, cancelFin); err != nil {
		t.Fatalf("finish cancelled run with branch: %v", err)
	}
	cancelledSaved, err := f.runs.Get(ctx, f.ws, runCancelID)
	if err != nil || cancelledSaved.Status != "cancelled" || cancelledSaved.BranchName != cancelFin.BranchName {
		t.Fatalf("cancelled run delivery = %s %q, err=%v", cancelledSaved.Status, cancelledSaved.BranchName, err)
	}

	// 4. Downgrade runtime (no local_worktree capability) -> claim-time gate fails the queued run permanently!
	downgradeIn := baseReg
	downgradeIn.BootID = uuid.New()
	downgradeIn.ExpectedGeneration = new(f.claim.Generation)
	downgradeIn.Runtimes = []service.RegisterRuntimeInput{{
		CLIKind: baseReg.Runtimes[0].CLIKind, CLIVersion: "1.6.0",
		Capabilities: protocol.RuntimeCapabilities{LocalWorktree: false},
	}}
	regOld, err := runtimes.Register(ctx, f.ws, f.owner, downgradeIn)
	if err != nil {
		t.Fatal(err)
	}
	f.claim.Generation = regOld.Runtimes[0].Generation

	gatedRunID := f.seedRun(t, issue.ID)
	gotBundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || gotBundle != nil {
		t.Fatalf("incapable runtime should not claim worktree run: bundle=%v err=%v", gotBundle != nil, err)
	}
	gatedRun, err := f.runs.Get(ctx, f.ws, gatedRunID)
	if err != nil || gatedRun.Status != "failed" || gatedRun.FailureKind != "permanent" ||
		gatedRun.FailureMessage != "run failed (runtime does not support local worktree mode)" {
		t.Fatalf("claim-time gated run = status=%q kind=%q msg=%q err=%v", gatedRun.Status, gatedRun.FailureKind, gatedRun.FailureMessage, err)
	}
}
