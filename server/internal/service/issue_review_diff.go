package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrReviewLineCommentNotFound  = errors.New("review line comment not found")
	ErrReviewLineCommentForbidden = errors.New("only the comment author or a workspace admin can delete this review line comment")
)

type ReviewLineCommentView struct {
	ID            uuid.UUID  `json:"id"`
	IssueID       uuid.UUID  `json:"issue_id"`
	ReviewID      uuid.UUID  `json:"review_id"`
	RunID         uuid.UUID  `json:"run_id"`
	FilePath      string     `json:"file_path"`
	LineSide      string     `json:"line_side"`
	LineNumber    int32      `json:"line_number"`
	EndLineNumber *int32     `json:"end_line_number"`
	CodeSnippet   string     `json:"code_snippet"`
	Body          string     `json:"body"`
	AuthorType    string     `json:"author_type"`
	AuthorID      uuid.UUID  `json:"author_id"`
	AuthorName    string     `json:"author_name"`
	ResolvedAt    *time.Time `json:"resolved_at"`
	CreatedAt     time.Time  `json:"created_at"`
}

type ReviewDiffResponse struct {
	ReviewID     uuid.UUID               `json:"review_id"`
	RunID        *uuid.UUID              `json:"run_id"`
	Diff         *RunDiffView            `json:"diff"`
	LineComments []ReviewLineCommentView `json:"line_comments"`
}

type CreateReviewLineCommentInput struct {
	FilePath      string `json:"file_path"`
	LineSide      string `json:"line_side"`
	LineNumber    int32  `json:"line_number"`
	EndLineNumber *int32 `json:"end_line_number"`
	CodeSnippet   string `json:"code_snippet"`
	Body          string `json:"body"`
}

func resolveReviewDiffSnapshot(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID, round db.IssueReview) (*db.RunDiff, *uuid.UUID, error) {
	if round.SourceRunID.Valid {
		rid := uuid.UUID(round.SourceRunID.Bytes)
		params := db.GetRunDiffParams{WorkspaceID: wsID, RunID: rid, Cumulative: round.Automatic}
		row, err := q.GetRunDiff(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) && params.Cumulative {
			params.Cumulative = false
			row, err = q.GetRunDiff(ctx, params)
		}
		if err == nil {
			return &row, &rid, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &rid, nil
		}
		return nil, nil, fmt.Errorf("read review run diff: %w", err)
	}
	row, err := q.GetLatestIssueRunDiffAtOrBefore(ctx, db.GetLatestIssueRunDiffAtOrBeforeParams{
		WorkspaceID: wsID,
		IssueID:     pgconv.UUID(issueID),
		CreatedAt:   round.SubmittedAt,
	})
	if err == nil {
		rid := row.RunID
		return &row, &rid, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	return nil, nil, fmt.Errorf("read latest issue run diff: %w", err)
}

func (s *IssueService) GetReviewDiff(ctx context.Context, wsID uuid.UUID, issueRef string, reviewID uuid.UUID) (ReviewDiffResponse, error) {
	out := ReviewDiffResponse{
		ReviewID:     reviewID,
		LineComments: []ReviewLineCommentView{},
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, issueRef)
		if err != nil {
			return err
		}
		round, err := q.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: wsID, IssueID: issue.ID, ID: reviewID})
		if err != nil {
			return issueLookupError("read review round", err)
		}

		diffRow, resolvedRunID, err := resolveReviewDiffSnapshot(ctx, q, wsID, issue.ID, round)
		if err != nil {
			return err
		}
		out.RunID = resolvedRunID
		if diffRow != nil {
			view := decodeRunDiffView(*diffRow)
			out.Diff = &view
		}

		rows, err := q.ListReviewLineComments(ctx, db.ListReviewLineCommentsParams{WorkspaceID: wsID, ReviewID: round.ID})
		if err != nil {
			return fmt.Errorf("list review line comments: %w", err)
		}
		nameCache := make(map[Actor]string)
		out.LineComments = make([]ReviewLineCommentView, 0, len(rows))
		for _, c := range rows {
			key := Actor{Type: c.AuthorType, ID: c.AuthorID}
			authorName, cached := nameCache[key]
			if !cached {
				authorName, err = runAuthorName(ctx, q, wsID, c.AuthorType, c.AuthorID)
				if err != nil {
					return err
				}
				nameCache[key] = authorName
			}
			out.LineComments = append(out.LineComments, toReviewLineCommentView(c, authorName))
		}
		return nil
	})
	return out, err
}

