package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/storage"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxDeliverableSlotKeyLen = 120
	maxDeliverableTitleRunes = 300
	maxDeliverableNoteRunes  = 4000
	maxDeliverableURLRunes   = 2048
)

var (
	ErrIssueDeliverableNotFound = errors.New("deliverable not found")
	ErrDeliverableFrozen        = errors.New("accepted deliverable cannot be deleted")
)

type FrozenDeliverableSnapshot struct {
	DeliverableID uuid.UUID  `json:"deliverable_id"`
	SlotKey       string     `json:"slot_key"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Version       int32      `json:"version"`
	AttachmentID  *uuid.UUID `json:"attachment_id"`
	DocID         *uuid.UUID `json:"doc_id"`
	DocRevision   *int32     `json:"doc_revision"`
	ExternalURL   string     `json:"external_url"`
	Filename      string     `json:"filename"`
}

type IssueDeliverableVersion struct {
	ID            uuid.UUID  `json:"id"`
	WorkspaceID   uuid.UUID  `json:"workspace_id"`
	DeliverableID uuid.UUID  `json:"deliverable_id"`
	IssueID       uuid.UUID  `json:"issue_id"`
	Version       int32      `json:"version"`
	AttachmentID  *uuid.UUID `json:"attachment_id"`
	DocID         *uuid.UUID `json:"doc_id"`
	DocRevision   *int32     `json:"doc_revision"`
	ExternalURL   string     `json:"external_url"`
	Filename      string     `json:"filename"`
	ContentType   string     `json:"content_type"`
	Size          int64      `json:"size"`
	ChangeNote    string     `json:"change_note"`
	AuthorType    string     `json:"author_type"`
	AuthorID      uuid.UUID  `json:"author_id"`
	CreatedAt     time.Time  `json:"created_at"`
	DownloadURL   string     `json:"download_url"`
}

type IssueDeliverable struct {
	ID                  uuid.UUID                 `json:"id"`
	WorkspaceID         uuid.UUID                 `json:"workspace_id"`
	IssueID             uuid.UUID                 `json:"issue_id"`
	SlotKey             string                    `json:"slot_key"`
	Title               string                    `json:"title"`
	Kind                string                    `json:"kind"`
	CurrentVersion      int32                     `json:"current_version"`
	CurrentAttachmentID *uuid.UUID                `json:"current_attachment_id"`
	CurrentDocID        *uuid.UUID                `json:"current_doc_id"`
	CurrentDocRevision  *int32                    `json:"current_doc_revision"`
	CurrentURL          string                    `json:"current_url"`
	CurrentFilename     string                    `json:"current_filename"`
	CurrentContentType  string                    `json:"current_content_type"`
	CurrentSize         int64                     `json:"current_size"`
	AcceptedVersion     *int32                    `json:"accepted_version"`
	AcceptedReviewID    *uuid.UUID                `json:"accepted_review_id"`
	AcceptedAt          *time.Time                `json:"accepted_at"`
	CreatedByType       string                    `json:"created_by_type"`
	CreatedByID         uuid.UUID                 `json:"created_by_id"`
	CreatedAt           time.Time                 `json:"created_at"`
	UpdatedAt           time.Time                 `json:"updated_at"`
	DownloadURL         string                    `json:"download_url"`
	Versions            []IssueDeliverableVersion `json:"versions"`
}

type UpsertIssueDeliverableInput struct {
	SlotKey      string
	Title        string
	Kind         string
	AttachmentID *uuid.UUID
	DocID        *uuid.UUID
	ExternalURL  string
	ChangeNote   string
}

type AddIssueDeliverableVersionInput struct {
	Title        *string
	Kind         *string
	AttachmentID *uuid.UUID
	DocID        *uuid.UUID
	ExternalURL  string
	ChangeNote   string
}

type DeliverableDownload struct {
	Filename        string
	ContentType     string
	CreatedAt       time.Time
	AttachmentBody  io.ReadSeekCloser
	MarkdownContent []byte
	RedirectURL     string
}

type IssueDeliverableService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	store   storage.Storage
	now     func() time.Time
}

func NewIssueDeliverableService(pool *pgxpool.Pool, queries *db.Queries, store storage.Storage, now func() time.Time) *IssueDeliverableService {
	if now == nil {
		now = time.Now
	}
	return &IssueDeliverableService{
		pool:    pool,
		queries: queries,
		store:   store,
		now:     now,
	}
}

func ptrInt4(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	n := v.Int32
	return &n
}

func toIssueDeliverableVersion(row db.IssueDeliverableVersion) IssueDeliverableVersion {
	return IssueDeliverableVersion{
		ID:            row.ID,
		WorkspaceID:   row.WorkspaceID,
		DeliverableID: row.DeliverableID,
		IssueID:       row.IssueID,
		Version:       row.Version,
		AttachmentID:  pgconv.PtrUUID(row.AttachmentID),
		DocID:         pgconv.PtrUUID(row.DocID),
		DocRevision:   ptrInt4(row.DocRevision),
		ExternalURL:   row.ExternalUrl,
		Filename:      row.Filename,
		ContentType:   row.ContentType,
		Size:          row.Size,
		ChangeNote:    row.ChangeNote,
		AuthorType:    row.AuthorType,
		AuthorID:      row.AuthorID,
		CreatedAt:     row.CreatedAt,
		DownloadURL:   fmt.Sprintf("/api/deliverables/%s/download?version=%d", row.DeliverableID, row.Version),
	}
}

func toIssueDeliverable(row db.IssueDeliverable, versions []IssueDeliverableVersion) IssueDeliverable {
	if versions == nil {
		versions = []IssueDeliverableVersion{}
	}
	return IssueDeliverable{
		ID:                  row.ID,
		WorkspaceID:         row.WorkspaceID,
		IssueID:             row.IssueID,
		SlotKey:             row.SlotKey,
		Title:               row.Title,
		Kind:                row.Kind,
		CurrentVersion:      row.CurrentVersion,
		CurrentAttachmentID: pgconv.PtrUUID(row.CurrentAttachmentID),
		CurrentDocID:        pgconv.PtrUUID(row.CurrentDocID),
		CurrentDocRevision:  ptrInt4(row.CurrentDocRevision),
		CurrentURL:          row.CurrentUrl,
		CurrentFilename:     row.CurrentFilename,
		CurrentContentType:  row.CurrentContentType,
		CurrentSize:         row.CurrentSize,
		AcceptedVersion:     ptrInt4(row.AcceptedVersion),
		AcceptedReviewID:    pgconv.PtrUUID(row.AcceptedReviewID),
		AcceptedAt:          pgconv.PtrTimestamptz(row.AcceptedAt),
		CreatedByType:       row.CreatedByType,
		CreatedByID:         row.CreatedByID,
		CreatedAt:           row.CreatedAt,
		UpdatedAt:           row.UpdatedAt,
		DownloadURL:         fmt.Sprintf("/api/deliverables/%s/download", row.ID),
		Versions:            versions,
	}
}

func validateDeliverableKind(raw string, hasDoc, hasURL bool) (string, error) {
	kind := strings.TrimSpace(raw)
	if kind == "" {
		switch {
		case hasDoc:
			return "document", nil
		case hasURL:
			return "link", nil
		default:
			return "file", nil
		}
	}
	switch kind {
	case "document", "file", "report", "spreadsheet", "link":
		return kind, nil
	default:
		return "", ErrValidation{Field: "kind", Message: "kind must be document, file, report, spreadsheet, or link"}
	}
}

func validateDeliverableTitle(raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > maxDeliverableTitleRunes || strings.ContainsFunc(title, unicode.IsControl) {
		return "", ErrValidation{Field: "title", Message: "title must be 1 to 300 characters without control characters"}
	}
	return title, nil
}

func validateDeliverableChangeNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if !utf8.ValidString(note) || strings.ContainsRune(note, 0) || utf8.RuneCountInString(note) > maxDeliverableNoteRunes {
		return "", ErrValidation{Field: "change_note", Message: "change_note must be at most 4000 characters"}
	}
	return note, nil
}

func validateDeliverableExternalURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > maxDeliverableURLRunes || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return "", ErrValidation{Field: "external_url", Message: "external_url must be a valid http or https URL"}
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ErrValidation{Field: "external_url", Message: "external_url must use http:// or https://"}
	}
	return trimmed, nil
}

func sanitizeSlotCandidate(s string) string {
	var b strings.Builder
	prevHyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-' {
			if r == '-' {
				if prevHyphen {
					continue
				}
				prevHyphen = true
			} else {
				prevHyphen = false
			}
			b.WriteRune(r)
		} else if !prevHyphen {
			b.WriteByte('-')
			prevHyphen = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", "-")
	}
	return strings.Trim(out, "-.")
}

func normalizeDeliverableSlotKey(explicit, title, filename string) (string, error) {
	raw := strings.TrimSpace(explicit)
	if raw != "" {
		if strings.Contains(raw, "..") || strings.ContainsAny(raw, "/\\") || strings.ContainsRune(raw, 0) {
			return "", ErrValidation{Field: "slot_key", Message: "slot_key must not contain '..' or '/'"}
		}
		if utf8.RuneCountInString(raw) > maxDeliverableSlotKeyLen {
			return "", ErrValidation{Field: "slot_key", Message: "slot_key must be at most 120 characters"}
		}
		slug := sanitizeSlotCandidate(raw)
		if slug == "" || utf8.RuneCountInString(slug) > maxDeliverableSlotKeyLen {
			return "", ErrValidation{Field: "slot_key", Message: "slot_key must contain valid characters up to 120 chars"}
		}
		return slug, nil
	}

	candidate := sanitizeSlotCandidate(title)
	if candidate == "" && filename != "" {
		candidate = sanitizeSlotCandidate(filename)
	}
	if candidate == "" {
		candidate = "deliverable"
	}
	runes := []rune(candidate)
	if len(runes) > maxDeliverableSlotKeyLen {
		candidate = strings.Trim(string(runes[:maxDeliverableSlotKeyLen]), "-.")
	}
	if candidate == "" {
		candidate = "deliverable"
	}
	return candidate, nil
}

type resolvedDeliverableSource struct {
	attachmentID pgtype.UUID
	docID        pgtype.UUID
	docRevision  pgtype.Int4
	externalURL  string
	filename     string
	contentType  string
	size         int64
}

func resolveDeliverableSource(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID, attachmentID, docID *uuid.UUID, rawURL string) (resolvedDeliverableSource, error) {
	extURL, err := validateDeliverableExternalURL(rawURL)
	if err != nil {
		return resolvedDeliverableSource{}, err
	}
	sources := 0
	if attachmentID != nil {
		sources++
	}
	if docID != nil {
		sources++
	}
	if extURL != "" {
		sources++
	}
	if sources == 0 {
		return resolvedDeliverableSource{}, ErrValidation{Field: "attachment_id", Message: "provide one of attachment_id, doc_id, or external_url"}
	}
	if sources > 1 {
		return resolvedDeliverableSource{}, ErrValidation{Field: "attachment_id", Message: "specify only one of attachment_id, doc_id, or external_url"}
	}

	switch {
	case attachmentID != nil:
		if *attachmentID == uuid.Nil {
			return resolvedDeliverableSource{}, ErrValidation{Field: "attachment_id", Message: "attachment must belong to this workspace"}
		}
		if _, err := lockAttachments(ctx, q, wsID, []uuid.UUID{*attachmentID}, pgtype.UUID{}); err != nil {
			return resolvedDeliverableSource{}, err
		}
		att, err := readableAttachment(ctx, q, userID, *attachmentID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && att.WorkspaceID != wsID {
			return resolvedDeliverableSource{}, ErrValidation{Field: "attachment_id", Message: "attachment must belong to this workspace"}
		}
		if err != nil {
			return resolvedDeliverableSource{}, fmt.Errorf("load deliverable attachment: %w", err)
		}
		return resolvedDeliverableSource{
			attachmentID: pgconv.UUID(att.ID),
			filename:     att.Filename,
			contentType:  att.ContentType,
			size:         att.Size,
		}, nil

	case docID != nil:
		if *docID == uuid.Nil {
			return resolvedDeliverableSource{}, ErrValidation{Field: "doc_id", Message: "document must belong to this workspace"}
		}
		doc, err := visibleDoc(ctx, q, wsID, *docID, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return resolvedDeliverableSource{}, ErrValidation{Field: "doc_id", Message: "document must belong to this workspace"}
		}
		if err != nil {
			return resolvedDeliverableSource{}, fmt.Errorf("load deliverable doc: %w", err)
		}
		if doc.Visibility == DocVisibilityPrivate {
			return resolvedDeliverableSource{}, ErrValidation{Field: "doc_id", Message: "private documents cannot be attached as issue deliverables; publish the document first"}
		}
		if err := q.PinDocRevisionForDeliverable(ctx, db.PinDocRevisionForDeliverableParams{
			WorkspaceID: wsID, DocID: doc.ID, Revision: doc.Revision,
		}); err != nil {
			return resolvedDeliverableSource{}, fmt.Errorf("pin deliverable document revision: %w", err)
		}
		docFile := sanitiseFilename(doc.Title)
		if !strings.HasSuffix(strings.ToLower(docFile), ".md") {
			docFile += ".md"
		}
		return resolvedDeliverableSource{
			docID:       pgconv.UUID(doc.ID),
			docRevision: pgconv.Int4(doc.Revision),
			filename:    docFile,
			contentType: "text/markdown; charset=utf-8",
			size:        int64(len(doc.Content)),
		}, nil

	default:
		return resolvedDeliverableSource{
			externalURL: extURL,
		}, nil
	}
}

func checkIssueDeliverableActor(ctx context.Context, wsID, issueID uuid.UUID, actor Actor) error {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return err
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	if run, ok := RunPrincipalFrom(ctx); ok {
		if run.WorkspaceID != wsID {
			return runWorkspaceForbidden(run.WorkspaceID)
		}
		if !run.IsChiefOfStaff && run.Scope == "issue" && run.IssueID != issueID {
			return RunForbidden(fmt.Sprintf("run token is bound to issue %s and cannot modify deliverables on another issue; target your bound issue instead", run.IssueID))
		}
	}
	return nil
}

func checkRunDeliveryIssue(ctx context.Context, q *db.Queries, issue db.Issue) error {
	run, ok := RunPrincipalFrom(ctx)
	if !ok {
		return nil
	}
	if run.WorkspaceID != issue.WorkspaceID {
		return ErrIssueDeliverableNotFound
	}
	if run.IssueID == issue.ID || runManagesChild(run, issue) || run.ActiveOriginUserRole() == RoleOwner {
		return nil
	}
	err := visibleDocProject(ctx, q, issue.WorkspaceID, issue.ProjectID)
	if errors.Is(err, ErrDocNotFound) {
		return ErrIssueDeliverableNotFound
	}
	return err
}

func (s *IssueDeliverableService) List(ctx context.Context, wsID uuid.UUID, issueRef string) ([]IssueDeliverable, error) {
	var out []IssueDeliverable
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		if err := checkRunDeliveryIssue(ctx, q, issue); err != nil {
			return err
		}
		filter, viewer := docViewer(ctx)
		rows, err := q.ListIssueDeliverables(ctx, db.ListIssueDeliverablesParams{
			FilterViewer: filter, ViewerID: viewer,
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("list issue deliverables: %w", err)
		}
		versions, err := q.ListIssueDeliverableVersionsByIssue(ctx, db.ListIssueDeliverableVersionsByIssueParams{
			FilterViewer: filter, ViewerID: viewer,
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("list issue deliverable versions: %w", err)
		}
		byDeliverable := make(map[uuid.UUID][]IssueDeliverableVersion, len(rows))
		for _, v := range versions {
			byDeliverable[v.DeliverableID] = append(byDeliverable[v.DeliverableID], toIssueDeliverableVersion(v))
		}
		out = make([]IssueDeliverable, 0, len(rows))
		for _, r := range rows {
			out = append(out, toIssueDeliverable(r, byDeliverable[r.ID]))
		}
		return nil
	})
	return out, err
}

func (s *IssueDeliverableService) Upsert(ctx context.Context, wsID uuid.UUID, issueRef string, actor Actor, in UpsertIssueDeliverableInput) (IssueDeliverable, error) {
	title, err := validateDeliverableTitle(in.Title)
	if err != nil {
		return IssueDeliverable{}, err
	}
	changeNote, err := validateDeliverableChangeNote(in.ChangeNote)
	if err != nil {
		return IssueDeliverable{}, err
	}
	kind, err := validateDeliverableKind(in.Kind, in.DocID != nil, strings.TrimSpace(in.ExternalURL) != "")
	if err != nil {
		return IssueDeliverable{}, err
	}

	var out IssueDeliverable
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		if err := checkIssueDeliverableActor(ctx, wsID, issue.ID, actor); err != nil {
			return err
		}
		var src resolvedDeliverableSource
		docOnly := in.DocID != nil && in.AttachmentID == nil && strings.TrimSpace(in.ExternalURL) == ""
		if docOnly {
			// Lock docs (rank 48) before issues (rank 50) to preserve global lock order.
			src, err = resolveDeliverableSource(ctx, q, wsID, actor.ID, in.AttachmentID, in.DocID, in.ExternalURL)
			if err != nil {
				return err
			}
		}
		issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for deliverable upsert", err)
		}
		if !docOnly {
			src, err = resolveDeliverableSource(ctx, q, wsID, actor.ID, in.AttachmentID, in.DocID, in.ExternalURL)
			if err != nil {
				return err
			}
		}
		slotKey, err := normalizeDeliverableSlotKey(in.SlotKey, title, src.filename)
		if err != nil {
			return err
		}

		now := s.now()
		var deliverable db.IssueDeliverable
		existing, err := q.GetIssueDeliverableBySlot(ctx, db.GetIssueDeliverableBySlotParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			SlotKey:     slotKey,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			deliverable, err = q.CreateIssueDeliverable(ctx, db.CreateIssueDeliverableParams{
				WorkspaceID:         wsID,
				IssueID:             issue.ID,
				SlotKey:             slotKey,
				Title:               title,
				Kind:                kind,
				CurrentAttachmentID: src.attachmentID,
				CurrentDocID:        src.docID,
				CurrentDocRevision:  src.docRevision,
				CurrentUrl:          src.externalURL,
				CurrentFilename:     src.filename,
				CurrentContentType:  src.contentType,
				CurrentSize:         src.size,
				CreatedByType:       actor.Type,
				CreatedByID:         actor.ID,
				Now:                 now,
			})
			if err != nil {
				return fmt.Errorf("create issue deliverable: %w", err)
			}
		case err != nil:
			return fmt.Errorf("lookup issue deliverable by slot: %w", err)
		default:
			effectiveKind := existing.Kind
			if strings.TrimSpace(in.Kind) != "" {
				effectiveKind = kind
			}
			deliverable, err = q.UpdateIssueDeliverableCurrent(ctx, db.UpdateIssueDeliverableCurrentParams{
				Title:               title,
				Kind:                effectiveKind,
				CurrentAttachmentID: src.attachmentID,
				CurrentDocID:        src.docID,
				CurrentDocRevision:  src.docRevision,
				CurrentUrl:          src.externalURL,
				CurrentFilename:     src.filename,
				CurrentContentType:  src.contentType,
				CurrentSize:         src.size,
				UpdatedAt:           now,
				WorkspaceID:         wsID,
				ID:                  existing.ID,
			})
			if err != nil {
				return fmt.Errorf("update issue deliverable slot: %w", err)
			}
		}

		if _, err := q.CreateIssueDeliverableVersion(ctx, db.CreateIssueDeliverableVersionParams{
			WorkspaceID:   wsID,
			DeliverableID: deliverable.ID,
			IssueID:       issue.ID,
			Version:       deliverable.CurrentVersion,
			AttachmentID:  src.attachmentID,
			DocID:         src.docID,
			DocRevision:   src.docRevision,
			ExternalUrl:   src.externalURL,
			Filename:      src.filename,
			ContentType:   src.contentType,
			Size:          src.size,
			ChangeNote:    changeNote,
			AuthorType:    actor.Type,
			AuthorID:      actor.ID,
			CreatedAt:     now,
		}); err != nil {
			return fmt.Errorf("create issue deliverable version: %w", err)
		}

		filter, viewer := docViewer(ctx)
		vRows, err := q.ListIssueDeliverableVersions(ctx, db.ListIssueDeliverableVersionsParams{
			FilterViewer: filter, ViewerID: viewer,
			WorkspaceID:   wsID,
			DeliverableID: deliverable.ID,
		})
		if err != nil {
			return fmt.Errorf("list deliverable versions after upsert: %w", err)
		}
		versions := make([]IssueDeliverableVersion, 0, len(vRows))
		for _, v := range vRows {
			versions = append(versions, toIssueDeliverableVersion(v))
		}
		out = toIssueDeliverable(deliverable, versions)
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
	})
	if err != nil {
		return IssueDeliverable{}, err
	}
	s.publish(wsID, actor, EventIssueDeliverableChanged, IssueDeliverableChanged{ID: out.ID, IssueID: out.IssueID})
	return out, nil
}

func (s *IssueDeliverableService) AddVersion(ctx context.Context, wsID uuid.UUID, issueRef string, deliverableID uuid.UUID, actor Actor, in AddIssueDeliverableVersionInput) (IssueDeliverable, error) {
	var newTitle *string
	if in.Title != nil {
		t, err := validateDeliverableTitle(*in.Title)
		if err != nil {
			return IssueDeliverable{}, err
		}
		newTitle = &t
	}
	var newKind *string
	if in.Kind != nil && strings.TrimSpace(*in.Kind) != "" {
		k, err := validateDeliverableKind(*in.Kind, in.DocID != nil, strings.TrimSpace(in.ExternalURL) != "")
		if err != nil {
			return IssueDeliverable{}, err
		}
		newKind = &k
	}
	changeNote, err := validateDeliverableChangeNote(in.ChangeNote)
	if err != nil {
		return IssueDeliverable{}, err
	}

	var out IssueDeliverable
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		if err := checkIssueDeliverableActor(ctx, wsID, issue.ID, actor); err != nil {
			return err
		}
		if _, err := q.GetIssueDeliverable(ctx, db.GetIssueDeliverableParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			ID:          deliverableID,
		}); errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueDeliverableNotFound
		} else if err != nil {
			return fmt.Errorf("load deliverable for version upload: %w", err)
		}
		var src resolvedDeliverableSource
		docOnly := in.DocID != nil && in.AttachmentID == nil && strings.TrimSpace(in.ExternalURL) == ""
		if docOnly {
			src, err = resolveDeliverableSource(ctx, q, wsID, actor.ID, in.AttachmentID, in.DocID, in.ExternalURL)
			if err != nil {
				return err
			}
		}
		issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for deliverable version", err)
		}
		existing, err := q.GetIssueDeliverable(ctx, db.GetIssueDeliverableParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			ID:          deliverableID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueDeliverableNotFound
		}
		if err != nil {
			return fmt.Errorf("load deliverable for version upload: %w", err)
		}
		if !docOnly {
			src, err = resolveDeliverableSource(ctx, q, wsID, actor.ID, in.AttachmentID, in.DocID, in.ExternalURL)
			if err != nil {
				return err
			}
		}
		title := existing.Title
		if newTitle != nil {
			title = *newTitle
		}
		kind := existing.Kind
		if newKind != nil {
			kind = *newKind
		}

		now := s.now()
		updated, err := q.UpdateIssueDeliverableCurrent(ctx, db.UpdateIssueDeliverableCurrentParams{
			Title:               title,
			Kind:                kind,
			CurrentAttachmentID: src.attachmentID,
			CurrentDocID:        src.docID,
			CurrentDocRevision:  src.docRevision,
			CurrentUrl:          src.externalURL,
			CurrentFilename:     src.filename,
			CurrentContentType:  src.contentType,
			CurrentSize:         src.size,
			UpdatedAt:           now,
			WorkspaceID:         wsID,
			ID:                  existing.ID,
		})
		if err != nil {
			return fmt.Errorf("update deliverable current version: %w", err)
		}
		if _, err := q.CreateIssueDeliverableVersion(ctx, db.CreateIssueDeliverableVersionParams{
			WorkspaceID:   wsID,
			DeliverableID: updated.ID,
			IssueID:       issue.ID,
			Version:       updated.CurrentVersion,
			AttachmentID:  src.attachmentID,
			DocID:         src.docID,
			DocRevision:   src.docRevision,
			ExternalUrl:   src.externalURL,
			Filename:      src.filename,
			ContentType:   src.contentType,
			Size:          src.size,
			ChangeNote:    changeNote,
			AuthorType:    actor.Type,
			AuthorID:      actor.ID,
			CreatedAt:     now,
		}); err != nil {
			return fmt.Errorf("create deliverable version: %w", err)
		}
		filter, viewer := docViewer(ctx)
		vRows, err := q.ListIssueDeliverableVersions(ctx, db.ListIssueDeliverableVersionsParams{
			FilterViewer: filter, ViewerID: viewer,
			WorkspaceID:   wsID,
			DeliverableID: updated.ID,
		})
		if err != nil {
			return fmt.Errorf("list deliverable versions: %w", err)
		}
		versions := make([]IssueDeliverableVersion, 0, len(vRows))
		for _, v := range vRows {
			versions = append(versions, toIssueDeliverableVersion(v))
		}
		out = toIssueDeliverable(updated, versions)
		return fenceRunTokenWrite(ctx, q, wsID, s.now)
	})
	if err != nil {
		return IssueDeliverable{}, err
	}
	s.publish(wsID, actor, EventIssueDeliverableChanged, IssueDeliverableChanged{ID: out.ID, IssueID: out.IssueID})
	return out, nil
}

func (s *IssueDeliverableService) Delete(ctx context.Context, wsID uuid.UUID, issueRef string, deliverableID uuid.UUID, actor Actor) error {
	var issueID uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, issueRef)
		if err != nil {
			return err
		}
		if err := checkIssueDeliverableActor(ctx, wsID, issue.ID, actor); err != nil {
			return err
		}
		issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue for deliverable delete", err)
		}
		existing, err := q.GetIssueDeliverable(ctx, db.GetIssueDeliverableParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			ID:          deliverableID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueDeliverableNotFound
		}
		if err != nil {
			return fmt.Errorf("load deliverable for delete: %w", err)
		}
		if existing.AcceptedVersion.Valid {
			return ErrDeliverableFrozen
		}
		if err := q.DeleteIssueDeliverableVersions(ctx, db.DeleteIssueDeliverableVersionsParams{
			WorkspaceID:   wsID,
			DeliverableID: deliverableID,
		}); err != nil {
			return fmt.Errorf("delete deliverable versions: %w", err)
		}
		if err := q.DeleteIssueDeliverable(ctx, db.DeleteIssueDeliverableParams{
			WorkspaceID: wsID,
			ID:          deliverableID,
		}); err != nil {
			return fmt.Errorf("delete deliverable: %w", err)
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		issueID = issue.ID
		return nil
	})
	if err != nil {
		return err
	}
	s.publish(wsID, actor, EventIssueDeliverableChanged, IssueDeliverableChanged{ID: deliverableID, IssueID: issueID})
	return nil
}

// OpenDownload resolves either a workspace-scoped deliverable (when scopedWorkspaceID != nil)
// or a member-accessible deliverable (when scopedWorkspaceID == nil) and opens its target version.
func (s *IssueDeliverableService) OpenDownload(ctx context.Context, scopedWorkspaceID *uuid.UUID, userID, deliverableID uuid.UUID, requestedVersion *int32) (DeliverableDownload, error) {
	var deliverable db.IssueDeliverable
	var err error
	if scopedWorkspaceID != nil {
		deliverable, err = s.queries.GetIssueDeliverableByID(ctx, db.GetIssueDeliverableByIDParams{
			WorkspaceID: *scopedWorkspaceID,
			ID:          deliverableID,
		})
	} else {
		deliverable, err = s.queries.GetDownloadableIssueDeliverable(ctx, db.GetDownloadableIssueDeliverableParams{
			UserID: userID,
			ID:     deliverableID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliverableDownload{}, ErrIssueDeliverableNotFound
	}
	if err != nil {
		return DeliverableDownload{}, fmt.Errorf("load deliverable for download: %w", err)
	}
	if _, err := visibleIssue(ctx, s.queries, deliverable.WorkspaceID, deliverable.IssueID); errors.Is(err, ErrIssueNotFound) {
		return DeliverableDownload{}, ErrIssueDeliverableNotFound
	} else if err != nil {
		return DeliverableDownload{}, err
	}

	targetVersion := deliverable.CurrentVersion
	if requestedVersion != nil {
		if *requestedVersion < 1 {
			return DeliverableDownload{}, ErrValidation{Field: "version", Message: "version must be a positive integer"}
		}
		targetVersion = *requestedVersion
	}

	ver, err := s.queries.GetIssueDeliverableVersion(ctx, db.GetIssueDeliverableVersionParams{
		WorkspaceID:   deliverable.WorkspaceID,
		DeliverableID: deliverable.ID,
		Version:       targetVersion,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliverableDownload{}, ErrIssueDeliverableNotFound
	}
	if err != nil {
		return DeliverableDownload{}, fmt.Errorf("load deliverable version: %w", err)
	}

	switch {
	case ver.AttachmentID.Valid:
		att, err := readableAttachment(ctx, s.queries, userID, ver.AttachmentID.Bytes)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && att.WorkspaceID != deliverable.WorkspaceID {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		}
		if err != nil {
			return DeliverableDownload{}, fmt.Errorf("load deliverable attachment row: %w", err)
		}
		if s.store == nil {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		}
		file, err := s.store.Open(ctx, att.StorageKey)
		if errors.Is(err, os.ErrNotExist) {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		}
		if err != nil {
			return DeliverableDownload{}, fmt.Errorf("open deliverable attachment file: %w", err)
		}
		filename := ver.Filename
		if filename == "" {
			filename = att.Filename
		}
		contentType := ver.ContentType
		if contentType == "" {
			contentType = att.ContentType
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		return DeliverableDownload{
			Filename:       sanitiseFilename(filename),
			ContentType:    contentType,
			CreatedAt:      ver.CreatedAt,
			AttachmentBody: file,
		}, nil

	case ver.DocID.Valid:
		if _, ok := RunPrincipalFrom(ctx); ok {
			issue, err := s.queries.GetIssue(ctx, db.GetIssueParams{WorkspaceID: deliverable.WorkspaceID, ID: deliverable.IssueID})
			if errors.Is(err, pgx.ErrNoRows) {
				return DeliverableDownload{}, ErrIssueDeliverableNotFound
			}
			if err != nil {
				return DeliverableDownload{}, err
			}
			if err := checkRunDeliveryIssue(ctx, s.queries, issue); err != nil {
				return DeliverableDownload{}, err
			}
		}
		if _, err := visibleDoc(ctx, s.queries, deliverable.WorkspaceID, ver.DocID.Bytes, false); errors.Is(err, ErrDocNotFound) {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		} else if err != nil {
			return DeliverableDownload{}, err
		}
		docRev := int32(1)
		if ver.DocRevision.Valid && ver.DocRevision.Int32 > 0 {
			docRev = ver.DocRevision.Int32
		}
		revRow, err := s.queries.GetDocRevision(ctx, db.GetDocRevisionParams{
			WorkspaceID: deliverable.WorkspaceID,
			DocID:       ver.DocID.Bytes,
			Revision:    docRev,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		}
		if err != nil {
			return DeliverableDownload{}, fmt.Errorf("load deliverable doc revision: %w", err)
		}
		filename := ver.Filename
		if filename == "" {
			filename = revRow.Title
		}
		filename = sanitiseFilename(filename)
		if !strings.HasSuffix(strings.ToLower(filename), ".md") {
			filename += ".md"
		}
		return DeliverableDownload{
			Filename:        filename,
			ContentType:     "text/markdown; charset=utf-8",
			CreatedAt:       ver.CreatedAt,
			MarkdownContent: []byte(NeutralDocMentions(revRow.Content)),
		}, nil

	case ver.ExternalUrl != "":
		safeURL, err := validateDeliverableExternalURL(ver.ExternalUrl)
		if err != nil {
			return DeliverableDownload{}, ErrIssueDeliverableNotFound
		}
		return DeliverableDownload{
			RedirectURL: safeURL,
		}, nil

	default:
		return DeliverableDownload{}, ErrIssueDeliverableNotFound
	}
}

func (s *IssueDeliverableService) OnIssueDeleted(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) error {
	q := s.queries.WithTx(tx)
	if err := q.DeleteIssueDeliverableVersionsByIssue(ctx, db.DeleteIssueDeliverableVersionsByIssueParams{
		WorkspaceID: wsID,
		IssueID:     issueID,
	}); err != nil {
		return fmt.Errorf("delete issue deliverable versions: %w", err)
	}
	if err := q.DeleteIssueDeliverablesByIssue(ctx, db.DeleteIssueDeliverablesByIssueParams{
		WorkspaceID: wsID,
		IssueID:     issueID,
	}); err != nil {
		return fmt.Errorf("delete issue deliverables: %w", err)
	}
	return nil
}
