package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/storage"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrAttachmentNotFound  = errors.New("not found")
	ErrAttachmentForbidden = errors.New("forbidden")
	ErrFileTooLarge        = errors.New("file is too large")
)

const (
	commentAttachmentLimit     = 20
	descriptionAttachmentLimit = 50
	attachmentBatchSize        = 100
)

type AttachmentService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	store   storage.Storage
	now     func() time.Time
	logger  *slog.Logger
	kick    chan struct{}
}

func NewAttachmentService(pool *pgxpool.Pool, queries *db.Queries, store storage.Storage, now func() time.Time, logger *slog.Logger) *AttachmentService {
	return &AttachmentService{pool: pool, queries: queries, store: store, now: now, logger: logger, kick: make(chan struct{}, 1)}
}

func (s *AttachmentService) Upload(ctx context.Context, wsID uuid.UUID, actor Actor, filename string, r io.Reader, limit int64) (db.Attachment, error) {
	if err := checkRunUpload(ctx, wsID, actor); err != nil {
		return db.Attachment{}, err
	}
	bounded := &boundedUpload{LimitedReader: io.LimitedReader{R: r, N: limit}}
	var prefix [512]byte
	n, err := io.ReadFull(bounded, prefix[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return db.Attachment{}, err
	}
	if n == 0 {
		return db.Attachment{}, ErrValidation{Field: "file", Message: "file must not be empty"}
	}

	id := uuid.New()
	key := wsID.String() + "/" + id.String()
	if err := s.queries.CreateAttachment(ctx, db.CreateAttachmentParams{
		ID: id, WorkspaceID: wsID, UploaderType: actor.Type, UploaderID: actor.ID,
		Filename: sanitiseFilename(filename), StorageKey: key, CreatedAt: s.now(),
	}); err != nil {
		return db.Attachment{}, fmt.Errorf("reserve upload: %w", err)
	}

	size, err := s.store.Put(ctx, key, io.MultiReader(bytes.NewReader(prefix[:n]), bounded))
	if err != nil {
		s.cleanupUpload(ctx, wsID, id, "")
		return db.Attachment{}, fmt.Errorf("write attachment file: %w", err)
	}
	row, err := s.queries.FinishAttachmentUpload(ctx, db.FinishAttachmentUploadParams{
		WorkspaceID: wsID, ID: id, Size: size, ContentType: http.DetectContentType(prefix[:n]),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.cleanupUpload(ctx, wsID, id, key)
		return db.Attachment{}, ErrAttachmentNotFound
	}
	if err != nil {
		s.cleanupUpload(ctx, wsID, id, "")
		return db.Attachment{}, fmt.Errorf("finalize upload: %w", err)
	}
	return row, nil
}

// checkRunUpload lets a run upload as its own agent when it can write
// something that holds files: an issue, a comment or a document. Binding
// rechecks the run token.
func checkRunUpload(ctx context.Context, wsID uuid.UUID, actor Actor) error {
	run, ok := RunPrincipalFrom(ctx)
	if !ok {
		return nil
	}
	ordinaryChat := run.Scope == "chat" && !run.IsChiefOfStaff && !run.IssueCreation && !run.IsDocDiscussion
	if run.WorkspaceID != wsID {
		return runWorkspaceForbidden(run.WorkspaceID)
	}
	if ordinaryChat {
		return RunForbidden(fmt.Sprintf("run token is scoped to ordinary chat %s and cannot upload attachments; only issue runs, document-discussion runs, or the Chief of Staff agent may upload files", run.ChatID))
	}
	if actor != (Actor{Type: ActorAgent, ID: run.AgentID}) {
		return RunForbidden("run token can only upload attachments as its own agent")
	}
	return nil
}

func (s *AttachmentService) cleanupUpload(ctx context.Context, wsID, id uuid.UUID, lateKey string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	if lateKey != "" {
		// An earlier drain can have deleted the old file before this Put
		// published it. Its acknowledgement must not remove the new work.
		err = s.queries.QueueLateAttachmentFile(cleanupCtx, db.QueueLateAttachmentFileParams{
			ID: uuid.New(), WorkspaceID: wsID, StorageKey: lateKey, CreatedAt: s.now(),
		})
	} else {
		err = pgx.BeginFunc(cleanupCtx, s.pool, func(tx pgx.Tx) error {
			return queueAttachmentFiles(cleanupCtx, s.queries.WithTx(tx), db.LockAttachmentRemovalCandidatesParams{
				WorkspaceID: wsID, Ids: []uuid.UUID{id},
			}, s.now())
		})
	}
	if err != nil {
		s.logger.Error("clean up failed attachment upload", "id", id, "error", err)
		return
	}
	s.Kick()
}

type boundedUpload struct {
	io.LimitedReader
}

func (r *boundedUpload) Read(p []byte) (int, error) {
	if r.N > 0 {
		return r.LimitedReader.Read(p)
	}
	var extra [1]byte
	if n, err := r.R.Read(extra[:]); n > 0 {
		return 0, ErrFileTooLarge
	} else {
		return 0, err
	}
}

func sanitiseFilename(name string) string {
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimFunc(name, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	runes := []rune(name)
	if len(runes) > 255 {
		name = string(runes[:255])
	}
	if name == "" {
		return "file"
	}
	return name
}

func readableAttachment(ctx context.Context, q *db.Queries, userID, id uuid.UUID) (db.Attachment, error) {
	params := db.GetDownloadableAttachmentParams{UserID: userID, ID: id}
	if run, ok := RunPrincipalFrom(ctx); ok {
		params.UserID = run.ActiveOriginUserID()
		params.RunWorkspaceID = pgconv.UUID(run.WorkspaceID)
		params.RunIssueID = pgconv.UUID(run.IssueID)
		params.RunAgentID = pgconv.UUID(run.AgentID)
		params.RunAllowPrivateDocs = run.CanListPrivateDocs()
		if run.IsDocDiscussion && run.DocID != uuid.Nil && run.TriggerUserRole != RoleGuest && run.TriggerUserID != uuid.Nil {
			params.UserID = run.TriggerUserID
			params.RunPrivateDocID = pgconv.UUID(run.DocID)
		}
	}
	return q.GetDownloadableAttachment(ctx, params)
}

func (s *AttachmentService) OpenDownload(ctx context.Context, userID, id uuid.UUID) (db.Attachment, io.ReadSeekCloser, error) {
	row, err := s.downloadable(ctx, userID, id)
	if err != nil {
		return db.Attachment{}, nil, err
	}
	file, err := s.openFile(ctx, row)
	if err != nil {
		return db.Attachment{}, nil, err
	}
	return row, file, nil
}

// downloadable loads an issue, comment or chat attachment that userID, or the
// run of the request, may download.
func (s *AttachmentService) downloadable(ctx context.Context, userID, id uuid.UUID) (db.Attachment, error) {
	row, err := readableAttachment(ctx, s.queries, userID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		row, err = readableChatAttachment(ctx, s.queries, userID, id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Attachment{}, ErrAttachmentNotFound
	}
	if err != nil {
		return db.Attachment{}, fmt.Errorf("load attachment for download: %w", err)
	}
	return row, nil
}

func (s *AttachmentService) openFile(ctx context.Context, row db.Attachment) (io.ReadSeekCloser, error) {
	file, err := s.store.Open(ctx, row.StorageKey)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open attachment file: %w", err)
	}
	return file, nil
}

// Delete permits the uploader or a workspace owner/admin to remove unbound and
// comment attachments. Description attachments follow issue edit permissions.
func (s *AttachmentService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string) error {
	initial, err := s.queries.GetAttachment(ctx, db.GetAttachmentParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAttachmentNotFound
	}
	if err != nil {
		return fmt.Errorf("load attachment for deletion: %w", err)
	}
	description := initial.IssueID.Valid && !initial.CommentID.Valid
	var issueID pgtype.UUID
	bindingChanged := errors.New("attachment description binding changed during deletion")
	remove := func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var before db.Issue
		if description {
			var lockErr error
			before, lockErr = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.IssueID.Bytes})
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return ErrAttachmentNotFound
			}
			if lockErr != nil {
				return fmt.Errorf("lock issue for attachment deletion: %w", lockErr)
			}
		}
		rows, err := lockAttachments(ctx, q, wsID, []uuid.UUID{id}, pgtype.UUID{})
		if err != nil {
			return err
		}
		if len(rows) == 0 || rows[0].Size == 0 {
			return ErrAttachmentNotFound
		}
		row := rows[0]
		if row.ChatID.Valid {
			if row.ChatMessageID.Valid || row.UploaderType != actor.Type || row.UploaderID != actor.ID {
				return ErrAttachmentNotFound
			}
			return detachChatAttachments(ctx, q, wsID, []uuid.UUID{id}, false, s.now())
		}
		isDescription := row.IssueID.Valid && !row.CommentID.Valid
		if description != isDescription || isDescription && row.IssueID != initial.IssueID {
			// A retained file may have been detached or rebound while we waited.
			initial, description = row, isDescription
			return bindingChanged
		}
		if row.IssueID.Valid {
			if _, err := visibleIssue(ctx, q, wsID, row.IssueID.Bytes); err != nil {
				if errors.Is(err, ErrIssueNotFound) {
					return ErrAttachmentNotFound
				}
				return err
			}
		}
		referenced, err := q.AttachmentHasSavedReference(ctx, db.AttachmentHasSavedReferenceParams{
			WorkspaceID:  wsID,
			AttachmentID: id,
		})
		if err != nil {
			return fmt.Errorf("check saved attachment reference: %w", err)
		}
		if referenced {
			if !row.IssueID.Valid {
				if _, readErr := readableAttachment(ctx, q, actor.ID, id); errors.Is(readErr, pgx.ErrNoRows) {
					return ErrAttachmentNotFound
				} else if readErr != nil {
					return fmt.Errorf("check saved attachment visibility: %w", readErr)
				}
			}
			return ErrAttachmentForbidden
		}
		if !description && (row.UploaderType != actor.Type || row.UploaderID != actor.ID) && !CanAdministerWorkspace(role) {
			return ErrAttachmentForbidden
		}
		issueID = row.IssueID
		now := s.now()
		if err := queueAttachmentFiles(ctx, q, db.LockAttachmentRemovalCandidatesParams{
			WorkspaceID: wsID, Ids: []uuid.UUID{id},
		}, now); err != nil {
			return err
		}
		if !description {
			return nil
		}
		after, err := q.UpdateIssueAttachmentRevision(ctx, db.UpdateIssueAttachmentRevisionParams{
			WorkspaceID: wsID, ID: before.ID, UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("update issue attachment revision: %w", err)
		}
		return RecordIssueActivities(ctx, q, actor, &before, after, IssueActivityContext{AttachmentsChanged: true})
	}
	err = pgx.BeginFunc(ctx, s.pool, remove)
	for errors.Is(err, bindingChanged) {
		err = pgx.BeginFunc(ctx, s.pool, remove)
	}
	if err == nil && issueID.Valid {
		id := uuid.UUID(issueID.Bytes)
		if description {
			for _, issue := range s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, []uuid.UUID{id}) {
				s.publish(wsID, actor, EventIssueUpdated, issue)
			}
			s.publish(wsID, actor, EventActivityCreated, id)
		}
		s.publish(wsID, actor, EventIssueAttachmentsChanged, id)
	}
	return err
}

