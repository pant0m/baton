package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) issueDeliverableRoutes(actor chi.Router) {
	actor.Get("/api/issues/{issue}/deliverables", h.listIssueDeliverables)
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Post("/api/issues/{issue}/deliverables", h.upsertIssueDeliverable)
	actor.With(denyChatRunWrites, allowUnknownJSONFields).Post("/api/issues/{issue}/deliverables/{id}/versions", h.addIssueDeliverableVersion)
	actor.With(denyChatRunWrites).Delete("/api/issues/{issue}/deliverables/{id}", h.deleteIssueDeliverable)
}

func (h *Handler) writeIssueDeliverableError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrIssueDeliverableNotFound),
		forbiddenError(service.ErrRunForbidden),
		conflictError(service.ErrDeliverableFrozen, "deliverable_frozen"),
	)
}

func (h *Handler) listIssueDeliverables(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	deliverables, err := h.issueDeliverables.List(r.Context(), ws.ID, chi.URLParam(r, "issue"))
	if err != nil {
		h.writeIssueDeliverableError(w, "list issue deliverables", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deliverables []service.IssueDeliverable `json:"deliverables"`
	}{Deliverables: deliverables})
}

func (h *Handler) upsertIssueDeliverable(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SlotKey      string     `json:"slot_key"`
		Title        string     `json:"title"`
		Kind         string     `json:"kind"`
		AttachmentID *uuid.UUID `json:"attachment_id"`
		DocID        *uuid.UUID `json:"doc_id"`
		ExternalURL  string     `json:"external_url"`
		ChangeNote   string     `json:"change_note"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "upsert issue deliverable", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	created, err := h.issueDeliverables.Upsert(r.Context(), ws.ID, chi.URLParam(r, "issue"), actor, service.UpsertIssueDeliverableInput{
		SlotKey:      body.SlotKey,
		Title:        body.Title,
		Kind:         body.Kind,
		AttachmentID: body.AttachmentID,
		DocID:        body.DocID,
		ExternalURL:  body.ExternalURL,
		ChangeNote:   body.ChangeNote,
	})
	if err != nil {
		h.writeIssueDeliverableError(w, "upsert issue deliverable", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) addIssueDeliverableVersion(w http.ResponseWriter, r *http.Request) {
	deliverableID, ok := readResourceIDWith(w, r, "id", service.ErrIssueDeliverableNotFound)
	if !ok {
		return
	}
	var body struct {
		Title        *string    `json:"title"`
		Kind         *string    `json:"kind"`
		AttachmentID *uuid.UUID `json:"attachment_id"`
		DocID        *uuid.UUID `json:"doc_id"`
		ExternalURL  string     `json:"external_url"`
		ChangeNote   string     `json:"change_note"`
	}
	if !h.readCollaborationJSON(w, r, &body, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "add issue deliverable version", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	updated, err := h.issueDeliverables.AddVersion(r.Context(), ws.ID, chi.URLParam(r, "issue"), deliverableID, actor, service.AddIssueDeliverableVersionInput{
		Title:        body.Title,
		Kind:         body.Kind,
		AttachmentID: body.AttachmentID,
		DocID:        body.DocID,
		ExternalURL:  body.ExternalURL,
		ChangeNote:   body.ChangeNote,
	})
	if err != nil {
		h.writeIssueDeliverableError(w, "add issue deliverable version", err)
		return
	}
	writeJSON(w, http.StatusCreated, updated)
}

func (h *Handler) deleteIssueDeliverable(w http.ResponseWriter, r *http.Request) {
	deliverableID, ok := readResourceIDWith(w, r, "id", service.ErrIssueDeliverableNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "delete issue deliverable", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issueDeliverables.Delete(r.Context(), ws.ID, chi.URLParam(r, "issue"), deliverableID, actor); err != nil {
		h.writeIssueDeliverableError(w, "delete issue deliverable", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
}

func deliverableContentDisposition(filename string) string {
	fallback := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, filename)
	if fallback == "" {
		fallback = "file"
	}
	encoded := strings.ReplaceAll(url.QueryEscape(filename), "+", "%20")
	return `attachment; filename="` + fallback + `"; filename*=UTF-8''` + encoded
}

func (h *Handler) downloadDeliverable(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	deliverableID, ok := readResourceIDWith(w, r, "id", service.ErrIssueDeliverableNotFound)
	if !ok {
		return
	}

	var requestedVersion *int32
	if rawVersions, hasVersion := r.URL.Query()["version"]; hasVersion {
		if len(rawVersions) != 1 || strings.TrimSpace(rawVersions[0]) == "" {
			writeValidationError(w, "version", "version must be a positive integer")
			return
		}
		parsed, err := strconv.ParseInt(strings.TrimSpace(rawVersions[0]), 10, 32)
		if err != nil || parsed < 1 {
			writeValidationError(w, "version", "version must be a positive integer")
			return
		}
		v := int32(parsed)
		requestedVersion = &v
	}

	var scopedWS *uuid.UUID
	var userID uuid.UUID
	wsHeaders := r.Header.Values("X-Workspace-ID")
	if len(wsHeaders) > 1 || (len(wsHeaders) == 1 && strings.Contains(wsHeaders[0], ",")) {
		writeValidationError(w, "workspace_id", "expected at most one X-Workspace-ID header")
		return
	}

	if run, isRun := middleware.RunPrincipalFrom(r.Context()); isRun {
		if len(wsHeaders) == 1 && strings.TrimSpace(wsHeaders[0]) != "" {
			parsedWS, err := uuid.Parse(strings.TrimSpace(wsHeaders[0]))
			if err != nil || parsedWS != run.WorkspaceID {
				writeError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("X-Workspace-ID does not match this run token's workspace (%s); omit X-Workspace-ID or pass %s", run.WorkspaceID, run.WorkspaceID))
				return
			}
		}
		if _, err := h.workspaces.GetForRun(r.Context(), run); err != nil {
			if errors.Is(err, service.ErrNotMember) {
				writeError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("run token's originating member no longer has access to workspace %s", run.WorkspaceID))
				return
			}
			h.internalError(w, "verify run workspace for deliverable download", err)
			return
		}
		wsID := run.WorkspaceID
		scopedWS = &wsID
	} else {
		user, _ := middleware.UserFrom(r.Context())
		userID = user.ID
		if len(wsHeaders) == 1 && strings.TrimSpace(wsHeaders[0]) != "" {
			parsedWS, err := uuid.Parse(strings.TrimSpace(wsHeaders[0]))
			if err != nil || parsedWS == uuid.Nil {
				writeError(w, http.StatusBadRequest, "workspace_required", "a valid X-Workspace-ID header is required")
				return
			}
			_, member, err := h.workspaces.GetForMember(r.Context(), parsedWS, user.ID)
			if err != nil {
				if errors.Is(err, service.ErrNotMember) {
					writeError(w, http.StatusForbidden, "forbidden", "forbidden")
					return
				}
				h.internalError(w, "verify workspace membership for deliverable download", err)
				return
			}
			r = r.WithContext(service.WithViewer(r.Context(), member.UserID, member.Role))
			scopedWS = &parsedWS
		}
	}

	dl, err := h.issueDeliverables.OpenDownload(r.Context(), scopedWS, userID, deliverableID, requestedVersion)
	if err != nil {
		h.writeIssueDeliverableError(w, "download deliverable", err)
		return
	}

	if dl.RedirectURL != "" {
		http.Redirect(w, r, dl.RedirectURL, http.StatusFound)
		return
	}
	if dl.AttachmentBody != nil {
		defer dl.AttachmentBody.Close()
		w.Header().Set("Content-Type", dl.ContentType)
		w.Header().Set("Content-Disposition", deliverableContentDisposition(dl.Filename))
		http.ServeContent(attachmentContentWriter{w}, r, dl.Filename, dl.CreatedAt, dl.AttachmentBody)
		return
	}

	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", deliverableContentDisposition(dl.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(dl.MarkdownContent)
}
