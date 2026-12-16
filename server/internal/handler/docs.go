package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

const maxDocRequestBodyBytes = 4 << 20

type optionalDocUUID struct {
	Set   bool
	Value *uuid.UUID
}

func (o *optionalDocUUID) UnmarshalJSON(raw []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		o.Value = nil
		return nil
	}
	parsed, err := uuid.Parse(s)
	if err != nil || parsed == uuid.Nil {
		return errors.New("invalid UUID")
	}
	o.Value = &parsed
	return nil
}

func effectiveDocActorRole(r *http.Request) string {
	if run, ok := middleware.RunPrincipalFrom(r.Context()); ok {
		if run.IsChiefOfStaff {
			return run.TriggerUserRole
		}
		return ""
	}
	_, member, _ := middleware.WorkspaceFrom(r.Context())
	return member.Role
}

func denyOrdinaryChatRunDocWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := service.DenyOrdinaryChatRunForDoc(r.Context()); err != nil {
			writeError(w, http.StatusForbidden, "forbidden", err.Error())
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) docRoutes(actor chi.Router) {
	actor.Get("/api/doc-folders", h.listDocFolders)
	actor.With(denyOrdinaryChatRunDocWrites).Post("/api/doc-folders", h.createDocFolder)
	actor.With(denyOrdinaryChatRunDocWrites).Patch("/api/doc-folders/{id}", h.updateDocFolder)
	actor.With(denyOrdinaryChatRunDocWrites).Post("/api/doc-folders/{id}/move", h.moveDocFolder)
	actor.With(denyOrdinaryChatRunDocWrites).Delete("/api/doc-folders/{id}", h.deleteDocFolder)

	actor.Get("/api/docs", h.listDocs)
	actor.With(denyOrdinaryChatRunDocWrites, allowUnknownJSONFields).Post("/api/docs", h.createDoc)
	actor.Post("/api/docs/private", h.createPrivateDoc)
	actor.Get("/api/docs/{id}/reference", h.docReference)
	actor.Post("/api/docs/{id}/collab-ticket", h.docTicket)
	actor.Get("/api/docs/{id}/recovered-drafts", h.recoveredDraft)
	actor.Get("/api/docs/{id}/recovered-drafts/{epoch}", h.recoveredDraft)
	actor.Get("/api/docs/{id}", h.getDoc)
	actor.With(denyOrdinaryChatRunDocWrites, allowUnknownJSONFields).Patch("/api/docs/{id}", h.updateDoc)
	actor.Post("/api/docs/{id}/visibility", h.setDocVisibility)
	actor.With(denyOrdinaryChatRunDocWrites).Post("/api/docs/{id}/move", h.moveDoc)
	actor.With(denyOrdinaryChatRunDocWrites).Delete("/api/docs/{id}", h.deleteDoc)
	actor.With(denyOrdinaryChatRunDocWrites, allowUnknownJSONFields).Post("/api/docs/{id}/edit", h.editDoc)
	actor.Get("/api/docs/{id}/revisions/{revision}", h.docRevision)
	actor.Get("/api/docs/{id}/revisions", h.listDocRevisions)
	actor.With(denyOrdinaryChatRunDocWrites).Post("/api/docs/{id}/rollback", h.rollbackDoc)
	actor.Get("/api/docs/{id}/comments", h.listDocComments)
	actor.Get("/api/docs/{id}/discussion-runs", h.listDocDiscussionRuns)
	actor.With(denyOrdinaryChatRunDocWrites).Post("/api/docs/{id}/comments", h.createDocComment)
	actor.With(denyOrdinaryChatRunDocWrites).Patch("/api/docs/{id}/comments/{commentId}", h.updateDocComment)
	actor.With(denyOrdinaryChatRunDocWrites).Delete("/api/docs/{id}/comments/{commentId}", h.deleteDocComment)
}