func (s *AttachmentService) OnIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) error {
	return queueAttachmentFiles(ctx, s.queries.WithTx(tx), db.LockAttachmentRemovalCandidatesParams{
		WorkspaceID: wsID, IssueID: pgconv.UUID(issueID),
	}, s.now())
}

// CommentHooks fills in attachment binding when base leaves it unset and runs
// attachment cleanup after base's own delete hook.
func (s *AttachmentService) CommentHooks(base CommentHooks) CommentHooks {
	hooks := base
	if hooks.BindAttachments == nil {
		hooks.BindAttachments = s.BindCommentAttachments
	}
	previous := base.OnDeleted
	hooks.OnDeleted = func(ctx context.Context, tx pgx.Tx, comment Comment) error {
		if previous != nil {
			if err := previous(ctx, tx, comment); err != nil {
				return err
			}
		}
		return s.OnCommentDeleted(ctx, tx, comment)
	}
	return hooks
}

func (s *AttachmentService) OnCommentDeleted(ctx context.Context, tx pgx.Tx, comment Comment) error {
	return queueAttachmentFiles(ctx, s.queries.WithTx(tx), db.LockAttachmentRemovalCandidatesParams{
		WorkspaceID: comment.WorkspaceID, CommentID: pgconv.UUID(comment.ID),
	}, s.now())
}

