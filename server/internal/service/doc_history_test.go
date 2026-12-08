package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"testing"
	"time"
)

// seedActiveDocRunCtx persists a real active run and run_token matching p so
// document writes pass run-token fencing (INV-12).
func seedActiveDocRunCtx(t *testing.T, pool *pgxpool.Pool, ctx context.Context, p service.RunPrincipal) context.Context {
	t.Helper()
	if p.RunID == uuid.Nil {
		p.RunID = uuid.New()
	}
	var dbIssueID, dbChatID, dbChatTurnSeq any
	dbScope := "issue"
	triggerKind := "assign"
	if p.ChatID != uuid.Nil {
		dbScope = "chat"
		triggerKind = "chat"
		dbChatID = p.ChatID
		dbChatTurnSeq = int64(1)
	} else {
		issueID := p.IssueID
		if issueID == uuid.Nil {
			issueID = uuid.New()
		}
		dbIssueID = issueID
	}
	triggerID := p.TriggerUserID
	if triggerID == uuid.Nil {
		triggerID = uuid.New()
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO agents (id, workspace_id, name, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		ON CONFLICT (id) DO NOTHING`,
		p.AgentID, p.WorkspaceID, "Synthetic Doc Agent "+p.AgentID.String()[:8], triggerID, statusNow,
	); err != nil {
		t.Fatalf("seed synthetic doc agent: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO runs (
			id, workspace_id, issue_id, chat_id, chat_turn_seq, agent_id, trigger_kind,
			triggered_by_type, triggered_by_id, status, attempt, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'member', $8, 'running', 1, $9, $9)
		ON CONFLICT (id) DO UPDATE SET status = 'running', updated_at = EXCLUDED.updated_at`,
		p.RunID, p.WorkspaceID, dbIssueID, dbChatID, dbChatTurnSeq, p.AgentID, triggerKind, triggerID, statusNow,
	); err != nil {
		t.Fatalf("seed active doc run: %v", err)
	}
	rawToken := "baton_run_test_" + uuid.NewString()
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(sum[:])
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO run_tokens (
			workspace_id, run_id, agent_id, issue_id, chat_id, scope, token_hash, expires_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		p.WorkspaceID, p.RunID, p.AgentID, dbIssueID, dbChatID, dbScope, tokenHash,
		statusNow.Add(365*24*time.Hour), statusNow,
	); err != nil {
		t.Fatalf("seed active doc run token: %v", err)
	}
	return service.WithRunPrincipal(ctx, p, rawToken)
}

func TestDocumentEditsHistoryAndBlockAuthors(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	agent := service.Actor{Type: service.ActorAgent, ID: uuid.New()}
	runID := uuid.New()
	run := seedActiveDocRunCtx(t, f.pool, ctx, service.RunPrincipal{WorkspaceID: f.ws, AgentID: agent.ID, RunID: runID, TriggerUserID: f.owner})
	now := statusNow
	docs := service.NewDocService(f.pool, f.q, nil, nil, func() time.Time { return now })
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Draft", Content: "a\n\nb b\n\nc"})
	if err != nil {
		t.Fatal(err)
	}
	save := func(base int32, body string) service.DocDetail {
		t.Helper()
		v, e := docs.Update(ctx, f.ws, d.ID, owner, service.UpdateDocInput{ExpectedRevision: base, Content: &body})
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	save(1, "A\n\nb b\n\nc")
	v := save(1, "a\n\nb b\n\nC")
	if v.Content != "A\n\nb b\n\nC" {
		t.Fatal(v)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, owner, service.UpdateDocInput{ExpectedRevision: 1, Content: new("other\n\nb b\n\nc")})
	var conflict *service.DocRevisionConflictError
	if !errors.As(err, &conflict) || conflict.CurrentDoc.Revision != 3 || conflict.Code != "doc_merge_conflict" {
		t.Fatal(err)
	}
	edit := func(old, next string, all bool) (service.DocDetail, error) {
		return docs.Edit(run, f.ws, d.ID, agent, service.EditDocInput{Old: old, New: next, ReplaceAll: all})
	}
	for old, reason := range map[string]string{"missing": "not_found", "b": "ambiguous"} {
		_, err := edit(old, "x", false)
		if !errors.As(err, &conflict) || conflict.Reason != reason || conflict.CurrentDoc.Revision != 3 {
			t.Fatal(err)
		}
	}
	v, err = edit("A", "A", false)
	if err != nil || v.Revision != 3 {
		t.Fatal(v, err)
	}
	v, err = edit("b", "B", true)
	if err != nil || v.Content != "A\n\nB B\n\nC" || v.BlockAuthors[1].ID != agent.ID || v.BlockAuthors[0].ID != owner.ID {
		t.Fatal(v, err)
	}
	v = save(4, "B B\n\nA\n\nC")
	if v.BlockAuthors[0].ID != owner.ID {
		t.Fatal(v)
	}
	v, err = docs.Rollback(ctx, f.ws, d.ID, owner, service.RollbackDocInput{TargetRevision: 4, ExpectedRevision: 5})
	if err != nil || v.BlockAuthors[1].ID != agent.ID {
		t.Fatal(v, err)
	}
	history, err := docs.ListRevisions(ctx, f.ws, d.ID)
	if err != nil || len(history) != 5 || history[2].RunID == nil || *history[2].RunID != runID {
		t.Fatal(history, err)
	}
	now = now.Add(25 * time.Hour)
	save(6, "later")
	if _, err = docs.Revision(ctx, f.ws, d.ID, 2); err != nil {
		t.Fatal("first revision of group was pruned", err)
	}
}

func TestBlockAuthorSurvivesChangeToTheBlankLinesAfterIt(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	owner := service.Actor{Type: service.ActorMember, ID: f.owner}
	agent := service.Actor{Type: service.ActorAgent, ID: uuid.New()}
	run := seedActiveDocRunCtx(t, f.pool, ctx, service.RunPrincipal{WorkspaceID: f.ws, AgentID: agent.ID, RunID: uuid.New(), TriggerUserID: f.owner})
	docs := service.NewDocService(f.pool, f.q, nil, nil, func() time.Time { return statusNow })
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Draft", Content: "first\n\nlast"})
	if err != nil {
		t.Fatal(err)
	}
	writerOf := func(v service.DocDetail, text string) uuid.UUID {
		t.Helper()
		at := strings.Index(v.Content, text)
		for _, a := range v.BlockAuthors {
			if a.Start <= at && at < a.End {
				return a.ID
			}
		}
		t.Fatalf("%q has no author in %+v", text, v.BlockAuthors)
		return uuid.Nil
	}
	// Appending a paragraph puts a blank line after the paragraph that used to be last.
	v, err := docs.Edit(run, f.ws, d.ID, agent, service.EditDocInput{Old: "last", New: "last\n\nadded"})
	if err != nil {
		t.Fatal(err)
	}
	if writerOf(v, "first") != owner.ID || writerOf(v, "last") != owner.ID || writerOf(v, "added") != agent.ID {
		t.Fatalf("after append: %+v", v.BlockAuthors)
	}
	// Removing it again takes that blank line away.
	v, err = docs.Edit(run, f.ws, d.ID, agent, service.EditDocInput{Old: "\n\nadded", New: "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Content != "first\n\nlast\n" || writerOf(v, "first") != owner.ID || writerOf(v, "last") != owner.ID {
		t.Fatalf("after removal: %q %+v", v.Content, v.BlockAuthors)
	}
}

func TestDocHistoryBackfillAndPinRetention(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	owner := service.Actor{Type: "member", ID: f.owner}
	writer := service.Actor{Type: "member", ID: uuid.New()}
	now := statusNow
	docs := service.NewDocService(f.pool, f.q, nil, nil, func() time.Time { return now })
	d, err := docs.Create(ctx, f.ws, owner, service.CreateDocInput{Title: "Retained", Content: "first\n\nsecond"})
	if err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"first\n\nchanged", "first\n\nfinal"} {
		d, err = docs.Update(ctx, f.ws, d.ID, writer, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: &content})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.pool.Exec(ctx, "UPDATE doc_revisions SET block_authors=NULL, group_revision=0 WHERE workspace_id=$1 AND doc_id=$2", f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.BackfillDocHistory(ctx, f.pool); err != nil {
		t.Fatal(err)
	}
	d, err = docs.Get(ctx, f.ws, d.ID)
	if err != nil || d.BlockAuthors[0].ID != owner.ID || d.BlockAuthors[1].ID != writer.ID {
		t.Fatal(d, err)
	}
	_, err = f.pool.Exec(ctx, "INSERT INTO issue_deliverable_versions(workspace_id,deliverable_id,issue_id,version,doc_id,doc_revision,author_type,author_id,created_at) VALUES($1,$2,$3,1,$4,2,'member',$5,$6)", f.ws, uuid.New(), uuid.New(), d.ID, f.owner, now)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	_, err = docs.Update(ctx, f.ws, d.ID, owner, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new("latest"), Summary: new("Published")})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := docs.Revision(ctx, f.ws, d.ID, 2)
	if err != nil || pinned.Content != "first\n\nchanged" {
		t.Fatal(pinned, err)
	}
}

func TestDocHistoryRunSources(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	docs := service.NewDocService(f.pool, f.q, chats, nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Sources", Content: "quote"})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := docs.CreateComment(ctx, f.ws, d.ID, f.actor, service.CreateDocCommentInput{Body: "Review", MentionAgentID: &f.agent, AnchorQuote: "quote"})
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "backlog")
	for _, src := range []struct {
		kind  string
		id    uuid.UUID
		label string
	}{{"chat", chat.ID, ""}, {"discussion", *comment.ChatID, "quote"}, {"issue", issue.ID, issue.Identifier}} {
		run := service.RunPrincipal{WorkspaceID: f.ws, AgentID: f.agent, RunID: uuid.New(), TriggerUserID: f.owner}
		if src.kind == "issue" {
			run.IssueID = src.id
		} else {
			run.ChatID = src.id
		}
		d, err = docs.Edit(seedActiveDocRunCtx(t, f.pool, ctx, run), f.ws, d.ID, service.Actor{Type: "agent", ID: f.agent}, service.EditDocInput{Old: d.Content, New: src.kind})
		if err != nil {
			t.Fatal(err)
		}
		rev, err := docs.Revision(ctx, f.ws, d.ID, d.Revision)
		if err != nil {
			t.Fatal(err)
		}
		var source service.DocSource
		if err := json.Unmarshal(rev.Source, &source); err != nil {
			t.Fatal(err)
		}
		if source.Kind != src.kind || source.ID != src.id || source.Label != src.label || rev.RunID == nil || *rev.RunID != run.RunID {
			t.Fatal(source, rev)
		}
	}
}

func TestDocHistoryGroupWindowAndRetentionBoundaries(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusNow
	docs := service.NewDocService(f.pool, f.q, nil, nil, func() time.Time { return now })
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Window"})
	if err != nil {
		t.Fatal(err)
	}
	for i, delta := range []time.Duration{0, 20 * time.Minute, 30 * time.Minute, 31 * time.Minute, 32 * time.Minute, 33 * time.Minute, 24 * time.Hour, 25 * time.Hour} {
		now = statusNow.Add(delta)
		var summary *string
		if i == 4 {
			summary = new("Label")
		}
		d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new(now.String()), Summary: summary})
		if err != nil {
			t.Fatal(err)
		}
		rev, err := docs.Revision(ctx, f.ws, d.ID, d.Revision)
		want := []int32{2, 2, 2, 5, 6, 7, 8, 9}[i]
		if err != nil || rev.GroupRevision != want {
			t.Fatalf("revision %d group %d want %d: %v", d.Revision, rev.GroupRevision, want, err)
		}
		if i == 1 {
			// Pin an interior revision, then save another in the same group.
			if _, err := f.pool.Exec(ctx, "UPDATE doc_revisions SET deliverable_pinned=true WHERE workspace_id=$1 AND doc_id=$2 AND revision=$3", f.ws, d.ID, d.Revision); err != nil {
				t.Fatal(err)
			}
		}
		if i == 6 {
			if _, err := docs.Revision(ctx, f.ws, d.ID, 2); err != nil {
				t.Fatal("24 hour base missing", err)
			}
		}
	}
	if _, err := docs.Revision(ctx, f.ws, d.ID, 3); err != nil {
		t.Fatal("pinned intermediate missing", err)
	}
	for _, n := range []int32{1, 2, 4, 5, 6, 7, 8, 9} {
		if _, err := docs.Revision(ctx, f.ws, d.ID, n); err != nil {
			t.Fatal(n, err)
		}
	}
}

