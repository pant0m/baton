package handler

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type issuePropertyResponse struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Kind        string     `json:"kind"`
	Options     []string   `json:"options"`
	Position    int32      `json:"position"`
	ArchivedAt  *time.Time `json:"archived_at"`
	CreatedBy   uuid.UUID  `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func toIssuePropertyResponse(property service.IssueProperty) issuePropertyResponse {
	return issuePropertyResponse(property)
}

func toIssuePropertyResponses(properties []service.IssueProperty) []issuePropertyResponse {
	out := make([]issuePropertyResponse, 0, len(properties))
	for _, property := range properties {
		out = append(out, toIssuePropertyResponse(property))
	}
	return out
}

type issuePropertyList struct {
	IssueProperties []issuePropertyResponse `json:"issue_properties"`
}

func (h *Handler) listIssueProperties(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	properties, truncated, err := h.issueProperties.List(r.Context(), ws.ID)
	if err != nil {
		h.internalError(w, "list issue properties", err)
		return
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, issuePropertyList{toIssuePropertyResponses(properties)})
}

// readIssuePropertyInput reads the definition fields. Up to 200 options of 100
// characters each must fit, so the body limit is larger than the default.
func (h *Handler) readIssuePropertyInput(w http.ResponseWriter, r *http.Request) (service.IssuePropertyInput, bool) {
	var input struct {
		Name        *string   `json:"name"`
		Description *string   `json:"description"`
		Kind        *string   `json:"kind"`
		Options     *[]string `json:"options"`
	}
	if !h.readCollaborationJSON(w, r, &input, 128<<10) {
		return service.IssuePropertyInput{}, false
	}
	return service.IssuePropertyInput{Name: input.Name, Description: input.Description, Kind: input.Kind, Options: input.Options}, true
}

func (h *Handler) createIssueProperty(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readIssuePropertyInput(w, r)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "create issue property", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	property, err := h.issueProperties.Create(r.Context(), ws.ID, actor, in)
	if err != nil {
		h.writeIssuePropertyError(w, "create issue property", err)
		return
	}
	writeJSON(w, http.StatusCreated, toIssuePropertyResponse(property))
}

func (h *Handler) updateIssueProperty(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrIssuePropertyNotFound)
	if !ok {
		return
	}
	in, ok := h.readIssuePropertyInput(w, r)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "update issue property", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	property, err := h.issueProperties.Update(r.Context(), ws.ID, actor, id, in)
	if err != nil {
		h.writeIssuePropertyError(w, "update issue property", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssuePropertyResponse(property))
}

func (h *Handler) reorderIssueProperties(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "reorder issue properties", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	properties, err := h.issueProperties.Reorder(r.Context(), ws.ID, actor, input.IDs)
	if err != nil {
		h.writeIssuePropertyError(w, "reorder issue properties", err)
		return
	}
	writeJSON(w, http.StatusOK, issuePropertyList{toIssuePropertyResponses(properties)})
}

func (h *Handler) archiveIssueProperty(w http.ResponseWriter, r *http.Request) {
	h.setIssuePropertyArchived(w, r, true)
}

func (h *Handler) restoreIssueProperty(w http.ResponseWriter, r *http.Request) {
	h.setIssuePropertyArchived(w, r, false)
}

func (h *Handler) setIssuePropertyArchived(w http.ResponseWriter, r *http.Request, archive bool) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrIssuePropertyNotFound)
	if !ok {
		return
	}
	actor, err := service.ActorFromContext(r.Context())
	if err != nil {
		h.internalError(w, "archive issue property", err)
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	change := h.issueProperties.Restore
	if archive {
		change = h.issueProperties.Archive
	}
	property, err := change(r.Context(), ws.ID, actor, id)
	if err != nil {
		h.writeIssuePropertyError(w, "archive issue property", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssuePropertyResponse(property))
}

// setIssuePropertyValue answers with the updated issue. A JSON null clears the value.
func (h *Handler) setIssuePropertyValue(w http.ResponseWriter, r *http.Request) {
	propertyID, ok := readResourceIDWith(w, r, "property_id", service.ErrIssuePropertyNotFound)
	if !ok {
		return
	}
	var input struct {
		Value json.RawMessage `json:"value"`
	}
	if !h.readCollaborationJSON(w, r, &input, 64<<10) {
		return
	}
	if len(input.Value) == 0 {
		writeValidationError(w, "value", "value is required; send null to clear it")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	issue, err := h.issues.SetPropertyValue(r.Context(), ws.ID, chi.URLParam(r, "issue"), propertyID, input.Value)
	if err != nil {
		h.writeIssuePropertyError(w, "set issue property value", err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDetailResponse(issue))
}

func (h *Handler) writeIssuePropertyError(w http.ResponseWriter, action string, err error) {
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrIssuePropertyNotFound),
		notFoundError(service.ErrIssueNotFound),
		notFoundError(service.ErrWorkspaceNotFound),
		conflictError(service.ErrIssuePropertyNameTaken, "issue_property_name_taken"),
		conflictError(service.ErrIssuePropertyLimit, "issue_property_limit"),
		forbiddenError(service.ErrRunForbidden),
	)
}

// propertyValuesResponse decodes the stored values for a response; a row always holds a JSON object.
func propertyValuesResponse(raw []byte) map[string]any {
	values := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &values)
	}
	return values
}
