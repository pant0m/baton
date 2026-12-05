package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type projectPerson struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type projectListItem struct {
	ID          uuid.UUID               `json:"id"`
	Name        string                  `json:"name"`
	Icon        string                  `json:"icon"`
	Status      string                  `json:"status"`
	Priority    string                  `json:"priority"`
	Visibility  string                  `json:"visibility"`
	MemberCount int64                   `json:"member_count"`
	Lead        *projectPerson          `json:"lead"`
	StartDate   *string                 `json:"start_date"`
	TargetDate  *string                 `json:"target_date"`
	WorkflowID  uuid.UUID               `json:"workflow_id"`
	FolderID    *uuid.UUID              `json:"folder_id"`
	Creator     projectPerson           `json:"creator"`
	CreatedAt   time.Time               `json:"created_at"`
	UpdatedAt   time.Time               `json:"updated_at"`
	ArchivedAt  *time.Time              `json:"archived_at"`
	ArchivedBy  *uuid.UUID              `json:"archived_by"`
	Progress    projectProgressResponse `json:"progress"`
}

type projectArchiveResponse struct {
	projectResponse
	PausedAutopilotIDs []uuid.UUID `json:"paused_autopilot_ids"`
}

type projectResponse struct {
	projectListItem
	Description string `json:"description"`
}

type projectProgressResponse struct {
	Done      int64 `json:"done"`
	Total     int64 `json:"total"`
	Cancelled int64 `json:"cancelled"`
	Percent   int64 `json:"percent"`
}