func toReviewLineCommentView(row db.ReviewLineComment, authorName string) ReviewLineCommentView {
	var endLine *int32
	if row.EndLineNumber.Valid {
		v := row.EndLineNumber.Int32
		endLine = &v
	}
	return ReviewLineCommentView{
		ID:            row.ID,
		IssueID:       row.IssueID,
		ReviewID:      row.ReviewID,
		RunID:         row.RunID,
		FilePath:      row.FilePath,
		LineSide:      row.LineSide,
		LineNumber:    row.LineNumber,
		EndLineNumber: endLine,
		CodeSnippet:   row.CodeSnippet,
		Body:          row.Body,
		AuthorType:    row.AuthorType,
		AuthorID:      row.AuthorID,
		AuthorName:    authorName,
		ResolvedAt:    pgconv.PtrTimestamptz(row.ResolvedAt),
		CreatedAt:     row.CreatedAt,
	}
}

func (s *IssueService) CreateReviewLineComment(ctx context.Context, wsID uuid.UUID, issueRef string, reviewID uuid.UUID, in CreateReviewLineCommentInput) (ReviewLineCommentView, error) {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return ReviewLineCommentView{}, err
	}
	filePath, err := validateDiffFilePath(in.FilePath, "file_path")
	if err != nil {
		return ReviewLineCommentView{}, err
	}
	if in.LineSide != "new" && in.LineSide != "old" {
		return ReviewLineCommentView{}, ErrValidation{Field: "line_side", Message: "line_side must be new or old"}
	}
	if in.LineNumber <= 0 {
		return ReviewLineCommentView{}, ErrValidation{Field: "line_number", Message: "line_number must be greater than 0"}
	}
	var endLine pgtype.Int4
	if in.EndLineNumber != nil {
		if *in.EndLineNumber < in.LineNumber {
			return ReviewLineCommentView{}, ErrValidation{Field: "end_line_number", Message: "end_line_number must be greater than or equal to line_number"}
		}
		endLine = pgconv.Int4(*in.EndLineNumber)
	}
	if !utf8.ValidString(in.CodeSnippet) || strings.ContainsRune(in.CodeSnippet, 0) || utf8.RuneCountInString(in.CodeSnippet) > 2000 {
		return ReviewLineCommentView{}, ErrValidation{Field: "code_snippet", Message: "code_snippet must be valid UTF-8 of at most 2000 characters without NUL"}
	}
	body := strings.TrimSpace(in.Body)
	if body == "" || !utf8.ValidString(body) || strings.ContainsRune(body, 0) || utf8.RuneCountInString(body) > 4000 {
		return ReviewLineCommentView{}, ErrValidation{Field: "body", Message: "body must be 1 to 4000 characters without NUL"}
	}

	var created ReviewLineCommentView
	var issueSnapshot Issue
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, issueRef)
		if err != nil {
			return err
		}
		// Rank 5: lock issues row while verifying pending review round.
		locked, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: row.ID})
		if err != nil {
			return issueLookupError("lock issue for review line comment", err)
		}
		round, err := q.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: wsID, IssueID: locked.ID, ID: reviewID})
		if err != nil {
			return issueLookupError("read review round", err)
		}
		if round.State != "pending" {
			return ErrReviewConflict
		}
		_, resolvedRunID, err := resolveReviewDiffSnapshot(ctx, q, wsID, locked.ID, round)
		if err != nil {
			return err
		}
		var runID uuid.UUID
		if resolvedRunID != nil {
			runID = *resolvedRunID
		}
		saved, err := q.CreateReviewLineComment(ctx, db.CreateReviewLineCommentParams{
			WorkspaceID:   wsID,
			IssueID:       locked.ID,
			ReviewID:      round.ID,
			RunID:         runID,
			FilePath:      filePath,
			LineSide:      in.LineSide,
			LineNumber:    in.LineNumber,
			EndLineNumber: endLine,
			CodeSnippet:   in.CodeSnippet,
			Body:          body,
			AuthorType:    actor.Type,
			AuthorID:      actor.ID,
			CreatedAt:     s.now(),
		})
		if err != nil {
			return fmt.Errorf("create review line comment: %w", err)
		}
		authorName, err := runAuthorName(ctx, q, wsID, actor.Type, actor.ID)
		if err != nil {
			return err
		}
		created = toReviewLineCommentView(saved, authorName)
		issueSnapshot, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, locked)
		return err
	})
	if err != nil {
		return ReviewLineCommentView{}, err
	}
	s.publish(wsID, actor, EventIssueUpdated, issueSnapshot)
	return created, nil
}

