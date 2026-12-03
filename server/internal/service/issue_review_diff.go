package service

import (
	"baton/server/pkg/protocol"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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
	ChangedFiles *[]string               `json:"changed_files,omitempty"`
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
	return s.ReviewDiff(ctx, wsID, issueRef, reviewID, false)
}

func (s *IssueService) ReviewDiff(ctx context.Context, wsID uuid.UUID, issueRef string, reviewID uuid.UUID, commentsOnly bool) (ReviewDiffResponse, error) {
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

		if !commentsOnly {
			diffRow, resolvedRunID, err := resolveReviewDiffSnapshot(ctx, q, wsID, issue.ID, round)
			if err != nil {
				return err
			}
			out.RunID = resolvedRunID
			if diffRow != nil {
				view := decodeRunDiffView(*diffRow)
				out.Diff = &view
				out.ChangedFiles, err = changedReviewFiles(ctx, q, round, view)
				if err != nil {
					return err
				}
			}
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

func changedReviewFiles(ctx context.Context, q *db.Queries, round db.IssueReview, current RunDiffView) (*[]string, error) {
	if round.State != "pending" || round.RoundNo < 2 || !current.Cumulative {
		return nil, nil
	}
	currentPatches, ok := reviewFilePatches(current)
	if !ok {
		return nil, nil
	}
	previous, err := q.GetPreviousReviewCumulativeDiff(ctx, db.GetPreviousReviewCumulativeDiffParams{
		WorkspaceID: round.WorkspaceID,
		IssueID:     round.IssueID,
		RoundNo:     round.RoundNo - 1,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read previous review cumulative diff: %w", err)
	}
	previousPatches, ok := reviewFilePatches(decodeRunDiffView(previous))
	if !ok {
		return nil, nil
	}
	changed := []string{}
	for path, patch := range currentPatches {
		if before, exists := previousPatches[path]; !exists || before != patch {
			changed = append(changed, path)
		}
	}
	for path := range previousPatches {
		if _, exists := currentPatches[path]; !exists {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return &changed, nil
}

func reviewFilePatches(diff RunDiffView) (map[string]string, bool) {
	if diff.Truncated || diff.SecretRedacted {
		return nil, false
	}
	const header = "diff --git "
	patches := make(map[string]string, len(diff.Files))
	for remaining := diff.PatchText; remaining != ""; {
		if !strings.HasPrefix(remaining, header) {
			return nil, false
		}
		section := remaining
		if next := strings.Index(remaining, "\n"+header); next >= 0 {
			section, remaining = remaining[:next+1], remaining[next+1:]
		} else {
			remaining = ""
		}
		path := reviewGitPatchPath(section[len(header):])
		if _, exists := patches[path]; path == "" || exists {
			return nil, false
		}
		patches[path] = section
	}
	for _, file := range diff.Files {
		if _, exists := patches[file.Path]; !exists {
			return nil, false
		}
	}
	return patches, true
}

func reviewGitPatchPath(section string) string {
	header, body, _ := strings.Cut(section, "\n")
	header = strings.TrimSuffix(header, "\r")
	// Ordinary Git headers repeat the same path, even when it contains spaces.
	middle := len(header) / 2
	if len(header)%2 == 1 && header[middle] == ' ' {
		oldPath, newPath := unquoteReviewGitPath(header[:middle]), unquoteReviewGitPath(header[middle+1:])
		oldPath, oldOK := strings.CutPrefix(oldPath, "a/")
		if newPath, ok := strings.CutPrefix(newPath, "b/"); oldOK && ok && oldPath == newPath {
			return newPath
		}
	}

	// Rename metadata provides the destination without an ambiguous space separator.
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "@@ ") {
			break
		}
		if path, ok := strings.CutPrefix(line, "rename to "); ok {
			return unquoteReviewGitPath(strings.TrimSuffix(path, "\r"))
		}
	}
	return ""
}

func unquoteReviewGitPath(path string) string {
	if !strings.HasPrefix(path, "\"") {
		return path
	}
	decoded, _ := strconv.Unquote(path)
	return decoded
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
		Body:          NeutralDocMentions(row.Body),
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
	body := NeutralDocMentions(strings.TrimSpace(in.Body))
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

const legacyReviewHeading = "### Inline Code Review Comments\n"

var legacyReviewStart = regexp.MustCompile("(?:^|\\n\\n)### Inline Code Review Comments\\n- `\\[[^\\n]+:L[0-9]+(?:-L[0-9]+)?\\]` \\((?:old|new)\\): ")

// Stored human reasons were always trimmed. A leading newline makes the
// structured format distinguishable even when the author quotes this marker.
const structuredReturnPrefix = "\n<!-- baton:structured-return -->\n"

var legacyEntryStart = regexp.MustCompile("(?m)^- `\\[[^\\n]+:L[0-9]+(?:-L[0-9]+)?\\]` \\((?:old|new)\\): ")

func normalizeReviewReason(reason string, comments []db.ReviewLineComment) string {
	if authored, ok := strings.CutPrefix(reason, structuredReturnPrefix); ok {
		return authored
	}
	if len(comments) == 0 {
		return reason
	}
	matches := legacyReviewStart.FindAllStringIndex(reason, -1)
	if len(matches) == 0 {
		return reason
	}
	match := matches[len(matches)-1]
	headingStart := match[0] + strings.Index(reason[match[0]:match[1]], legacyReviewHeading)
	section := reason[headingStart:]
	if formatLegacyReviewLineComments(comments) == section {
		return reason[:match[0]]
	}
	entries := section[len(legacyReviewHeading):]
	starts := legacyEntryStart.FindAllStringIndex(entries, -1)
	copies := make(map[string]int, len(comments))
	for _, c := range comments {
		entry := strings.TrimPrefix(formatReviewLineCommentsMarkdown([]db.ReviewLineComment{c}), legacyReviewHeading)
		copies[entry]++
	}
	var remaining []string
	for i, start := range starts {
		end := len(entries)
		if i+1 < len(starts) {
			end = starts[i+1][0] - 1
		}
		entry := entries[start[0]:end]
		if copies[entry] > 0 {
			copies[entry]--
			continue
		}
		if i == len(starts)-1 && len(section) >= legacyReviewSectionLimit-utf8.UTFMax+1 && len(section) <= legacyReviewSectionLimit {
			matches := 0
			for full, count := range copies {
				if count == 0 || !strings.HasPrefix(full, entry) {
					continue
				}
				clipped, cut := truncateUTF8Bytes(section[:len(section)-len(entry)]+full, legacyReviewSectionLimit)
				if cut && clipped == section {
					matches += count
				}
			}
			if matches == 1 {
				continue
			}
		}
		remaining = append(remaining, entry)
	}
	if len(remaining) == len(starts) {
		return reason
	}
	if len(remaining) == 0 {
		return reason[:match[0]]
	}
	return reason[:headingStart] + legacyReviewHeading + strings.Join(remaining, "\n")
}

func readReviewReason(ctx context.Context, q *db.Queries, ws, id uuid.UUID, reason string) (string, error) {
	if authored, ok := strings.CutPrefix(reason, structuredReturnPrefix); ok {
		return authored, nil
	}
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

func reviewLineCommentsByRound(ctx context.Context, q *db.Queries, ws uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]db.ReviewLineComment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.ListReviewLineCommentsForRounds(ctx, db.ListReviewLineCommentsForRoundsParams{WorkspaceID: ws, Ids: ids})
	if err != nil {
		return nil, err
	}
	groups := make(map[uuid.UUID][]db.ReviewLineComment)
	for _, c := range rows {
		groups[c.ReviewID] = append(groups[c.ReviewID], c)
	}
	return groups, nil
}

func loadReturnedReviewFeedback(ctx context.Context, q *db.Queries, run db.Run, covered string, issue *protocol.IssueSnapshot) error {
	squad := run.SquadID
	if run.IsGuest {
		squad.Valid = false
	}
	rounds, err := q.ListReturnedReviewsForAgent(ctx, db.ListReturnedReviewsForAgentParams{WorkspaceID: run.WorkspaceID, IssueID: issue.ID, AgentID: run.AgentID, SquadID: squad})
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(rounds))
	for _, r := range rounds {
		ids = append(ids, r.ID)
	}
	comments, err := reviewLineCommentsByRound(ctx, q, run.WorkspaceID, ids)
	if err != nil {
		return err
	}
	known := strings.Split(covered, ",")
	var full, delta []string
	for _, r := range rounds {
		feedback := composeReviewFeedback(r.DecisionReason, comments[r.ID])
		if len(rounds) > 1 {
			feedback = fmt.Sprintf("Round %d\n%s", r.RoundNo, feedback)
		}
		full = append(full, feedback)
		if !slices.Contains(known, r.ID.String()) {
			delta = append(delta, feedback)
		}
		issue.ReviewRoundIDs = append(issue.ReviewRoundIDs, r.ID.String())
		issue.ReviewRoundID = r.ID
	}
	issue.ReviewFeedback = strings.Join(full, "\n\n")
	issue.ReviewFeedbackSynced = len(full) > 0 && len(delta) == 0
	if len(delta) > 0 && len(delta) < len(full) {
		issue.ReviewFeedbackDelta = strings.Join(delta, "\n\n")
	}
	return nil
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
	return strings.TrimSpace(b.String())
}

const legacyReviewSectionLimit = 24 << 10

func formatLegacyReviewLineComments(comments []db.ReviewLineComment) string {
	section, _ := truncateUTF8Bytes(formatReviewLineCommentsMarkdown(comments), legacyReviewSectionLimit)
	return section
}
