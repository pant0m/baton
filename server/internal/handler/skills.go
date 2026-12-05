package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

func (h *Handler) chiefSkillRoutes(actor chi.Router) {
	actor.With(requireUserOrChiefOfStaff).Get("/api/skills/{id}", h.getSkill)
	actor.With(requireUserOrChiefOfStaff).Get("/api/skills/{id}/revisions", h.listSkillRevisions)
	actor.With(requireUserOrChiefOfStaff).Get("/api/skills/{id}/revisions/{revision}", h.getSkillRevision)
	actor.With(requireUserOrChiefOfStaff, h.requireVisibleAgent).Get("/api/agents/{id}/skills", h.listAgentSkills)

	admin := actor.With(requireAdminOrChiefOfStaffAdmin)
	admin.Post("/api/skills", h.createSkill)
	admin.Patch("/api/skills/{id}", h.updateSkill)
	admin.Post("/api/skills/{id}/revisions/{revision}/rollback", h.rollbackSkill)
	admin.With(h.requireVisibleAgent).Put("/api/agents/{id}/skills/{skill_id}", h.bindSkill)
	admin.With(h.requireVisibleAgent).Delete("/api/agents/{id}/skills/{skill_id}", h.unbindSkill)
}

func (h *Handler) skillRoutes(_, writes chi.Router) {
	writes.Delete("/api/skills/{id}", h.deleteSkill)
	writes.Put("/api/skills/{id}/files", h.putSkillFile)
	writes.Delete("/api/skills/{id}/files", h.deleteSkillFile)
	writes.Post("/api/skills/import/upload", h.importSkillUpload)
	writes.Post("/api/skills/import/github", h.importSkillGitHub)
	writes.Post("/api/skills/{id}/refresh", h.refreshSkill)
}

func (h *Handler) writeSkillError(w http.ResponseWriter, action string, err error) {
	var conflict service.ErrSkillNameConflict
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "file_too_large", "skill request body exceeds the size limit")
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": "skill_name_conflict", "message": conflict.Error(), "existing_id": conflict.ExistingID,
		}})
	default:
		h.writeServiceError(w, action, err,
			conflictError(service.ErrSkillStaleRevision, "stale_revision"),
			conflictError(service.ErrSkillFileExists, "skill_file_exists"),
			notFoundError(service.ErrSkillNotFound),
			notFoundError(service.ErrSkillRevisionNotFound),
			notFoundError(service.ErrAgentNotFound),
			notFoundError(service.ErrSkillFileNotFound),
		)
	}
}

func (h *Handler) readSkillJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	var raw json.RawMessage
	if !h.decodeJSONLimit(w, r, &raw, limit, func(err error) {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			h.writeSkillError(w, "read skill request", err)
		} else {
			writeValidationError(w, "", "expected a skill request object")
		}
	}) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	// encoding/json replaces malformed UTF-8 and unpaired surrogates in strings.
	if len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || !pairedJSONSurrogates(raw) || decoder.Decode(dst) != nil {
		writeValidationError(w, "", "expected a valid UTF-8 skill request object")
		return false
	}
	return true
}