func (s *IssueService) DeleteReviewLineComment(ctx context.Context, wsID uuid.UUID, issueRef string, reviewID, commentID uuid.UUID, role string) error {
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return err
	}
	var issueSnapshot Issue
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, issueRef)
		if err != nil {
			return err
		}
		// Rank 5: lock issues row while checking and deleting review line comment.
		locked, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: row.ID})
		if err != nil {
			return issueLookupError("lock issue for deleting review line comment", err)
		}
		round, err := q.GetIssueReview(ctx, db.GetIssueReviewParams{WorkspaceID: wsID, IssueID: locked.ID, ID: reviewID})
		if err != nil {
			return issueLookupError("read review round", err)
		}
		if round.State != "pending" {
			return ErrReviewConflict
		}
		comment, err := q.GetReviewLineComment(ctx, db.GetReviewLineCommentParams{
			WorkspaceID: wsID,
			IssueID:     locked.ID,
			ReviewID:    reviewID,
			ID:          commentID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReviewLineCommentNotFound
		}
		if err != nil {
			return fmt.Errorf("read review line comment: %w", err)
		}
		if !(comment.AuthorType == actor.Type && comment.AuthorID == actor.ID) && !CanAdministerWorkspace(role) {
			return ErrReviewLineCommentForbidden
		}
		deleted, err := q.DeleteReviewLineComment(ctx, db.DeleteReviewLineCommentParams{
			WorkspaceID: wsID,
			IssueID:     locked.ID,
			ReviewID:    reviewID,
			ID:          commentID,
		})
		if err != nil {
			return fmt.Errorf("delete review line comment: %w", err)
		}
		if deleted == 0 {
			return ErrReviewLineCommentNotFound
		}
		issueSnapshot, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, locked)
		return err
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventIssueUpdated, issueSnapshot)
	return nil
}

func (s *IssueService) ReviewLineCommentsByIssue(ctx context.Context, wsID, issueID uuid.UUID) (map[uuid.UUID][]ReviewLineCommentView, error) {
	rows, err := s.queries.ListIssueReviewLineComments(ctx, db.ListIssueReviewLineCommentsParams{
		WorkspaceID: wsID,
		IssueID:     issueID,
	})
	if err != nil {
		return nil, fmt.Errorf("list issue review line comments: %w", err)
	}
	out := make(map[uuid.UUID][]ReviewLineCommentView)
	nameCache := make(map[Actor]string)
	for _, c := range rows {
		key := Actor{Type: c.AuthorType, ID: c.AuthorID}
		authorName, cached := nameCache[key]
		if !cached {
			authorName, err = runAuthorName(ctx, s.queries, wsID, c.AuthorType, c.AuthorID)
			if err != nil {
				return nil, err
			}
			nameCache[key] = authorName
		}
		out[c.ReviewID] = append(out[c.ReviewID], toReviewLineCommentView(c, authorName))
	}
	return out, nil
}