func TestDocHistoryCrossDocumentDiscussionSourceVisibility(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, service.NewChatService(f.pool, f.q, statusClock, f.runs), nil, statusClock)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Secret"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	source, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Source", Content: "restricted quote", ProjectID: &project.ID})
	if err != nil {
		t.Fatal(err)
	}
	root, err := docs.CreateComment(ctx, f.ws, source.ID, f.actor, service.CreateDocCommentInput{Body: "Work on another document", MentionAgentID: &f.agent, AnchorQuote: source.Content})
	if err != nil {
		t.Fatal(err)
	}
	target, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Public", Content: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	principal := service.RunPrincipal{WorkspaceID: f.ws, AgentID: f.agent, RunID: *root.RunID, ChatID: *root.ChatID, TriggerUserID: f.owner}
	_, err = docs.Edit(seedActiveDocRunCtx(t, f.pool, ctx, principal), f.ws, target.ID, service.Actor{Type: "agent", ID: f.agent}, service.EditDocInput{Old: "initial", New: "final"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := createWorkspaceUser(t, f.q, "history-outsider@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, outsider, service.RoleMember)
	for _, viewer := range []uuid.UUID{f.owner, outsider} {
		history, err := docs.ListRevisions(service.WithMemberActor(t.Context(), viewer), f.ws, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		var info map[string]string
		if err = json.Unmarshal(history[0].Source, &info); err != nil {
			t.Fatal(err)
		}
		if info["kind"] != "discussion" {
			t.Fatal(info)
		}
		if viewer == f.owner {
			if info["doc_id"] != source.ID.String() || info["thread_id"] != root.ID.String() || info["label"] != source.Content {
				t.Fatal(info)
			}
		} else if len(info) != 1 || history[0].RunID != nil {
			t.Fatal("hidden discussion exposed", info)
		}
	}
}

func TestDeliverablePinSurvivesDeletionOfTheDeliverable(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusNow
	clock := func() time.Time { return now }
	docs := service.NewDocService(f.pool, f.q, nil, nil, clock)
	files := service.NewIssueDeliverableService(f.pool, f.q, nil, clock)
	issue := f.createRunIssue(t, "backlog")
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Specification", Content: "first"})
	if err != nil {
		t.Fatal(err)
	}
	d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("pinned")})
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Upsert(ctx, f.ws, issue.Identifier, f.actor, service.UpsertIssueDeliverableInput{Title: "Spec", DocID: &d.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 2, Content: new("later")})
	if err != nil {
		t.Fatal(err)
	}
	if err = files.Delete(ctx, f.ws, issue.Identifier, file.ID, f.actor); err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	_, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 3, Content: new("published")})
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := docs.Revision(ctx, f.ws, d.ID, 2)
	if err != nil || pinned.Content != "pinned" {
		t.Fatalf("permanent pin lost: %q, %v", pinned.Content, err)
	}
	if err = docs.Delete(ctx, f.ws, d.ID, f.actor, service.RoleOwner); !errors.Is(err, service.ErrDocInUse) {
		t.Fatal("pinned history would be deleted", err)
	}
}
func TestSavingHistoricalTableBoundary(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	docs := service.NewDocService(f.pool, f.q, nil, nil, nil)
	source := "| A | B |\n| - | - |\n=======\n\nlast"
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Historical table", Content: source})
	if err != nil {
		t.Fatal(err)
	}
	// The old splitter stored the table, its setext-like row and the tail as
	// three separately attributed blocks.
	authors := []service.BlockAuthor{{Actor: f.actor}, {Actor: service.Actor{Type: service.ActorAgent, ID: f.agent}}, {Actor: f.actor}}
	raw, err := json.Marshal(authors)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE doc_revisions SET block_authors=$1 WHERE workspace_id=$2 AND doc_id=$3 AND revision=1", raw, f.ws, d.ID); err != nil {
		t.Fatal(err)
	}
	next, err := docs.Edit(ctx, f.ws, d.ID, f.actor, service.EditDocInput{Old: "last", New: "last edited"})
	if err != nil {
		t.Fatal(err)
	}
	if next.Content != source+" edited" || len(next.BlockAuthors) != 1 || next.BlockAuthors[0].Start != len(source)-4 {
		t.Fatalf("new revision: %q, authors %v", next.Content, next.BlockAuthors)
	}
	restored, err := docs.Rollback(ctx, f.ws, d.ID, f.actor, service.RollbackDocInput{ExpectedRevision: next.Revision, TargetRevision: 1})
	if err != nil || restored.Content != source || len(restored.BlockAuthors) != 0 {
		t.Fatalf("restore: %v, %v", restored, err)
	}
	next, err = docs.Edit(ctx, f.ws, d.ID, f.actor, service.EditDocInput{Old: "=======", New: "updated row"})
	if err != nil || len(next.BlockAuthors) != 1 || next.BlockAuthors[0].Start != 0 {
		t.Fatalf("re-attribution: %v, %v", next.BlockAuthors, err)
	}
}

