package service

import (
	"baton/server/internal/docmerge"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxDocTreeDepth   = 32
	maxDocTitleRunes  = 300
	maxDocIconRunes   = 64
	maxDocContentSize = 2 << 20
	maxDocSummarySize = 500
	maxDocAnchorRunes = 10_000
)

var (
	ErrDocNotFound         = errors.New("document not found")
	ErrDocInUse            = errors.New("document is referenced by an issue deliverable")
	ErrDocCommentNotFound  = errors.New("document comment not found")
	ErrDocCommentForbidden = errors.New("only the comment author or a workspace admin can modify this comment")
)

type DocRevisionConflictError struct {
	Code       string
	Reason     string
	CurrentDoc DocDetail
}

func (e *DocRevisionConflictError) Error() string {
	return "document has been updated by another actor"
}

type DocSummary struct {
	ID            uuid.UUID  `json:"id"`
	WorkspaceID   uuid.UUID  `json:"workspace_id"`
	ProjectID     *uuid.UUID `json:"project_id"`
	ParentID      *uuid.UUID `json:"parent_id"`
	Title         string     `json:"title"`
	Icon          string     `json:"icon"`
	Position      float64    `json:"position"`
	Revision      int32      `json:"revision"`
	CreatedByType string     `json:"created_by_type"`
	CreatedByID   uuid.UUID  `json:"created_by_id"`
	UpdatedByType string     `json:"updated_by_type"`
	UpdatedByID   uuid.UUID  `json:"updated_by_id"`
	ArchivedAt    *time.Time `json:"archived_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type DocDetail struct {
	DocSummary
	BlockAuthors []BlockAuthor `json:"block_authors"`
	Content      string        `json:"content"`
}

type DocRevision struct {
	BlockAuthors  json.RawMessage `json:"block_authors"`
	RunID         *uuid.UUID      `json:"run_id"`
	Source        json.RawMessage `json:"source"`
	GroupRevision int32           `json:"group_revision"`
	ID            uuid.UUID       `json:"id"`
	WorkspaceID   uuid.UUID       `json:"workspace_id"`
	DocID         uuid.UUID       `json:"doc_id"`
	Revision      int32           `json:"revision"`
	Title         string          `json:"title"`
	Content       string          `json:"content"`
	Summary       string          `json:"summary"`
	AuthorType    string          `json:"author_type"`
	AuthorID      uuid.UUID       `json:"author_id"`
	CreatedAt     time.Time       `json:"created_at"`
}

type DocComment struct {
	ID           uuid.UUID  `json:"id"`
	WorkspaceID  uuid.UUID  `json:"workspace_id"`
	DocID        uuid.UUID  `json:"doc_id"`
	ParentID     *uuid.UUID `json:"parent_id"`
	AnchorQuote  string     `json:"anchor_quote"`
	AnchorPrefix string     `json:"anchor_prefix"`
	AnchorSuffix string     `json:"anchor_suffix"`
	Body         string     `json:"body"`
	AuthorType   string     `json:"author_type"`
	AuthorID     uuid.UUID  `json:"author_id"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	ResolvedBy   *uuid.UUID `json:"resolved_by"`
	ChatID       *uuid.UUID `json:"chat_id"`
	RunID        *uuid.UUID `json:"run_id"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type ListDocsInput struct {
	ProjectFilter   string
	IncludeArchived bool
}

type CreateDocInput struct {
	Title     string
	Content   string
	Icon      string
	ParentID  *uuid.UUID
	ProjectID *uuid.UUID
}

type UpdateDocInput struct {
	edit             *EditDocInput
	ExpectedRevision int32
	Title            *string
	Content          *string
	Icon             *string
	SetProject       bool
	ProjectID        *uuid.UUID
	Summary          *string
	Archived         *bool
}

type MoveDocInput struct {
	ParentID *uuid.UUID
	Position *float64
}

type RollbackDocInput struct {
	TargetRevision   int32
	ExpectedRevision int32
}

type CreateDocCommentInput struct {
	Body           string
	ParentID       *uuid.UUID
	AnchorQuote    string
	AnchorPrefix   string
	AnchorSuffix   string
	MentionAgentID *uuid.UUID
}

type UpdateDocCommentInput struct {
	Body     *string
	Resolved *bool
}

type DocService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
	Chats   *ChatService
	Inbox   *InboxService
}

func NewDocService(pool *pgxpool.Pool, queries *db.Queries, chats *ChatService, inbox *InboxService, now func() time.Time) *DocService {
	if now == nil {
		now = time.Now
	}
	if chats == nil {
		chats = NewChatService(pool, queries, now, NewRunService(pool, queries, now))
	}
	return &DocService{
		pool:    pool,
		queries: queries,
		now:     now,
		Chats:   chats,
		Inbox:   inbox,
	}
}

func toDocSummaryFromRow(row db.ListDocsRow) DocSummary {
	return DocSummary{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		ProjectID:     pgconv.PtrUUID(row.ProjectID),
		ParentID:      pgconv.PtrUUID(row.ParentID),
		Title:         row.Title,
		Icon:          row.Icon,
		Position:      row.Position,
		Revision:      row.Revision,
		CreatedByType: row.CreatedByType,
		CreatedByID:   row.CreatedByID,
		UpdatedByType: row.UpdatedByType,
		UpdatedByID:   row.UpdatedByID,
		ArchivedAt:    pgconv.PtrTimestamptz(row.ArchivedAt),
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}
}

func toDocDetail(row db.Doc) DocDetail {
	return DocDetail{
		DocSummary: DocSummary{
			ID:            row.ID,
			WorkspaceID:   row.WorkspaceID,
			ProjectID:     pgconv.PtrUUID(row.ProjectID),
			ParentID:      pgconv.PtrUUID(row.ParentID),
			Title:         row.Title,
			Icon:          row.Icon,
			Position:      row.Position,
			Revision:      row.Revision,
			CreatedByType: row.CreatedByType,
			CreatedByID:   row.CreatedByID,
			UpdatedByType: row.UpdatedByType,
			UpdatedByID:   row.UpdatedByID,
			ArchivedAt:    pgconv.PtrTimestamptz(row.ArchivedAt),
			CreatedAt:     row.CreatedAt,
			UpdatedAt:     row.UpdatedAt,
		},
		Content: row.Content,
	}
}

func toDocRevision(row db.DocRevision) DocRevision {
	return DocRevision{
		BlockAuthors: row.BlockAuthors, RunID: pgconv.PtrUUID(row.RunID), Source: row.Source, GroupRevision: row.GroupRevision,
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		DocID:       row.DocID,
		Revision:    row.Revision,
		Title:       row.Title,
		Content:     row.Content,
		Summary:     row.Summary,
		AuthorType:  row.AuthorType,
		AuthorID:    row.AuthorID,
		CreatedAt:   row.CreatedAt,
	}
}

func toDocComment(row db.DocComment) DocComment {
	return DocComment{
		ID:           row.ID,
		WorkspaceID:  row.WorkspaceID,
		DocID:        row.DocID,
		ParentID:     pgconv.PtrUUID(row.ParentID),
		AnchorQuote:  row.AnchorQuote,
		AnchorPrefix: row.AnchorPrefix,
		AnchorSuffix: row.AnchorSuffix,
		Body:         row.Body,
		AuthorType:   row.AuthorType,
		AuthorID:     row.AuthorID,
		ResolvedAt:   pgconv.PtrTimestamptz(row.ResolvedAt),
		ResolvedBy:   pgconv.PtrUUID(row.ResolvedBy),
		ChatID:       pgconv.PtrUUID(row.ChatID),
		RunID:        pgconv.PtrUUID(row.RunID),
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}
}

func validateDocTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > maxDocTitleRunes || strings.ContainsFunc(title, unicode.IsControl) {
		return "", ErrValidation{Field: "title", Message: "title must be 1 to 300 characters without control characters"}
	}
	return title, nil
}

func validateDocIcon(raw string) (string, error) {
	icon := strings.TrimSpace(raw)
	if icon == "" {
		return "doc", nil
	}
	if !utf8.ValidString(icon) || utf8.RuneCountInString(icon) > maxDocIconRunes || strings.ContainsFunc(icon, unicode.IsControl) {
		return "", ErrValidation{Field: "icon", Message: "icon must be at most 64 characters without control characters"}
	}
	return icon, nil
}

func validateDocContent(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || len(raw) > maxDocContentSize {
		return "", ErrValidation{Field: "content", Message: "content must be valid UTF-8 up to 2 MiB without null bytes"}
	}
	return raw, nil
}

func validateDocSummary(raw string) (string, error) {
	summary := strings.TrimSpace(raw)
	if !utf8.ValidString(summary) || strings.ContainsRune(summary, 0) || utf8.RuneCountInString(summary) > maxDocSummarySize {
		return "", ErrValidation{Field: "summary", Message: "summary must be at most 500 characters"}
	}
	return summary, nil
}

func validateDocAnchor(raw, field string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || utf8.RuneCountInString(raw) > maxDocAnchorRunes {
		return "", ErrValidation{Field: field, Message: "anchor text must be at most 10000 characters"}
	}
	return raw, nil
}

func checkDocWorkspaceActor(ctx context.Context, wsID uuid.UUID, actor Actor) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	if run, ok := RunPrincipalFrom(ctx); ok && run.WorkspaceID != wsID {
		return ErrRunForbidden
	}
	return nil
}

func validateDocTreePlacement(rows []db.ListWorkspaceDocParentsRow, movingID uuid.UUID, newParentID *uuid.UUID) error {
	parentOf := make(map[uuid.UUID]pgtype.UUID, len(rows))
	childrenOf := make(map[uuid.UUID][]uuid.UUID, len(rows))
	for _, r := range rows {
		parentOf[r.ID] = r.ParentID
		if r.ParentID.Valid && r.ID != movingID {
			childrenOf[r.ParentID.Bytes] = append(childrenOf[r.ParentID.Bytes], r.ID)
		}
	}

	ancestors := 0
	if newParentID != nil {
		if *newParentID == uuid.Nil {
			return ErrValidation{Field: "parent_id", Message: "parent document not found"}
		}
		if movingID != uuid.Nil && *newParentID == movingID {
			return ErrValidation{Field: "parent_id", Message: "cannot move a document into itself"}
		}
		if _, exists := parentOf[*newParentID]; !exists {
			return ErrValidation{Field: "parent_id", Message: "parent document must belong to this workspace"}
		}
		visited := make(map[uuid.UUID]struct{}, maxDocTreeDepth+2)
		cur := *newParentID
		for {
			if movingID != uuid.Nil && cur == movingID {
				return ErrValidation{Field: "parent_id", Message: "cannot move a document into its own descendant"}
			}
			if _, seen := visited[cur]; seen {
				return ErrValidation{Field: "parent_id", Message: "document hierarchy contains a cycle"}
			}
			visited[cur] = struct{}{}
			ancestors++
			if ancestors >= maxDocTreeDepth {
				return ErrValidation{Field: "parent_id", Message: "document tree depth cannot exceed 32"}
			}
			next, exists := parentOf[cur]
			if !exists || !next.Valid {
				break
			}
			cur = next.Bytes
		}
	}

	subtreeHeight := 1
	if movingID != uuid.Nil {
		type item struct {
			id    uuid.UUID
			depth int
		}
		seen := map[uuid.UUID]struct{}{movingID: {}}
		queue := []item{{id: movingID, depth: 1}}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur.depth > subtreeHeight {
				subtreeHeight = cur.depth
			}
			for _, child := range childrenOf[cur.id] {
				if _, ok := seen[child]; ok {
					continue
				}
				seen[child] = struct{}{}
				queue = append(queue, item{id: child, depth: cur.depth + 1})
			}
		}
	}

	if ancestors+subtreeHeight > maxDocTreeDepth {
		return ErrValidation{Field: "parent_id", Message: "document tree depth cannot exceed 32"}
	}
	return nil
}

func docViewer(ctx context.Context) (bool, uuid.UUID) {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return true, run.TriggerUserID
	}
	if viewer, ok := ViewerFromContext(ctx); ok {
		return true, viewer.UserID
	}
	if actor, err := ActorFromContext(ctx); err == nil {
		return true, actor.ID
	}
	return false, uuid.Nil
}

func visibleDocProject(ctx context.Context, q *db.Queries, ws uuid.UUID, project pgtype.UUID) error {
	filter, user := docViewer(ctx)
	if !filter || !project.Valid {
		return nil
	}
	row, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: ws, ID: project.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDocNotFound
	}
	if err != nil {
		return err
	}
	ok, err := isProjectVisibleToUser(ctx, q, row, user)
	if err != nil {
		return err
	}
	if !ok {
		return ErrDocNotFound
	}
	return nil
}

func visibleDoc(ctx context.Context, q *db.Queries, ws, id uuid.UUID, lock bool) (db.Doc, error) {
	var row db.Doc
	var err error
	if lock {
		row, err = q.LockDocForWrite(ctx, db.LockDocForWriteParams{WorkspaceID: ws, ID: id})
	} else {
		row, err = q.GetDoc(ctx, db.GetDocParams{WorkspaceID: ws, ID: id})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrDocNotFound
	}
	if err != nil {
		return row, err
	}
	return row, visibleDocProject(ctx, q, ws, row.ProjectID)
}

func (s *DocService) List(ctx context.Context, wsID uuid.UUID, in ListDocsInput) ([]DocSummary, error) {
	filterViewer, viewerUserID := docViewer(ctx)
	params := db.ListDocsParams{
		WorkspaceID:     wsID,
		IncludeArchived: in.IncludeArchived,
		FilterViewer:    filterViewer,
		ViewerUserID:    viewerUserID,
	}
	filter := strings.TrimSpace(in.ProjectFilter)
	if filter != "" {
		params.FilterProject = true
		if filter == "none" {
			params.ProjectUnassigned = true
		} else {
			pid, err := uuid.Parse(filter)
			if err != nil || pid == uuid.Nil {
				return nil, ErrValidation{Field: "project_id", Message: "project_id must be a valid UUID or none"}
			}
			params.ProjectID = pgconv.UUID(pid)
		}
	}
	rows, err := s.queries.ListDocs(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list docs: %w", err)
	}
	out := make([]DocSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, toDocSummaryFromRow(r))
	}
	return out, nil
}

func (s *DocService) Get(ctx context.Context, wsID, id uuid.UUID) (DocDetail, error) {
	row, err := s.queries.GetDoc(ctx, db.GetDocParams{WorkspaceID: wsID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return DocDetail{}, ErrDocNotFound
	}
	if err != nil {
		return DocDetail{}, fmt.Errorf("get doc: %w", err)
	}
	if err := visibleDocProject(ctx, s.queries, wsID, row.ProjectID); err != nil {
		return DocDetail{}, err
	}
	rev, err := s.queries.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: row.Revision})
	if err != nil {
		return DocDetail{}, err
	}
	out := toDocDetail(row)
	out.BlockAuthors, err = revisionAuthors(rev)
	return out, err
}

func (s *DocService) Create(ctx context.Context, wsID uuid.UUID, actor Actor, in CreateDocInput) (DocDetail, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocDetail{}, err
	}
	title, err := validateDocTitle(in.Title)
	if err != nil {
		return DocDetail{}, err
	}
	content, err := validateDocContent(in.Content)
	if err != nil {
		return DocDetail{}, err
	}
	icon, err := validateDocIcon(in.Icon)
	if err != nil {
		return DocDetail{}, err
	}

	var out DocDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for doc create: %w", err)
		}
		if in.ProjectID != nil {
			if *in.ProjectID == uuid.Nil {
				return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
			}
			if err := visibleDocProject(ctx, q, wsID, pgconv.UUID(*in.ProjectID)); err != nil {
				return err
			}
			if _, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: *in.ProjectID}); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				}
				return fmt.Errorf("validate doc project: %w", err)
			}
		}
		if in.ParentID != nil {
			parents, err := q.ListWorkspaceDocParents(ctx, wsID)
			if err != nil {
				return fmt.Errorf("list doc hierarchy: %w", err)
			}
			if in.ParentID != nil {
				if _, err := visibleDoc(ctx, q, wsID, *in.ParentID, false); err != nil {
					return err
				}
			}
			if err := validateDocTreePlacement(parents, uuid.Nil, in.ParentID); err != nil {
				return err
			}
		}
		parentParam := pgconv.UUIDPtr(in.ParentID)
		pos, err := q.NextDocPosition(ctx, db.NextDocPositionParams{
			WorkspaceID: wsID,
			ParentID:    parentParam,
		})
		if err != nil {
			return fmt.Errorf("next doc position: %w", err)
		}
		now := s.now()
		if err := validateDocMentions(ctx, q, wsID, ParseMentions(content)); err != nil {
			return err
		}
		created, err := q.CreateDoc(ctx, db.CreateDocParams{
			WorkspaceID: wsID,
			ProjectID:   pgconv.UUIDPtr(in.ProjectID),
			ParentID:    parentParam,
			Title:       title,
			Content:     content,
			Icon:        icon,
			Position:    pos,
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Now:         now,
		})
		if err != nil {
			return fmt.Errorf("create doc: %w", err)
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       created.ID,
			Revision:    1,
			Title:       created.Title,
			Content:     created.Content,
			Summary:     "Initial version",
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create initial doc revision: %w", err)
		}
		out, err = finishDocRevision(ctx, q, created, rev, nil)
		return err
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) Update(ctx context.Context, wsID, id uuid.UUID, actor Actor, in UpdateDocInput) (DocDetail, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocDetail{}, err
	}
	if in.edit == nil && in.ExpectedRevision < 1 {
		return DocDetail{}, ErrValidation{Field: "expected_revision", Message: "expected_revision must be a positive integer"}
	}
	var newTitle *string
	if in.Title != nil {
		t, err := validateDocTitle(*in.Title)
		if err != nil {
			return DocDetail{}, err
		}
		newTitle = &t
	}
	var newContent *string
	if in.Content != nil {
		c, err := validateDocContent(*in.Content)
		if err != nil {
			return DocDetail{}, err
		}
		newContent = &c
	}
	var newIcon *string
	if in.Icon != nil {
		ic, err := validateDocIcon(*in.Icon)
		if err != nil {
			return DocDetail{}, err
		}
		newIcon = &ic
	}
	summary := ""
	if in.Summary != nil {
		var err error
		summary, err = validateDocSummary(*in.Summary)
		if err != nil {
			return DocDetail{}, err
		}
	}

	var out DocDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.SetProject && in.ProjectID != nil {
			if *in.ProjectID == uuid.Nil {
				return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
			}
			if err := visibleDocProject(ctx, q, wsID, pgconv.UUID(*in.ProjectID)); err != nil {
				return err
			}
			if _, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: *in.ProjectID}); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				}
				return fmt.Errorf("validate doc project: %w", err)
			}
		}

		current, err := visibleDoc(ctx, q, wsID, id, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc for update: %w", err)
		}
		if in.edit != nil {
			replacement, reason := applyDocEdit(current.Content, *in.edit)
			if reason != "" {
				return &DocRevisionConflictError{Code: "doc_edit_failed", Reason: reason, CurrentDoc: toDocDetail(current)}
			}
			if replacement == current.Content {
				out = toDocDetail(current)
				rev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: current.Revision})
				if err != nil {
					return err
				}
				out.BlockAuthors, err = revisionAuthors(rev)
				return err
			}
			newContent = &replacement
		} else if current.Revision != in.ExpectedRevision {
			conflict := &DocRevisionConflictError{CurrentDoc: toDocDetail(current)}
			if newContent == nil || newIcon != nil && *newIcon != current.Icon || in.SetProject || in.Archived != nil {
				return conflict
			}
			base, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: in.ExpectedRevision})
			if errors.Is(err, pgx.ErrNoRows) {
				return conflict
			}
			if err != nil {
				return err
			}
			conflict.Code = "doc_merge_conflict"
			if newTitle != nil && *newTitle != current.Title {
				if *newTitle == base.Title {
					newTitle = nil
				} else if current.Title != base.Title {
					return conflict
				}
			}
			merged, ok := docmerge.Merge(base.Content, current.Content, *newContent)
			if !ok {
				return conflict
			}
			newContent = &merged
		}
		if newContent != nil {
			if err := validateDocMentions(ctx, q, wsID, ParseMentions(*newContent)); err != nil {
				return err
			}
			if _, err := validateDocContent(*newContent); err != nil {
				return err
			}
		}

		title := current.Title
		if newTitle != nil {
			title = *newTitle
		}
		content := current.Content
		if newContent != nil {
			content = *newContent
		}
		icon := current.Icon
		if newIcon != nil {
			icon = *newIcon
		}
		projectID := current.ProjectID
		if in.SetProject {
			projectID = pgconv.UUIDPtr(in.ProjectID)
		}
		now := s.now()
		archivedAt := current.ArchivedAt
		if in.Archived != nil {
			if *in.Archived {
				if !archivedAt.Valid {
					archivedAt = pgconv.Timestamptz(now)
				}
			} else {
				archivedAt = pgtype.Timestamptz{}
			}
		}

		updated, err := q.UpdateDocOptimistic(ctx, db.UpdateDocOptimisticParams{
			Title:            title,
			Content:          content,
			Icon:             icon,
			ProjectID:        projectID,
			ArchivedAt:       archivedAt,
			UpdatedByType:    actor.Type,
			UpdatedByID:      actor.ID,
			UpdatedAt:        now,
			WorkspaceID:      wsID,
			ID:               id,
			ExpectedRevision: current.Revision,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			latest, latestErr := visibleDoc(ctx, q, wsID, id, true)
			if errors.Is(latestErr, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			if latestErr != nil {
				return fmt.Errorf("reload doc after conflict: %w", latestErr)
			}
			return &DocRevisionConflictError{CurrentDoc: toDocDetail(latest)}
		}
		if err != nil {
			return fmt.Errorf("update doc optimistic: %w", err)
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       updated.ID,
			Revision:    updated.Revision,
			Title:       updated.Title,
			Content:     updated.Content,
			Summary:     summary,
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create doc revision: %w", err)
		}
		out, err = finishDocRevision(ctx, q, updated, rev, nil)
		return err
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) Move(ctx context.Context, wsID, id uuid.UUID, actor Actor, in MoveDocInput) (DocDetail, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocDetail{}, err
	}
	if in.Position != nil && (math.IsNaN(*in.Position) || math.IsInf(*in.Position, 0)) {
		return DocDetail{}, ErrValidation{Field: "position", Message: "position must be finite"}
	}
	if in.ParentID != nil && *in.ParentID == id {
		return DocDetail{}, ErrValidation{Field: "parent_id", Message: "cannot move a document into itself"}
	}

	var out DocDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for doc move: %w", err)
		}
		if _, err := visibleDoc(ctx, q, wsID, id, true); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock doc for move: %w", err)
		}
		parents, err := q.ListWorkspaceDocParents(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list doc hierarchy: %w", err)
		}
		if in.ParentID != nil {
			if _, err := visibleDoc(ctx, q, wsID, *in.ParentID, false); err != nil {
				return err
			}
		}
		if err := validateDocTreePlacement(parents, id, in.ParentID); err != nil {
			return err
		}
		parentParam := pgconv.UUIDPtr(in.ParentID)
		pos := 0.0
		if in.Position != nil {
			pos = *in.Position
		} else {
			pos, err = q.NextDocPosition(ctx, db.NextDocPositionParams{
				WorkspaceID: wsID,
				ParentID:    parentParam,
			})
			if err != nil {
				return fmt.Errorf("next doc position: %w", err)
			}
		}
		moved, err := q.MoveDoc(ctx, db.MoveDocParams{
			ParentID:      parentParam,
			Position:      pos,
			UpdatedByType: actor.Type,
			UpdatedByID:   actor.ID,
			UpdatedAt:     s.now(),
			WorkspaceID:   wsID,
			ID:            id,
		})
		if err != nil {
			return fmt.Errorf("move doc: %w", err)
		}
		out = toDocDetail(moved)
		return nil
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor) error {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return err
	}
	if actor.Type == ActorAgent {
		return ErrRunForbidden
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for doc delete: %w", err)
		}
		doc, err := visibleDoc(ctx, q, wsID, id, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("lock doc for delete: %w", err)
		}
		inUse, err := q.IsDocReferencedByDeliverable(ctx, db.IsDocReferencedByDeliverableParams{
			WorkspaceID: wsID,
			DocID:       id,
		})
		if err != nil {
			return fmt.Errorf("check doc deliverable references: %w", err)
		}
		if inUse {
			return ErrDocInUse
		}
		if err := q.ReparentDocChildren(ctx, db.ReparentDocChildrenParams{
			NewParentID: doc.ParentID,
			UpdatedAt:   s.now(),
			WorkspaceID: wsID,
			DocID:       id,
		}); err != nil {
			return fmt.Errorf("reparent doc children: %w", err)
		}
		if err := q.DeleteDocCommentsByDoc(ctx, db.DeleteDocCommentsByDocParams{
			WorkspaceID: wsID,
			DocID:       id,
		}); err != nil {
			return fmt.Errorf("delete doc comments: %w", err)
		}
		if err := q.DeleteDocRevisionsByDoc(ctx, db.DeleteDocRevisionsByDocParams{
			WorkspaceID: wsID,
			DocID:       id,
		}); err != nil {
			return fmt.Errorf("delete doc revisions: %w", err)
		}
		if err := q.DeleteDoc(ctx, db.DeleteDocParams{
			WorkspaceID: wsID,
			ID:          id,
		}); err != nil {
			return fmt.Errorf("delete doc: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventDocDeleted, id)
	return nil
}

func (s *DocService) ListRevisions(ctx context.Context, wsID, docID uuid.UUID) ([]DocRevision, error) {
	if _, err := visibleDoc(ctx, s.queries, wsID, docID, false); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDocNotFound
		}
		return nil, fmt.Errorf("load doc for revisions: %w", err)
	}
	rows, err := s.queries.ListDocRevisions(ctx, db.ListDocRevisionsParams{
		WorkspaceID: wsID,
		DocID:       docID,
	})
	if err != nil {
		return nil, fmt.Errorf("list doc revisions: %w", err)
	}
	out := make([]DocRevision, 0, len(rows))
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].GroupRevision != r.GroupRevision || r.GroupRevision == 0 {
			out = append(out, toDocRevision(r))
		}
	}
	return out, nil
}

func (s *DocService) Rollback(ctx context.Context, wsID, docID uuid.UUID, actor Actor, in RollbackDocInput) (DocDetail, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocDetail{}, err
	}
	if in.TargetRevision < 1 {
		return DocDetail{}, ErrValidation{Field: "target_revision", Message: "target_revision must be a positive integer"}
	}
	if in.ExpectedRevision < 1 {
		return DocDetail{}, ErrValidation{Field: "expected_revision", Message: "expected_revision must be a positive integer"}
	}

	var out DocDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		current, err := visibleDoc(ctx, q, wsID, docID, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc for rollback: %w", err)
		}
		if current.Revision != in.ExpectedRevision {
			return &DocRevisionConflictError{CurrentDoc: toDocDetail(current)}
		}
		targetRev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       docID,
			Revision:    in.TargetRevision,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrValidation{Field: "target_revision", Message: "target revision not found"}
		}
		if err != nil {
			return fmt.Errorf("load target doc revision: %w", err)
		}

		now := s.now()
		updated, err := q.UpdateDocOptimistic(ctx, db.UpdateDocOptimisticParams{
			Title:            targetRev.Title,
			Content:          targetRev.Content,
			Icon:             current.Icon,
			ProjectID:        current.ProjectID,
			ArchivedAt:       current.ArchivedAt,
			UpdatedByType:    actor.Type,
			UpdatedByID:      actor.ID,
			UpdatedAt:        now,
			WorkspaceID:      wsID,
			ID:               docID,
			ExpectedRevision: in.ExpectedRevision,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			latest, latestErr := visibleDoc(ctx, q, wsID, docID, true)
			if errors.Is(latestErr, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			if latestErr != nil {
				return fmt.Errorf("reload doc after rollback conflict: %w", latestErr)
			}
			return &DocRevisionConflictError{CurrentDoc: toDocDetail(latest)}
		}
		if err != nil {
			return fmt.Errorf("rollback doc optimistic: %w", err)
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       updated.ID,
			Revision:    updated.Revision,
			Title:       updated.Title,
			Content:     updated.Content,
			Summary:     fmt.Sprintf("Rollback to v%d", in.TargetRevision),
			AuthorType:  actor.Type,
			AuthorID:    actor.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create rollback doc revision: %w", err)
		}
		out, err = finishDocRevision(ctx, q, updated, rev, &targetRev)
		return err
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) ListComments(ctx context.Context, wsID, docID uuid.UUID) ([]DocComment, error) {
	if _, err := visibleDoc(ctx, s.queries, wsID, docID, false); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDocNotFound
		}
		return nil, fmt.Errorf("load doc for comments: %w", err)
	}
	rows, err := s.queries.ListDocComments(ctx, db.ListDocCommentsParams{
		WorkspaceID: wsID,
		DocID:       docID,
	})
	if err != nil {
		return nil, fmt.Errorf("list doc comments: %w", err)
	}
	out := make([]DocComment, 0, len(rows))
	for _, r := range rows {
		out = append(out, toDocComment(r))
	}
	return out, nil
}

func resolveDocMentionAgent(ctx context.Context, q *db.Queries, wsID uuid.UUID, explicitID *uuid.UUID, body string) (*db.Agent, error) {
	if explicitID != nil {
		if *explicitID == uuid.Nil {
			return nil, ErrValidation{Field: "mention_agent_id", Message: "agent must be active in this workspace"}
		}
		ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: *explicitID})
		if errors.Is(err, pgx.ErrNoRows) || ag.ArchivedAt.Valid {
			return nil, ErrValidation{Field: "mention_agent_id", Message: "agent must be active in this workspace"}
		}
		if err != nil {
			return nil, fmt.Errorf("load mentioned agent: %w", err)
		}
		return &ag, nil
	}

	for _, m := range ParseMentions(body) {
		if m.Type == ActorAgent {
			ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: m.ID})
			if errors.Is(err, pgx.ErrNoRows) || ag.ArchivedAt.Valid {
				return nil, ErrValidation{Field: "body", Message: "mentioned agent must be active in this workspace"}
			}
			if err != nil {
				return nil, fmt.Errorf("load inline mentioned agent: %w", err)
			}
			return &ag, nil
		}
	}

	if !strings.Contains(body, "@") {
		return nil, nil
	}
	agents, err := q.ListAgents(ctx, db.ListAgentsParams{WorkspaceID: wsID, IncludeArchived: false})
	if err != nil {
		return nil, fmt.Errorf("list agents for mention match: %w", err)
	}
	slices.SortFunc(agents, func(a, b db.Agent) int {
		return cmp.Compare(len(b.Name), len(a.Name))
	})
	lowerBody := strings.ToLower(body)
	for _, ag := range agents {
		name := strings.TrimSpace(ag.Name)
		if name == "" {
			continue
		}
		needle := "@" + strings.ToLower(name)
		searchFrom := 0
		for {
			idx := strings.Index(lowerBody[searchFrom:], needle)
			if idx < 0 {
				break
			}
			pos := searchFrom + idx
			end := pos + len(needle)
			prevOK := pos == 0
			if !prevOK {
				prevRune, _ := utf8.DecodeLastRuneInString(lowerBody[:pos])
				prevOK = !unicode.IsLetter(prevRune) && !unicode.IsDigit(prevRune)
			}
			nextOK := end == len(lowerBody)
			if !nextOK {
				nextRune, _ := utf8.DecodeRuneInString(lowerBody[end:])
				nextOK = !unicode.IsLetter(nextRune) && !unicode.IsDigit(nextRune) && nextRune != '_' && nextRune != '-'
			}
			if prevOK && nextOK {
				matched := ag
				return &matched, nil
			}
			searchFrom = pos + 1
		}
	}
	return nil, nil
}

func buildDocWakeupTitle(docTitle string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(docTitle))
	full := "Doc: " + clean
	runes := []rune(full)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return full
}

func buildDocWakeupPrompt(doc db.Doc, anchorQuote, commentBody string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You have been summoned on workspace document %q (ID: %s, current revision: %d).\n\n", doc.Title, doc.ID, doc.Revision)
	if strings.TrimSpace(anchorQuote) != "" {
		fmt.Fprintf(&b, "Quoted passage:\n> %s\n\n", strings.ReplaceAll(strings.TrimSpace(anchorQuote), "\n", "\n> "))
	}
	fmt.Fprintf(&b, "Comment:\n%s\n\n", strings.TrimSpace(commentBody))
	fmt.Fprintf(&b, "Instructions:\n")
	fmt.Fprintf(&b, "1. Read the full document using `baton doc get %s` (or MCP `baton_doc_get`).\n", doc.ID)
	fmt.Fprintf(&b, "2. If edits are needed, update the document using `baton doc update %s --expected-revision %d --content-file <path> --summary \"...\"` (or MCP `baton_doc_update`).\n", doc.ID, doc.Revision)
	fmt.Fprintf(&b, "3. Reply in this chat summarizing your review or revision.")
	return b.String()
}