// Release the binding being removed. Check independent references in a fresh
// statement after acquiring the locks, so a concurrent writer's commit is visible.
func queueAttachmentFiles(ctx context.Context, q *db.Queries, params db.LockAttachmentRemovalCandidatesParams, now time.Time) error {
	ids, err := q.LockAttachmentRemovalCandidates(ctx, params)
	if err != nil {
		return err
	}
	if err = q.DetachAttachmentBindings(ctx, db.DetachAttachmentBindingsParams{WorkspaceID: params.WorkspaceID, Ids: ids}); err != nil {
		return err
	}
	return q.DeleteAttachmentsAndQueueFiles(ctx, db.DeleteAttachmentsAndQueueFilesParams{WorkspaceID: params.WorkspaceID, Ids: ids, CreatedAt: now})
}

func AttachmentIDsError(field string) ErrValidation {
	return ErrValidation{Field: field, Message: fmt.Sprintf("invalid %s; expected an array of uploaded attachment UUIDs (upload files first with \"baton attachment upload <file>\")", field)}
}

func AttachmentRawIDError(field, rawID string) ErrValidation {
	return ErrValidation{
		Field:   field,
		Message: fmt.Sprintf("invalid attachment ID %q in %s; pass distinct unbound attachment UUIDs uploaded by this caller (upload with \"baton attachment upload <file>\")", sanitizeErrorValue(rawID), field),
	}
}

func AttachmentIDError(field string, id uuid.UUID, _ string) ErrValidation {
	return AttachmentRawIDError(field, id.String())
}

