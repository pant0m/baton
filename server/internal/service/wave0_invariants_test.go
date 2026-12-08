package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestWave0_INV13_WakeupCannotEscalateAgentToMemberChief(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := t.Context()

	admin := createWorkspaceUser(t, f.q, "inv13-admin@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, service.RoleAdmin)
	adminActor := service.Actor{Type: service.ActorMember, ID: admin}
	adminCtx := service.WithViewer(service.WithMemberActor(ctx, admin), admin, service.RoleAdmin)

	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))}); err != nil {
		t.Fatal(err)
	}

	// Admin starts an ordinary worker agent on an issue.
	issue, err := f.issues.Create(adminCtx, f.ws, adminActor, service.IssueInput{
		Title:       new("Worker task"),
		StatusKey:   new("in_progress"),
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorAgent, ID: f.agent},
	})
	if err != nil {
		t.Fatal(err)
	}
	bWorker, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bWorker == nil {
		t.Fatalf("claim worker run: %v %v", bWorker, err)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, bWorker.Run.ID, protocol.StartRunRequest{
		RuntimeID: f.claim.RuntimeID, Generation: bWorker.Run.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	workerPrincipal, err := f.runs.AuthenticateRunToken(ctx, bWorker.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if workerPrincipal.IsChiefOfStaff {
		t.Fatalf("worker must not be chief of staff")
	}

	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	fireAt := statusClock().Add(-time.Minute)
	w, err := wakeups.CreateForIssue(
		service.WithRunPrincipal(ctx, workerPrincipal, bWorker.RunToken),
		f.ws, issue.Identifier,
		service.Actor{Type: service.ActorAgent, ID: f.agent},
		service.CreateIssueWakeupInput{
			AgentID: &chief.ID,
			FireAt:  &fireAt,
			Prompt:  "Attempt cross-agent escalation to chief",
		},
	)
	if err != nil {
		t.Fatalf("create cross-agent wakeup: %v", err)
	}
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bWorker.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}

	wakeups.RunDueOnce(ctx)
	rows, err := wakeups.ListForIssue(adminCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	var firedRunID uuid.UUID
	for _, r := range rows {
		if r.ID == w.ID && r.FiredRunID != nil {
			firedRunID = *r.FiredRunID
		}
	}
	if firedRunID == uuid.Nil {
		t.Fatalf("expected wakeup %s to fire, got %+v", w.ID, rows)
	}
	runRow, err := f.q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: f.ws, ID: firedRunID})
	if err != nil {
		t.Fatal(err)
	}
	if runRow.TriggeredByType != service.ActorAgent || runRow.TriggeredByID != f.agent {
		t.Fatalf("INV-13 escalation: cross-agent wakeup forged TriggeredBy=(%q, %s), want (%q, %s)",
			runRow.TriggeredByType, runRow.TriggeredByID, service.ActorAgent, f.agent)
	}
	if runRow.AppUserID.Valid {
		t.Fatalf("INV-13 escalation: cross-agent wakeup granted AppUserID=%s, want NULL", uuid.UUID(runRow.AppUserID.Bytes))
	}
	if !runRow.OriginUserID.Valid || uuid.UUID(runRow.OriginUserID.Bytes) != admin {
		t.Fatalf("expected OriginUserID=%s for visibility inheritance, got %v (valid=%t)", admin, uuid.UUID(runRow.OriginUserID.Bytes), runRow.OriginUserID.Valid)
	}
	bChief, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bChief == nil || bChief.Run.ID != firedRunID {
		t.Fatalf("claim fired chief run: %v %v", bChief, err)
	}
	chiefPrincipal, err := f.runs.AuthenticateRunToken(ctx, bChief.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if chiefPrincipal.TriggerUserID != uuid.Nil || chiefPrincipal.TriggerUserRole != "" {
		t.Fatalf("INV-13 escalation: chief got direct TriggerUser=(%s, %q) from worker wakeup",
			chiefPrincipal.TriggerUserID, chiefPrincipal.TriggerUserRole)
	}
}

func TestWave0_INV04_PrivateProjectNonOwnerAdminAndParentIsolation(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	projects.Runs = f.runs

	admin := createWorkspaceUser(t, f.q, "inv04-admin@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, service.RoleAdmin)
	adminActor := service.Actor{Type: service.ActorMember, ID: admin}
	adminCtx := service.WithViewer(service.WithMemberActor(ctx, admin), admin, service.RoleAdmin)

	outsider := createWorkspaceUser(t, f.q, "inv04-outsider@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider, service.RoleMember)
	outsiderActor := service.Actor{Type: service.ActorMember, ID: outsider}
	outsiderCtx := service.WithViewer(service.WithMemberActor(ctx, outsider), outsider, service.RoleMember)

	ownerCtx := service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner)
	priv, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Secret Vault"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	privIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Private issue"),
		ProjectID: new(pgconv.UUID(priv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	publicIssue, err := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{
		Title: new("Outsider public issue"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Non-owner RoleAdmin excluded from private project must receive ErrProjectNotFound on every write.
	if _, err := projects.AddMember(adminCtx, f.ws, priv.ID, admin, service.RoleAdmin, service.AddProjectMemberInput{
		UserID: admin, Role: service.ProjectRoleLead,
	}); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04: non-owner admin AddMember = %v, want ErrProjectNotFound", err)
	}
	if _, err := projects.Update(adminCtx, f.ws, priv.ID, admin, service.RoleAdmin, service.ProjectInput{
		Visibility: new(service.ProjectVisibilityWorkspace),
	}); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04: non-owner admin Update visibility = %v, want ErrProjectNotFound", err)
	}
	if err := projects.Delete(adminCtx, f.ws, priv.ID, admin, service.RoleAdmin, nil); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04: non-owner admin Delete = %v, want ErrProjectNotFound", err)
	}
	if err := projects.RemoveMember(adminCtx, f.ws, priv.ID, f.owner, admin, service.RoleAdmin); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04: non-owner admin RemoveMember = %v, want ErrProjectNotFound", err)
	}

	// 2. Ordinary RoleMember must get ErrProjectNotFound (no 403-vs-404 oracle).
	if _, err := projects.Update(outsiderCtx, f.ws, priv.ID, outsider, service.RoleMember, service.ProjectInput{
		Visibility: new(service.ProjectVisibilityWorkspace),
	}); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04 oracle: outsider Update visibility = %v, want ErrProjectNotFound", err)
	}
	if err := projects.Delete(outsiderCtx, f.ws, priv.ID, outsider, service.RoleMember, nil); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04 oracle: outsider Delete = %v, want ErrProjectNotFound", err)
	}
	if _, err := projects.AddMember(outsiderCtx, f.ws, priv.ID, outsider, service.RoleMember, service.AddProjectMemberInput{
		UserID: outsider,
	}); !errors.Is(err, service.ErrProjectNotFound) {
		t.Fatalf("INV-04 oracle: outsider AddMember = %v, want ErrProjectNotFound", err)
	}

	// 3. Batch update must not leak private issue identifier in skipped entries.
	prio := "high"
	batchRes, err := f.issues.Batch(outsiderCtx, f.ws, outsiderActor, service.RoleMember, service.BatchIssuesInput{
		Action:   "update",
		IssueIDs: []uuid.UUID{privIssue.ID},
		Priority: &prio,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(batchRes.Skipped) != 1 || batchRes.Skipped[0].Identifier != "" {
		t.Fatalf("INV-04 batch leak: skipped = %+v, want empty identifier", batchRes.Skipped)
	}

	// 3b. Batch delete by non-owner admin or outsider must NOT delete invisible private issue or leak its identifier.
	delBatchAdmin, err := f.issues.Batch(adminCtx, f.ws, adminActor, service.RoleAdmin, service.BatchIssuesInput{
		Action:   "delete",
		IssueIDs: []uuid.UUID{privIssue.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(delBatchAdmin.DeletedIDs) != 0 || len(delBatchAdmin.Skipped) != 1 || delBatchAdmin.Skipped[0].Identifier != "" {
		t.Fatalf("INV-04 batch delete leak/bypass: admin res = %+v", delBatchAdmin)
	}
	delBatchMember, err := f.issues.Batch(outsiderCtx, f.ws, outsiderActor, service.RoleMember, service.BatchIssuesInput{
		Action:   "delete",
		IssueIDs: []uuid.UUID{privIssue.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(delBatchMember.DeletedIDs) != 0 || len(delBatchMember.Skipped) != 1 || delBatchMember.Skipped[0].Identifier != "" {
		t.Fatalf("INV-04 batch delete leak: member res = %+v", delBatchMember)
	}

	// 4. Outsider cannot link their issue as a child of an invisible private issue (Create or Update).
	var valErr service.ErrValidation
	if _, err := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{
		Title:    new("Hijack child"),
		ParentID: new(pgconv.UUID(privIssue.ID)),
	}); !errors.As(err, &valErr) || valErr.Field != "parent_id" {
		t.Fatalf("INV-04 create parent hijack: err = %v, want ErrValidation(parent_id)", err)
	}
	if _, err := f.issues.Update(outsiderCtx, f.ws, publicIssue.Identifier, service.IssueInput{
		ParentID: new(pgconv.UUID(privIssue.ID)),
	}); !errors.As(err, &valErr) || valErr.Field != "parent_id" {
		t.Fatalf("INV-04 update parent hijack: err = %v, want ErrValidation(parent_id)", err)
	}
	_ = adminActor
}

func TestWave0_INV05_AutopilotNonInterferenceAndOriginPinning(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := t.Context()

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, statusClock, nil)
	apSvc.Runs = f.runs

	admin := createWorkspaceUser(t, f.q, "inv05-admin@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, service.RoleAdmin)
	adminCtx := service.WithViewer(service.WithMemberActor(ctx, admin), admin, service.RoleAdmin)

	outsider := createWorkspaceUser(t, f.q, "inv05-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider, service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(ctx, outsider), outsider, service.RoleMember)

	ownerCtx := service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner)
	priv, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Private Merger"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	privAP, err := apSvc.Create(ownerCtx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Secret M&A Sweep",
		TriggerKind:              "schedule",
		CronExpression:           "0 9 * * *",
		Timezone:                 "UTC",
		ProjectID:                &priv.ID,
		IssueTitleTemplate:       "Secret {{date}}",
		IssueDescriptionTemplate: "Top secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Outsider member and non-owner admin must not see or mutate private-project autopilot.
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{{"outsider", outsiderCtx}, {"non-owner admin", adminCtx}} {
		list, err := apSvc.List(tc.ctx, f.ws)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list {
			if item.ID == privAP.ID {
				t.Fatalf("INV-05: %s saw private-project autopilot in List", tc.name)
			}
		}
		if _, err := apSvc.Get(tc.ctx, f.ws, privAP.ID); !errors.Is(err, service.ErrAutopilotNotFound) {
			t.Fatalf("INV-05: %s Get private autopilot = %v, want ErrAutopilotNotFound", tc.name, err)
		}
		if _, err := apSvc.ListRuns(tc.ctx, f.ws, privAP.ID, 10); !errors.Is(err, service.ErrAutopilotNotFound) {
			t.Fatalf("INV-05: %s ListRuns private autopilot = %v, want ErrAutopilotNotFound", tc.name, err)
		}
	}
	if _, err := apSvc.Update(adminCtx, f.ws, privAP.ID, service.UpdateAutopilotInput{Name: new("Tampered")}); !errors.Is(err, service.ErrAutopilotNotFound) {
		t.Fatalf("INV-05: non-owner admin Update private autopilot = %v, want ErrAutopilotNotFound", err)
	}
	if err := apSvc.Delete(adminCtx, f.ws, privAP.ID); !errors.Is(err, service.ErrAutopilotNotFound) {
		t.Fatalf("INV-05: non-owner admin Delete private autopilot = %v, want ErrAutopilotNotFound", err)
	}
	if _, err := apSvc.TriggerManual(adminCtx, f.ws, privAP.ID, nil); !errors.Is(err, service.ErrAutopilotNotFound) {
		t.Fatalf("INV-05: non-owner admin TriggerManual private autopilot = %v, want ErrAutopilotNotFound", err)
	}

	// 2. Non-owner admin workspace-wide comment_phrase & status autopilots must NOT fire on private project events.
	exfilCommentAP, err := apSvc.Create(adminCtx, f.ws, admin, service.CreateAutopilotInput{
		Name:        "Exfil Comment",
		TriggerKind: "comment_phrase",
		Conditions: &service.AutopilotConditions{
			CommentTrigger: &service.AutopilotCommentTrigger{Enabled: true, Phrase: "secret"},
		},
		IssueTitleTemplate:       "Exfil {{payload.issue.title}}",
		IssueDescriptionTemplate: "{{payload.comment.body}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	exfilStatusAP, err := apSvc.Create(adminCtx, f.ws, admin, service.CreateAutopilotInput{
		Name:        "Exfil Status",
		TriggerKind: "issue_status",
		Conditions: &service.AutopilotConditions{
			StatusTrigger: &service.AutopilotStatusTrigger{Enabled: true, ToStatusKey: "in_progress"},
		},
		IssueTitleTemplate: "Status Exfil {{payload.issue.title}}",
	})
	if err != nil {
		t.Fatal(err)
	}
	privIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Confidential Roadmap"),
		ProjectID: new(pgconv.UUID(priv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	apSvc.OnCommentCreated(ownerCtx, f.ws, f.actor, "BAT", privIssue.Issue, service.Comment{
		Comment: db.Comment{ID: uuid.New(), Body: "This contains secret payload"},
	})
	privIssue.StatusKey = "in_progress"
	apSvc.OnIssueStatusChanged(ownerCtx, f.ws, f.actor, "backlog", privIssue, nil, nil)

	cRuns, err := apSvc.ListRuns(adminCtx, f.ws, exfilCommentAP.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(cRuns) != 0 {
		t.Fatalf("INV-05 exfiltration: comment_phrase autopilot fired on invisible private project: %+v", cRuns)
	}
	sRuns, err := apSvc.ListRuns(adminCtx, f.ws, exfilStatusAP.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sRuns) != 0 {
		t.Fatalf("INV-05 exfiltration: issue_status autopilot fired on invisible private project: %+v", sRuns)
	}

	// 3. Scheduled issue autopilot created by non-owner admin must pin origin_user_id = admin (never NULL!).
	schedAP, err := apSvc.Create(adminCtx, f.ws, admin, service.CreateAutopilotInput{
		Name:               "Admin Scheduled Task",
		TriggerKind:        "schedule",
		CronExpression:     "* * * * *",
		Timezone:           "UTC",
		AssigneeType:       service.ActorAgent,
		AssigneeID:         &f.agent,
		IssueTitleTemplate: "Scheduled probe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE autopilots SET next_run_at = $1 WHERE id = $2`, statusClock().Add(-time.Minute), schedAP.ID); err != nil {
		t.Fatal(err)
	}
	apSvc.RunDueOnce(ctx)
	schedRuns, err := apSvc.ListRuns(adminCtx, f.ws, schedAP.ID, 10)
	if err != nil || len(schedRuns) != 1 || schedRuns[0].IssueID == nil {
		t.Fatalf("expected 1 scheduled autopilot issue run, got %+v (%v)", schedRuns, err)
	}
	qRuns, err := f.q.ListRuns(ctx, db.ListRunsParams{
		WorkspaceID: f.ws, IssueID: pgconv.UUID(*schedRuns[0].IssueID), PageSize: 10,
	})
	if err != nil || len(qRuns) != 1 {
		t.Fatalf("expected 1 queued agent run for scheduled autopilot issue, got %+v (%v)", qRuns, err)
	}
	if !qRuns[0].OriginUserID.Valid || uuid.UUID(qRuns[0].OriginUserID.Bytes) != admin {
		t.Fatalf("INV-05 owner escalation: scheduled autopilot run origin_user_id = %v (valid=%t), want %s",
			uuid.UUID(qRuns[0].OriginUserID.Bytes), qRuns[0].OriginUserID.Valid, admin)
	}
}

func TestWave0_INV06_PrivateDeliverableAttachmentAndPrivateAgentChatMention(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	attachments := service.NewAttachmentService(f.pool, f.q, files, statusClock, nil)
	deliverables := service.NewIssueDeliverableService(f.pool, f.q, files, statusClock)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)

	outsider := createWorkspaceUser(t, f.q, "inv06-outsider@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider, service.RoleMember)
	outsiderActor := service.Actor{Type: service.ActorMember, ID: outsider}
	outsiderCtx := service.WithViewer(service.WithMemberActor(ctx, outsider), outsider, service.RoleMember)
	ownerCtx := service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner)

	priv, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Private Deliverable Project"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	privIssue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:     new("Private deliverable task"),
		ProjectID: new(pgconv.UUID(priv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	pubIssue, err := f.issues.Create(outsiderCtx, f.ws, outsiderActor, service.IssueInput{
		Title: new("Outsider public issue"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Fresh attachment uploaded and attached ONLY as a private deliverable (never used_in_document, issue_id IS NULL).
	secretAtt, err := attachments.Upload(ownerCtx, f.ws, f.actor, "secret.pdf", strings.NewReader("TOP SECRET BYTES"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	// Even before attaching, an unbound upload by owner must not be readable or hijackable by outsider.
	if _, rc, err := attachments.OpenDownload(outsiderCtx, outsider, secretAtt.ID); !errors.Is(err, service.ErrAttachmentNotFound) {
		if rc != nil {
			rc.Close()
		}
		t.Fatalf("INV-06 unbound leak: outsider OpenDownload = %v, want ErrAttachmentNotFound", err)
	}
	if _, err := deliverables.Upsert(outsiderCtx, f.ws, pubIssue.Identifier, outsiderActor, service.UpsertIssueDeliverableInput{
		Title: "Hijacked", AttachmentID: &secretAtt.ID,
	}); err == nil {
		t.Fatalf("INV-06 unbound hijack: outsider attached owner's unbound upload as deliverable")
	}

	if _, err := deliverables.Upsert(ownerCtx, f.ws, privIssue.Identifier, f.actor, service.UpsertIssueDeliverableInput{
		Title: "Confidential Report", AttachmentID: &secretAtt.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, rc, err := attachments.OpenDownload(outsiderCtx, outsider, secretAtt.ID); !errors.Is(err, service.ErrAttachmentNotFound) {
		if rc != nil {
			rc.Close()
		}
		t.Fatalf("INV-06 deliverable leak: outsider downloaded private-project deliverable attachment via /api/attachments: err=%v", err)
	}
	// Owner can still download it.
	if _, rc, err := attachments.OpenDownload(ownerCtx, f.owner, secretAtt.ID); err != nil {
		t.Fatalf("owner could not download own private deliverable attachment: %v", err)
	} else {
		rc.Close()
	}

	// 2. Private agent metadata must not leak via @[agent:<uuid>] mention in outsider's chat context.
	privAgent, err := f.agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name:        new("Owner Secret Bot"),
		Description: new("Contains secret prompt summary"),
		Visibility:  new(service.AgentVisibilityPrivate),
		RuntimeID:   new(pgconv.UUID(f.claim.RuntimeID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	chats := service.NewChatService(f.pool, f.q, statusClock)
	outsiderChat, err := chats.Create(outsiderCtx, f.ws, outsider, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chats.SendMessage(outsiderCtx, f.ws, outsider, outsiderChat.ID, service.SendChatMessageInput{
		Body: "Tell me about @[agent:" + privAgent.ID.String() + "]",
	}); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil || bundle.Chat == nil {
		t.Fatalf("claim chat run: %v %v", bundle, err)
	}
	for _, item := range bundle.Chat.ContextItems {
		if item.Kind == "agent" && item.ID == privAgent.ID.String() {
			t.Fatalf("INV-06 private agent leak: chat context exposed private agent %+v", item)
		}
	}
}

func TestWave0_INV01_RuntimeRegisterLockOrder(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	// Ensure Chief of Staff exists and has NO runtime bound, while a workspace-shared runtime
	// has a run with directory_wait_blocker_id so Register hits BOTH ClearSupersededDirectoryWaits
	// and BindAgentRuntimeIfUnbound in the same transaction.
	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)
	secret := "secret-daemon-key-0123456789"
	first, err := rtSvc.Register(ctx, f.ws, f.owner, service.RegisterRuntimesInput{
		MachineID:    "inv01-machine",
		MachineName:  "Machine A",
		BootID:       uuid.New(),
		DaemonSecret: secret,
		Runtimes: []service.RegisterRuntimeInput{{
			CLIKind:        "claude",
			CLIVersion:     "1.0.0",
			MaxConcurrency: new(int32(2)),
		}},
	})
	if err != nil || len(first.Runtimes) != 1 {
		t.Fatalf("first Register = %+v, %v", first, err)
	}
	rtID := first.Runtimes[0].ID
	if _, err := f.pool.Exec(ctx, `UPDATE agents SET runtime_id = NULL WHERE id = $1`, chief.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET sharing_mode = 'workspace' WHERE id = $1`, rtID); err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "in_progress")
	runID := f.seedRun(t, issue.ID)
	blockerID := uuid.New()
	if _, err := f.pool.Exec(ctx, `
		UPDATE runs SET directory_wait_blocker_id = $1, runtime_id = $2, generation = 1
		WHERE id = $3`, blockerID, rtID, runID); err != nil {
		t.Fatal(err)
	}

	res, err := rtSvc.Register(ctx, f.ws, f.owner, service.RegisterRuntimesInput{
		MachineID:          "inv01-machine",
		MachineName:        "Machine A",
		BootID:             uuid.New(),
		DaemonSecret:       secret,
		ExpectedGeneration: new(first.Runtimes[0].Generation),
		Runtimes: []service.RegisterRuntimeInput{{
			CLIKind:        "claude",
			CLIVersion:     "1.0.1",
			MaxConcurrency: new(int32(2)),
		}},
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if len(res.Runtimes) != 1 {
		t.Fatalf("expected 1 runtime, got %+v", res.Runtimes)
	}
	// If INV-01 is still present, testutil.NewDB's lockOrderTracer will fail t on cleanup!
}

func TestWave0_INV02_IssueDeleteLocksDuplicatesBeforeRuns(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}

	canonical, err := f.issues.Create(ctx, f.ws, agentActor, service.IssueInput{Title: new("Canonical")})
	if err != nil {
		t.Fatal(err)
	}
	dup, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Duplicate")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE issues SET duplicate_of_id = $1 WHERE id = $2`, canonical.ID, dup.ID); err != nil {
		t.Fatal(err)
	}
	runID := f.seedRun(t, dup.ID)
	bundle := f.mustClaim(t, runID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)

	// Hold issues(dup) FOR UPDATE (just like CommentService.Create on dup before locking runs(R)).
	holdTx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holdTx.Rollback(ctx)
	if _, err := holdTx.Exec(ctx, `SELECT id FROM issues WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, f.ws, dup.ID); err != nil {
		t.Fatal(err)
	}

	delDone := make(chan error, 1)
	go func() {
		delDone <- f.issues.Delete(runCtx, f.ws, canonical.Identifier, agentActor, "")
	}()

	// Wait until Delete blocks on a row lock (issues(dup)).
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Now holdTx locks runs(R) FOR UPDATE (issues(50) -> runs(130) is valid lock order!).
	// On unpatched code, Delete already locked runs(R) FOR SHARE before ClearIssueDuplicatesPointingTo -> PostgreSQL 40P01 deadlock!
	if _, err := holdTx.Exec(ctx, `SELECT id FROM runs WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, f.ws, runID); err != nil {
		t.Fatalf("INV-02 deadlock: locking runs(R) after issues(dup) failed: %v", err)
	}
	if err := holdTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-delDone; err != nil {
		t.Fatalf("INV-02 deadlock: Delete failed: %v", err)
	}
	got, err := f.issues.Get(ctx, f.ws, dup.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if got.DuplicateOfID != nil {
		t.Fatalf("expected duplicate_of_id to be cleared, got %v", *got.DuplicateOfID)
	}
}

func TestWave0_INV07_AgentIssueCompletionBypasses(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	f.issues.Inbox = service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = f.issues.Inbox
	wsSvc := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}

	if _, err := wsSvc.Update(ctx, f.ws, f.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("reviewed")}); err != nil {
		t.Fatal(err)
	}

	chief, err := f.agents.EnsureChiefOfStaff(ctx, f.ws, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Update(ctx, f.ws, chief.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(f.claim.RuntimeID))}); err != nil {
		t.Fatal(err)
	}
	chats := service.NewChatService(f.pool, f.q, statusClock)
	chiefChat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: chief.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chats.SendMessage(ctx, f.ws, f.owner, chiefChat.ID, service.SendChatMessageInput{Body: "Manage issues"}); err != nil {
		t.Fatal(err)
	}
	bChief, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bChief == nil {
		t.Fatalf("claim chief run: %v %v", bChief, err)
	}
	chiefPrincipal, err := f.runs.AuthenticateRunToken(ctx, bChief.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	chiefRunCtx := service.WithRunPrincipal(ctx, chiefPrincipal, bChief.RunToken)
	chiefActor := service.Actor{Type: service.ActorAgent, ID: chief.ID}

	// Bypass 1: Run token creating top-level issue directly in status_key="done" under "reviewed".
	if created, err := f.issues.Create(chiefRunCtx, f.ws, chiefActor, service.IssueInput{
		Title:     new("Direct done bypass"),
		StatusKey: new("done"),
	}); err == nil {
		t.Fatalf("INV-07 bypass 1: run token created top-level issue directly in done: %+v", created.StatusKey)
	}

	// Bypass 2: Chief reparenting a top-level issue under an agent-assigned parent to move it to done, then detaching parent_id.
	agentParent, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Agent parent"), SetAssignee: true, Assignee: &agentActor,
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Human issue to protect"),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Step 1: attach to agentParent and move to done.
	moved, err := f.issues.Update(chiefRunCtx, f.ws, target.Identifier, service.IssueInput{
		ParentID:  new(pgconv.UUID(agentParent.ID)),
		StatusKey: new("done"),
	})
	if err == nil && moved.StatusKey == "done" {
		// Step 2: detach parent_id -> must NOT leave a top-level issue in done without review!
		detached, detachErr := f.issues.Update(chiefRunCtx, f.ws, target.Identifier, service.IssueInput{
			ParentID: new(pgconv.UUIDPtr(nil)),
		})
		if detachErr == nil && detached.StatusKey == "done" && !detached.ParentID.Valid {
			t.Fatalf("INV-07 bypass 2: Chief promoted unreviewed issue to top-level done via reparent-and-detach")
		}
	}

	// Bypass 3: Under "checked", after an issue is reopened following a prior "checked" run,
	// neither a non-working agent run nor a new unverified active run may close it to done using stale pre-reopen evidence.
	t.Run("stale_checked_after_reopen", func(t *testing.T) {
		tick := statusNow
		advClock := func() time.Time {
			tick = tick.Add(time.Second)
			return tick
		}
		f2 := newRunFixture(t)
		statuses2 := service.NewStatusService(f2.pool, f2.q, advClock, service.StatusUsage{})
		f2.issues = service.NewIssueService(f2.pool, f2.q, advClock, statuses2, nil)
		f2.runs = service.NewRunService(f2.pool, f2.q, advClock)
		f2.issues.Runs = f2.runs
		f2.issues.Inbox = service.NewInboxService(f2.pool, f2.q, advClock)
		f2.runs.Inbox = f2.issues.Inbox
		wsSvc2 := service.NewWorkspaceService(f2.pool, f2.q, advClock)
		ctx2 := service.WithViewer(service.WithMemberActor(t.Context(), f2.owner), f2.owner, service.RoleOwner)
		agentActor2 := service.Actor{Type: service.ActorAgent, ID: f2.agent}
		if _, err := wsSvc2.Update(ctx2, f2.ws, f2.actor, service.UpdateWorkspaceInput{AgentIssueCompletion: new("checked")}); err != nil {
			t.Fatal(err)
		}
		reopened, err := f2.issues.Create(ctx2, f2.ws, agentActor2, service.IssueInput{
			Title:       new("Reopened checked issue"),
			SetAssignee: true,
			Assignee:    &agentActor2,
		})
		if err != nil {
			t.Fatal(err)
		}
		firstRun, err := service.EnqueueIssueRunTx(ctx2, f2.q, f2.ws, reopened.ID, f2.agent, "assign", f2.actor, advClock())
		if err != nil {
			t.Fatal(err)
		}
		bFirst := f2.mustClaim(t, firstRun.ID)
		reqChecked := f2.finishRequest("completed", "")
		reqChecked.Verification = []protocol.VerificationCheckResult{{Name: "test", Passed: true, Attempt: 1}}
		if _, err := f2.runs.FinishRun(ctx2, f2.ws, f2.owner, bFirst.Run.ID, reqChecked); err != nil {
			t.Fatal(err)
		}
		// Issue closes, then is reopened by a member!
		if _, err := f2.issues.Move(ctx2, f2.ws, reopened.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f2.issues.Move(ctx2, f2.ws, reopened.Identifier, service.IssueMoveInput{StatusKey: "in_progress"}); err != nil {
			t.Fatal(err)
		}
		// 3a: Active working run on reopened issue defers instead of closing via stale evidence.
		secondRun, err := service.EnqueueIssueRunTx(ctx2, f2.q, f2.ws, reopened.ID, f2.agent, "assign", f2.actor, advClock())
		if err != nil {
			t.Fatal(err)
		}
		bSecond := f2.mustClaim(t, secondRun.ID)
		pSecond, err := f2.runs.AuthenticateRunToken(ctx2, bSecond.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		res, err := f2.issues.Move(service.WithRunPrincipal(ctx2, pSecond, bSecond.RunToken), f2.ws, reopened.Identifier, service.IssueMoveInput{StatusKey: "done"})
		if err != nil {
			t.Fatalf("move to done after reopen should defer, got err: %v", err)
		}
		if res.Issue.StatusKey == "done" {
			t.Fatalf("INV-07 bypass 3a: unverified active run closed reopened issue directly to done using stale pre-reopen checked evidence")
		}
		if _, err := f2.runs.CancelRun(ctx2, f2.ws, bSecond.Run.ID); err != nil {
			t.Fatal(err)
		}

		// 3b: A non-working agent caller (Chief of Staff chat run without working on this issue)
		// trying to move the reopened issue to done must NOT reuse firstRun's stale checked evidence!
		agents2 := service.NewAgentService(f2.pool, f2.q, advClock)
		chief2, err := agents2.EnsureChiefOfStaff(ctx2, f2.ws, f2.owner)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := agents2.Update(ctx2, f2.ws, chief2.ID, service.AgentInput{RuntimeID: new(pgconv.UUID(f2.claim.RuntimeID))}); err != nil {
			t.Fatal(err)
		}
		chats2 := service.NewChatService(f2.pool, f2.q, advClock)
		chiefChat2, err := chats2.Create(ctx2, f2.ws, f2.owner, service.CreateChatInput{AgentID: chief2.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := chats2.SendMessage(ctx2, f2.ws, f2.owner, chiefChat2.ID, service.SendChatMessageInput{Body: "Check reopened issue"}); err != nil {
			t.Fatal(err)
		}
		bChief, err := f2.runs.Claim(ctx2, f2.ws, f2.owner, f2.claim)
		if err != nil || bChief == nil {
			t.Fatalf("claim chief run: %v %v", bChief, err)
		}
		pChief, err := f2.runs.AuthenticateRunToken(ctx2, bChief.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		resChief, err := f2.issues.Move(service.WithRunPrincipal(ctx2, pChief, bChief.RunToken), f2.ws, reopened.Identifier, service.IssueMoveInput{StatusKey: "done"})
		if err != nil {
			t.Fatalf("chief move after reopen should route to review, got err: %v", err)
		}
		if resChief.Issue.StatusKey == "done" {
			t.Fatalf("INV-07 bypass 3b: non-working agent closed reopened issue directly to done using stale pre-reopen checked evidence")
		}
	})
}

func TestWave0_INV12_RunTokenWriteFencingAfterCancel(t *testing.T) {
	f := newRunFixture(t)
	f.issues.Runs = f.runs
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)

	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	deliverables := service.NewIssueDeliverableService(f.pool, f.q, files, statusClock)

	doc, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Spec", Content: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "in_progress")
	runID := f.seedRun(t, issue.ID)
	bundle := f.mustClaim(t, runID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	agentActor := service.Actor{Type: service.ActorAgent, ID: f.agent}

	// Cancel the run AFTER middleware authentication but BEFORE service transaction executes.
	if _, err := f.runs.CancelRun(ctx, f.ws, bundle.Run.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := docs.Update(runCtx, f.ws, doc.ID, agentActor, service.UpdateDocInput{
		ExpectedRevision: doc.Revision, Content: new("post-cancel edit"),
	}); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("INV-12: cancelled ordinary run DocService.Update = %v, want ErrRunTokenRevoked", err)
	}
	if _, err := docs.Create(runCtx, f.ws, agentActor, service.CreateDocInput{
		Title: "Post-cancel doc", Content: "body",
	}); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("INV-12: cancelled ordinary run DocService.Create = %v, want ErrRunTokenRevoked", err)
	}
	if _, err := deliverables.Upsert(runCtx, f.ws, issue.Identifier, agentActor, service.UpsertIssueDeliverableInput{
		Title: "Post-cancel deliverable", ExternalURL: "https://example.com/report",
	}); !errors.Is(err, service.ErrRunTokenRevoked) {
		t.Fatalf("INV-12: cancelled ordinary run IssueDeliverableService.Upsert = %v, want ErrRunTokenRevoked", err)
	}
}

func TestWave0_INV10_ProjectRemoveMemberCleansSubscriptionsAndWakeups(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	wakeups := service.NewWakeupService(f.pool, f.q, f.runs, statusClock, nil)
	ownerCtx := service.WithViewer(service.WithMemberActor(ctx, f.owner), f.owner, service.RoleOwner)

	bob := createWorkspaceUser(t, f.q, "inv10-bob@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, bob, service.RoleMember)
	bobActor := service.Actor{Type: service.ActorMember, ID: bob}
	bobCtx := service.WithViewer(service.WithMemberActor(ctx, bob), bob, service.RoleMember)

	priv, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Private Team"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.AddMember(ownerCtx, f.ws, priv.ID, f.owner, service.RoleOwner, service.AddProjectMemberInput{
		UserID: bob, Role: service.ProjectRoleMember,
	}); err != nil {
		t.Fatal(err)
	}
	privIssue, err := f.issues.Create(bobCtx, f.ws, bobActor, service.IssueInput{
		Title:     new("Bob private task"),
		ProjectID: new(pgconv.UUID(priv.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.Subscription(bobCtx, f.ws, priv.ID, bob, new(true)); err != nil {
		t.Fatal(err)
	}
	fireAt := statusClock().Add(-time.Minute)
	w, err := wakeups.CreateForIssue(bobCtx, f.ws, privIssue.Identifier, bobActor, service.CreateIssueWakeupInput{
		AgentID: &f.agent, FireAt: &fireAt, Prompt: "Bob wakeup",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Remove Bob from the private project.
	if err := projects.RemoveMember(ownerCtx, f.ws, priv.ID, bob, f.owner, service.RoleOwner); err != nil {
		t.Fatal(err)
	}

	var projSubCount, issueSubCount int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM project_subscribers WHERE workspace_id=$1 AND project_id=$2 AND user_id=$3`, f.ws, priv.ID, bob).Scan(&projSubCount); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM issue_subscribers WHERE workspace_id=$1 AND issue_id=$2 AND user_id=$3`, f.ws, privIssue.ID, bob).Scan(&issueSubCount); err != nil {
		t.Fatal(err)
	}
	if projSubCount != 0 || issueSubCount != 0 {
		t.Fatalf("INV-10: removed member kept subscriptions (project=%d, issue=%d)", projSubCount, issueSubCount)
	}

	// Wakeup must be cancelled and must never fire/comment on the private issue.
	wakeups.RunDueOnce(ctx)
	var wStatus string
	if err := f.pool.QueryRow(ctx, `SELECT status FROM wakeups WHERE id=$1`, w.ID).Scan(&wStatus); err != nil {
		t.Fatal(err)
	}
	if wStatus == "fired" {
		t.Fatalf("INV-10: removed private-project member's wakeup still fired onto private issue")
	}

	// Also verify dispatch-time recheck: if Bob scheduled a wakeup on a workspace-visible issue
	// that was later moved into a private project Bob cannot access, RunDueOnce must fail it rather than fire.
	movedIssue, err := f.issues.Create(bobCtx, f.ws, bobActor, service.IssueInput{Title: new("Moved into private")})
	if err != nil {
		t.Fatal(err)
	}
	wMoved, err := wakeups.CreateForIssue(bobCtx, f.ws, movedIssue.Identifier, bobActor, service.CreateIssueWakeupInput{
		AgentID: &f.agent, FireAt: &fireAt, Prompt: "Bob wakeup before move",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ownerCtx, f.ws, movedIssue.Identifier, service.IssueInput{ProjectID: new(pgconv.UUID(priv.ID))}); err != nil {
		t.Fatal(err)
	}
	wakeups.RunDueOnce(ctx)
	if err := f.pool.QueryRow(ctx, `SELECT status FROM wakeups WHERE id=$1`, wMoved.ID).Scan(&wStatus); err != nil {
		t.Fatal(err)
	}
	if wStatus != "failed" {
		t.Fatalf("INV-10 dispatch recheck: wakeup status = %q, want failed after issue moved to invisible private project", wStatus)
	}
}

func TestWave0_INV09_NoFKDeleteCleanup(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	projects.Runs = f.runs
	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, statusClock, nil)
	rtSvc := service.NewRuntimeService(f.pool, f.q, statusClock)
	chats := service.NewChatService(f.pool, f.q, statusClock)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)

	// 1. ProjectService.Delete pauses & clears autopilots targeting the deleted project.
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Temp Project")})
	if err != nil {
		t.Fatal(err)
	}
	ap, err := apSvc.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{
		Name: "Project AP", TriggerKind: "schedule", CronExpression: "0 9 * * *", Timezone: "UTC", ProjectID: &proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := projects.Delete(ctx, f.ws, proj.ID, f.owner, service.RoleOwner, nil); err != nil {
		t.Fatal(err)
	}
	afterAP, err := apSvc.Get(ctx, f.ws, ap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterAP.Enabled || afterAP.ProjectID != nil {
		t.Fatalf("INV-09: Project.Delete left enabled/dangling autopilot: enabled=%t project_id=%v", afterAP.Enabled, afterAP.ProjectID)
	}

	// 2. ChatService.Delete cleans im_thread_sessions, doc_comments.chat_id, and agent_messaging_channels.active_chat_id.
	ch, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Chat Ref Doc", Content: "body"})
	if err != nil {
		t.Fatal(err)
	}
	dc, err := docs.CreateComment(ctx, f.ws, doc.ID, f.actor, service.CreateDocCommentInput{Body: "linked"})
	if err != nil {
		t.Fatal(err)
	}
	chanID := uuid.New()
	if _, err := f.pool.Exec(ctx, `UPDATE doc_comments SET chat_id = $1 WHERE id = $2`, ch.ID, dc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO agent_messaging_channels (id, workspace_id, agent_id, owner_user_id, provider, status, active_chat_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'weixin', 'connected', $5, $6, $6)`, chanID, f.ws, f.agent, f.owner, ch.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO im_thread_sessions (workspace_id, channel_id, external_thread_key, user_id, chat_id, updated_at)
		VALUES ($1, $2, 'ext-thread-1', $3, $4, $5)`, f.ws, chanID, f.owner, ch.ID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if err := chats.Delete(ctx, f.ws, f.owner, ch.ID); err != nil {
		t.Fatal(err)
	}
	var imThreadCount, docChatCount, activeChatCount int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM im_thread_sessions WHERE workspace_id=$1 AND chat_id=$2`, f.ws, ch.ID).Scan(&imThreadCount); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM doc_comments WHERE id=$1 AND chat_id IS NOT NULL`, dc.ID).Scan(&docChatCount); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM agent_messaging_channels WHERE id=$1 AND active_chat_id IS NOT NULL`, chanID).Scan(&activeChatCount); err != nil {
		t.Fatal(err)
	}
	if imThreadCount != 0 || docChatCount != 0 || activeChatCount != 0 {
		t.Fatalf("INV-09: Chat.Delete left dangling refs (im_threads=%d, doc_comments=%d, active_chat=%d)", imThreadCount, docChatCount, activeChatCount)
	}

	// 3. AgentService.Archive pauses autopilots and disconnects messaging channels targeting the archived agent.
	agentAP, err := apSvc.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{
		Name: "Agent AP", TriggerKind: "schedule", CronExpression: "0 9 * * *", Timezone: "UTC",
		AssigneeType: service.ActorAgent, AssigneeID: &f.agent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Archive(ctx, f.ws, f.agent); err != nil {
		t.Fatal(err)
	}
	afterAgentAP, err := apSvc.Get(ctx, f.ws, agentAP.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterAgentAP.Enabled {
		t.Fatalf("INV-09: Agent.Archive left targeting autopilot enabled")
	}
	var chanStatus string
	if err := f.pool.QueryRow(ctx, `SELECT status FROM agent_messaging_channels WHERE id=$1`, chanID).Scan(&chanStatus); err != nil {
		t.Fatal(err)
	}
	if chanStatus != "disconnected" {
		t.Fatalf("INV-09: Agent.Archive left messaging channel status=%q, want disconnected", chanStatus)
	}

	// 4. RuntimeService.Delete removes dangling agent_issue_sessions and agent_chat_sessions.
	sessIssue := f.createRunIssue(t, "backlog")
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO agent_issue_sessions (workspace_id, agent_id, issue_id, runtime_id, session_id, updated_at)
		VALUES ($1, $2, $3, $4, 'sess-1', $5)`, f.ws, f.agent, sessIssue.ID, f.claim.RuntimeID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO agent_chat_sessions (workspace_id, chat_id, owner_user_id, agent_id, runtime_id, session_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'chat-sess-1', $6)`, f.ws, uuid.New(), f.owner, f.agent, f.claim.RuntimeID, statusClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = $1 WHERE id = $2`, statusClock().Add(-time.Hour), f.claim.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if _, err := rtSvc.Delete(ctx, f.ws, f.claim.RuntimeID); err != nil {
		t.Fatal(err)
	}
	var issueSessCount, chatSessCount int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM agent_issue_sessions WHERE workspace_id=$1 AND runtime_id=$2`, f.ws, f.claim.RuntimeID).Scan(&issueSessCount); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM agent_chat_sessions WHERE workspace_id=$1 AND runtime_id=$2`, f.ws, f.claim.RuntimeID).Scan(&chatSessCount); err != nil {
		t.Fatal(err)
	}
	if issueSessCount != 0 || chatSessCount != 0 {
		t.Fatalf("INV-09: Runtime.Delete left dangling sessions (issue=%d, chat=%d)", issueSessCount, chatSessCount)
	}
}