func TestUnpinnedInteriorRevisionExpires(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	now := statusNow
	docs := service.NewDocService(f.pool, f.q, nil, nil, func() time.Time { return now })
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Prune"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"first", "interior", "last"} {
		d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: &body})
		if err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(25 * time.Hour)
	d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new("new group")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = docs.Revision(ctx, f.ws, d.ID, 3); !errors.Is(err, service.ErrDocNotFound) {
		t.Fatal("expired intermediate", err)
	}
	history, err := docs.ListRevisions(ctx, f.ws, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range history {
		d, err = docs.Rollback(ctx, f.ws, d.ID, f.actor, service.RollbackDocInput{ExpectedRevision: d.Revision, TargetRevision: r.Revision})
		if err != nil || d.Content != r.Content {
			t.Fatalf("restore displayed revision %d: %v", r.Revision, err)
		}
	}
}

func TestRevisionIssueSourceUsesReaderVisibility(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "backlog")
	if _, err = f.pool.Exec(ctx, "update issues set project_id=$1 where workspace_id=$2 and id=$3", project.ID, f.ws, issue.ID); err != nil {
		t.Fatal(err)
	}
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	run := service.RunPrincipal{IssueID: issue.ID, RunID: uuid.New(), WorkspaceID: f.ws, TriggerUserID: f.owner, AgentID: f.agent}
	d, err := docs.Create(seedActiveDocRunCtx(t, f.pool, ctx, run), f.ws, service.Actor{Type: "agent", ID: f.agent}, service.CreateDocInput{Title: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	reader := createWorkspaceUser(t, f.q, "history-reader@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reader, service.RoleMember)
	ctx = service.WithViewer(t.Context(), reader, service.RoleMember)
	rev, err := docs.Revision(ctx, f.ws, d.ID, d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	list, err := docs.ListRevisions(ctx, f.ws, d.ID)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	for _, v := range []service.DocRevision{rev, list[0]} {
		var source map[string]any
		if err := json.Unmarshal(v.Source, &source); err != nil || len(source) != 1 || source["kind"] != "issue" || v.RunID != nil {
			t.Errorf("expected only generic issue-run attribution, got %s", v.Source)
		}
	}
}

func TestRevisionChatSourceUsesReaderVisibility(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	_, chat := newRunChat(t, f)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	run := service.RunPrincipal{ChatID: chat.ID, RunID: uuid.New(), WorkspaceID: f.ws, TriggerUserID: f.owner, AgentID: f.agent}
	d, err := docs.Create(seedActiveDocRunCtx(t, f.pool, ctx, run), f.ws, service.Actor{Type: "agent", ID: f.agent}, service.CreateDocInput{Title: "Shared"})
	if err != nil {
		t.Fatal(err)
	}
	ownerRevision, err := docs.Revision(ctx, f.ws, d.ID, d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	var ownerSource service.DocSource
	if err = json.Unmarshal(ownerRevision.Source, &ownerSource); err != nil || ownerSource.ID != chat.ID || ownerRevision.RunID == nil || *ownerRevision.RunID != run.RunID {
		t.Fatalf("visible chat attribution: %s, %v", ownerRevision.Source, err)
	}
	reader := createWorkspaceUser(t, f.q, "history-reader@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reader, service.RoleMember)
	ctx = service.WithViewer(t.Context(), reader, service.RoleMember)
	rev, err := docs.Revision(ctx, f.ws, d.ID, d.Revision)
	if err != nil {
		t.Fatal(err)
	}
	list, err := docs.ListRevisions(ctx, f.ws, d.ID)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	for _, v := range []service.DocRevision{rev, list[0]} {
		var source map[string]any
		if err := json.Unmarshal(v.Source, &source); err != nil || len(source) != 1 || source["kind"] != "chat" || v.RunID != nil {
			t.Errorf("expected only generic chat-run attribution, got %s", v.Source)
		}
	}
}

func TestHistoryBackfillLockTimeoutAndResume(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Legacy", Content: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "UPDATE doc_revisions SET block_authors=NULL WHERE doc_id=$1", d.ID); err != nil {
		t.Fatal(err)
	}
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err = tx.Exec(ctx, "select id from docs where id=$1 for update", d.ID); err != nil {
		t.Fatal(err)
	}
	err = service.BackfillDocHistory(ctx, f.pool)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("expected lock_timeout (55P03), got %v", err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = service.BackfillDocHistory(t.Context(), f.pool); err != nil {
		t.Fatal(err)
	}
	d, err = docs.Get(t.Context(), f.ws, d.ID)
	if err != nil || len(d.BlockAuthors) != 1 {
		t.Fatal(d.BlockAuthors, err)
	}
}

func TestHistoryBackfillCommitsBatchesAndKeepsConcurrentSaves(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	hot, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Hot", Content: "one"})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Legacy", Content: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `INSERT INTO doc_revisions(workspace_id,doc_id,revision,title,content,author_type,author_id,created_at)
 SELECT workspace_id,doc_id,n,title,content,author_type,author_id,created_at FROM doc_revisions CROSS JOIN generate_series(2,131) n WHERE doc_id=$1 AND revision=1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, "update docs set revision=131 where id=$1", legacy.ID); err != nil {
		t.Fatal(err)
	}
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err = tx.Exec(ctx, "select id from doc_revisions where doc_id=$1 and revision=131 for update", legacy.ID); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err = tx.QueryRow(ctx, "select pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- service.BackfillDocHistory(ctx, f.pool) }()
	f.waitRunLock(t, ctx, pid, 1)
	hot, err = docs.Update(ctx, f.ws, hot.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("two")})
	if err != nil {
		t.Fatal(err)
	}
	var completed int
	if err = f.pool.QueryRow(ctx, "select count(*) from doc_revisions where doc_id=$1 and block_authors is not null", legacy.ID).Scan(&completed); err != nil || completed != 129 {
		t.Fatalf("committed revisions=%d err=%v", completed, err)
	}
	if err = <-result; err == nil {
		t.Fatal("expected second batch to time out")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = docs.Rollback(ctx, f.ws, legacy.ID, f.actor, service.RollbackDocInput{ExpectedRevision: 131, TargetRevision: 130}); !errors.Is(err, service.ErrDocHistoryPending) {
		t.Fatalf("restore of pending revision: %v", err)
	}
	if err = service.BackfillDocHistory(ctx, f.pool); err != nil {
		t.Fatal(err)
	}
	for _, d := range []service.DocDetail{hot, legacy} {
		got, err := docs.Get(ctx, f.ws, d.ID)
		if err != nil || len(got.BlockAuthors) != 1 || got.BlockAuthors[0].ID != f.owner {
			t.Fatal(got, err)
		}
	}
	restored, err := docs.Rollback(ctx, f.ws, legacy.ID, f.actor, service.RollbackDocInput{ExpectedRevision: 131, TargetRevision: 130})
	if err != nil || len(restored.BlockAuthors) != 1 {
		t.Fatal(restored, err)
	}
}
