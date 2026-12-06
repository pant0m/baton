package handler

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) listProjectFolders(w http.ResponseWriter, r *http.Request) {
	workspace, _, _ := middleware.WorkspaceFrom(r.Context())
	folders, err := h.projects.ListFolders(r.Context(), workspace.ID)
	if err != nil {
		h.writeProjectError(w, "list project folders", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Folders []service.ProjectFolder `json:"folders"`
	}{Folders: folders})
}

func (h *Handler) createProjectFolder(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Name     string          `json:"name"`
		Position json.RawMessage `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &payload, 16<<10) {
		return
	}
	in := service.CreateProjectFolderInput{Name: payload.Name}
	if payload.Position != nil {
		var pos int32
		if err := json.Unmarshal(payload.Position, &pos); err != nil || pos < 0 {
			writeValidationError(w, "position", "position must be a non-negative integer")
			return
		}
		in.Position = &pos
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	created, err := h.projects.CreateFolder(r.Context(), workspace.ID, originator, role, in)
	if err != nil {
		h.writeProjectError(w, "create project folder", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (h *Handler) updateProjectFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectFolderNotFound)
	if !ok {
		return
	}
	var payload struct {
		Name     *string         `json:"name"`
		Position json.RawMessage `json:"position"`
	}
	if !h.readCollaborationJSON(w, r, &payload, 16<<10) {
		return
	}
	in := service.UpdateProjectFolderInput{Name: payload.Name}
	if payload.Position != nil {
		var pos int32
		if err := json.Unmarshal(payload.Position, &pos); err != nil || pos < 0 {
			writeValidationError(w, "position", "position must be a non-negative integer")
			return
		}
		in.Position = &pos
	}
	workspace, member, _ := middleware.WorkspaceFrom(r.Context())
	originator, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	_, role := actorUserAndRole(r.Context(), member)
	updated, err := h.projects.UpdateFolder(r.Context(), workspace.ID, id, originator, role, in)
	if err != nil {
		h.writeProjectError(w, "update project folder", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) deleteProjectFolder(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrProjectFolderNotFound)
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
	if err := h.projects.DeleteFolder(r.Context(), workspace.ID, id, originator, role); err != nil {
		h.writeProjectError(w, "delete project folder", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reorderProjectFolders(w http.ResponseWriter, r *http.Request) {
	var input struct {
		FolderIDs []uuid.UUID `json:"folder_ids"`
	}
	if !h.readJSON(w, r, &input, func() { writeValidationError(w, "folder_ids", "expected an array of folder UUIDs") }) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	_, role := actorUserAndRole(r.Context(), member)
	if err := h.projects.ReorderFolders(r.Context(), ws.ID, role, input.FolderIDs); err != nil {
		h.writeProjectError(w, "reorder project folders", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
