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
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestOrphanSweepRemovesOnlyOldUnbound(t *testing.T) {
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
	actor := service.Actor{Type: "member", ID: f.owner}
	uploadAt := func(hoursAgo time.Duration) db.Attachment {
		t.Helper()
		s := service.NewAttachmentService(f.pool, q, files, func() time.Time { return now.Add(-hoursAgo) }, slog.Default())
		row, err := s.Upload(t.Context(), f.ws, actor, "upload.txt", strings.NewReader("file"), 1000)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	old := uploadAt(25 * time.Hour)
	bound := uploadAt(25 * time.Hour)
	fresh := uploadAt(23 * time.Hour)
	exactly24 := uploadAt(24 * time.Hour)
	if err := q.BindAttachments(t.Context(), db.BindAttachmentsParams{
		WorkspaceID: f.ws, Ids: []uuid.UUID{bound.ID}, IssueID: pgtype.UUID{Bytes: uuid.New(), Valid: true},
		BoundAt: pgtype.Timestamptz{Time: now, Valid: true},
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
	for _, row := range []db.Attachment{old, bound, fresh, exactly24} {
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
