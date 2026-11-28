package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/httpresponse"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type issueViewOwnerResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type issueViewResponse struct {
	ID        uuid.UUID                `json:"id"`
	Name      string                   `json:"name"`
	ProjectID *uuid.UUID               `json:"project_id"`
	Layout    string                   `json:"layout"`
	Filters   service.IssueViewFilters `json:"filters"`
	// UnavailableFilters names the filters that were dropped because their target no longer exists.
	UnavailableFilters []string               `json:"unavailable_filters"`
	Shared             bool                   `json:"shared"`
	Owner              issueViewOwnerResponse `json:"owner"`
	Mine               bool                   `json:"mine"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
}

func toIssueViewResponse(view service.IssueView, viewerID uuid.UUID) issueViewResponse {
	out := issueViewResponse{
		ID: view.ID, Name: view.Name, Layout: view.Layout, Filters: view.Filters, UnavailableFilters: view.Unavailable,
		Shared: view.Shared, Owner: issueViewOwnerResponse{ID: view.OwnerID, Name: view.OwnerName},
		Mine: view.OwnerID == viewerID, CreatedAt: view.CreatedAt, UpdatedAt: view.UpdatedAt,
	}
	if view.ProjectID.Valid {
		out.ProjectID = new(uuid.UUID(view.ProjectID.Bytes))
	}
	return out
}

func (h *Handler) listIssueViews(w http.ResponseWriter, r *http.Request) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeValidationError(w, "", "invalid query string")
		return
	}
	var projectID *uuid.UUID
	for key, entries := range values {
		if key != "project_id" {
			writeValidationError(w, key, "unknown issue view list parameter")
			return
		}
		id, err := uuid.Parse(entries[0])
		if len(entries) != 1 || err != nil || id == uuid.Nil {
			writeValidationError(w, key, "project_id must be a UUID")
			return
		}
		projectID = &id
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	views, truncated, err := h.issueViews.List(r.Context(), workspace.ID, member.UserID, projectID)
	if err != nil {
		h.writeIssueViewError(w, "list issue views", err)
		return
	}
	if truncated {
		w.Header().Set("X-Baton-Truncated", "true")
	}
	out := make([]issueViewResponse, 0, len(views))
	for _, view := range views {
		out = append(out, toIssueViewResponse(view, member.UserID))
	}
	writeJSON(w, http.StatusOK, struct {
		Views []issueViewResponse `json:"views"`
	}{Views: out})
}

func (h *Handler) getIssueView(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	view, err := h.issueViews.Get(r.Context(), workspace.ID, member.UserID, id)
	if err != nil {
		h.writeIssueViewError(w, "get issue view", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueViewResponse(view, member.UserID))
}

// readIssueViewFields accepts only the listed fields. The filters object is validated by the service.
func (h *Handler) readIssueViewFields(w http.ResponseWriter, r *http.Request, allowed ...string) (map[string]json.RawMessage, bool) {
	var fields map[string]json.RawMessage
	invalid := func() { writeValidationError(w, "", "expected a JSON object with view fields") }
	if !h.readJSON(w, r, &fields, invalid) {
		return nil, false
	}
	if fields == nil {
		invalid()
		return nil, false
	}
	for field := range fields {
		known := false
		for _, name := range allowed {
			known = known || name == field
		}
		if !known {
			writeValidationError(w, field, "unknown view field")
			return nil, false
		}
	}
	return fields, true
}

func (h *Handler) createIssueView(w http.ResponseWriter, r *http.Request) {
	fields, ok := h.readIssueViewFields(w, r, "name", "project_id", "layout", "filters", "shared")
	if !ok {
		return
	}
	var in service.CreateIssueViewInput
	for field, target := range map[string]*string{"name": &in.Name, "layout": &in.Layout} {
		// A missing name or layout fails the service validation for that field.
		if raw, sent := fields[field]; sent {
			value, ok := readIssueValue[string](w, field, raw)
			if !ok {
				return
			}
			*target = *value
		}
	}
	if raw, sent := fields["project_id"]; sent && string(raw) != "null" {
		var text string
		id, err := uuid.Nil, json.Unmarshal(raw, &text)
		if err == nil {
			id, err = uuid.Parse(text)
		}
		if err != nil || id == uuid.Nil {
			writeValidationError(w, "project_id", "project_id must be a UUID or null")
			return
		}
		in.ProjectID = &id
	}
	if raw, sent := fields["shared"]; sent {
		value, ok := readIssueValue[bool](w, "shared", raw)
		if !ok {
			return
		}
		in.Shared = *value
	}
	if in.Filters = fields["filters"]; in.Filters == nil {
		writeValidationError(w, "filters", "filters must be a JSON object")
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	view, err := h.issueViews.Create(r.Context(), workspace.ID, member.UserID, in)
	if err != nil {
		h.writeIssueViewError(w, "create issue view", err)
		return
	}
	writeJSON(w, http.StatusCreated, toIssueViewResponse(view, member.UserID))
}

func (h *Handler) updateIssueView(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	fields, ok := h.readIssueViewFields(w, r, "name", "layout", "filters", "shared")
	if !ok {
		return
	}
	in := service.UpdateIssueViewInput{Filters: fields["filters"]}
	for field, target := range map[string]**string{"name": &in.Name, "layout": &in.Layout} {
		if raw, sent := fields[field]; sent {
			if *target, ok = readIssueValue[string](w, field, raw); !ok {
				return
			}
		}
	}
	if raw, sent := fields["shared"]; sent {
		if in.Shared, ok = readIssueValue[bool](w, "shared", raw); !ok {
			return
		}
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	view, err := h.issueViews.Update(r.Context(), workspace.ID, member.UserID, id, in)
	if err != nil {
		h.writeIssueViewError(w, "update issue view", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueViewResponse(view, member.UserID))
}

func (h *Handler) deleteIssueView(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceID(w, r, "id")
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.issueViews.Delete(r.Context(), workspace.ID, member.UserID, id); err != nil {
		h.writeIssueViewError(w, "delete issue view", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeIssueViewError(w http.ResponseWriter, action string, err error) {
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case errors.Is(err, service.ErrIssueViewNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrIssueViewForbidden), errors.Is(err, service.ErrNotMember):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, service.ErrIssueViewNameTaken):
		httpresponse.Error(w, http.StatusConflict, "issue_view_name_taken", err.Error(), "name")
	case errors.Is(err, service.ErrIssueViewLimit):
		writeError(w, http.StatusConflict, "issue_view_limit", err.Error())
	default:
		h.internalError(w, action, err)
	}
}