func (s *AttachmentService) BindCommentAttachments(ctx context.Context, tx pgx.Tx, comment Comment, ids []uuid.UUID) error {
	_, err := bindAttachments(ctx, s.queries.WithTx(tx), comment.WorkspaceID, comment.IssueID, pgconv.UUID(comment.ID),
		Actor{Type: comment.AuthorType, ID: comment.AuthorID}, ids, comment.CreatedAt)
	return err
}

func bindAttachments(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, commentID pgtype.UUID, actor Actor, ids []uuid.UUID, now time.Time) (bool, error) {
	field, limit := "attachment_ids", commentAttachmentLimit
	var descriptionIssueID pgtype.UUID
	if !commentID.Valid {
		field, limit = "description_attachment_ids", descriptionAttachmentLimit
		descriptionIssueID = pgconv.UUID(issueID)
	}
	if len(ids) > limit {
		return false, AttachmentIDError(field, ids[limit], fmt.Sprintf("at most %d attachments are allowed", limit))
	}
	requested := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if _, duplicate := requested[id]; duplicate {
			return false, AttachmentIDError(field, id, "duplicate attachment ID; list each attachment UUID at most once")
		}
		requested[id] = struct{}{}
	}

	rows, err := lockAttachments(ctx, q, wsID, ids, descriptionIssueID)
	if err != nil {
		return false, err
	}
	bind := make([]uuid.UUID, 0, len(ids))
	var remove []uuid.UUID
	for _, row := range rows {
		_, wanted := requested[row.ID]
		retained := descriptionIssueID.Valid && row.IssueID == descriptionIssueID && !row.CommentID.Valid
		switch {
		case retained && !wanted:
			remove = append(remove, row.ID)
		case retained:
			delete(requested, row.ID)
		case wanted:
			if row.IssueID.Valid || row.ChatID.Valid || row.Size == 0 || row.UploaderType != actor.Type || row.UploaderID != actor.ID {
				return false, AttachmentIDError(field, row.ID, "attachment is already bound or was uploaded by another actor; upload a new file with \"baton attachment upload <file>\"")
			}
			bind = append(bind, row.ID)
			delete(requested, row.ID)
		}
	}
	if len(requested) > 0 {
		for _, id := range ids {
			if _, missing := requested[id]; missing {
				return false, AttachmentIDError(field, id, "attachment was not found in this workspace; upload the file first with \"baton attachment upload <file>\"")
			}
		}
		return false, AttachmentIDsError(field)
	}
	// Removal deletes the file, and deleting attachments stays with members.
	if _, fromRun := RunPrincipalFrom(ctx); fromRun && len(remove) > 0 {
		return false, RunForbidden(fmt.Sprintf("run tokens cannot remove existing attachments; include all current attachment IDs in %q", field))
	}
	if len(bind) > 0 {
		if err := q.BindAttachments(ctx, db.BindAttachmentsParams{
			WorkspaceID: wsID, IssueID: pgconv.UUID(issueID), CommentID: commentID, Ids: bind,
			BoundAt: pgconv.Timestamptz(now),
		}); err != nil {
			return false, fmt.Errorf("bind attachment rows: %w", err)
		}
	}
	if len(remove) > 0 {
		if err := queueAttachmentFiles(ctx, q, db.LockAttachmentRemovalCandidatesParams{WorkspaceID: wsID, Ids: remove}, now); err != nil {
			return false, err
		}
	}
	return len(bind) > 0 || len(remove) > 0, nil
}

func lockAttachments(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID, descriptionIssueID pgtype.UUID) ([]db.Attachment, error) {
	rows, err := q.LockAttachments(ctx, db.LockAttachmentsParams{WorkspaceID: wsID, Ids: ids, DescriptionIssueID: descriptionIssueID})
	if err != nil {
		return nil, fmt.Errorf("lock attachments: %w", err)
	}
	return rows, nil
}

const issueAttachmentListLimit = 1000

func (s *AttachmentService) ListIssue(ctx context.Context, wsID uuid.UUID, ref string) ([]db.Attachment, bool, error) {
	var out []db.Attachment
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		out, err = listIssueAttachments(ctx, q, issue, false)
		return err
	})
	truncated := len(out) > issueAttachmentListLimit
	if truncated {
		out = out[:issueAttachmentListLimit]
	}
	return out, truncated, err
}

func listIssueAttachments(ctx context.Context, q *db.Queries, issue db.Issue, descriptionOnly bool) ([]db.Attachment, error) {
	rows, err := q.ListIssueAttachments(ctx, db.ListIssueAttachmentsParams{
		WorkspaceID: issue.WorkspaceID, IssueID: pgconv.UUID(issue.ID), DescriptionOnly: descriptionOnly, PageSize: issueAttachmentListLimit + 1,
	})
	if err != nil {
		return nil, fmt.Errorf("list issue attachments: %w", err)
	}
	return rows, nil
}