func (s *DocService) CreateComment(ctx context.Context, wsID, docID uuid.UUID, actor Actor, in CreateDocCommentInput) (DocComment, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocComment{}, err
	}
	body, err := validateCommentBody(in.Body)
	if err != nil {
		return DocComment{}, err
	}
	anchorQuote, err := validateDocAnchor(in.AnchorQuote, "anchor_quote")
	if err != nil {
		return DocComment{}, err
	}
	anchorPrefix, err := validateDocAnchor(in.AnchorPrefix, "anchor_prefix")
	if err != nil {
		return DocComment{}, err
	}
	anchorSuffix, err := validateDocAnchor(in.AnchorSuffix, "anchor_suffix")
	if err != nil {
		return DocComment{}, err
	}

	var (
		out         DocComment
		docRow      db.Doc
		parentRow   *db.DocComment
		wokenChat   *db.Chat
		wokenResult SendChatMessageResult
		wokenAgent  *db.Agent
	)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		doc, err := visibleDoc(ctx, q, wsID, docID, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc for comment: %w", err)
		}
		if err := validateDocMentions(ctx, q, wsID, ParseMentions(body)); err != nil {
			return err
		}
		docRow = doc

		if in.ParentID != nil {
			if *in.ParentID == uuid.Nil {
				return ErrValidation{Field: "parent_id", Message: "parent comment not found"}
			}
			parent, err := q.GetDocComment(ctx, db.GetDocCommentParams{
				WorkspaceID: wsID,
				DocID:       docID,
				ID:          *in.ParentID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "parent_id", Message: "parent comment not found"}
			}
			if err != nil {
				return fmt.Errorf("load parent doc comment: %w", err)
			}
			parentRow = &parent
		}

		var chatID, runID pgtype.UUID
		// Inline @Agent wakeup ONLY runs for human member actors, NEVER for agent actors (prevents loops).
		if actor.Type == ActorMember {
			agent, err := resolveDocMentionAgent(ctx, q, wsID, in.MentionAgentID, body)
			if err != nil {
				return err
			}
			if agent != nil && s.Chats != nil {
				prompt := buildDocWakeupPrompt(doc, anchorQuote, body)
				chat, chatRes, err := s.Chats.startChat(ctx, q, wsID, actor.ID, CreateChatInput{
					AgentID:    agent.ID,
					Title:      buildDocWakeupTitle(doc.Title),
					Visibility: ChatVisibilityWorkspace,
					AutoMode:   true,
				}, prompt)
				if err != nil {
					return err
				}
				chatID = pgconv.UUID(chat.ID)
				if chatRes.Run != nil {
					runID = pgconv.UUID(chatRes.Run.ID)
				}
				wokenChat = &chat
				wokenResult = chatRes
				wokenAgent = agent
			}
		}

		created, err := q.CreateDocComment(ctx, db.CreateDocCommentParams{
			WorkspaceID:  wsID,
			DocID:        docID,
			ParentID:     pgconv.UUIDPtr(in.ParentID),
			AnchorQuote:  anchorQuote,
			AnchorPrefix: anchorPrefix,
			AnchorSuffix: anchorSuffix,
			Body:         body,
			AuthorType:   actor.Type,
			AuthorID:     actor.ID,
			ChatID:       chatID,
			RunID:        runID,
			Now:          s.now(),
		})
		if err != nil {
			return fmt.Errorf("create doc comment: %w", err)
		}
		out = toDocComment(created)
		return nil
	})
	if err != nil {
		return DocComment{}, err
	}

	s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: out.ID, DocID: docID})
	if wokenChat != nil && s.Chats != nil {
		s.Chats.publishSentMessage(*wokenChat, actor.ID, wokenResult)
	}
	if s.Inbox != nil {
		actorID := actor.ID
		recipients := make(map[uuid.UUID]struct{})
		if docRow.CreatedByType == ActorMember && docRow.CreatedByID != uuid.Nil && !(actor.Type == ActorMember && docRow.CreatedByID == actor.ID) {
			recipients[docRow.CreatedByID] = struct{}{}
		}
		if parentRow != nil && parentRow.AuthorType == ActorMember && parentRow.AuthorID != uuid.Nil && !(actor.Type == ActorMember && parentRow.AuthorID == actor.ID) {
			recipients[parentRow.AuthorID] = struct{}{}
		}
		for userID := range recipients {
			s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
				WorkspaceID: wsID,
				UserID:      userID,
				Kind:        "doc_comment",
				Title:       fmt.Sprintf("New comment on doc: %s", docRow.Title),
				Body:        out.Body,
				ActorType:   actor.Type,
				ActorID:     &actorID,
				Details: map[string]any{
					"doc_id":     docID,
					"comment_id": out.ID,
				},
			})
		}
		if wokenAgent != nil && wokenChat != nil {
			agentID := wokenAgent.ID
			details := map[string]any{
				"doc_id":     docID,
				"comment_id": out.ID,
				"chat_id":    wokenChat.ID,
			}
			if out.RunID != nil {
				details["run_id"] = *out.RunID
			}
			s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
				WorkspaceID: wsID,
				UserID:      actor.ID,
				Kind:        "doc_agent_wakeup",
				Title:       fmt.Sprintf("%s summoned on doc: %s", wokenAgent.Name, docRow.Title),
				Body:        out.Body,
				ActorType:   ActorAgent,
				ActorID:     &agentID,
				Details:     details,
			})
		}
	}
	return out, nil
}

