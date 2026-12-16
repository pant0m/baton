package service

import (
	"baton/server/internal/docmerge"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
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
	DocVisibilityWorkspace = "workspace"
	DocVisibilityPrivate   = "private"

	maxDocTreeDepth   = 32
	maxDocTitleRunes  = 300
	maxDocIconRunes   = 64
	maxDocContentSize = 2 << 20
	maxDocSummarySize = 500
	maxDocAnchorRunes = 10_000
)

var (
	ErrDocNotFound            = errors.New("document not found")
	ErrDocArchived            = errors.New("document is archived")
	ErrDocInUse               = errors.New("document is referenced by an issue deliverable")
	ErrDocDeleteForbidden     = errors.New("only the creator, creator of the authoring agent, or a workspace admin can delete this item")
	ErrDocCommentNotFound     = errors.New("document comment not found")
	ErrDocCommentForbidden    = errors.New("only the comment author or a workspace admin can modify this comment")
	ErrDocVisibilityForbidden = errors.New("only the document creator can change private visibility")
	ErrDocPrivateHasChildren  = errors.New("cannot make a document with sub-documents private")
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
	FolderID      *uuid.UUID `json:"folder_id"`
	Title         string     `json:"title"`
	Icon          string     `json:"icon"`
	Visibility    string     `json:"visibility"`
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
	Contributors  json.RawMessage `json:"contributors,omitempty"`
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
	ReplyNotice       string      `json:"reply_notice,omitempty"`
	UnavailableAgents []uuid.UUID `json:"unavailable_agents,omitempty"`
	ID                uuid.UUID   `json:"id"`
	WorkspaceID       uuid.UUID   `json:"workspace_id"`
	DocID             uuid.UUID   `json:"doc_id"`
	ParentID          *uuid.UUID  `json:"parent_id"`
	AnchorQuote       string      `json:"anchor_quote"`
	AnchorPrefix      string      `json:"anchor_prefix"`
	AnchorSuffix      string      `json:"anchor_suffix"`
	Body              string      `json:"body"`
	AuthorType        string      `json:"author_type"`
	AuthorID          uuid.UUID   `json:"author_id"`
	ResolvedAt        *time.Time  `json:"resolved_at"`
	ResolvedBy        *uuid.UUID  `json:"resolved_by"`
	ChatID            *uuid.UUID  `json:"chat_id"`
	RunID             *uuid.UUID  `json:"run_id"`
	CreatedAt         time.Time   `json:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
}

type ListDocsInput struct {
	ProjectFilter   string
	FolderFilter    string
	IncludeArchived bool
}

type CreateDocInput struct {
	Title     string
	Content   string
	Icon      string
	ParentID  *uuid.UUID
	FolderID  *uuid.UUID
	ProjectID *uuid.UUID
}

type UpdateDocInput struct {
	live             *LiveSave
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
	FolderID *uuid.UUID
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
	pool       *pgxpool.Pool
	queries    *db.Queries
	now        func() time.Time
	Chats      *ChatService
	Inbox      *InboxService
	purgeNudge chan struct{}
}

func NewDocService(pool *pgxpool.Pool, queries *db.Queries, chats *ChatService, inbox *InboxService, now func() time.Time) *DocService {
	if now == nil {
		now = time.Now
	}
	if chats == nil {
		chats = NewChatService(pool, queries, now, NewRunService(pool, queries, now))
	}
	return &DocService{
		pool:       pool,
		queries:    queries,
		now:        now,
		Chats:      chats,
		Inbox:      inbox,
		purgeNudge: make(chan struct{}, 1),
	}
}

func normalizeDocVisibilityValue(raw string) string {
	if raw == DocVisibilityPrivate {
		return DocVisibilityPrivate
	}
	return DocVisibilityWorkspace
}

func toDocSummaryFromRow(row db.ListDocsRow) DocSummary {
	return DocSummary{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		ProjectID:     pgconv.PtrUUID(row.ProjectID),
		ParentID:      pgconv.PtrUUID(row.ParentID),
		FolderID:      pgconv.PtrUUID(row.FolderID),
		Title:         row.Title,
		Icon:          row.Icon,
		Visibility:    normalizeDocVisibilityValue(row.Visibility),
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
			FolderID:      pgconv.PtrUUID(row.FolderID),
			Title:         row.Title,
			Icon:          row.Icon,
			Visibility:    normalizeDocVisibilityValue(row.Visibility),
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
		Content: NeutralDocMentions(row.Content),
	}
}

func toDocRevision(row db.DocRevision) DocRevision {
	return DocRevision{
		Contributors: row.Contributors, BlockAuthors: row.BlockAuthors, RunID: pgconv.PtrUUID(row.RunID), Source: row.Source, GroupRevision: row.GroupRevision,
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		DocID:       row.DocID,
		Revision:    row.Revision,
		Title:       row.Title,
		Content:     NeutralDocMentions(row.Content),
		Summary:     NeutralDocMentions(row.Summary),
		AuthorType:  row.AuthorType,
		AuthorID:    row.AuthorID,
		CreatedAt:   row.CreatedAt,
	}
}

func toDocComment(row db.DocComment) DocComment {
	return DocComment{
		ReplyNotice:  row.ReplyNotice,
		ID:           row.ID,
		WorkspaceID:  row.WorkspaceID,
		DocID:        row.DocID,
		ParentID:     pgconv.PtrUUID(row.ParentID),
		AnchorQuote:  NeutralDocMentions(row.AnchorQuote),
		AnchorPrefix: NeutralDocMentions(row.AnchorPrefix),
		AnchorSuffix: NeutralDocMentions(row.AnchorSuffix),
		Body:         NeutralDocMentions(row.Body),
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
	return NeutralDocMentions(raw), nil
}

func validateDocSummary(raw string) (string, error) {
	summary := strings.TrimSpace(raw)
	if !utf8.ValidString(summary) || strings.ContainsRune(summary, 0) || utf8.RuneCountInString(summary) > maxDocSummarySize {
		return "", ErrValidation{Field: "summary", Message: "summary must be at most 500 characters"}
	}
	return NeutralDocMentions(summary), nil
}

func validateDocAnchor(raw, field string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || utf8.RuneCountInString(raw) > maxDocAnchorRunes {
		return "", ErrValidation{Field: field, Message: "anchor text must be at most 10000 characters"}
	}
	return NeutralDocMentions(raw), nil
}

func checkDocWorkspaceActor(ctx context.Context, wsID uuid.UUID, actor Actor) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	if run, ok := RunPrincipalFrom(ctx); ok && run.WorkspaceID != wsID {
		return runWorkspaceForbidden(run.WorkspaceID)
	}
	return DenyOrdinaryChatRunForDoc(ctx)
}

func validateDocTreePlacement(rows []db.ListWorkspaceDocParentsRow, movingID uuid.UUID, newParentID *uuid.UUID) error {
	parentOf := make(map[uuid.UUID]pgtype.UUID, len(rows))
	visibilityOf := make(map[uuid.UUID]string, len(rows))
	childrenOf := make(map[uuid.UUID][]uuid.UUID, len(rows))
	for _, r := range rows {
		parentOf[r.ID] = r.ParentID
		visibilityOf[r.ID] = r.Visibility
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
		if visibilityOf[*newParentID] == DocVisibilityPrivate {
			return ErrValidation{Field: "parent_id", Message: "private documents cannot have sub-documents"}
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
		return true, run.ActiveOriginUserID()
	}
	if viewer, ok := ViewerFromContext(ctx); ok {
		return true, viewer.UserID
	}
	if actor, err := ActorFromContext(ctx); err == nil {
		return true, actor.ID
	}
	return false, uuid.Nil
}

var docAttachmentRefPattern = regexp.MustCompile(`/api/attachments/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`)

// Grant download access only when the writer introducing a new reference can
// read the attachment at save time.
func grantDocAttachments(ctx context.Context, q *db.Queries, ws, doc, user uuid.UUID, previous, content string, live *LiveSave) error {
	if !strings.Contains(content, "/api/attachments/") {
		return nil
	}
	existing := make(map[uuid.UUID]bool)
	if strings.Contains(previous, "/api/attachments/") {
		for _, m := range docAttachmentRefPattern.FindAllStringSubmatch(previous, -1) {
			if id, err := uuid.Parse(m[1]); err == nil {
				existing[id] = true
			}
		}
	}
	writersByID := make(map[uuid.UUID][]uuid.UUID)
	var refs []string
	cursor := 0
	for _, loc := range docAttachmentRefPattern.FindAllStringSubmatchIndex(content, -1) {
		id, err := uuid.Parse(content[loc[2]:loc[3]])
		if err != nil || existing[id] {
			continue
		}
		writer := user
		if live != nil {
			for cursor < len(live.Writers) && live.Writers[cursor].End <= loc[0] {
				cursor++
			}
			if cursor >= len(live.Writers) || live.Writers[cursor].Start > loc[0] || live.Writers[cursor].End < loc[1] {
				continue
			}
			if live.Writers[cursor].Actor.Type != ActorMember || live.Writers[cursor].Actor.ID == uuid.Nil {
				continue
			}
			writer = live.Writers[cursor].Actor.ID
		}
		if _, seen := writersByID[id]; !seen {
			refs = append(refs, "/api/attachments/"+id.String())
		}
		if !slices.Contains(writersByID[id], writer) {
			writersByID[id] = append(writersByID[id], writer)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	ids, err := q.ListDocumentAttachmentReferences(ctx, db.ListDocumentAttachmentReferencesParams{
		WorkspaceID: ws,
		Content:     strings.Join(refs, " "),
	})
	if err != nil {
		return err
	}
	var allowed []uuid.UUID
	for _, id := range ids {
		for _, u := range writersByID[id] {
			var err error
			if live != nil {
				_, err = q.GetDownloadableAttachment(ctx, db.GetDownloadableAttachmentParams{UserID: u, ID: id})
			} else {
				_, err = readableAttachment(ctx, q, u, id)
			}
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			allowed = append(allowed, id)
			break
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	return q.GrantDocumentAttachments(ctx, db.GrantDocumentAttachmentsParams{WorkspaceID: ws, DocID: doc, Ids: allowed})
}

func visibleDocProject(ctx context.Context, q *db.Queries, ws uuid.UUID, project pgtype.UUID) error {
	filter, user := docViewer(ctx)
	if !filter {
		return nil
	}
	if !project.Valid {
		// Documents outside projects are shared with members, not with guests.
		role, err := memberRole(ctx, q, ws, user)
		if err != nil {
			return err
		}
		if role == RoleGuest {
			return ErrDocNotFound
		}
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

func docAllowPrivate(ctx context.Context) bool {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return run.CanListPrivateDocs()
	}
	filter, user := docViewer(ctx)
	return filter && user != uuid.Nil && !viewerIsGuest(ctx)
}

func visibleDocAccess(ctx context.Context, q *db.Queries, ws, docID uuid.UUID, visibility, createdByType string, createdByID uuid.UUID, project pgtype.UUID) error {
	if visibility == DocVisibilityPrivate {
		if run, ok := RunPrincipalFrom(ctx); ok {
			if !run.CanAccessPrivateDoc(docID, createdByType, createdByID) {
				return ErrDocNotFound
			}
			role, err := memberRole(ctx, q, ws, createdByID)
			if err != nil {
				return err
			}
			if role == "" || role == RoleGuest {
				return ErrDocNotFound
			}
			return nil
		}
		filter, user := docViewer(ctx)
		if !filter {
			if collabUser, ok := collabInternalUserFrom(ctx); ok {
				filter = true
				user = collabUser
			}
		}
		if !filter || user == uuid.Nil || createdByType != ActorMember || createdByID != user {
			return ErrDocNotFound
		}
		role, err := memberRole(ctx, q, ws, user)
		if err != nil {
			return err
		}
		if role == "" || role == RoleGuest {
			return ErrDocNotFound
		}
		return nil
	}
	return visibleDocProject(ctx, q, ws, project)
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
	row.Content = NeutralDocMentions(row.Content)
	if err := visibleDocAccess(ctx, q, ws, row.ID, row.Visibility, row.CreatedByType, row.CreatedByID, row.ProjectID); err != nil {
		return row, err
	}
	if lock {
		pending, err := q.DocHistoryPending(ctx, db.DocHistoryPendingParams{WorkspaceID: ws, DocID: id})
		if err != nil {
			return row, err
		}
		if pending {
			return row, ErrDocHistoryPending
		}
	}
	return row, nil
}

func (s *DocService) List(ctx context.Context, wsID uuid.UUID, in ListDocsInput) ([]DocSummary, error) {
	filterViewer, viewerUserID := docViewer(ctx)
	params := db.ListDocsParams{
		WorkspaceID:     wsID,
		IncludeArchived: in.IncludeArchived,
		AllowPrivate:    docAllowPrivate(ctx),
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
	folderFilter := strings.TrimSpace(in.FolderFilter)
	if folderFilter != "" {
		params.FilterFolder = true
		if folderFilter == "none" {
			params.FolderUnassigned = true
		} else {
			fid, err := uuid.Parse(folderFilter)
			if err != nil || fid == uuid.Nil {
				return nil, ErrValidation{Field: "folder_id", Message: "folder_id must be a valid UUID or none"}
			}
			params.FolderID = pgconv.UUID(fid)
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

// Use one snapshot so that moving a document into a private project cannot
// expose its new comments or revisions after an earlier visibility check.
func readDocSnapshot[T any](ctx context.Context, s *DocService, ws, id uuid.UUID, read func(*db.Queries, db.Doc) (T, error)) (T, error) {
	var result T
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		d, err := visibleDoc(ctx, q, ws, id, false)
		if err != nil {
			return err
		}
		result, err = read(q, d)
		return err
	})
	return result, err
}

func (s *DocService) Get(ctx context.Context, wsID, id uuid.UUID) (DocDetail, error) {
	return readDocSnapshot(ctx, s, wsID, id, func(q *db.Queries, row db.Doc) (DocDetail, error) {
		rev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: row.Revision})
		if err != nil {
			return DocDetail{}, err
		}
		out := toDocDetail(row)
		out.BlockAuthors, err = revisionAuthors(rev)
		return out, err
	})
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
	if in.ParentID != nil && in.FolderID != nil {
		return DocDetail{}, ErrValidation{Field: "folder_id", Message: "cannot specify both parent_id and folder_id"}
	}

	var out DocDetail
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDocNotFound
			}
			return fmt.Errorf("lock workspace for doc create: %w", err)
		}
		if err := validateActiveDocFolder(ctx, q, wsID, in.FolderID); err != nil {
			return err
		}
		if in.ProjectID == nil && actorIsGuest(ctx, actor) {
			return ErrValidation{Field: "project_id", Message: "a guest's documents must belong to one of their projects"}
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
		folderParam := pgconv.UUIDPtr(in.FolderID)
		pos, err := q.NextDocPosition(ctx, db.NextDocPositionParams{
			WorkspaceID: wsID,
			Visibility:  DocVisibilityWorkspace,
			ParentID:    parentParam,
			FolderID:    folderParam,
		})
		if err != nil {
			return fmt.Errorf("next doc position: %w", err)
		}
		now := s.now()
		created, err := q.CreateDoc(ctx, db.CreateDocParams{
			WorkspaceID: wsID,
			ProjectID:   pgconv.UUIDPtr(in.ProjectID),
			ParentID:    parentParam,
			FolderID:    folderParam,
			Title:       title,
			Content:     content,
			Icon:        icon,
			Visibility:  DocVisibilityWorkspace,
			Position:    pos,
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Now:         now,
		})
		if err != nil {
			return fmt.Errorf("create doc: %w", err)
		}
		if err := grantDocAttachments(ctx, q, wsID, created.ID, actor.ID, "", content, nil); err != nil {
			return err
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
		out, err = finishDocRevision(ctx, q, created, rev, nil, nil)
		if err != nil {
			return err
		}
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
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

	var accessChanged bool
	var out DocDetail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.SetProject {
			// Project deletion checks the retained content counts under this same lock.
			if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
				return fmt.Errorf("lock workspace for document project change: %w", err)
			}
		}
		if in.live != nil && !in.SetProject {
			if err := lockLiveDocWorkspace(ctx, q, wsID); err != nil {
				return err
			}
		}
		if in.SetProject && in.ProjectID == nil && viewerIsGuest(ctx) {
			return ErrValidation{Field: "project_id", Message: "a guest's documents must belong to one of their projects"}
		}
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
		if current.Visibility == DocVisibilityPrivate {
			if in.SetProject && in.ProjectID != nil {
				return ErrValidation{Field: "project_id", Message: "private documents cannot belong to a project; publish the document first"}
			}
			if in.live != nil {
				for _, contributor := range in.live.Contributors {
					if contributor.Type != ActorMember || contributor.ID != current.CreatedByID {
						return ErrDocNotFound
					}
				}
			}
		}
		if current.ArchivedAt.Valid && in.live == nil {
			// Sidecar flushes (in.live != nil) persist edits accepted before archiving;
			// all direct edits are refused until the document is restored alone.
			restoringOnly := in.Archived != nil && !*in.Archived &&
				in.edit == nil && newTitle == nil && newContent == nil && newIcon == nil && !in.SetProject && in.Summary == nil
			if !restoringOnly {
				return ErrDocArchived
			}
		}
		if in.live != nil {
			currentScope := BuildCollabDraftScope(current.Visibility, current.CreatedByType, current.CreatedByID, current.ProjectID)
			for _, ps := range in.live.ProofScopes {
				if !SameCollabDraftScope(ps, currentScope) {
					return &DocRevisionConflictError{Code: "stale_epoch", CurrentDoc: toDocDetail(current)}
				}
			}
			if current.Revision != in.ExpectedRevision {
				return &DocRevisionConflictError{CurrentDoc: toDocDetail(current)}
			}
			if current.Content == *newContent {
				out = toDocDetail(current)
				return in.live.persist(ctx, q, out)
			}
		}
		if in.edit != nil {
			replacement, reason := applyDocEdit(current.Content, *in.edit)
			if reason == "too_large" {
				return ErrValidation{Field: "new", Message: "replacement exceeds the 2 MiB document limit"}
			}
			if reason != "" {
				return &DocRevisionConflictError{Code: "doc_edit_failed", Reason: reason, CurrentDoc: toDocDetail(current)}
			}
			validated, err := validateDocContent(replacement)
			if err != nil {
				return err
			}
			if validated == current.Content {
				out = toDocDetail(current)
				rev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: current.Revision})
				if err != nil {
					return err
				}
				out.BlockAuthors, err = revisionAuthors(rev)
				return err
			}
			newContent = &validated
		} else if current.Revision != in.ExpectedRevision {
			conflict := &DocRevisionConflictError{CurrentDoc: toDocDetail(current)}
			titleOnly := newTitle != nil && newIcon == nil && !in.SetProject && in.Archived == nil
			if current.ScopeChangedRevision > in.ExpectedRevision || newContent == nil && !titleOnly || newIcon != nil && *newIcon != current.Icon || in.SetProject && current.ProjectID != pgconv.UUIDPtr(in.ProjectID) || in.Archived != nil {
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
			if newContent != nil {
				merged, ok := docmerge.Merge(NeutralDocMentions(base.Content), current.Content, *newContent)
				if !ok {
					return conflict
				}
				newContent = &merged
			}
		}
		title := current.Title
		if newTitle != nil {
			title = *newTitle
		}
		content := current.Content
		if newContent != nil {
			validated, err := validateDocContent(*newContent)
			if err != nil {
				return err
			}
			content = validated
			if err := grantDocAttachments(ctx, q, wsID, id, actor.ID, current.Content, content, in.live); err != nil {
				return err
			}
		}
		icon := current.Icon
		if newIcon != nil {
			icon = *newIcon
		}
		projectID := current.ProjectID
		if in.SetProject {
			projectID = pgconv.UUIDPtr(in.ProjectID)
			accessChanged = projectID != current.ProjectID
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
		out, err = finishDocRevision(ctx, q, updated, rev, nil, in.live)
		if err != nil {
			return err
		}
		if in.live != nil {
			if err := in.live.persist(ctx, q, out); err != nil {
				return err
			}
		}
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
	})
	if err != nil {
		return DocDetail{}, err
	}
	if in.live == nil || out.Revision != in.live.Revision {
		s.publish(wsID, actor, EventDocChanged, out.ID)
	}
	if accessChanged {
		s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	}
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
	if in.ParentID != nil && in.FolderID != nil {
		return DocDetail{}, ErrValidation{Field: "folder_id", Message: "cannot specify both parent_id and folder_id"}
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
		if err := validateActiveDocFolder(ctx, q, wsID, in.FolderID); err != nil {
			return err
		}
		doc, err := visibleDoc(ctx, q, wsID, id, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("lock doc for move: %w", err)
		}
		if doc.ArchivedAt.Valid {
			return ErrDocArchived
		}
		if doc.Visibility == DocVisibilityPrivate {
			if in.ParentID != nil {
				return ErrValidation{Field: "parent_id", Message: "private documents cannot be nested under another document"}
			}
			if in.FolderID != nil {
				return ErrValidation{Field: "folder_id", Message: "private documents cannot be placed in workspace folders"}
			}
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
		folderParam := pgconv.UUIDPtr(in.FolderID)
		pos := 0.0
		if in.Position != nil {
			pos = *in.Position
		} else {
			pos, err = q.NextDocPosition(ctx, db.NextDocPositionParams{
				WorkspaceID: wsID,
				Visibility:  doc.Visibility,
				ParentID:    parentParam,
				FolderID:    folderParam,
			})
			if err != nil {
				return fmt.Errorf("next doc position: %w", err)
			}
		}
		moved, err := q.MoveDoc(ctx, db.MoveDocParams{
			ParentID:      parentParam,
			FolderID:      folderParam,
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
		rev, err := q.GetDocRevision(ctx, db.GetDocRevisionParams{WorkspaceID: wsID, DocID: id, Revision: moved.Revision})
		if err != nil {
			return err
		}
		out.BlockAuthors, err = revisionAuthors(rev)
		if err != nil {
			return err
		}
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func canDeleteDocResource(ctx context.Context, q *db.Queries, wsID uuid.UUID, createdByType string, createdByID uuid.UUID, actor Actor, role string) (bool, error) {
	if CanAdministerWorkspace(role) {
		return true, nil
	}
	if actor.Type != ActorMember {
		return false, nil
	}
	if createdByType == ActorMember && createdByID == actor.ID {
		return true, nil
	}
	if createdByType == ActorAgent {
		ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: createdByID})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load authoring agent for delete check: %w", err)
		}
		return ag.CreatedBy == actor.ID, nil
	}
	return false, nil
}

func (s *DocService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string) error {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return err
	}
	if actor.Type == ActorAgent {
		return RunForbidden("run tokens cannot delete documents; only a signed-in workspace member may delete a document")
	}
	var cancelledRuns []cancelledDiscussionRun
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
		allowed, err := canDeleteDocResource(ctx, q, wsID, doc.CreatedByType, doc.CreatedByID, actor, role)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrDocDeleteForbidden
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
		now := s.now()
		if err := q.ReparentDocChildren(ctx, db.ReparentDocChildrenParams{
			NewParentID: doc.ParentID,
			NewFolderID: doc.FolderID,
			UpdatedAt:   now,
			WorkspaceID: wsID,
			DocID:       id,
		}); err != nil {
			return fmt.Errorf("reparent doc children: %w", err)
		}
		cancelledRuns, err = cancelDocThreadRunsTx(ctx, q, wsID, id, nil, now)
		if err != nil {
			return err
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
		if err := q.DeleteDocCollab(ctx, db.DeleteDocCollabParams{WorkspaceID: wsID, DocID: id}); err != nil {
			return err
		}
		if err := q.DeleteDocumentAttachmentGrants(ctx, db.DeleteDocumentAttachmentGrantsParams{WorkspaceID: wsID, DocID: id}); err != nil {
			return err
		}
		if err := q.DeleteDocInboxItems(ctx, db.DeleteDocInboxItemsParams{WorkspaceID: wsID, DocIDText: id.String()}); err != nil {
			return fmt.Errorf("delete doc inbox items: %w", err)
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
	s.publishCancelledDiscussionRuns(actor, cancelledRuns)
	s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	return nil
}

func (s *DocService) ListRevisions(ctx context.Context, wsID, docID uuid.UUID) ([]DocRevision, error) {
	return readDocSnapshot(ctx, s, wsID, docID, func(q *db.Queries, _ db.Doc) ([]DocRevision, error) {
		rows, err := q.ListDocHistoryGroups(ctx, db.ListDocHistoryGroupsParams{WorkspaceID: wsID, DocID: docID})
		if err != nil {
			return nil, fmt.Errorf("list doc revisions: %w", err)
		}
		out := make([]DocRevision, 0, len(rows))
		readable := make(map[revisionSourceKey]bool)
		for _, r := range rows {
			rev, err := visibleRevision(ctx, q, r, readable)
			if err != nil {
				return nil, err
			}
			out = append(out, rev)
		}
		return out, nil
	})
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
		if current.ArchivedAt.Valid {
			return ErrDocArchived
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
			Content:          NeutralDocMentions(targetRev.Content),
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
		out, err = finishDocRevision(ctx, q, updated, rev, &targetRev, nil)
		if err != nil {
			return err
		}
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
	})
	if err != nil {
		return DocDetail{}, err
	}
	s.publish(wsID, actor, EventDocChanged, out.ID)
	return out, nil
}

func (s *DocService) ListComments(ctx context.Context, wsID, docID uuid.UUID) ([]DocComment, error) {
	return readDocSnapshot(ctx, s, wsID, docID, func(q *db.Queries, _ db.Doc) ([]DocComment, error) {
		rows, err := q.ListDocComments(ctx, db.ListDocCommentsParams{WorkspaceID: wsID, DocID: docID})
		if err != nil {
			return nil, fmt.Errorf("list doc comments: %w", err)
		}
		out := make([]DocComment, 0, len(rows))
		for _, r := range rows {
			out = append(out, toDocComment(r))
		}
		return out, nil
	})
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

func (s *DocService) CreateComment(ctx context.Context, wsID, docID uuid.UUID, actor Actor, in CreateDocCommentInput) (DocComment, error) {
	if err := checkDocWorkspaceActor(ctx, wsID, actor); err != nil {
		return DocComment{}, err
	}
	body, err := validateCommentBody(in.Body)
	if err != nil {
		return DocComment{}, err
	}
	guest := actorIsGuest(ctx, actor)
	if guest && in.MentionAgentID != nil {
		return DocComment{}, ErrGuestAgentForbidden
	}
	if err := checkGuestText(ctx, actor, &body); err != nil {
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

	var out DocComment
	var parentRow *db.DocComment
	var turns []discussionTurn
	var items []db.InboxItem
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		doc, err := visibleDoc(ctx, q, wsID, docID, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDocNotFound
		}
		if err != nil {
			return fmt.Errorf("load doc for comment: %w", err)
		}
		mentions := discussionMentions(body)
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

		var rootID pgtype.UUID
		if parentRow != nil {
			rootID = pgconv.UUID(threadRoot(*parentRow))
		}
		created, err := q.CreateDocComment(ctx, db.CreateDocCommentParams{
			WorkspaceID:  wsID,
			DocID:        docID,
			ParentID:     rootID,
			AnchorQuote:  anchorQuote,
			AnchorPrefix: anchorPrefix,
			AnchorSuffix: anchorSuffix,
			Body:         body,
			AuthorType:   actor.Type,
			AuthorID:     actor.ID,

			Now: s.now(),
		})
		if err != nil {
			return fmt.Errorf("create doc comment: %w", err)
		}
		root := created
		if rootID.Valid {
			root, err = q.GetDocComment(ctx, db.GetDocCommentParams{WorkspaceID: wsID, DocID: docID, ID: rootID.Bytes})
			if err != nil {
				return err
			}
		}
		var ids []uuid.UUID
		// A guest's reply stays with the people in the thread; it never wakes the thread's agent.
		if !guest {
			ids, err = discussionAgents(ctx, q, doc, created, parentRow, mentions, in.MentionAgentID)
			if err != nil {
				return err
			}
		}
		var unavailable []uuid.UUID
		if len(ids) > 0 {
			turns, unavailable, err = prepareDiscussionTurns(ctx, q, doc, root, created, ids, s.now())
			if err != nil {
				return err
			}
			if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
			for _, turn := range turns {
				if turn.run.ID != uuid.Nil {
					created, err = q.AttachDocCommentRun(ctx, db.AttachDocCommentRunParams{WorkspaceID: wsID, DocID: docID, ID: created.ID, ChatID: pgconv.UUID(turn.chat.ID), RunID: pgconv.UUID(turn.run.ID)})
					if err != nil {
						return err
					}
					break
				}
			}
		} else if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		out = toDocComment(created)
		out.UnavailableAgents = unavailable
		items, err = notifyDocThread(ctx, q, created)
		return err
	})
	if err != nil {
		return DocComment{}, err
	}
	s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: out.ID, DocID: docID})
	for _, item := range items {
		s.publishScoped(wsID, actor, &item.UserID, EventInboxChanged, nil)
	}
	for _, turn := range turns {
		if turn.run.ID != uuid.Nil {
			s.Chats.Runs.publishQueued(actor, turn.run, chatAudience(turn.chat))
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
		if in.Resolved != nil && existing.ParentID.Valid {
			if validatedBody != nil {
				return ErrValidation{Field: "body", Message: "edit a reply and resolve its thread in separate requests"}
			}
			commentID = existing.ParentID.Bytes
			existing, err = q.GetDocComment(ctx, db.GetDocCommentParams{WorkspaceID: wsID, DocID: docID, ID: commentID})
			if err != nil {
				return err
			}
		}
		isAuthor := existing.AuthorType == actor.Type && existing.AuthorID == actor.ID
		if !isAuthor && !CanAdministerWorkspace(role) {
			return ErrDocCommentForbidden
		}

		body := existing.Body
		if validatedBody != nil {
			body = *validatedBody
		}
		if err := checkGuestTextEdit(ctx, actor, existing.Body, validatedBody); err != nil {
			return err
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

		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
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
	if actor.Type == ActorAgent {
		return RunForbidden("run tokens cannot delete documents; only a signed-in workspace member may delete a document")
	}
	var cancelledRuns []cancelledDiscussionRun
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
		if !existing.ParentID.Valid {
			cancelledRuns, err = cancelDocThreadRunsTx(ctx, q, wsID, docID, &commentID, s.now())
			if err != nil {
				return err
			}
			if err := q.DeleteDocThreadReplies(ctx, db.DeleteDocThreadRepliesParams{WorkspaceID: wsID, DocID: docID, RootID: commentID}); err != nil {
				return err
			}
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
	s.publishCancelledDiscussionRuns(actor, cancelledRuns)
	s.publish(wsID, actor, EventDocCommentChanged, DocCommentChanged{ID: commentID, DocID: docID})
	return nil
}

func (s *DocService) OnProjectDeleted(ctx context.Context, tx pgx.Tx, wsID, projectID uuid.UUID) error {
	q := s.queries.WithTx(tx)
	now := s.now()
	detached, err := q.ClearDocsProject(ctx, db.ClearDocsProjectParams{
		UpdatedAt:   now,
		WorkspaceID: wsID,
		ProjectID:   projectID,
	})
	if err != nil {
		return fmt.Errorf("clear docs project on delete: %w", err)
	}
	actor, actorErr := ActorFromContext(ctx)
	for _, updated := range detached {
		author := actor
		if actorErr != nil || author.Type == "" || author.ID == uuid.Nil {
			author = Actor{Type: updated.UpdatedByType, ID: updated.UpdatedByID}
		}
		rev, err := q.CreateDocRevision(ctx, db.CreateDocRevisionParams{
			WorkspaceID: wsID,
			DocID:       updated.ID,
			Revision:    updated.Revision,
			Title:       updated.Title,
			Content:     updated.Content,
			Summary:     "",
			AuthorType:  author.Type,
			AuthorID:    author.ID,
			CreatedAt:   now,
		})
		if err != nil {
			return fmt.Errorf("create doc revision on project delete: %w", err)
		}
		if _, err := finishDocRevision(ctx, q, updated, rev, nil, nil); err != nil {
			return fmt.Errorf("finish doc revision on project delete: %w", err)
		}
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
		return DocReference{Status: "forbidden"}, nil
	}
	if err != nil {
		return DocReference{}, err
	}
	if err := visibleDocAccess(ctx, s.queries, ws, row.ID, row.Visibility, row.CreatedByType, row.CreatedByID, row.ProjectID); err != nil {
		if errors.Is(err, ErrDocNotFound) {
			return DocReference{Status: "forbidden"}, nil
		}
		return DocReference{}, err
	}
	return DocReference{Status: "visible", Title: row.Title}, nil
}

func (s *DocService) ConnectedReaders(ctx context.Context, ws, id uuid.UUID, users []uuid.UUID) ([]uuid.UUID, error) {
	return s.queries.ConnectedDocReaders(ctx, db.ConnectedDocReadersParams{WorkspaceID: ws, DocID: id, UserIds: users})
}
