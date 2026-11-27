package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
)

const issueCommentsLimit = 1000

var (
	ErrCommentNotFound  = errors.New("comment not found")
	ErrCommentForbidden = errors.New("only the comment author or a workspace admin can edit or delete this comment")
	ErrCommentDeleted   = errors.New("comment has been deleted")
)

type ErrStaleCommentRevision struct {
	Body     string
	Revision int32
}

func (ErrStaleCommentRevision) Error() string { return "comment revision is stale" }

type Comment struct {
	db.Comment
	Mentions    []Mention
	Attachments []db.Attachment
}

type CreateCommentInput struct {
	Body          string
	ReplyToID     *uuid.UUID
	AttachmentIDs []uuid.UUID
}

type EditCommentInput struct {
	Body     string
	Revision *int32
}

type CommentHooks struct {
	BindAttachments func(context.Context, pgx.Tx, Comment, []uuid.UUID) error
	OnDeleted       func(context.Context, pgx.Tx, Comment) error
}

type CommentService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
	hooks   CommentHooks
}

func NewCommentService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, hooks CommentHooks) *CommentService {
	return &CommentService{pool: pool, queries: queries, now: now, hooks: hooks}
}

func LoadComment(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (Comment, error) {
	row, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return Comment{}, commentLookupError("load comment", err)
	}
	return commentWithMentions(row)
}

func (s *CommentService) List(ctx context.Context, wsID uuid.UUID, ref string) ([]Comment, bool, error) {
	var out []Comment
	var truncated bool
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
		rows, err := q.ListIssueComments(ctx, db.ListIssueCommentsParams{
			WorkspaceID: wsID, IssueID: issue.ID, PageSize: issueCommentsLimit + 1,
		})
		if err != nil {
			return fmt.Errorf("list issue comments: %w", err)
		}
		truncated = len(rows) > issueCommentsLimit
		if truncated {
			rows = rows[:issueCommentsLimit]
		}
		slices.Reverse(rows)
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			if !row.DeletedAt.Valid {
				ids = append(ids, row.ID)
			}
		}
		attachments, err := listCommentAttachments(ctx, q, wsID, ids)
		if err != nil {
			return err
		}
		byComment := make(map[uuid.UUID][]db.Attachment)
		for _, attachment := range attachments {
			id := attachment.CommentID.Bytes
			byComment[id] = append(byComment[id], attachment)
		}
		out = make([]Comment, 0, len(rows))
		for _, row := range rows {
			comment, err := commentWithMentions(row)
			if err != nil {
				return err
			}
			comment.Attachments = byComment[comment.ID]
			out = append(out, comment)
		}
		return nil
	})
	return out, truncated, err
}

func (s *CommentService) Create(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, in CreateCommentInput) (Comment, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Comment{}, errMissingActor
	}
	body, err := validateCommentBody(in.Body)
	if err != nil {
		return Comment{}, err
	}
	isNote := IsNote(body)
	mentions, payload, err := parseCommentMentions(body)
	if err != nil {
		return Comment{}, err
	}
	var out Comment
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if run, ok := RunPrincipalFrom(ctx); ok && issue.ID != run.IssueID {
			return ErrRunForbidden
		}
		if _, err := q.LockIssueForComment(ctx, db.LockIssueForCommentParams{WorkspaceID: wsID, ID: issue.ID}); err != nil {
			return issueLookupError("lock issue to add comment", err)
		}
		params := db.CreateCommentParams{
			WorkspaceID: wsID, IssueID: issue.ID, AuthorType: actor.Type, AuthorID: actor.ID,
			Body: body, IsNote: isNote, Mentions: payload,
		}
		if in.ReplyToID != nil {
			root, err := lockCommentReplyRoot(ctx, q, wsID, issue.ID, *in.ReplyToID)
			if err != nil {
				return err
			}
			params.RootID, params.ReplyToID = issueUUID(root.ID), issueUUID(*in.ReplyToID)
		}
		if err := validateCommentMentions(ctx, q, wsID, mentions, nil); err != nil {
			return err
		}
		params.CreatedAt = s.now()
		row, err := q.CreateComment(ctx, params)
		if err != nil {
			return fmt.Errorf("create comment: %w", err)
		}
		out = Comment{Comment: row, Mentions: mentions}
		if len(in.AttachmentIDs) > 0 {
			if err := s.hooks.BindAttachments(ctx, tx, out, in.AttachmentIDs); err != nil {
				return fmt.Errorf("bind comment attachments: %w", err)
			}
			out.Attachments, err = listCommentAttachments(ctx, q, wsID, []uuid.UUID{row.ID})
			if err != nil {
				return err
			}
		}
		return fenceRunWrite(ctx, q, wsID, s.now)
	})
	if err == nil {
		s.publish(wsID, actor, EventCommentCreated, out)
	}
	return out, err
}