func (h *Handler) listDocDiscussionRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	runs, err := h.docs.ListDiscussionRuns(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "list document discussion runs", err)
		return
	}
	type discussionRun struct {
		ThreadID uuid.UUID   `json:"thread_id"`
		Run      runResponse `json:"run"`
	}
	out := make([]discussionRun, 0, len(runs))
	guest := requestIsGuest(r)
	for _, row := range runs {
		run := toRunResponse(row.Run)
		if guest {
			run = guestRun(run)
		}
		out = append(out, discussionRun{ThreadID: row.DocThreadID.Bytes, Run: run})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, struct {
		Runs []discussionRun `json:"runs"`
	}{Runs: out})
}

func (h *Handler) writeDocError(w http.ResponseWriter, action string, err error) {
	var revConflict *service.DocRevisionConflictError
	if errors.As(err, &revConflict) {
		code := revConflict.Code
		if code == "" {
			code = "revision_conflict"
		}
		message := revConflict.Error()
		if code == "doc_edit_failed" {
			switch revConflict.Reason {
			case "not_found":
				message = fmt.Sprintf(
					"the quoted text does not occur in current revision %d (not_found), so run 'baton doc get %s' or baton_doc_get and copy the exact passage before retrying",
					revConflict.CurrentDoc.Revision, revConflict.CurrentDoc.ID,
				)
			case "ambiguous":
				message = fmt.Sprintf(
					"the quoted text matches multiple places in current revision %d (ambiguous), so run 'baton doc get %s' or baton_doc_get and quote more context or pass --replace-all (replace_all: true) before retrying",
					revConflict.CurrentDoc.Revision, revConflict.CurrentDoc.ID,
				)
			default:
				message = "Read the document again before retrying."
			}
		}
		fields := map[string]string{"code": code, "message": message, "reason": revConflict.Reason}
		if code == "doc_merge_conflict" {
			fields["kind"] = code
			fields["code"] = "revision_conflict"
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": fields, "reason": revConflict.Reason, "current_doc": revConflict.CurrentDoc})
		return
	}
	if writeCollaborationError(w, err) {
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrDocNotFound),
		notFoundError(service.ErrDocFolderNotFound),
		notFoundError(service.ErrDocCommentNotFound),
		forbiddenError(service.ErrDocCommentForbidden),
		forbiddenError(service.ErrDocDeleteForbidden),
		forbiddenError(service.ErrDocVisibilityForbidden),
		forbiddenError(service.ErrRunForbidden),
		conflictError(service.ErrDocArchived, "doc_archived"),
		conflictError(service.ErrDocInUse, "doc_in_use"),
		conflictError(service.ErrDocPrivateHasChildren, "doc_has_children"),
	)
}

func (h *Handler) listDocs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	for key := range query {
		switch key {
		case "project_id", "folder_id", "include_archived":
		default:
			writeValidationError(w, key, "unknown query parameter")
			return
		}
	}
	includeArchived := false
	switch strings.TrimSpace(query.Get("include_archived")) {
	case "", "false":
		includeArchived = false
	case "true":
		includeArchived = true
	default:
		writeValidationError(w, "include_archived", "expected true or false")
		return
	}

	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	docs, err := h.docs.List(r.Context(), ws.ID, service.ListDocsInput{
		ProjectFilter:   query.Get("project_id"),
		FolderFilter:    query.Get("folder_id"),
		IncludeArchived: includeArchived,
	})
	if err != nil {
		h.writeDocError(w, "list docs", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Docs []service.DocSummary `json:"docs"`
	}{Docs: docs})
}