type projectResourceResponse struct {
	ID                 uuid.UUID       `json:"id"`
	ProjectID          uuid.UUID       `json:"project_id"`
	Kind               string          `json:"kind"`
	Ref                json.RawMessage `json:"ref"`
	Label              string          `json:"label"`
	Position           int32           `json:"position"`
	VerificationPolicy json.RawMessage `json:"verification_policy"`
	CreatedBy          uuid.UUID       `json:"created_by"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

func toProjectResponse(row service.Project) projectResponse {
	item := toProjectListItem(service.ProjectListItem{
		ListProjectsRow: db.ListProjectsRow{
			ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, Icon: row.Icon,
			Status: row.Status, Priority: row.Priority, Visibility: row.Visibility, LeadType: row.LeadType, LeadID: row.LeadID,
			StartDate: row.StartDate, TargetDate: row.TargetDate, WorkflowID: row.WorkflowID, FolderID: row.FolderID,
			CreatorType: row.CreatorType, CreatorID: row.CreatorID, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			ArchivedAt: row.ArchivedAt, ArchivedBy: row.ArchivedBy,
			MemberCount: row.MemberCount,
		},
		Progress: row.Progress,
	})
	return projectResponse{projectListItem: item, Description: row.Description}
}

func toProjectListItem(row service.ProjectListItem) projectListItem {
	visibility := row.Visibility
	if visibility == "" {
		visibility = service.ProjectVisibilityWorkspace
	}
	out := projectListItem{
		ID: row.ID, Name: row.Name, Icon: row.Icon, Status: row.Status, Priority: row.Priority,
		Visibility: visibility, MemberCount: row.MemberCount,
		StartDate: projectDateString(row.StartDate), TargetDate: projectDateString(row.TargetDate),
		WorkflowID: row.WorkflowID,
		FolderID:   pgconv.PtrUUID(row.FolderID),
		Progress:   projectProgressResponse(row.Progress),
		Creator:    projectPerson{Type: row.CreatorType, ID: row.CreatorID}, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		ArchivedAt: pgconv.PtrTimestamptz(row.ArchivedAt), ArchivedBy: pgconv.PtrUUID(row.ArchivedBy),
	}
	if row.LeadType.Valid && row.LeadID.Valid {
		out.Lead = &projectPerson{Type: row.LeadType.String, ID: row.LeadID.Bytes}
	}
	return out
}

func projectDateString(date pgtype.Date) *string {
	if !date.Valid {
		return nil
	}
	return new(date.Time.Format(time.DateOnly))
}

func toProjectResourceResponse(row db.ProjectResource) projectResourceResponse {
	policy := row.VerificationPolicy
	if len(policy) == 0 {
		policy = json.RawMessage("{}")
	}
	return projectResourceResponse{
		ID: row.ID, ProjectID: row.ProjectID, Kind: row.Kind, Ref: row.Ref, Label: row.Label,
		Position: row.Position, VerificationPolicy: policy, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func (h *Handler) readProjectInput(w http.ResponseWriter, r *http.Request, allowWorkflowID bool) (service.ProjectInput, bool) {
	var payload struct {
		Name        *string         `json:"name"`
		Icon        *string         `json:"icon"`
		Description *string         `json:"description"`
		Status      *string         `json:"status"`
		Priority    *string         `json:"priority"`
		Visibility  *string         `json:"visibility"`
		Lead        json.RawMessage `json:"lead"`
		StartDate   json.RawMessage `json:"start_date"`
		TargetDate  json.RawMessage `json:"target_date"`
		WorkflowID  json.RawMessage `json:"workflow_id"`
		FolderID    json.RawMessage `json:"folder_id"`
	}
	// Allow the 100,000-character description even when every rune is JSON escaped.
	if !h.decodeJSONLimit(w, r, &payload, 2<<20, func(err error) {
		writeProjectJSONError(w, err, "", "expected a JSON object with project fields")
	}) {
		return service.ProjectInput{}, false
	}
	var workflowID *uuid.UUID
	if payload.WorkflowID != nil {
		if !allowWorkflowID {
			writeValidationError(w, "workflow_id", "use the project workflow endpoint to change the workflow")
			return service.ProjectInput{}, false
		}
		if err := json.Unmarshal(payload.WorkflowID, &workflowID); err != nil || (workflowID != nil && *workflowID == uuid.Nil) {
			writeValidationError(w, "workflow_id", "workflow_id must be a UUID or null")
			return service.ProjectInput{}, false
		}
	}
	var folderID *uuid.UUID
	setFolder := payload.FolderID != nil
	if setFolder {
		if string(payload.FolderID) != "null" {
			var parsed uuid.UUID
			if err := json.Unmarshal(payload.FolderID, &parsed); err != nil || parsed == uuid.Nil {
				writeValidationError(w, "folder_id", "folder_id must be a UUID or null")
				return service.ProjectInput{}, false
			}
			folderID = &parsed
		}
	}
	in := service.ProjectInput{
		Name: payload.Name, Icon: payload.Icon, Description: payload.Description, Status: payload.Status, Priority: payload.Priority,
		Visibility: payload.Visibility,
		SetLead:    payload.Lead != nil,
		WorkflowID: workflowID,
		FolderID:   folderID,
		SetFolder:  setFolder,
	}
	if in.SetLead {
		var lead *projectPerson
		if err := json.Unmarshal(payload.Lead, &lead); err != nil {
			writeProjectJSONError(w, err, "lead", "expected a lead type and user ID, or null")
			return service.ProjectInput{}, false
		}
		if lead != nil {
			in.Lead = &service.ProjectLead{Type: lead.Type, ID: lead.ID}
		}
	}
	var ok bool
	in.StartDate, ok = readProjectDate(w, "start_date", payload.StartDate)
	if !ok {
		return service.ProjectInput{}, false
	}
	in.TargetDate, ok = readProjectDate(w, "target_date", payload.TargetDate)
	return in, ok
}

func writeProjectJSONError(w http.ResponseWriter, err error, field, message string) {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		if field == "" {
			field, _, _ = strings.Cut(typeErr.Field, ".")
		}
		message = "invalid JSON type for " + field
	}
	writeValidationError(w, field, message)
}

func readProjectDate(w http.ResponseWriter, field string, raw json.RawMessage) (*pgtype.Date, bool) {
	if raw == nil {
		return nil, true
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err == nil {
		if value == nil {
			return &pgtype.Date{}, true
		}
		parsed, err := time.Parse(time.DateOnly, *value)
		if err == nil && parsed.Year() > 0 && parsed.Format(time.DateOnly) == *value {
			return &pgtype.Date{Time: parsed, Valid: true}, true
		}
	}
	writeValidationError(w, field, "expected a YYYY-MM-DD date or null")
	return nil, false
}

func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.projects.List(r.Context(), workspace.ID)
	if err != nil {
		h.writeProjectError(w, "list projects", err)
		return
	}
	out := make([]projectListItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, toProjectListItem(row))
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, map[string][]projectListItem{"projects": out})
}

func (h *Handler) getProject(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	project, err := h.projects.Get(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeProjectError(w, "get project", err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(project))
}

func (h *Handler) getProjectProgress(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	trend, err := h.projects.Progress(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeProjectError(w, "get project progress", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, trend)
}

type projectActivityResponse struct {
	ID              uuid.UUID       `json:"id"`
	IssueID         *uuid.UUID      `json:"issue_id"`
	Actor           projectPerson   `json:"actor"`
	Action          string          `json:"action"`
	Details         json.RawMessage `json:"details"`
	CreatedAt       time.Time       `json:"created_at"`
	IssueIdentifier string          `json:"issue_identifier"`
	IssueTitle      string          `json:"issue_title"`
}

func (h *Handler) listProjectActivities(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.issues.ProjectActivities(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeProjectError(w, "list project activities", err)
		return
	}
	out := make([]projectActivityResponse, 0, len(rows))
	for _, row := range rows {
		var issueID *uuid.UUID
		if !row.ProjectLevel {
			iid := row.IssueID
			issueID = &iid
		}
		details := json.RawMessage(row.Details)
		if len(details) == 0 {
			details = json.RawMessage("{}")
		}
		out = append(out, projectActivityResponse{
			ID:              row.PublicID,
			IssueID:         issueID,
			Actor:           projectPerson{Type: row.ActorType, ID: row.ActorID},
			Action:          row.Action,
			Details:         details,
			CreatedAt:       row.CreatedAt,
			IssueIdentifier: row.IssueIdentifier,
			IssueTitle:      row.IssueTitle,
		})
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Activities []projectActivityResponse `json:"activities"`
	}{Activities: out})
}

func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readProjectInput(w, r, true)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	actorUserID, _ := actorUserAndRole(r.Context(), member)
	project, err := h.projects.Create(r.Context(), workspace.ID, actorUserID, in)
	if err != nil {
		h.writeProjectError(w, "create project", err)
		return
	}
	writeJSON(w, http.StatusCreated, toProjectResponse(project))
}

func (h *Handler) updateProject(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	in, ok := h.readProjectInput(w, r, false)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	actorUserID, role := actorUserAndRole(r.Context(), member)
	project, err := h.projects.Update(r.Context(), workspace.ID, id, actorUserID, role, in)
	if err != nil {
		h.writeProjectError(w, "update project", err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(project))
}

func (h *Handler) archiveProject(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	result, err := h.projects.Archive(r.Context(), workspace.ID, id, originator, role)
	if err != nil {
		h.writeProjectError(w, "archive project", err)
		return
	}
	writeJSON(w, http.StatusOK, projectArchiveResponse{
		projectResponse:    toProjectResponse(result.Project),
		PausedAutopilotIDs: result.PausedAutopilotIDs,
	})
}

func (h *Handler) restoreProject(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	project, err := h.projects.Restore(r.Context(), workspace.ID, id, originator, role)
	if err != nil {
		h.writeProjectError(w, "restore project", err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(project))
}

func (h *Handler) getProjectSubscription(w http.ResponseWriter, r *http.Request) {
	h.handleProjectSubscription(w, r, nil)
}

func (h *Handler) subscribeProject(w http.ResponseWriter, r *http.Request) {
	subscribed := true
	h.handleProjectSubscription(w, r, &subscribed)
}

func (h *Handler) unsubscribeProject(w http.ResponseWriter, r *http.Request) {
	subscribed := false
	h.handleProjectSubscription(w, r, &subscribed)
}

func (h *Handler) handleProjectSubscription(w http.ResponseWriter, r *http.Request, set *bool) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.projects.Subscription(r.Context(), workspace.ID, id, member.UserID, set)
	if err != nil {
		h.writeProjectError(w, "project subscription", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) previewProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	var target *uuid.UUID
	if raw := r.URL.Query().Get("workflow_id"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			h.writeWorkflowError(w, "preview project workflow", service.ErrWorkflowNotFound)
			return
		}
		target = &parsed
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	missing, err := h.workflows.PreviewProjectWorkflow(r.Context(), workspace.ID, id, target)
	if err != nil {
		h.writeProjectError(w, "preview project workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Missing []statusUsage `json:"missing"`
	}{Missing: toStatusUsage(missing)})
}

func (h *Handler) switchProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	var input struct {
		WorkflowID json.RawMessage `json:"workflow_id"`
		Remap      json.RawMessage `json:"remap"`
	}
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "", "expected a JSON object with a workflow_id")
	}) {
		return
	}
	var target *uuid.UUID
	if err := json.Unmarshal(input.WorkflowID, &target); err != nil {
		writeValidationError(w, "workflow_id", "workflow_id must be a UUID or null")
		return
	}
	remap, ok := readWorkflowRemap(w, input.Remap)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	_, role := actorUserAndRole(r.Context(), member)
	result, err := h.workflows.SwitchProjectWorkflow(r.Context(), workspace.ID, id, role, target, remap)
	if err != nil {
		h.writeProjectError(w, "switch project workflow", err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResponse(result.Project))
}

func (h *Handler) deleteProject(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	var acknowledgement *service.ProjectContents
	query := r.URL.Query()
	tasks, taskErr := strconv.ParseInt(query.Get("acknowledge_public_tasks"), 10, 64)
	docs, docErr := strconv.ParseInt(query.Get("acknowledge_public_docs"), 10, 64)
	if taskErr == nil && docErr == nil {
		acknowledgement = &service.ProjectContents{Tasks: tasks, Docs: docs}
	}
	if err := h.projects.Delete(r.Context(), workspace.ID, id, member.UserID, member.Role, acknowledgement); err != nil {
		var contents service.ProjectContents
		if errors.As(err, &contents) {
			writeErrorWithDetails(w, http.StatusConflict, "project_visibility_ack_required", contents.Error(), contents)
			return
		}
		h.writeProjectError(w, "delete project", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type workspaceRepositoryResponse struct {
	ID          uuid.UUID       `json:"id"`
	ProjectID   uuid.UUID       `json:"project_id"`
	ProjectName string          `json:"project_name"`
	ProjectIcon string          `json:"project_icon"`
	Kind        string          `json:"kind"`
	Label       string          `json:"label"`
	Ref         json.RawMessage `json:"ref"`
	CreatedAt   time.Time       `json:"created_at"`
}

func (h *Handler) listWorkspaceRepositories(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.projects.ListWorkspaceRepositories(r.Context(), workspace.ID)
	if err != nil {
		h.writeProjectError(w, "list workspace repositories", err)
		return
	}
	out := make([]workspaceRepositoryResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, workspaceRepositoryResponse{
			ID:          row.ID,
			ProjectID:   row.ProjectID,
			ProjectName: row.ProjectName,
			ProjectIcon: row.ProjectIcon,
			Kind:        row.Kind,
			Label:       row.Label,
			Ref:         row.Ref,
			CreatedAt:   row.CreatedAt,
		})
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, struct {
		Repositories []workspaceRepositoryResponse `json:"repositories"`
	}{Repositories: out})
}

func (h *Handler) listProjectResources(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	rows, truncated, err := h.projects.ListResources(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeProjectError(w, "list project resources", err)
		return
	}
	out := make([]projectResourceResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, toProjectResourceResponse(row))
	}
	writeTruncatedJSON(w, http.StatusOK, truncated, map[string][]projectResourceResponse{"resources": out})
}

func (h *Handler) addProjectResource(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	var in service.AddProjectResourceInput
	if !h.decodeJSONLimit(w, r, &in, 64<<10, func(err error) {
		writeProjectJSONError(w, err, "", "expected a JSON object with a resource kind and reference")
	}) {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	actorUserID, _ := actorUserAndRole(r.Context(), member)
	row, err := h.projects.AddResource(r.Context(), workspace.ID, id, actorUserID, in)
	if err != nil {
		h.writeProjectError(w, "add project resource", err)
		return
	}
	writeJSON(w, http.StatusCreated, toProjectResourceResponse(row))
}

func (h *Handler) updateProjectResource(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	rid, ok := readResourceIDWith(w, r, "rid", service.ErrProjectResourceNotFound)
	if !ok {
		return
	}
	var payload struct {
		service.UpdateProjectResourceInput
		Position           json.RawMessage `json:"position"`
		VerificationPolicy json.RawMessage `json:"verification_policy"`
	}
	if !h.decodeJSONLimit(w, r, &payload, 64<<10, func(err error) {
		writeProjectJSONError(w, err, "", "expected a JSON object with resource fields")
	}) {
		return
	}
	in := payload.UpdateProjectResourceInput
	if payload.Position != nil {
		if err := json.Unmarshal(payload.Position, &in.Position); err != nil || in.Position == nil {
			writeValidationError(w, "position", "position must be a non-negative integer")
			return
		}
	}
	if payload.VerificationPolicy != nil {
		in.SetVerificationPolicy = true
		if string(payload.VerificationPolicy) != "null" {
			if err := json.Unmarshal(payload.VerificationPolicy, &in.VerificationPolicy); err != nil {
				writeValidationError(w, "verification_policy", "invalid verification policy JSON")
				return
			}
		} else {
			in.VerificationPolicy = nil
		}
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	row, err := h.projects.UpdateResource(r.Context(), workspace.ID, id, rid, in)
	if err != nil {
		h.writeProjectError(w, "update project resource", err)
		return
	}
	writeJSON(w, http.StatusOK, toProjectResourceResponse(row))
}

func (h *Handler) removeProjectResource(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	rid, ok := readResourceIDWith(w, r, "rid", service.ErrProjectResourceNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.projects.RemoveResource(r.Context(), workspace.ID, id, rid); err != nil {
		h.writeProjectError(w, "remove project resource", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listProjectMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	members, err := h.projects.ListMembers(r.Context(), workspace.ID, id)
	if err != nil {
		h.writeProjectError(w, "list project members", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Members []service.ProjectMemberView `json:"members"`
	}{Members: members})
}

func (h *Handler) addProjectMember(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	var in service.AddProjectMemberInput
	if !h.readCollaborationJSON(w, r, &in, 8<<10) {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	added, err := h.projects.AddMember(r.Context(), workspace.ID, id, member.UserID, member.Role, in)
	if err != nil {
		h.writeProjectError(w, "add project member", err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Member service.ProjectMemberView `json:"member"`
	}{Member: added})
}

func (h *Handler) removeProjectMember(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectNotFound)
	if !ok {
		return
	}
	userID, ok := readResourceIDWith(w, r, "user_id", service.ErrProjectMemberNotFound)
	if !ok {
		return
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.projects.RemoveMember(r.Context(), workspace.ID, id, userID, member.UserID, member.Role); err != nil {
		h.writeProjectError(w, "remove project member", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) writeProjectError(w http.ResponseWriter, action string, err error) {
	if errors.Is(err, service.ErrDockerSandboxUnsupported) {
		writeValidationError(w, "mode", err.Error())
		return
	}
	var inUse service.ErrStepsInUse
	if errors.Is(err, service.ErrWorkflowNotFound) || errors.As(err, &inUse) {
		h.writeWorkflowError(w, action, err)
		return
	}
	h.writeServiceError(w, action, err,
		notFoundError(service.ErrProjectNotFound),
		notFoundError(service.ErrProjectMemberNotFound),
		conflictError(service.ErrProjectLeadActive, "project_lead_active"),
		notFoundError(service.ErrProjectResourceNotFound),
		notFoundError(service.ErrProjectFolderNotFound),
		forbiddenError(service.ErrProjectForbidden),
		forbiddenError(service.ErrProjectFolderForbidden),
		forbiddenError(service.ErrProjectArchiveForbidden),
		forbiddenError(service.ErrProjectDeleteForbidden),
		forbiddenError(service.ErrProjectLeadForbidden),
		forbiddenError(service.ErrProjectWorkflowForbidden),
		conflictError(service.ErrProjectArchived, "project_archived"),
		serviceError{service.ErrNotSupportedYet, http.StatusBadRequest, "not_supported_yet", "agent and squad project leads are not supported yet"},
		serviceError{service.ErrDuplicateResource, http.StatusConflict, "duplicate_resource", service.ErrDuplicateResource.Error()},
		serviceError{service.ErrWorktreeUnsupported, http.StatusUnprocessableEntity, "runtime_worktree_unsupported", service.ErrWorktreeUnsupported.Error()},
	)
}
