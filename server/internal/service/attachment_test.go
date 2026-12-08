package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestOrphanSweepRemovesOnlyOldUnbound(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	dir := t.TempDir()
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := service.NewAttachmentService(f.pool, q, files, clock, slog.Default())
	publisher := new(testutil.RecordingPublisher)
	s.SetPublisher(publisher)
	actor := service.Actor{Type: "member", ID: f.owner}
	uploadAt := func(hoursAgo time.Duration) db.Attachment {
		t.Helper()
		s := service.NewAttachmentService(f.pool, q, files, func() time.Time { return now.Add(-hoursAgo) }, slog.Default())
		s.SetPublisher(publisher)
		row, err := s.Upload(t.Context(), f.ws, actor, "upload.txt", strings.NewReader("file"), 1000)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	old := uploadAt(25 * time.Hour)
	documentImage := uploadAt(25 * time.Hour)
	docs := service.NewDocService(f.pool, q, nil, nil, clock)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	doc, err := docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Diagram", Content: "![image](/api/attachments/" + documentImage.ID.String() + ")"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docs.Update(ctx, f.ws, doc.ID, actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("new text")}); err != nil {
		t.Fatal(err)
	}
	bound := uploadAt(25 * time.Hour)
	fresh := uploadAt(23 * time.Hour)
	exactly24 := uploadAt(24 * time.Hour)
	if err := q.BindAttachments(t.Context(), db.BindAttachmentsParams{
		WorkspaceID: f.ws, Ids: []uuid.UUID{bound.ID}, IssueID: pgconv.UUID(uuid.New()),
		BoundAt: pgconv.Timestamptz(now),
	}); err != nil {
		t.Fatal(err)
	}
	interrupted := uuid.New()
	key := f.ws.String() + "/" + interrupted.String()
	if err := q.CreateAttachment(t.Context(), db.CreateAttachmentParams{
		ID: interrupted, WorkspaceID: f.ws, UploaderType: actor.Type, UploaderID: actor.ID,
		Filename: "interrupted", StorageKey: key, CreatedAt: now.Add(-25 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key+".upload"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepOrphans(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, row := range []db.Attachment{old, bound, fresh, exactly24, documentImage} {
		var count int
		if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id = $1 AND id = $2", f.ws, row.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if (count == 0) != (row.ID == old.ID) {
			t.Errorf("unexpected sweep result for %s: %d rows", row.ID, count)
		}
		f, err := files.Open(t.Context(), row.StorageKey)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if events := publisher.Drain(); len(events) != 0 {
		t.Fatalf("uploads or attachment maintenance published %v", events)
	}
	for _, path := range []string{old.StorageKey, key + ".upload"} {
		if _, err := os.Stat(filepath.Join(dir, path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat swept path = %v", err)
		}
	}
}

type retryAttachmentStore struct {
	storage.Storage
	failDelete bool
	failUpload bool
}

var errAttachmentStore = errors.New("attachment store unavailable")

func (s *retryAttachmentStore) Delete(ctx context.Context, key string) error {
	if s.failDelete {
		return errAttachmentStore
	}
	return s.Storage.Delete(ctx, key)
}

func (s *retryAttachmentStore) Put(ctx context.Context, key string, input io.Reader) (int64, error) {
	if s.failUpload {
		return 0, errAttachmentStore
	}
	return s.Storage.Put(ctx, key, input)
}

func TestAttachmentDrainRetriesFailedDeletion(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	dir := t.TempDir()
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := &retryAttachmentStore{Storage: files, failDelete: true}
	logs := new(testutil.LogBuffer)
	s := service.NewAttachmentService(f.pool, q, store, statusClock, slog.New(slog.NewTextHandler(logs, nil)))
	actor := service.Actor{Type: "member", ID: f.owner}
	row, err := s.Upload(t.Context(), f.ws, actor, "file.txt", strings.NewReader("file"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), f.ws, row.ID, actor, "member"); err != nil {
		t.Fatal(err)
	}
	pending := func() int {
		t.Helper()
		rows, err := q.ListAttachmentFileDeletions(t.Context(), db.ListAttachmentFileDeletionsParams{WorkspaceID: f.ws, BatchSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := pending(); n != 1 || !strings.Contains(logs.String(), errAttachmentStore.Error()) {
		t.Fatalf("after failed drain, %d pending and logs %q", n, logs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, row.StorageKey)); err != nil {
		t.Fatal(err)
	}
	// A crash after physical deletion but before acknowledging the queue is retried.
	if err := files.Delete(t.Context(), row.StorageKey); err != nil {
		t.Fatal(err)
	}
	store.failDelete = false
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := pending(); n != 0 {
		t.Fatalf("after retry, %d pending", n)
	}
}

func TestFailedAttachmentWriteClearsReservation(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &retryAttachmentStore{Storage: files, failUpload: true}
	s := service.NewAttachmentService(f.pool, q, store, statusClock, slog.Default())
	actor := service.Actor{Type: "member", ID: f.owner}
	_, err = s.Upload(t.Context(), f.ws, actor, "file.txt", strings.NewReader("file"), 1000)
	if !errors.Is(err, errAttachmentStore) {
		t.Fatalf("upload returned %v", err)
	}
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id = $1", f.ws).Scan(&count); err != nil || count != 0 {
		t.Fatalf("attachments = %d, %v", count, err)
	}
	rows, err := q.ListAttachmentFileDeletions(t.Context(), db.ListAttachmentFileDeletionsParams{WorkspaceID: f.ws, BatchSize: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("queued failed upload = %v, %v", rows, err)
	}
}

func TestAttachmentWorkerDrainsStartupAndKicks(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	dir := t.TempDir()
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := service.NewAttachmentService(f.pool, q, files, statusClock, slog.Default())
	old := service.NewAttachmentService(f.pool, q, files, func() time.Time {
		return statusClock().Add(-25 * time.Hour)
	}, slog.Default())
	actor := service.Actor{Type: "member", ID: f.owner}
	orphan, err := old.Upload(t.Context(), f.ws, actor, "orphan.txt", strings.NewReader("orphan"), 1000)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := s.StartWorker(ctx)
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("attachment worker did not stop after cancellation")
		}
	})
	waitForRemoval := func(row db.Attachment) {
		t.Helper()
		for {
			_, err := os.Stat(filepath.Join(dir, row.StorageKey))
			if errors.Is(err, os.ErrNotExist) {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("worker did not remove %s: %v", row.ID, ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	waitForRemoval(orphan)
	row, err := s.Upload(t.Context(), f.ws, actor, "file.txt", strings.NewReader("file"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), f.ws, row.ID, actor, "member"); err != nil {
		t.Fatal(err)
	}
	s.Kick()
	waitForRemoval(row)
}

type pausedAttachmentStore struct {
	storage.Storage
	started chan string
	resume  chan struct{}
}

func (s pausedAttachmentStore) Put(ctx context.Context, key string, body io.Reader) (int64, error) {
	s.started <- key
	select {
	case <-s.resume:
		return s.Storage.Put(ctx, key, body)
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func TestConcurrentAttachmentFinalizationQueuesAfterReservationRemoval(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	dir := t.TempDir()
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := pausedAttachmentStore{files, make(chan string, 1), make(chan struct{})}
	s := service.NewAttachmentService(f.pool, q, store, statusClock, slog.Default())
	actor := service.Actor{Type: "member", ID: f.owner}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Upload(ctx, f.ws, actor, "file.txt", strings.NewReader("file"), 1000)
		done <- err
	}()
	var key string
	select {
	case key = <-store.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, idText, _ := strings.Cut(key, "/")
	id := uuid.MustParse(idText)
	// Simulate a remover whose worker already attempted file deletion but has
	// not yet acknowledged the original queue entry.
	removeCtx, stopRemove := context.WithTimeout(ctx, time.Second)
	defer stopRemove()
	if err := q.DeleteAttachmentsAndQueueFiles(removeCtx, db.DeleteAttachmentsAndQueueFilesParams{
		WorkspaceID: f.ws, Ids: []uuid.UUID{id}, CreatedAt: statusClock(),
	}); err != nil {
		t.Fatalf("remove reservation during Put: %v", err)
	}
	if err := files.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	close(store.resume)
	if err := <-done; !errors.Is(err, service.ErrAttachmentNotFound) {
		t.Fatalf("upload returned %v, want not found", err)
	}
	if err := q.CompleteAttachmentFileDeletion(ctx, db.CompleteAttachmentFileDeletionParams{WorkspaceID: f.ws, ID: id}); err != nil {
		t.Fatal(err)
	}
	rows, err := q.ListAttachmentFileDeletions(ctx, db.ListAttachmentFileDeletionsParams{WorkspaceID: f.ws, BatchSize: 10})
	if err != nil || len(rows) != 1 || rows[0].StorageKey != key {
		t.Fatalf("queued late file = %v, %v", rows, err)
	}
	if err := s.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, key)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat late file after drain: %v", err)
	}
}

func TestAttachmentMaintenanceFindsWorkWithoutWorkspaceRow(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	dir := t.TempDir()
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	wsID := uuid.New()
	actor := service.Actor{Type: "member", ID: f.owner}
	now := statusClock()
	uploads := service.NewAttachmentService(f.pool, q, files, func() time.Time { return now.Add(-25 * time.Hour) }, slog.Default())
	maintenance := service.NewAttachmentService(f.pool, q, files, func() time.Time { return now }, slog.Default())
	orphan, err := uploads.Upload(t.Context(), wsID, actor, "orphan.txt", strings.NewReader("orphan"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := uploads.Upload(t.Context(), wsID, actor, "deleted.txt", strings.NewReader("deleted"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := uploads.Delete(t.Context(), wsID, deleted.ID, actor, "member"); err != nil {
		t.Fatal(err)
	}
	if err := maintenance.SweepOrphans(t.Context()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id=$1", wsID).Scan(&count); err != nil || count != 0 {
		t.Errorf("attachments after sweep = %d, %v", count, err)
	}
	if err := maintenance.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, row := range []db.Attachment{orphan, deleted} {
		if _, err := os.Stat(filepath.Join(dir, row.StorageKey)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat %s after drain: %v", row.Filename, err)
		}
	}
	rows, err := q.ListAttachmentFileDeletions(t.Context(), db.ListAttachmentFileDeletionsParams{WorkspaceID: wsID, BatchSize: 10})
	if err != nil || len(rows) != 0 {
		t.Fatalf("queued files after drain: %v, %v", rows, err)
	}
}

func TestDownloadableAttachmentRequiresReadableDocument(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	attachments := service.NewAttachmentService(f.pool, f.q, files, statusClock, slog.Default())
	a, err := attachments.Upload(ctx, f.ws, f.actor, "diagram.txt", strings.NewReader("diagram"), 100)
	if err != nil {
		t.Fatal(err)
	}
	project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
	body := "![Diagram](/api/attachments/" + a.ID.String() + ")"
	d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Private", ProjectID: &project.ID, Content: body})
	if err != nil {
		t.Fatal(err)
	}
	_, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: 1, Content: new("plain text")})
	if err != nil {
		t.Fatal(err)
	}
	reader := createWorkspaceUser(t, f.q, "attachment-reader@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reader, service.RoleMember)
	check := func(user uuid.UUID, allowed bool) {
		t.Helper()
		_, err := f.q.GetDownloadableAttachment(ctx, db.GetDownloadableAttachmentParams{ID: a.ID, UserID: user})
		if allowed && err != nil || !allowed && !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("download eligibility: expected allowed=%v, err=%v", allowed, err)
		}
	}
	check(reader, false)
	check(f.owner, true)
	outsider := service.Actor{Type: service.ActorMember, ID: reader}
	readerCtx := service.WithViewer(service.WithMemberActor(t.Context(), reader), reader, service.RoleMember)
	if copy, err := docs.Create(readerCtx, f.ws, outsider, service.CreateDocInput{Title: "Copy", Content: body}); err != nil || copy.Content != body {
		t.Fatal("cannot save literal attachment reference", copy, err)
	}
	check(reader, false)
	issue := f.createRunIssue(t, "backlog")
	deliverables := service.NewIssueDeliverableService(f.pool, f.q, files, statusClock)
	input := service.UpsertIssueDeliverableInput{Title: "Diagram", AttachmentID: &a.ID}
	if _, err := deliverables.Upsert(readerCtx, f.ws, issue.Identifier, outsider, input); err == nil {
		t.Fatal("unreadable attachment accepted as deliverable")
	}
	delivery, err := deliverables.Upsert(ctx, f.ws, issue.Identifier, f.actor, input)
	if err != nil {
		t.Fatal(err)
	}
	check(reader, true)
	if _, err := f.pool.Exec(ctx, "update issues set project_id=$1 where workspace_id=$2 and id=$3", project.ID, f.ws, issue.ID); err != nil {
		t.Fatal(err)
	}
	check(reader, false)
	if _, err := deliverables.OpenDownload(readerCtx, &f.ws, reader, delivery.ID, nil); !errors.Is(err, service.ErrIssueDeliverableNotFound) {
		t.Fatal("private deliverable attachment download eligibility", err)
	}
	recipients, err := f.issues.ConnectedReaders(ctx, f.ws, issue.ID, []uuid.UUID{reader, f.owner})
	if err != nil || len(recipients) != 1 || recipients[0] != f.owner {
		t.Fatal("unexpected private issue event recipients", recipients, err)
	}
	if _, err = docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Public", Content: body}); err != nil {
		t.Fatal(err)
	}
	check(reader, true)
}

func TestDocumentAttachmentLifetime(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"explicit", "cleanup", "last reference"} {
		t.Run(path, func(t *testing.T) {
			f := newRunFixture(t)
			ctx := service.WithMemberActor(t.Context(), f.owner)
			files, err := storage.NewLocal(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			attachments := service.NewAttachmentService(f.pool, f.q, files, statusClock, slog.Default())
			a, err := attachments.Upload(ctx, f.ws, f.actor, "image", strings.NewReader("image"), 100)
			if err != nil {
				t.Fatal(err)
			}
			project, err := service.NewProjectService(f.pool, f.q, statusClock, nil).Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
			if err != nil {
				t.Fatal(err)
			}
			docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)
			body := "![diagram](/api/attachments/" + a.ID.String() + ")"
			d, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Diagram", Content: body, ProjectID: &project.ID})
			if err != nil {
				t.Fatal(err)
			}
			d, err = docs.Update(ctx, f.ws, d.ID, f.actor, service.UpdateDocInput{ExpectedRevision: d.Revision, Content: new("plain")})
			if err != nil {
				t.Fatal(err)
			}
			switch path {
			case "explicit":
				if err := attachments.Delete(ctx, f.ws, a.ID, f.actor, "owner"); !errors.Is(err, service.ErrAttachmentForbidden) {
					t.Errorf("history attachment delete returned %v", err)
				}
			case "cleanup":
				issue := f.createRunIssue(t, "backlog")
				if _, err = f.pool.Exec(ctx, "update attachments set issue_id=$1,bound_at=now() where id=$2", issue.ID, a.ID); err != nil {
					t.Fatal(err)
				}
				if err = pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error { return attachments.OnIssueDeleted(ctx, tx, f.ws, issue.ID) }); err != nil {
					t.Fatal(err)
				}
				row, err := f.q.GetAttachment(ctx, db.GetAttachmentParams{WorkspaceID: f.ws, ID: a.ID})
				if err != nil || row.IssueID.Valid {
					t.Fatalf("retained attachment after task cleanup: err=%v issue bound=%t", err, row.IssueID.Valid)
				}
			case "last reference":
				reader := createWorkspaceUser(t, f.q, "reader@example.test")
				testutil.AddWorkspaceMember(t, f.pool, f.ws, reader, service.RoleMember)
				if err = docs.Delete(ctx, f.ws, d.ID, f.actor, service.RoleOwner); err != nil {
					t.Fatal(err)
				}
				_, file, err := attachments.OpenDownload(ctx, reader, a.ID)
				if file != nil {
					file.Close()
				}
				if !errors.Is(err, service.ErrAttachmentNotFound) {
					t.Errorf("last reference removal widened access: %v", err)
				}
				return
			}
			if err = attachments.Drain(ctx); err != nil {
				t.Fatal(err)
			}
			restored, err := docs.Rollback(ctx, f.ws, d.ID, f.actor, service.RollbackDocInput{TargetRevision: 1, ExpectedRevision: d.Revision})
			if err != nil || restored.Content != body {
				t.Fatal(restored, err)
			}
			_, file, err := attachments.OpenDownload(ctx, f.owner, a.ID)
			if err != nil {
				t.Fatal("restored image", err)
			}
			defer file.Close()
		})
	}
}

func TestPlantedAndLiveDocumentAttachmentGrants(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	attachments := service.NewAttachmentService(f.pool, f.q, files, statusClock, slog.Default())
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	docs := service.NewDocService(f.pool, f.q, nil, nil, statusClock)

	privProj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name: new("Private"), Visibility: new("private"),
	})
	if err != nil {
		t.Fatal(err)
	}

	makePrivateAttachment := func(name string) uuid.UUID {
		t.Helper()
		att, err := attachments.Upload(ctx, f.ws, f.actor, name, strings.NewReader("secret-"+name), 100)
		if err != nil {
			t.Fatal(err)
		}
		ref := "![secret](/api/attachments/" + att.ID.String() + ")"
		if _, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
			Title: "Vault " + name, ProjectID: &privProj.ID, Content: ref,
		}); err != nil {
			t.Fatal(err)
		}
		return att.ID
	}

	attackerID := createWorkspaceUser(t, f.q, "att-plant-attacker@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, attackerID, service.RoleMember)
	attacker := service.Actor{Type: service.ActorMember, ID: attackerID}
	attackerCtx := service.WithViewer(service.WithMemberActor(t.Context(), attackerID), attackerID, service.RoleMember)

	canDownload := func(user, attID uuid.UUID) bool {
		t.Helper()
		_, err := f.q.GetDownloadableAttachment(ctx, db.GetDownloadableAttachmentParams{ID: attID, UserID: user})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		return err == nil
	}

	// 1. Planted reference followed by solo save, doc edit, three-way merge, and live save by owner.
	for _, mode := range []string{"solo", "edit", "merge", "live"} {
		t.Run("planted_"+mode, func(t *testing.T) {
			attID := makePrivateAttachment("planted-" + mode)
			planted := "<!-- /api/attachments/" + attID.String() + " -->"
			pub, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{
				Title: "Public " + mode, Content: "first\n\nsecond",
			})
			if err != nil {
				t.Fatal(err)
			}
			baseRev := pub.Revision
			withPlant := planted + "\n\nfirst\n\nsecond"
			pub, err = docs.Update(attackerCtx, f.ws, pub.ID, attacker, service.UpdateDocInput{
				ExpectedRevision: pub.Revision, Content: &withPlant,
			})
			if err != nil {
				t.Fatal(err)
			}
			if canDownload(attackerID, attID) {
				t.Fatal("attacker planting reference granted download")
			}

			switch mode {
			case "solo":
				next := planted + "\n\nfirst\n\nsecond fixed"
				_, err = docs.Update(ctx, f.ws, pub.ID, f.actor, service.UpdateDocInput{
					ExpectedRevision: pub.Revision, Content: &next,
				})
			case "edit":
				_, err = docs.Edit(ctx, f.ws, pub.ID, f.actor, service.EditDocInput{
					Old: "second", New: "second fixed",
				})
			case "merge":
				// Owner started from baseRev before attacker planted the reference.
				next := "first\n\nsecond fixed"
				_, err = docs.Update(ctx, f.ws, pub.ID, f.actor, service.UpdateDocInput{
					ExpectedRevision: baseRev, Content: &next,
				})
			case "live":
				snap, sErr := docs.CollabSnapshot(ctx, f.ws, pub.ID)
				if sErr != nil {
					t.Fatal(sErr)
				}
				prefix := planted + "\n\nfirst\n\n"
				next := prefix + "second fixed"
				_, err = docs.SaveLive(ctx, f.ws, pub.ID, f.actor, service.LiveSave{
					Epoch:        snap.Epoch,
					Revision:     snap.Revision,
					Content:      next,
					State:        []byte{1},
					Contributors: []service.Actor{f.actor},
					Writers:      []service.WriterRange{{Start: len(prefix), End: len(next), Actor: f.actor}},
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			if canDownload(attackerID, attID) {
				t.Errorf("%s edit by owner turned planted reference into a download grant", mode)
			}
		})
	}

	// 2. Live mixed batch: attacker writes private ref in their range, owner edits elsewhere -> no grant.
	t.Run("live_mixed_attacker_range", func(t *testing.T) {
		attID := makePrivateAttachment("live-attacker")
		pub, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Live Mixed", Content: "init"})
		if err != nil {
			t.Fatal(err)
		}
		snap, err := docs.CollabSnapshot(ctx, f.ws, pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		block0 := "<!-- /api/attachments/" + attID.String() + " -->\n\n"
		block1 := "owner paragraph"
		content := block0 + block1
		if _, err := docs.SaveLive(ctx, f.ws, pub.ID, f.actor, service.LiveSave{
			Epoch:        snap.Epoch,
			Revision:     snap.Revision,
			Content:      content,
			State:        []byte{1},
			Contributors: []service.Actor{attacker, f.actor},
			Writers: []service.WriterRange{
				{Start: 0, End: len(block0), Actor: attacker},
				{Start: len(block0), End: len(content), Actor: f.actor},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if canDownload(attackerID, attID) {
			t.Errorf("live save granted attachment introduced in attacker's writer range")
		}
	})

	// 3. Live save: unattributed new attachment -> no grant even if owner is sole contributor.
	t.Run("live_unattributed", func(t *testing.T) {
		attID := makePrivateAttachment("live-unattributed")
		pub, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Live Unattributed", Content: "init"})
		if err != nil {
			t.Fatal(err)
		}
		snap, err := docs.CollabSnapshot(ctx, f.ws, pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		block0 := "![x](/api/attachments/" + attID.String() + ")\n\n"
		block1 := "attributed text"
		content := block0 + block1
		if _, err := docs.SaveLive(ctx, f.ws, pub.ID, f.actor, service.LiveSave{
			Epoch:        snap.Epoch,
			Revision:     snap.Revision,
			Content:      content,
			State:        []byte{1},
			Contributors: []service.Actor{f.actor},
			Writers:      []service.WriterRange{{Start: len(block0), End: len(content), Actor: f.actor}},
		}); err != nil {
			t.Fatal(err)
		}
		if canDownload(attackerID, attID) {
			t.Errorf("live save granted unattributed attachment")
		}
	})

	// 4. Live mixed batch: owner legitimately pastes private image while co-editor lacks access -> granted!
	t.Run("live_mixed_owner_paste", func(t *testing.T) {
		attID := makePrivateAttachment("live-owner-paste")
		pub, err := docs.Create(ctx, f.ws, f.actor, service.CreateDocInput{Title: "Live Owner Paste", Content: "init"})
		if err != nil {
			t.Fatal(err)
		}
		snap, err := docs.CollabSnapshot(ctx, f.ws, pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		block0 := "![pasted](/api/attachments/" + attID.String() + ")\n\n"
		block1 := "co-editor note"
		content := block0 + block1
		if _, err := docs.SaveLive(ctx, f.ws, pub.ID, attacker, service.LiveSave{
			Epoch:        snap.Epoch,
			Revision:     snap.Revision,
			Content:      content,
			State:        []byte{1},
			Contributors: []service.Actor{f.actor, attacker},
			Writers: []service.WriterRange{
				{Start: 0, End: len(block0), Actor: f.actor},
				{Start: len(block0), End: len(content), Actor: attacker},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if !canDownload(attackerID, attID) {
			t.Errorf("legitimately pasted attachment by owner got no grant when co-editor lacked access")
		}
	})
}