const legacyReviewHeading = "### Inline Code Review Comments\n"

var legacyReviewStart = regexp.MustCompile("(?:^|\\n\\n)### Inline Code Review Comments\\n- `\\[[^\\n]+:L[0-9]+(?:-L[0-9]+)?\\]` \\((?:old|new)\\): ")

func normalizeReviewReason(reason string, comments []db.ReviewLineComment) string {
	match := legacyReviewStart.FindStringIndex(reason)
	if match == nil {
		return reason
	}
	prefix := strings.TrimRight(reason[:match[0]], "\n")
	block := strings.TrimPrefix(strings.TrimLeft(reason[match[0]:], "\n"), legacyReviewHeading)
	if section := formatReviewLineCommentsMarkdown(comments); section == legacyReviewHeading+block {
		return prefix
	}
	// Deleted anchors survive only in the old text. Remove only complete entries
	// for which a structured copy still exists.
	block = "\n" + block + "\n"
	for _, comment := range comments {
		entry := strings.TrimPrefix(formatReviewLineCommentsMarkdown([]db.ReviewLineComment{comment}), legacyReviewHeading)
		block = strings.Replace(block, "\n"+entry+"\n", "\n", 1)
	}
	return strings.TrimSpace(prefix + "\n\n" + strings.TrimSpace(block))
}

func readReviewReason(ctx context.Context, q *db.Queries, ws, id uuid.UUID, reason string) (string, error) {
	if !legacyReviewStart.MatchString(reason) {
		return reason, nil
	}
	comments, err := q.ListReviewLineComments(ctx, db.ListReviewLineCommentsParams{WorkspaceID: ws, ReviewID: id})
	if err != nil {
		return "", err
	}
	return normalizeReviewReason(reason, comments), nil
}

func composeReviewFeedback(reason string, comments []db.ReviewLineComment) string {
	reason = strings.TrimSpace(normalizeReviewReason(reason, comments))
	section := formatReviewLineCommentsMarkdown(comments)
	if section == "" {
		return reason
	}
	if reason == "" {
		return section
	}
	return reason + "\n\n" + section
}

func returnedReviewFeedback(ctx context.Context, q *db.Queries, wsID, issueID uuid.UUID) (string, uuid.UUID, error) {
	round, err := q.LatestReviewState(ctx, db.LatestReviewStateParams{WorkspaceID: wsID, IssueID: issueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", uuid.Nil, nil
	}
	if err != nil {
		return "", uuid.Nil, err
	}
	if round.State != "returned" {
		return "", uuid.Nil, nil
	}
	comments, err := q.ListReviewLineComments(ctx, db.ListReviewLineCommentsParams{WorkspaceID: wsID, ReviewID: round.ID})
	if err != nil {
		return "", uuid.Nil, err
	}
	return composeReviewFeedback(round.DecisionReason, comments), round.ID, nil
}

func formatReviewLineCommentsMarkdown(comments []db.ReviewLineComment) string {
	if len(comments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(legacyReviewHeading)
	for _, c := range comments {
		loc := fmt.Sprintf("[%s:L%d]", c.FilePath, c.LineNumber)
		if c.EndLineNumber.Valid && c.EndLineNumber.Int32 > c.LineNumber {
			loc = fmt.Sprintf("[%s:L%d-L%d]", c.FilePath, c.LineNumber, c.EndLineNumber.Int32)
		}
		fmt.Fprintf(&b, "- `%s` (%s): %s\n", loc, c.LineSide, strings.TrimSpace(c.Body))
		if snippet := strings.TrimSpace(c.CodeSnippet); snippet != "" {
			if utf8.RuneCountInString(snippet) > 200 {
				snippet = string([]rune(snippet)[:200]) + "..."
			}
			fmt.Fprintf(&b, "  > `%s`\n", strings.ReplaceAll(snippet, "\n", " "))
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 24<<10 {
		out, _ = truncateUTF8Bytes(out, 24<<10)
	}
	return out
}
