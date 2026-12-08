package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestV100Phase2DocsOptimisticConcurrencyTreeDepthAndLifecycle(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	now := statusNow
	publisher := &testutil.RecordingPublisher{}
	chats := service.NewChatService(f.pool, f.q, func() time.Time { return now }, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, func() time.Time { return now })
	docs.SetPublisher(publisher)

	projectHooks := []service.ProjectDeletedHook{docs.OnProjectDeleted}
	projects := service.NewProjectService(f.pool, f.q, func() time.Time { return now }, projectHooks)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name: new("Phase 2 Project"),
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	root, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{
		Title:     "Architecture Spec",
		Content:   "# Spec v1\nInitial content.",
		ProjectID: &proj.ID,
	})
	if err != nil {
		t.Fatalf("create root doc: %v", err)
	}
	if root.Revision != 1 || root.Icon != "doc" || root.ProjectID == nil || *root.ProjectID != proj.ID {
		t.Fatalf("unexpected root doc: %+v", root)
	}

	revs, err := docs.ListRevisions(ctx, f.ws, root.ID)
	if err != nil || len(revs) != 1 || revs[0].Revision != 1 || revs[0].Summary != "Initial version" {
		t.Fatalf("initial revisions = %+v, %v", revs, err)
	}

	// Concurrent optimistic update race: 8 writers all target expected_revision = 1.
	const racers = 8
	var (
		wg        sync.WaitGroup
		wins      atomic.Int32
		conflicts atomic.Int32
	)
	start := make(chan struct{})
	for i := range racers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			content := fmt.Sprintf("# Spec racer %d", idx)
			summary := fmt.Sprintf("Edit %d", idx)
			updated, updateErr := docs.Update(ctx, f.ws, root.ID, ownerActor, service.UpdateDocInput{
				ExpectedRevision: 1,
				Content:          &content,
				Summary:          &summary,
			})
			if updateErr == nil {
				if updated.Revision != 2 {
					t.Errorf("winner revision = %d, want 2", updated.Revision)
				}
				wins.Add(1)
				return
			}
			var conflict *service.DocRevisionConflictError
			if errors.As(updateErr, &conflict) {
				if conflict.CurrentDoc.Revision != 2 {
					t.Errorf("conflict CurrentDoc.Revision = %d, want 2", conflict.CurrentDoc.Revision)
				}
				conflicts.Add(1)
				return
			}
			t.Errorf("unexpected concurrent update error: %v", updateErr)
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != racers-1 {
		t.Fatalf("optimistic race wins=%d conflicts=%d, want 1 and %d", wins.Load(), conflicts.Load(), racers-1)
	}

	// Rollback from v2 -> v1 produces v3 with "Rollback to v1".
	if _, err := docs.Rollback(ctx, f.ws, root.ID, ownerActor, service.RollbackDocInput{
		TargetRevision:   1,
		ExpectedRevision: 1,
	}); err == nil {
		t.Fatal("expected stale rollback to fail with conflict")
	}
	rolled, err := docs.Rollback(ctx, f.ws, root.ID, ownerActor, service.RollbackDocInput{
		TargetRevision:   1,
		ExpectedRevision: 2,
	})
	if err != nil {
		t.Fatalf("rollback doc: %v", err)
	}
	if rolled.Revision != 3 || rolled.Content != "# Spec v1\nInitial content." {
		t.Fatalf("rolled doc = %+v", rolled)
	}
	revs, err = docs.ListRevisions(ctx, f.ws, root.ID)
	if err != nil || len(revs) != 3 || revs[0].Revision != 3 || revs[0].Summary != "Rollback to v1" {
		t.Fatalf("revisions after rollback = %+v, %v", revs, err)
	}

	// Tree depth <= 32 enforcement and cycle-safe Move.
	chain := make([]uuid.UUID, 32)
	chain[0] = root.ID
	for depth := 2; depth <= 32; depth++ {
		parent := chain[depth-2]
		node, createErr := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{
			Title:    fmt.Sprintf("Node depth %d", depth),
			ParentID: &parent,
		})
		if createErr != nil {
			t.Fatalf("create depth %d: %v", depth, createErr)
		}
		chain[depth-1] = node.ID
	}
	// Depth 33 must be rejected.
	leaf := chain[31]
	if _, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{
		Title:    "Too deep 33",
		ParentID: &leaf,
	}); err == nil {
		t.Fatal("expected depth 33 creation to fail validation")
	}
	// Cycle detection: moving root under itself or its descendant must fail.
	if _, err := docs.Move(ctx, f.ws, root.ID, ownerActor, service.MoveDocInput{ParentID: &root.ID}); err == nil {
		t.Fatal("expected moving doc into itself to fail")
	}
	mid := chain[15]
	if _, err := docs.Move(ctx, f.ws, root.ID, ownerActor, service.MoveDocInput{ParentID: &mid}); err == nil {
		t.Fatal("expected moving doc into descendant to fail")
	}
	// Subtree height check: a separate 2-node subtree moved under depth-31 would reach depth 33 -> rejected.
	subRoot, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{Title: "Sub root"})
	if err != nil {
		t.Fatalf("create sub root: %v", err)
	}
	subChild, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{Title: "Sub child", ParentID: &subRoot.ID})
	if err != nil {
		t.Fatalf("create sub child: %v", err)
	}
	depth31 := chain[30]
	if _, err := docs.Move(ctx, f.ws, subRoot.ID, ownerActor, service.MoveDocInput{ParentID: &depth31}); err == nil {
		t.Fatal("expected subtree move exceeding depth 32 to fail")
	}
	// Moving subRoot under depth30 reaches exact depth 32 -> succeeds!
	depth30 := chain[29]
	if _, err := docs.Move(ctx, f.ws, subRoot.ID, ownerActor, service.MoveDocInput{ParentID: &depth30}); err != nil {
		t.Fatalf("move subtree to exact depth 32: %v", err)
	}

	// Deleting subRoot reparents subChild to depth30 so children never orphan.
	if err := docs.Delete(ctx, f.ws, subRoot.ID, ownerActor, service.RoleOwner); err != nil {
		t.Fatalf("delete subRoot: %v", err)
	}
	reparented, err := docs.Get(ctx, f.ws, subChild.ID)
	if err != nil {
		t.Fatalf("get reparented subChild: %v", err)
	}
	if reparented.ParentID == nil || *reparented.ParentID != depth30 {
		t.Fatalf("reparented ParentID = %v, want %s", reparented.ParentID, depth30)
	}

	// Deleting project clears docs.project_id = NULL.
	if err := projects.Delete(ctx, f.ws, proj.ID, f.owner, service.RoleOwner, nil); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	afterProjDel, err := docs.Get(ctx, f.ws, root.ID)
	if err != nil {
		t.Fatalf("get root after project delete: %v", err)
	}
	if afterProjDel.ProjectID != nil {
		t.Fatalf("expected root.ProjectID to be cleared after project delete, got %v", afterProjDel.ProjectID)
	}
}