func (h *Handler) createDoc(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title     string     `json:"title"`
		Content   string     `json:"content"`
		Icon      string     `json:"icon"`
		ParentID  *uuid.UUID `json:"parent_id"`
		FolderID  *uuid.UUID `json:"folder_id"`
		ProjectID *uuid.UUID `json:"project_id"`
	}
	if !h.readCollaborationJSON(w, r, &body, maxDocRequestBodyBytes) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.docs.Create(r.Context(), ws.ID, actor, service.CreateDocInput{
		Title:     body.Title,
		Content:   body.Content,
		Icon:      body.Icon,
		ParentID:  body.ParentID,
		FolderID:  body.FolderID,
		ProjectID: body.ProjectID,
	})
	if err != nil {
		h.writeDocError(w, "create doc", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

type createPrivateDocRequest struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Icon    string `json:"icon"`
}

func (h *Handler) createPrivateDoc(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrictJSONObject[createPrivateDocRequest](h, w, r, maxDocRequestBodyBytes)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create private doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.docs.CreatePrivate(r.Context(), ws.ID, actor, service.CreatePrivateDocInput{
		Title:   body.Title,
		Content: body.Content,
		Icon:    body.Icon,
	})
	if err != nil {
		h.writeDocError(w, "create private doc", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

type setDocVisibilityRequest struct {
	Visibility       string          `json:"visibility"`
	ExpectedRevision *int32          `json:"expected_revision"`
	ProjectID        optionalDocUUID `json:"project_id"`
	FolderID         optionalDocUUID `json:"folder_id"`
}

func (h *Handler) setDocVisibility(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	body, ok := readStrictJSONObject[setDocVisibilityRequest](h, w, r, 64<<10)
	if !ok {
		return
	}
	if body.ExpectedRevision == nil || *body.ExpectedRevision < 1 {
		writeValidationError(w, "expected_revision", "expected_revision must be a positive integer")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "set doc visibility", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, ok := h.liveVisibilityWrite(w, r, ws.ID, id, func(writeCtx context.Context, checkEpoch bool, expectedEpoch uuid.UUID) (service.DocDetail, bool, error) {
		return h.docs.SetVisibilityWithMeta(writeCtx, ws.ID, id, actor, service.SetDocVisibilityInput{
			Visibility:          body.Visibility,
			ExpectedRevision:    *body.ExpectedRevision,
			SetProject:          body.ProjectID.Set,
			ProjectID:           body.ProjectID.Value,
			SetFolder:           body.FolderID.Set,
			FolderID:            body.FolderID.Value,
			CheckCollabEpoch:    checkEpoch,
			ExpectedCollabEpoch: expectedEpoch,
		})
	})
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) getDoc(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if !h.flushVisible(w, r, ws.ID, id, service.Actor{}) {
		return
	}
	doc, err := h.docs.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "get doc", err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) updateDoc(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		ExpectedRevision *int32          `json:"expected_revision"`
		Title            *string         `json:"title"`
		Content          *string         `json:"content"`
		Icon             *string         `json:"icon"`
		ProjectID        optionalDocUUID `json:"project_id"`
		Summary          *string         `json:"summary"`
		Archived         *bool           `json:"archived"`
	}
	if !h.readCollaborationJSON(w, r, &body, maxDocRequestBodyBytes) {
		return
	}
	if body.ExpectedRevision == nil || *body.ExpectedRevision < 1 {
		writeValidationError(w, "expected_revision", "expected_revision must be a positive integer")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	write := func() (service.DocDetail, error) {
		return h.docs.Update(r.Context(), ws.ID, id, actor, service.UpdateDocInput{
			ExpectedRevision: *body.ExpectedRevision,
			Title:            body.Title,
			Content:          body.Content,
			Icon:             body.Icon,
			SetProject:       body.ProjectID.Set,
			ProjectID:        body.ProjectID.Value,
			Summary:          body.Summary,
			Archived:         body.Archived,
		})
	}
	var updated service.DocDetail
	switch {
	case body.Archived != nil:
		updated, err = write()
	case body.ProjectID.Set:
		updated, err = h.liveProjectWrite(r.Context(), ws.ID, id, actor, body.ProjectID.Value, write)
	default:
		updated, err = h.liveWrite(r.Context(), ws.ID, id, actor, write)
	}
	if err != nil {
		h.writeDocError(w, "update doc", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) moveDoc(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		ParentID *uuid.UUID `json:"parent_id"`
		FolderID *uuid.UUID `json:"folder_id"`
		Position *float64   `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "move doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	moved, err := h.docs.Move(r.Context(), ws.ID, id, actor, service.MoveDocInput{
		ParentID: body.ParentID,
		FolderID: body.FolderID,
		Position: body.Position,
	})
	if err != nil {
		h.writeDocError(w, "move doc", err)
		return
	}
	writeJSON(w, http.StatusOK, moved)
}

func (h *Handler) deleteDoc(w http.ResponseWriter, r *http.Request) {
	if middleware.AuthMethodFrom(r.Context()) != "cookie" {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete doc", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.docs.Delete(r.Context(), ws.ID, id, actor, member.Role); err != nil {
		h.writeDocError(w, "delete doc", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}

func (h *Handler) listDocRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	revs, err := h.docs.ListRevisions(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "list doc revisions", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Revisions []service.DocRevision `json:"revisions"`
	}{Revisions: revs})
}

func (h *Handler) rollbackDoc(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		TargetRevision   int32 `json:"target_revision"`
		ExpectedRevision int32 `json:"expected_revision"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "rollback doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	doc, err := h.liveWrite(r.Context(), ws.ID, id, actor, func() (service.DocDetail, error) {
		return h.docs.Rollback(r.Context(), ws.ID, id, actor, service.RollbackDocInput{
			TargetRevision:   body.TargetRevision,
			ExpectedRevision: body.ExpectedRevision,
		})
	})
	if err != nil {
		h.writeDocError(w, "rollback doc", err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *Handler) listDocComments(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	comments, err := h.docs.ListComments(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "list doc comments", err)
		return
	}
	if thread := r.URL.Query().Get("thread"); thread != "" {
		root, err := uuid.Parse(thread)
		if err != nil {
			writeValidationError(w, "thread", "expected a thread UUID")
			return
		}
		filtered := comments[:0]
		for _, c := range comments {
			if c.ID == root || c.ParentID != nil && *c.ParentID == root {
				filtered = append(filtered, c)
			}
		}
		comments = filtered
	}
	writeJSON(w, http.StatusOK, struct {
		Comments []service.DocComment `json:"comments"`
	}{Comments: comments})
}

func (h *Handler) createDocComment(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Body           string     `json:"body"`
		ParentID       *uuid.UUID `json:"parent_id"`
		AnchorQuote    string     `json:"anchor_quote"`
		AnchorPrefix   string     `json:"anchor_prefix"`
		AnchorSuffix   string     `json:"anchor_suffix"`
		MentionAgentID *uuid.UUID `json:"mention_agent_id"`
	}
	if !h.readCollaborationJSON(w, r, &body, 256<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create doc comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.docs.CreateComment(r.Context(), ws.ID, id, actor, service.CreateDocCommentInput{
		Body:           body.Body,
		ParentID:       body.ParentID,
		AnchorQuote:    body.AnchorQuote,
		AnchorPrefix:   body.AnchorPrefix,
		AnchorSuffix:   body.AnchorSuffix,
		MentionAgentID: body.MentionAgentID,
	})
	if err != nil {
		h.writeDocError(w, "create doc comment", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateDocComment(w http.ResponseWriter, r *http.Request) {
	docID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	commentID, ok := readResourceID(w, r, "commentId")
	if !ok {
		return
	}
	var body struct {
		Body     *string `json:"body"`
		Resolved *bool   `json:"resolved"`
	}
	if !h.readCollaborationJSON(w, r, &body, 256<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update doc comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.docs.UpdateComment(r.Context(), ws.ID, docID, commentID, actor, effectiveDocActorRole(r), service.UpdateDocCommentInput{
		Body:     body.Body,
		Resolved: body.Resolved,
	})
	if err != nil {
		h.writeDocError(w, "update doc comment", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) deleteDocComment(w http.ResponseWriter, r *http.Request) {
	docID, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	commentID, ok := readResourceID(w, r, "commentId")
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete doc comment", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.docs.DeleteComment(r.Context(), ws.ID, docID, commentID, actor, effectiveDocActorRole(r)); err != nil {
		h.writeDocError(w, "delete doc comment", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}

func (h *Handler) editDoc(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Old        string  `json:"old"`
		New        *string `json:"new"`
		ReplaceAll bool    `json:"replace_all"`
		Summary    *string `json:"summary"`
	}
	if !h.readCollaborationJSON(w, r, &body, maxDocRequestBodyBytes) {
		return
	}
	if body.New == nil {
		writeValidationError(w, "new", "new text is required")
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "edit doc", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	d, err := h.liveWrite(r.Context(), ws.ID, id, actor, func() (service.DocDetail, error) {
		return h.docs.Edit(r.Context(), ws.ID, id, actor, service.EditDocInput{Old: body.Old, New: *body.New, ReplaceAll: body.ReplaceAll, Summary: body.Summary})
	})
	if err != nil {
		h.writeDocError(w, "edit doc", err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
func (h *Handler) docRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	n, err := strconv.ParseInt(chi.URLParam(r, "revision"), 10, 32)
	if err != nil || n < 1 {
		writeValidationError(w, "revision", "expected a positive revision")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	rev, err := h.docs.Revision(r.Context(), ws.ID, id, int32(n))
	if err != nil {
		h.writeDocError(w, "read revision", err)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

func (h *Handler) docReference(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	ref, err := h.docs.Reference(r.Context(), ws.ID, id)
	if err != nil {
		h.writeDocError(w, "doc reference", err)
		return
	}
	writeJSON(w, http.StatusOK, ref)
}

func (h *Handler) listDocFolders(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Query()) > 0 {
		for key := range r.URL.Query() {
			writeValidationError(w, key, "unknown query parameter")
			return
		}
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	folders, err := h.docs.ListFolders(r.Context(), ws.ID)
	if err != nil {
		h.writeDocError(w, "list doc folders", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Folders []service.DocFolder `json:"folders"`
	}{Folders: folders})
}

func (h *Handler) createDocFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string     `json:"name"`
		ParentID *uuid.UUID `json:"parent_id"`
		Position *float64   `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create doc folder", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.docs.CreateFolder(r.Context(), ws.ID, actor, service.CreateDocFolderInput{
		Name:     body.Name,
		ParentID: body.ParentID,
		Position: body.Position,
	})
	if err != nil {
		h.writeDocError(w, "create doc folder", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateDocFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Name     *string  `json:"name"`
		Position *float64 `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update doc folder", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.docs.UpdateFolder(r.Context(), ws.ID, id, actor, service.UpdateDocFolderInput{
		Name:     body.Name,
		Position: body.Position,
	})
	if err != nil {
		h.writeDocError(w, "update doc folder", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) moveDocFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		ParentID *uuid.UUID `json:"parent_id"`
		Position *float64   `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "move doc folder", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	moved, err := h.docs.MoveFolder(r.Context(), ws.ID, id, actor, service.MoveDocFolderInput{
		ParentID: body.ParentID,
		Position: body.Position,
	})
	if err != nil {
		h.writeDocError(w, "move doc folder", err)
		return
	}
	writeJSON(w, http.StatusOK, moved)
}

func (h *Handler) deleteDocFolder(w http.ResponseWriter, r *http.Request) {
	if middleware.AuthMethodFrom(r.Context()) != "cookie" {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete doc folder", err)
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.docs.DeleteFolder(r.Context(), ws.ID, id, actor, member.Role); err != nil {
		h.writeDocError(w, "delete doc folder", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}
