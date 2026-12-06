package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type workspaceResponse struct {
	ID                   uuid.UUID `json:"id"`
	Name                 string    `json:"name"`
	Slug                 string    `json:"slug"`
	IssuePrefix          string    `json:"issue_prefix"`
	Role                 string    `json:"role"`
	AgentIssueCompletion string    `json:"agent_issue_completion"`
}

type meResponse struct {
	User       userResponse        `json:"user"`
	Workspaces []workspaceResponse `json:"workspaces"`
}

func (h *Handler) getMe(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	rows, err := h.account.ListWorkspacesForUser(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "list user workspaces", err)
		return
	}
	workspaces := make([]workspaceResponse, 0, len(rows))
	for _, row := range rows {
		workspaces = append(workspaces, workspaceResponse{
			ID:                   row.ID,
			Name:                 row.Name,
			Slug:                 row.Slug,
			IssuePrefix:          row.IssuePrefix,
			Role:                 row.Role,
			AgentIssueCompletion: service.NormalizeAgentIssueCompletion(row.AgentIssueCompletion),
		})
	}
	writeJSON(w, http.StatusOK, meResponse{User: toUserResponse(user), Workspaces: workspaces})
}

type invalidTimezoneTypeError struct{}

func (invalidTimezoneTypeError) Error() string {
	return "timezone must be a valid IANA timezone or null"
}

type optionalTimezone struct {
	Set   bool
	Value *string
}

func (o *optionalTimezone) UnmarshalJSON(raw []byte) error {
	o.Set = true
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return invalidTimezoneTypeError{}
	}
	o.Value = &s
	return nil
}

type updateMeRequest struct {
	Name                     *string          `json:"name"`
	AboutMe                  *string          `json:"about_me"`
	Avatar                   *string          `json:"avatar"`
	InterfaceLanguage        *string          `json:"interface_language"`
	InterfaceLanguageIfUnset bool             `json:"interface_language_if_unset"`
	Timezone                 optionalTimezone `json:"timezone"`
}

type updateMeResponse struct {
	User userResponse `json:"user"`
}

func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	var input updateMeRequest
	if !h.decodeJSONLimit(w, r, &input, 128<<10, func(err error) {
		var invalidType *json.UnmarshalTypeError
		if errors.As(err, &invalidType) && invalidType.Field == "interface_language" {
			writeValidationError(w, "interface_language", "interface_language must be en or zh-CN")
			return
		}
		var badTZ invalidTimezoneTypeError
		if errors.As(err, &badTZ) {
			writeValidationError(w, "timezone", badTZ.Error())
			return
		}
		writeValidationError(w, "name", "expected a JSON object with a name, about_me, avatar, interface_language, or timezone")
	}) {
		return
	}
	if input.InterfaceLanguageIfUnset && input.InterfaceLanguage == nil {
		writeValidationError(w, "interface_language", "interface_language is required for initialization")
		return
	}
	if input.Name == nil && input.AboutMe == nil && input.Avatar == nil && input.InterfaceLanguage == nil && !input.Timezone.Set {
		writeValidationError(w, "name", "expected a name, about_me, avatar, interface_language, or timezone")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	updated, err := h.account.UpdateProfile(r.Context(), user.ID, service.UpdateProfileInput{
		Name: input.Name, AboutMe: input.AboutMe, Avatar: input.Avatar,
		InterfaceLanguage: input.InterfaceLanguage, InterfaceLanguageIfUnset: input.InterfaceLanguageIfUnset,
		SetTimezone: input.Timezone.Set, Timezone: input.Timezone.Value,
	})
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case err != nil:
		h.internalError(w, "update user profile", err)
	default:
		writeJSON(w, http.StatusOK, updateMeResponse{User: toUserResponse(updated)})
	}
}

func (h *Handler) getNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	prefs, err := h.account.GetNotificationPreferences(r.Context(), user.ID)
	if err != nil {
		h.writeServiceError(w, "get notification preferences", err, notFoundError(service.ErrUserNotFound))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Preferences service.NotificationPreferences `json:"preferences"`
	}{Preferences: prefs})
}

func (h *Handler) updateNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateNotificationPreferencesInput
	if !h.readCollaborationJSON(w, r, &in, 64<<10) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	prefs, err := h.account.UpdateNotificationPreferences(r.Context(), user.ID, in)
	if err != nil {
		h.writeServiceError(w, "update notification preferences", err, notFoundError(service.ErrUserNotFound))
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Preferences service.NotificationPreferences `json:"preferences"`
	}{Preferences: prefs})
}