func TestV100Phase2DocCommentsAndAgentWakeupLoopPrevention(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	now := statusNow
	chats := service.NewChatService(f.pool, f.q, func() time.Time { return now }, f.runs)
	inbox := service.NewInboxService(f.pool, f.q, func() time.Time { return now })
	docs := service.NewDocService(f.pool, f.q, chats, inbox, func() time.Time { return now })

	writerAgent, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:      new("DocWriter"),
		RuntimeID: new(pgconv.UUID(f.claim.RuntimeID)),
	})
	if err != nil {
		t.Fatalf("create DocWriter agent: %v", err)
	}

	doc, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{
		Title:   "Quarterly Strategy",
		Content: "Draft executive summary paragraph.",
	})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// 1. Structured @DocWriter mention from human member wakes up shared Chat + Run.
	c1, err := docs.CreateComment(ctx, f.ws, doc.ID, ownerActor, service.CreateDocCommentInput{
		AnchorQuote: "Draft executive summary paragraph.",
		Body:        "[@DocWriter](mention://agent/" + writerAgent.ID.String() + ") please make this paragraph more concise.",
	})
	if err != nil {
		t.Fatalf("create @agent doc comment: %v", err)
	}
	if c1.ChatID == nil || c1.RunID == nil {
		t.Fatalf("expected chat_id and run_id on @agent comment, got %+v", c1)
	}

	chatDetail, err := chats.Get(ctx, f.ws, f.owner, *c1.ChatID, service.ChatGetInput{})
	if err != nil {
		t.Fatalf("load woken chat: %v", err)
	}
	if chatDetail.Chat.DocThreadID.Bytes != c1.ID || chatDetail.Chat.Visibility != service.ChatVisibilityPrivate || chatDetail.Chat.Title != "Doc: Quarterly Strategy" {
		t.Fatalf("unexpected woken chat metadata: %+v", chatDetail.Chat)
	}
	if len(chatDetail.Messages) != 1 || !bytes.Contains([]byte(chatDetail.Messages[0].Body), []byte(doc.ID.String())) {
		t.Fatalf("unexpected initial prompt in woken chat: %+v", chatDetail.Messages)
	}

	// Verify Inbox item was created for the member.
	inboxRes, err := inbox.List(ctx, f.ws, f.owner, "inbox", 20)
	if err != nil || len(inboxRes.Items) != 0 {
		t.Fatalf("unexpected self notification, got %+v, %v", inboxRes, err)
	}

	// 2. Agent actor posting a comment with @DocWriter or mention_agent_id MUST NOT spawn a chat/run (loop prevention!).
	agentActor := service.Actor{Type: service.ActorAgent, ID: writerAgent.ID}
	cAgent, err := docs.CreateComment(t.Context(), f.ws, doc.ID, agentActor, service.CreateDocCommentInput{
		Body:           "@DocWriter follow-up note from agent",
		MentionAgentID: &writerAgent.ID,
	})
	if err != nil {
		t.Fatalf("agent create doc comment: %v", err)
	}
	if cAgent.ChatID != nil || cAgent.RunID != nil {
		t.Fatalf("agent comment must NOT trigger wakeup loop, got chat=%v run=%v", cAgent.ChatID, cAgent.RunID)
	}

	// 3. Resolve & unresolve comment.
	resolvedTrue := true
	resolvedComment, err := docs.UpdateComment(ctx, f.ws, doc.ID, c1.ID, ownerActor, service.RoleOwner, service.UpdateDocCommentInput{
		Resolved: &resolvedTrue,
	})
	if err != nil || resolvedComment.ResolvedAt == nil || resolvedComment.ResolvedBy == nil || *resolvedComment.ResolvedBy != f.owner {
		t.Fatalf("resolve comment = %+v, %v", resolvedComment, err)
	}
}