func (s *DocService) UpdateComment(ctx context.Context, wsID, docID, commentID uuid.UUID, actor Actor, role string, in UpdateDocCommentInput) (DocComment, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocComment{}, err
	}
	if in.Body == nil && in.Resolved == nil {
		return DocComment{}, ErrValidation{Field: "body", Message: "expected body or resolved"}
	}
	var validatedBody *string
	if in.Body != nil {
		b, err := validateCommentBody(*in.Body)
		if err != nil {
			return DocComment{}, err
		}
		validatedBody = &b
	}

	var out DocComment
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := visibleDoc(ctx, q, wsID, docID, true); err != nil {
			return err
		}
		existing, err := q.GetDocComment(ctx, db.GetDocCommentParams{
			WorkspaceID: wsID,
			DocID:       docID,
			ID:          commentID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocCommentNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc comment for update: %w", err)
		}
		isAuthor := existing.AuthorType == actor.Type && existing.AuthorID == actor.ID
		if validatedBody != nil && !isAuthor && !CanAdministerWorkspace(role) {
			return ErrDocCommentForbidden
		}

		body := existing.Body
		if validatedBody != nil {
			body = *validatedBody
		}
		now := s.now()
		resolvedAt := existing.ResolvedAt
		resolvedBy := existing.ResolvedBy
		if in.Resolved != nil {
			if *in.Resolved {
				resolvedAt = pgconv.Timestamptz(now)
				resolvedBy = pgconv.UUID(actor.ID)
			} else {
				resolvedAt = pgtype.Timestamptz{}
				resolvedBy = pgtype.UUID{}
			}
		}

		updated, err := q.UpdateDocComment(ctx, db.UpdateDocCommentParams{
			Body:        body,
			ResolvedAt:  resolvedAt,
			ResolvedBy:  resolvedBy,
			UpdatedAt:   now,
			WorkspaceID: wsID,
			DocID:       docID,
			ID:          commentID,
		})
		if err != nil {
			return fmt.Errorf("update doc comment: %w", err)
		}
		out = toDocComment(updated)
		return nil
	})
	if err != nil {
		return DocComment{}, err
	}
	s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: out.ID, DocID: docID})
	return out, nil
}

