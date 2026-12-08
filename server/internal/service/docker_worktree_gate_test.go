package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestDockerWorktreeCapabilityGatesImageValidationAndClaimDowngrade(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	runtimes := service.NewRuntimeService(f.pool, f.q, statusClock)

	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Docker Sandbox Project")})
	if err != nil {
		t.Fatal(err)
	}

	baseReg := runtimeInput()
	machineID := baseReg.MachineID
	dirPath := "/tmp/docker-sandbox-repo"
	dockerMode := "docker_worktree"

	// 1. Without DockerSandbox + LocalWorktree capability, saving docker_worktree fails with ErrDockerSandboxUnsupported.
	_, err = projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind: "local_directory",
		Ref:  service.ResourceRefInput{MachineID: &machineID, Path: &dirPath, Mode: &dockerMode},
	})
	if !errors.Is(err, service.ErrDockerSandboxUnsupported) {
		t.Fatalf("save docker_worktree without capability = %v, want ErrDockerSandboxUnsupported", err)
	}

	// 2. Validate invalid docker_image values before DB check.
	for _, badImg := range []string{"-leading-dash", "has space:tag", strings.Repeat("a", 257)} {
		_, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
			Kind: "local_directory",
			Ref:  service.ResourceRefInput{MachineID: &machineID, Path: &dirPath, Mode: &dockerMode, DockerImage: &badImg},
		})
		var vErr service.ErrValidation
		if !errors.As(err, &vErr) || vErr.Field != "docker_image" {
			t.Fatalf("docker_image %q = %v, want ErrValidation on docker_image", badImg, err)
		}
	}

	// 3. Upgrade runtime to advertise LocalWorktree + DockerSandbox -> default docker_image becomes ubuntu:24.04.
	upgradeIn := baseReg
	upgradeIn.BootID = uuid.New()
	upgradeIn.ExpectedGeneration = new(f.claim.Generation)
	upgradeIn.Runtimes = []service.RegisterRuntimeInput{{
		CLIKind:      baseReg.Runtimes[0].CLIKind,
		CLIVersion:   "1.6.1",
		Capabilities: protocol.RuntimeCapabilities{LocalWorktree: true, DockerSandbox: true},
	}}
	regCapable, err := runtimes.Register(ctx, f.ws, f.owner, upgradeIn)
	if err != nil {
		t.Fatal(err)
	}
	f.claim.Generation = regCapable.Runtimes[0].Generation

	res, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind: "local_directory",
		Ref:  service.ResourceRefInput{MachineID: &machineID, Path: &dirPath, Mode: &dockerMode},
	})
	if err != nil {
		t.Fatalf("add docker_worktree resource: %v", err)
	}
	var storedRef map[string]any
	if err := json.Unmarshal(res.Ref, &storedRef); err != nil || storedRef["docker_image"] != "ubuntu:24.04" {
		t.Fatalf("default docker_image = %#v, err = %v", storedRef, err)
	}

	customImg := "python:3.12-slim"
	res, err = projects.UpdateResource(ctx, f.ws, project.ID, res.ID, service.UpdateProjectResourceInput{
		Ref: service.ResourceRefInput{DockerImage: &customImg},
	})
	if err != nil {
		t.Fatalf("update custom docker_image: %v", err)
	}

	// 4. Claim exposes DockerImage on bundle and accepts ContextAck with WorkspaceStrategy="docker_worktree".
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Docker sandbox task"), ProjectID: new(pgconv.UUID(project.ID)), StatusKey: new("todo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runID := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, runID)
	if bundle.Project == nil || len(bundle.Project.Resources) != 1 ||
		bundle.Project.Resources[0].Mode != "docker_worktree" ||
		bundle.Project.Resources[0].DockerImage != "python:3.12-slim" {
		t.Fatalf("unexpected bundle project resources: %+v", bundle.Project)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{
		RuntimeID:  f.claim.RuntimeID,
		Generation: f.claim.Generation,
		ContextAck: &protocol.RunContextAck{
			WorkspaceStrategy: "docker_worktree",
			WorktreeBranch:    "baton/reviewer/bat-1",
			StagedSkillCount:  1,
		},
	}); err != nil {
		t.Fatalf("StartRun with docker_worktree strategy: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	// 5. Downgrade runtime so DockerSandbox=false -> claim-time gate fails run permanently.
	downgradeIn := baseReg
	downgradeIn.BootID = uuid.New()
	downgradeIn.ExpectedGeneration = new(f.claim.Generation)
	downgradeIn.Runtimes = []service.RegisterRuntimeInput{{
		CLIKind:      baseReg.Runtimes[0].CLIKind,
		CLIVersion:   "1.6.1",
		Capabilities: protocol.RuntimeCapabilities{LocalWorktree: true, DockerSandbox: false},
	}}
	regDowngraded, err := runtimes.Register(ctx, f.ws, f.owner, downgradeIn)
	if err != nil {
		t.Fatal(err)
	}
	f.claim.Generation = regDowngraded.Runtimes[0].Generation

	gatedRunID := f.seedRun(t, issue.ID)
	gotBundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || gotBundle != nil {
		t.Fatalf("expected claim to fail unsupported docker_worktree run, got bundle=%v err=%v", gotBundle != nil, err)
	}
	gatedRun, err := f.runs.Get(ctx, f.ws, gatedRunID)
	if err != nil || gatedRun.Status != "failed" || gatedRun.FailureKind != "permanent" ||
		gatedRun.FailureMessage != "run failed (runtime does not support docker worktree sandbox)" {
		t.Fatalf("gated run = status=%q kind=%q msg=%q err=%v", gatedRun.Status, gatedRun.FailureKind, gatedRun.FailureMessage, err)
	}
}