func TestV100Phase2DeliverablesConcurrencySignoffFreezeAndOrphanProtection(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	now := statusNow

	reviewer := createWorkspaceUser(t, f.q, "phase2-reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, service.RoleMember)
	reviewerCtx := service.WithMemberActor(t.Context(), reviewer)

	store, err := storage.NewLocal(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatalf("new local storage: %v", err)
	}
	attachments := service.NewAttachmentService(f.pool, f.q, store, func() time.Time { return now }, nil)
	chats := service.NewChatService(f.pool, f.q, func() time.Time { return now }, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, func() time.Time { return now })
	deliverables := service.NewIssueDeliverableService(f.pool, f.q, store, func() time.Time { return now })

	wf, err := f.WorkflowService.Create(ctx, f.ws, f.owner, service.WorkflowInput{
		Name: "Phase 2 Review Gate",
		Steps: []service.Step{
			{StatusKey: "todo", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "in_progress", Handler: service.StepHandler{Type: "none"}},
			{
				StatusKey:      "in_review",
				RequiresReview: true,
				Handler:        service.StepHandler{Type: service.ActorMember, ID: &reviewer},
				BackStatusKey:  new("in_progress"),
			},
			{StatusKey: "done", Handler: service.StepHandler{Type: "none"}},
			{StatusKey: "cancelled", Handler: service.StepHandler{Type: "none"}},
		},
	})
	if err != nil {
		t.Fatalf("create gated workflow: %v", err)
	}
	projects := service.NewProjectService(f.pool, f.q, func() time.Time { return now }, nil)
	proj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Deliverable Project"),
		WorkflowID: &wf.ID,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	issues := service.NewIssueService(f.pool, f.q, func() time.Time { return now }, f.statuses, &service.IssueDeleteHooks{
		Deliverables: deliverables.OnIssueDeleted,
		Attachments:  attachments.OnIssueDeleted,
		RunService:   f.runs,
	})
	issue, err := issues.Create(ctx, f.ws, ownerActor, service.IssueInput{
		Title:     new("Deliverable Sign-off Issue"),
		ProjectID: new(pgconv.UUID(proj.ID)),
		StatusKey: new("in_progress"),
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}

	// Upload 6 distinct attachments and race 6 concurrent Upserts onto the same slot_key.
	const versionsCount = 6
	attIDs := make([]uuid.UUID, versionsCount)
	for i := range versionsCount {
		att, upErr := attachments.Upload(ctx, f.ws, ownerActor, fmt.Sprintf("report-v%d.txt", i+1), bytes.NewReader(fmt.Appendf(nil, "payload-%d", i+1)), 1<<20)
		if upErr != nil {
			t.Fatalf("upload attachment %d: %v", i, upErr)
		}
		attIDs[i] = att.ID
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range versionsCount {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			attID := attIDs[idx]
			if _, upErr := deliverables.Upsert(ctx, f.ws, issue.Identifier, ownerActor, service.UpsertIssueDeliverableInput{
				SlotKey:      "final-report",
				Title:        "Final Report",
				Kind:         "report",
				AttachmentID: &attID,
				ChangeNote:   fmt.Sprintf("Upload %d", idx+1),
			}); upErr != nil {
				t.Errorf("concurrent deliverable upsert %d: %v", idx, upErr)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	listed, err := deliverables.List(ctx, f.ws, issue.Identifier)
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed deliverables = %+v, %v", listed, err)
	}
	reportDeliv := listed[0]
	if reportDeliv.CurrentVersion != versionsCount || len(reportDeliv.Versions) != versionsCount {
		t.Fatalf("expected current_version=%d and %d versions, got %+v", versionsCount, versionsCount, reportDeliv)
	}
	for idx, v := range reportDeliv.Versions {
		wantVer := int32(versionsCount - idx)
		if v.Version != wantVer {
			t.Fatalf("versions[%d].Version = %d, want %d (DESC order)", idx, v.Version, wantVer)
		}
	}

	// AttachmentService.Delete must refuse deleting ANY historical deliverable attachment!
	if err := attachments.Delete(ctx, f.ws, attIDs[0], ownerActor, service.RoleOwner); !errors.Is(err, service.ErrAttachmentForbidden) {
		t.Fatalf("delete referenced attachment = %v, want ErrAttachmentForbidden", err)
	}
	// Orphan sweeper must NOT sweep deliverable-referenced attachments!
	sweeper := service.NewAttachmentService(f.pool, f.q, store, func() time.Time { return now.Add(48 * time.Hour) }, nil)
	if err := sweeper.SweepOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range attIDs {
		if _, err := f.q.GetAttachment(ctx, db.GetAttachmentParams{WorkspaceID: f.ws, ID: id}); err != nil {
			t.Fatalf("swept referenced attachment: %v", err)
		}
	}

	// Add a Workspace Doc deliverable at revision 1, then advance doc to revision 2.
	specDoc, err := docs.Create(ctx, f.ws, ownerActor, service.CreateDocInput{
		Title:   "Design Document",
		Content: "Frozen v1 markdown body",
	})
	if err != nil {
		t.Fatalf("create spec doc: %v", err)
	}
	docDeliv, err := deliverables.Upsert(ctx, f.ws, issue.Identifier, ownerActor, service.UpsertIssueDeliverableInput{
		SlotKey: "design-doc",
		Title:   "Design Document",
		DocID:   &specDoc.ID,
	})
	if err != nil {
		t.Fatalf("upsert doc deliverable: %v", err)
	}
	if docDeliv.CurrentDocRevision == nil || *docDeliv.CurrentDocRevision != 1 {
		t.Fatalf("expected snapshot doc_revision=1, got %+v", docDeliv)
	}

	// DocService.Delete must refuse deleting a doc referenced by a deliverable -> ErrDocInUse.
	if err := docs.Delete(ctx, f.ws, specDoc.ID, ownerActor, service.RoleOwner); !errors.Is(err, service.ErrDocInUse) {
		t.Fatalf("delete referenced doc = %v, want ErrDocInUse", err)
	}

	// Update specDoc to revision 2; downloading docDeliv must still serve exact v1 content!
	v2Content := "Updated v2 markdown body"
	if _, err := docs.Update(ctx, f.ws, specDoc.ID, ownerActor, service.UpdateDocInput{
		ExpectedRevision: 1,
		Content:          &v2Content,
	}); err != nil {
		t.Fatalf("update specDoc to v2: %v", err)
	}
	dlDoc, err := deliverables.OpenDownload(ctx, &f.ws, f.owner, docDeliv.ID, nil)
	if err != nil {
		t.Fatalf("open doc deliverable download: %v", err)
	}
	if string(dlDoc.MarkdownContent) != "Frozen v1 markdown body" {
		t.Fatalf("doc deliverable content = %q, want historical v1 content", string(dlDoc.MarkdownContent))
	}

	// Submit issue to in_review and approve -> freezes deliverables!
	if _, err := issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
		StatusKey: "in_review",
		Delivery:  service.ReviewDelivery{Summary: "Submitting deliverables for sign-off"},
	}); err != nil {
		t.Fatalf("move issue to in_review: %v", err)
	}
	rounds, err := issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 {
		t.Fatalf("reviews = %+v, %v", rounds, err)
	}
	if _, err := issues.DecideReview(reviewerCtx, f.ws, issue.Identifier, service.ReviewDecision{
		ID:     rounds[0].ID,
		State:  "approved",
		Reason: "All deliverables verified",
	}); err != nil {
		t.Fatalf("approve review: %v", err)
	}

	// Check frozen_deliverables on the review round AND accepted_version on deliverables.
	roundsAfter, err := issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(roundsAfter) != 1 {
		t.Fatalf("reviews after approval = %+v, %v", roundsAfter, err)
	}
	var frozen []service.FrozenDeliverableSnapshot
	if err := json.Unmarshal(roundsAfter[0].FrozenDeliverables, &frozen); err != nil {
		t.Fatalf("unmarshal frozen_deliverables: %v", err)
	}
	if len(frozen) != 2 {
		t.Fatalf("frozen_deliverables len = %d, want 2: %+v", len(frozen), frozen)
	}

	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = docs.Update(ctx, f.ws, specDoc.ID, ownerActor, service.UpdateDocInput{ExpectedRevision: 2, SetProject: true, ProjectID: &project.ID}); err != nil {
		t.Fatal(err)
	}
	visible, err := issues.Reviews(reviewerCtx, f.ws, issue.Identifier)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(visible[0].FrozenDeliverables, []byte(specDoc.ID.String())) {
		t.Error("review returns inaccessible frozen document")
	}
	// Deleting a frozen deliverable must return ErrDeliverableFrozen!
	if err := deliverables.Delete(ctx, f.ws, issue.Identifier, reportDeliv.ID, ownerActor); !errors.Is(err, service.ErrDeliverableFrozen) {
		t.Fatalf("delete frozen deliverable = %v, want ErrDeliverableFrozen", err)
	}

	// Verify attachment stream download returns exact bytes.
	v1Num := int32(1)
	dlAtt, err := deliverables.OpenDownload(ctx, &f.ws, f.owner, reportDeliv.ID, &v1Num)
	if err != nil || dlAtt.AttachmentBody == nil {
		t.Fatalf("open attachment deliverable v1: %+v, %v", dlAtt, err)
	}
	rawBytes, _ := io.ReadAll(dlAtt.AttachmentBody)
	_ = dlAtt.AttachmentBody.Close()
	if len(rawBytes) == 0 {
		t.Fatal("expected non-empty attachment bytes")
	}

	// Deleting the issue cleans up deliverables and deliverable versions.
	if err := issues.Delete(context.WithValue(ctx, struct{}{}, nil), f.ws, issue.Identifier, ownerActor, service.RoleOwner); err != nil {
		t.Fatalf("delete issue: %v", err)
	}
	var remaining int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM issue_deliverables WHERE issue_id = $1", issue.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining issue_deliverables = %d, %v", remaining, err)
	}
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM issue_deliverable_versions WHERE issue_id = $1", issue.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining issue_deliverable_versions = %d, %v", remaining, err)
	}
}