func (s *CommentService) Edit(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string, in EditCommentInput) (Comment, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Comment{}, errMissingActor
	}
	if in.Revision == nil {
		return Comment{}, ErrValidation{Field: "revision", Message: "revision is required"}
	}
	body, err := validateCommentBody(in.Body)
	if err != nil {
		return Comment{}, err
	}
	isNote := IsNote(body)
	mentions, payload, err := parseCommentMentions(body)
	if err != nil {
		return Comment{}, err
	}
	var out Comment
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockComment(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if !canModifyComment(row, actor, role) {
			return ErrCommentForbidden
		}
		if row.DeletedAt.Valid {
			return ErrCommentDeleted
		}
		if row.Revision != *in.Revision {
			return ErrStaleCommentRevision{Body: row.Body, Revision: row.Revision}
		}
		current, err := commentWithMentions(row)
		if err != nil {
			return err
		}
		current.Attachments, err = listCommentAttachments(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		if row.Body == body {
			out = current
			return nil
		}
		if err := validateCommentMentions(ctx, q, wsID, mentions, current.Mentions); err != nil {
			return err
		}
		row, err = q.EditComment(ctx, db.EditCommentParams{
			WorkspaceID: wsID, ID: id, Body: body, IsNote: isNote, Mentions: payload, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("edit comment: %w", err)
		}
		out = Comment{Comment: row, Mentions: mentions, Attachments: current.Attachments}
		changed = true
		return nil
	})
	if err == nil && changed {
		s.publish(wsID, actor, EventCommentUpdated, out)
	}
	return out, err
}

func (s *CommentService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	var deleted CommentDeletion
	var removedRoot bool
	var rootID uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		initial, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return commentLookupError("find comment to delete", err)
		}
		if _, err := q.LockIssueForComment(ctx, db.LockIssueForCommentParams{WorkspaceID: wsID, ID: initial.IssueID}); err != nil {
			return commentLookupError("lock issue for comment delete", err)
		}
		root, err := lockComment(ctx, q, wsID, commentRootID(initial))
		if err != nil {
			return err
		}
		row := root
		if id != root.ID {
			row, err = lockComment(ctx, q, wsID, id)
			if err != nil {
				return err
			}
		}
		if row.DeletedAt.Valid {
			return ErrCommentNotFound
		}
		if !canModifyComment(row, actor, role) {
			return ErrCommentForbidden
		}
		if s.hooks.OnDeleted != nil {
			comment, err := commentWithMentions(row)
			if err != nil {
				return err
			}
			if err := s.hooks.OnDeleted(ctx, tx, comment); err != nil {
				return fmt.Errorf("run comment delete hook: %w", err)
			}
		}
		deleted = CommentDeletion{ID: row.ID, IssueID: row.IssueID}
		replies := db.CommentHasRepliesParams{WorkspaceID: wsID, IssueID: root.IssueID, RootID: issueUUID(root.ID)}
		if row.ID == root.ID {
			hasReplies, err := q.CommentHasReplies(ctx, replies)
			if err != nil {
				return fmt.Errorf("check replies before deleting root: %w", err)
			}
			if hasReplies {
				deleted.Placeholder = true
				err := q.MarkCommentDeleted(ctx, db.MarkCommentDeletedParams{
					WorkspaceID: wsID, ID: row.ID, DeletedAt: pgtype.Timestamptz{Time: s.now(), Valid: true},
				})
				if err != nil {
					return fmt.Errorf("mark comment deleted: %w", err)
				}
				return nil
			}
		}
		if err := q.DeleteComment(ctx, db.DeleteCommentParams{WorkspaceID: wsID, ID: row.ID}); err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		if root.DeletedAt.Valid {
			hasReplies, err := q.CommentHasReplies(ctx, replies)
			if err != nil {
				return fmt.Errorf("check replies after delete: %w", err)
			}
			if !hasReplies {
				removedRoot = true
				rootID = root.ID
				if err := q.DeleteComment(ctx, db.DeleteCommentParams{WorkspaceID: wsID, ID: root.ID}); err != nil {
					return fmt.Errorf("delete comment placeholder: %w", err)
				}
			}
		}
		return nil
	})
	if err == nil {
		s.publish(wsID, actor, EventCommentDeleted, deleted)
		if removedRoot {
			s.publish(wsID, actor, EventCommentDeleted, CommentDeletion{ID: rootID, IssueID: deleted.IssueID})
		}
	}
	return err
}