// raw has already passed the JSON syntax check and still contains its original escapes.
func pairedJSONSurrogates(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '"':
			inString = !inString
		case inString && raw[i] == '\\':
			i++
			if raw[i] != 'u' {
				continue
			}
			code, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			i += 4
			if code >= 0xDC00 && code <= 0xDFFF {
				return false
			}
			if code >= 0xD800 && code <= 0xDBFF {
				if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
					return false
				}
				low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
				if low < 0xDC00 || low > 0xDFFF {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

func (h *Handler) listSkills(w http.ResponseWriter, r *http.Request) {
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skills, err := h.skills.List(r.Context(), ws.ID)
	if err != nil {
		h.writeSkillError(w, "list skills", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Skills []service.SkillSummary `json:"skills"`
	}{Skills: skills})
}

func (h *Handler) getSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skill, err := h.skills.Get(r.Context(), ws.ID, id)
	if err != nil {
		h.writeSkillError(w, "get skill", err)
		return
	}
	writeJSON(w, http.StatusOK, skill)
}

func (h *Handler) createSkill(w http.ResponseWriter, r *http.Request) {
	var input service.SkillImportBundle
	if !h.readSkillJSON(w, r, &input, service.MaxSkillUploadBytes) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	userID, ok := originatorUserID(r.Context(), member)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	result, err := h.skills.ImportBundle(r.Context(), ws.ID, userID, input, "")
	if err != nil {
		h.writeSkillError(w, "create skill", err)
		return
	}
	writeJSON(w, http.StatusCreated, result.Skill)
}

func (h *Handler) updateSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	var patch service.SkillPatch
	if !h.readSkillJSON(w, r, &patch, service.MaxSkillUploadBytes) {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skill, err := h.skills.Update(r.Context(), ws.ID, id, patch)
	if err != nil {
		h.writeSkillError(w, "update skill", err)
		return
	}
	writeJSON(w, http.StatusOK, skill)
}

func (h *Handler) deleteSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.skills.DeleteSkill(r.Context(), ws.ID, id); err != nil {
		h.writeSkillError(w, "delete skill", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) putSkillFile(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	var input struct {
		RelPath    string  `json:"rel_path"`
		Content    *string `json:"content"`
		CreateOnly bool    `json:"create_only"`
	}
	if !h.readSkillJSON(w, r, &input, service.MaxSkillUploadBytes) {
		return
	}
	if input.Content == nil {
		writeValidationError(w, "content", "file content is required")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	file, err := h.skills.PutFile(r.Context(), ws.ID, id, service.UpsertSkillFileInput{
		SkillFileInput: service.SkillFileInput{RelPath: input.RelPath, Content: *input.Content}, CreateOnly: input.CreateOnly,
	})
	if err != nil {
		h.writeSkillError(w, "put skill file", err)
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (h *Handler) deleteSkillFile(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" && r.ContentLength != 0 {
		var input struct {
			RelPath string `json:"rel_path"`
		}
		if !h.readSkillJSON(w, r, &input, 64<<10) {
			return
		}
		path = input.RelPath
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.skills.DeleteFile(r.Context(), ws.ID, id, path); err != nil {
		h.writeSkillError(w, "delete skill file", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) importSkillUpload(w http.ResponseWriter, r *http.Request) {
	controller := http.NewResponseController(w)
	defer controller.SetReadDeadline(time.Time{})
	_ = controller.SetReadDeadline(time.Now().Add(h.deps.JSONReadTimeout))
	if r.ContentLength > service.MaxSkillUploadBytes {
		rejectJSONBody(w, r, controller)
		h.writeSkillError(w, "read skill upload", &http.MaxBytesError{Limit: service.MaxSkillUploadBytes})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, service.MaxSkillUploadBytes)
	bundle, policy, err := readSkillUpload(r)
	if err != nil {
		rejectJSONBody(w, r, controller)
		h.writeSkillError(w, "read skill upload", err)
		return
	}
	_ = controller.SetReadDeadline(time.Time{})
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.skills.ImportBundle(r.Context(), ws.ID, member.UserID, bundle, policy)
	if err != nil {
		h.writeSkillError(w, "import uploaded skill", err)
		return
	}
	writeSkillImport(w, result)
}

func readSkillUpload(r *http.Request) (service.SkillImportBundle, string, error) {
	invalid := service.ErrValidation{Field: "files", Message: "expected a ZIP archive or files with matching paths"}
	bundle, policy, err := parseSkillUploadForm(r, invalid)
	if err != nil {
		var limit *http.MaxBytesError
		var validation service.ErrValidation
		if !errors.As(err, &limit) && !errors.As(err, &validation) {
			err = invalid
		}
	}
	return bundle, policy, err
}

func parseSkillUploadForm(r *http.Request, invalid service.ErrValidation) (service.SkillImportBundle, string, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return service.SkillImportBundle{}, "", err
	}
	var archive []byte
	var files []service.SkillFileInput
	var paths []string
	fields := make(map[string]string, 3)
	remaining := int64(service.MaxSkillFileBytes + service.MaxSkillSupportingBytes)
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return service.SkillImportBundle{}, "", err
			}
			break
		}
		if err != nil {
			return service.SkillImportBundle{}, "", err
		}
		key := part.FormName()
		limit := int64(4096)
		switch key {
		case "archive":
			if archive != nil || len(files) != 0 || part.FileName() == "" {
				return service.SkillImportBundle{}, "", invalid
			}
			limit = service.MaxSkillUploadBytes
		case "files":
			if archive != nil || len(files) >= service.MaxSkillFiles+1 || part.FileName() == "" {
				return service.SkillImportBundle{}, "", invalid
			}
			limit = min(service.MaxSkillFileBytes, remaining)
		case "paths":
			if len(paths) >= service.MaxSkillFiles+1 || part.FileName() != "" {
				return service.SkillImportBundle{}, "", invalid
			}
		case "name", "description", "on_conflict":
			if _, duplicate := fields[key]; duplicate || part.FileName() != "" {
				return service.SkillImportBundle{}, "", invalid
			}
		default:
			return service.SkillImportBundle{}, "", invalid
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return service.SkillImportBundle{}, "", err
		}
		if int64(len(data)) > limit {
			return service.SkillImportBundle{}, "", service.ErrValidation{Field: key, Message: "skill upload part exceeds its size limit"}
		}
		switch key {
		case "archive":
			archive = data
		case "files":
			remaining -= int64(len(data))
			files = append(files, service.SkillFileInput{Content: string(data)})
		case "paths":
			paths = append(paths, string(data))
		default:
			fields[key] = string(data)
		}
	}
	var bundle service.SkillImportBundle
	if archive != nil {
		if len(paths) != 0 {
			return bundle, "", invalid
		}
		bundle, err = service.ParseSkillZIP(archive, fields["name"], fields["description"])
	} else {
		if len(paths) != len(files) {
			return bundle, "", invalid
		}
		for i := range files {
			files[i].RelPath = paths[i]
		}
		bundle, err = service.ParseSkillUpload(files, fields["name"], fields["description"])
	}
	return bundle, fields["on_conflict"], err
}

func (h *Handler) importSkillGitHub(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL        string `json:"url"`
		OnConflict string `json:"on_conflict"`
	}
	if !h.readSkillJSON(w, r, &input, 64<<10) {
		return
	}
	ws, member, _ := middleware.WorkspaceFrom(r.Context())
	result, err := h.skills.ImportFromGitHub(r.Context(), ws.ID, member.UserID, input.URL, input.OnConflict)
	if err != nil {
		h.writeSkillError(w, "import GitHub skill", err)
		return
	}
	writeSkillImport(w, result)
}

func writeSkillImport(w http.ResponseWriter, result service.ImportSkillResult) {
	status := http.StatusOK
	if result.Action == "created" {
		status = http.StatusCreated
	}
	writeJSON(w, status, result)
}

func (h *Handler) refreshSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skill, err := h.skills.RefreshFromGitHub(r.Context(), ws.ID, id)
	if err != nil {
		h.writeSkillError(w, "refresh skill", err)
		return
	}
	writeJSON(w, http.StatusOK, skill)
}

func (h *Handler) listSkillRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	list, err := h.skills.ListRevisions(r.Context(), ws.ID, id)
	if err != nil {
		h.writeSkillError(w, "list skill revisions", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *Handler) getSkillRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	revision, ok := readRevisionNumber(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	out, err := h.skills.Revision(r.Context(), ws.ID, id, revision)
	if err != nil {
		h.writeSkillError(w, "get skill revision", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) rollbackSkill(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	revision, ok := readRevisionNumber(w, r)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skill, err := h.skills.Rollback(r.Context(), ws.ID, id, revision)
	if err != nil {
		h.writeSkillError(w, "roll back skill", err)
		return
	}
	writeJSON(w, http.StatusOK, skill)
}

func (h *Handler) listAgentSkills(w http.ResponseWriter, r *http.Request) {
	id, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	skills, err := h.skills.ListAgentSkills(r.Context(), ws.ID, id)
	if err != nil {
		h.writeSkillError(w, "list agent skills", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Skills []service.AgentSkill `json:"skills"`
	}{Skills: skills})
}

func (h *Handler) bindSkill(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	skill, ok := readResourceIDWith(w, r, "skill_id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !h.readSkillJSON(w, r, &input, 64<<10) {
		return
	}
	if input.Enabled == nil {
		writeValidationError(w, "enabled", "enabled is required")
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	binding, err := h.skills.BindSkill(r.Context(), ws.ID, agent, skill, *input.Enabled)
	if err != nil {
		h.writeSkillError(w, "bind skill", err)
		return
	}
	writeJSON(w, http.StatusOK, binding)
}

func (h *Handler) unbindSkill(w http.ResponseWriter, r *http.Request) {
	agent, ok := readResourceIDWith(w, r, "id", service.ErrAgentNotFound)
	if !ok {
		return
	}
	skill, ok := readResourceIDWith(w, r, "skill_id", service.ErrSkillNotFound)
	if !ok {
		return
	}
	ws, _, _ := middleware.WorkspaceFrom(r.Context())
	if err := h.skills.UnbindSkill(r.Context(), ws.ID, agent, skill); err != nil {
		h.writeSkillError(w, "unbind skill", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