func (s *DocService) DeleteComment(ctx context.Context, wsID, docID, commentID uuid.UUID, actor Actor, role string) error {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := visibleDoc(ctx, q, wsID, docID, true); err != nil {
			return err
		}
		existing, err := q.GetDocComment(ctx, db.GetDocCommentParams{
			WorkspaceID: wsID,
			DocID:       docID,
			ID:          commentID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocCommentNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc comment for delete: %w", err)
		}
		isAuthor := existing.AuthorType == actor.Type && existing.AuthorID == actor.ID
		if !isAuthor && !CanAdministerWorkspace(role) {
			return ErrDocCommentForbidden
		}
		now := s.now()
		if err := q.ReparentDocCommentReplies(ctx, db.ReparentDocCommentRepliesParams{
			NewParentID: existing.ParentID,
			UpdatedAt:   now,
			WorkspaceID: wsID,
			DocID:       docID,
			CommentID:   commentID,
		}); err != nil {
			return fmt.Errorf("reparent doc comment replies: %w", err)
		}
		if err := q.DeleteDocComment(ctx, db.DeleteDocCommentParams{
			WorkspaceID: wsID,
			DocID:       docID,
			ID:          commentID,
		}); err != nil {
			return fmt.Errorf("delete doc comment: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: commentID, DocID: docID})
	return nil
}

func (s *DocService) OnProjectDeleted(ctx context.Context, tx pgx.Tx, wsID, projectID uuid.UUID) error {
	if err := s.queries.WithTx(tx).ClearDocsProject(ctx, db.ClearDocsProjectParams{
		UpdatedAt:   s.now(),
		WorkspaceID: wsID,
		ProjectID:   projectID,
	}); err != nil {
		return fmt.Errorf("clear docs project on delete: %w", err)
	}
	return nil
}

type DocReference struct {
	Status string `json:"status"`
	Title  string `json:"title,omitempty"`
}

func (s *DocService) Reference(ctx context.Context, ws, id uuid.UUID) (DocReference, error) {
	row, err := s.queries.GetDoc(ctx, db.GetDocParams{WorkspaceID: ws, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return DocReference{Status: "deleted"}, nil
	}
	if err != nil {
		return DocReference{}, err
	}
	if err := visibleDocProject(ctx, s.queries, ws, row.ProjectID); err != nil {
		if errors.Is(err, ErrDocNotFound) {
			return DocReference{Status: "forbidden"}, nil
		}
		return DocReference{}, err
	}
	return DocReference{Status: "visible", Title: row.Title}, nil
}