func lockCommentReplyRoot(ctx context.Context, q *db.Queries, wsID, issueID, targetID uuid.UUID) (db.Comment, error) {
	target, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: targetID})
	if err != nil {
		return db.Comment{}, commentLookupError("find reply target", err)
	}
	if target.IssueID != issueID {
		return db.Comment{}, ErrCommentNotFound
	}
	root, err := lockComment(ctx, q, wsID, commentRootID(target))
	if err != nil {
		return db.Comment{}, err
	}
	target = root
	if targetID != root.ID {
		target, err = q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: targetID})
		if err != nil {
			return db.Comment{}, commentLookupError("recheck reply target under thread lock", err)
		}
	}
	if root.IssueID != issueID || target.IssueID != issueID {
		return db.Comment{}, ErrCommentNotFound
	}
	if target.DeletedAt.Valid {
		return db.Comment{}, ErrCommentDeleted
	}
	return root, nil
}

func lockComment(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Comment, error) {
	row, err := q.LockCommentForWrite(ctx, db.LockCommentForWriteParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Comment{}, commentLookupError("lock comment", err)
	}
	return row, nil
}

func commentRootID(row db.Comment) uuid.UUID {
	if row.RootID.Valid {
		return row.RootID.Bytes
	}
	return row.ID
}

func commentLookupError(action string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCommentNotFound
	}
	return fmt.Errorf("%s: %w", action, err)
}

func commentWithMentions(row db.Comment) (Comment, error) {
	var mentions []Mention
	if err := json.Unmarshal(row.Mentions, &mentions); err != nil {
		return Comment{}, fmt.Errorf("decode comment mentions: %w", err)
	}
	return Comment{Comment: row, Mentions: mentions}, nil
}

func canModifyComment(row db.Comment, actor Actor, role string) bool {
	return (row.AuthorType == actor.Type && row.AuthorID == actor.ID) || role == "owner" || role == "admin"
}

func validateCommentBody(body string) (string, error) {
	body = strings.ReplaceAll(body, "\x00", "")
	if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 100_000 {
		return "", ErrValidation{Field: "body", Message: "body must contain text and be at most 100000 characters"}
	}
	return body, nil
}

func (s *IssueService) deleteComments(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) error {
	err := s.queries.WithTx(tx).DeleteIssueComments(ctx, db.DeleteIssueCommentsParams{WorkspaceID: wsID, IssueID: issueID})
	if err != nil {
		return fmt.Errorf("delete issue comments: %w", err)
	}
	return nil
}

func listCommentAttachments(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]db.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.ListCommentAttachments(ctx, db.ListCommentAttachmentsParams{WorkspaceID: wsID, CommentIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list comment attachments: %w", err)
	}
	return rows, nil
}
