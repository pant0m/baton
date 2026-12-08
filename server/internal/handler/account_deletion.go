package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/locale"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

// requireSignedInSession admits only a person signed in to the web or desktop
// app. Personal access tokens outlive the session that should confirm a
// deletion, and the protected routes already refuse run tokens.
func requireSignedInSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := middleware.SessionIDFrom(r.Context()); !ok {
			writeError(w, http.StatusForbidden, "forbidden", "deleting an account requires a signed-in session")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) getAccountDeletionPreflight(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	plan, err := h.account.AccountDeletionPreflight(r.Context(), user.ID)
	if err != nil {
		h.writeAccountDeletionError(w, "plan account deletion", err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

type accountDeletionCodeRequest struct {
	Email string `json:"email"`
}

func (h *Handler) sendAccountDeletionCode(w http.ResponseWriter, r *http.Request) {
	var input accountDeletionCodeRequest
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "email", "expected a JSON object with an email")
	}) {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	devCode, err := h.account.SendAccountDeletionCode(r.Context(), user.ID, input.Email,
		locale.FromAcceptLanguage(r.Header.Get("Accept-Language")))
	if err != nil {
		h.writeAccountDeletionError(w, "send account deletion code", err)
		return
	}
	writeJSON(w, http.StatusOK, sendCodeResponse{
		Sent: true, ExpiresIn: int(service.CodeTTL / time.Second), DevCode: devCode,
	})
}

type deleteAccountRequest struct {
	Email                string   `json:"email"`
	Code                 string   `json:"code"`
	WorkspaceIDsToDelete []string `json:"workspace_ids_to_delete"`
}

func (h *Handler) deleteAccount(w http.ResponseWriter, r *http.Request) {
	var input deleteAccountRequest
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "code", "expected a JSON object with email, code and workspace_ids_to_delete")
	}) {
		return
	}
	confirmed := make([]uuid.UUID, 0, len(input.WorkspaceIDsToDelete))
	for _, raw := range input.WorkspaceIDsToDelete {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			writeValidationError(w, "workspace_ids_to_delete", "workspace_ids_to_delete must list workspace IDs")
			return
		}
		confirmed = append(confirmed, id)
	}
	user, _ := middleware.UserFrom(r.Context())
	if err := h.account.DeleteAccount(r.Context(), user.ID, service.DeleteAccountInput{
		Email: input.Email, Code: input.Code, WorkspaceIDsToDelete: confirmed,
	}); err != nil {
		h.writeAccountDeletionError(w, "delete account", err)
		return
	}
	now := h.deps.Now()
	middleware.SetAuthCookie(w, h.deps.Config, middleware.SessionCookieName, "", now)
	middleware.SetAuthCookie(w, h.deps.Config, middleware.CSRFCookieName, "", now)
	writeJSON(w, http.StatusOK, struct {
		Deleted bool `json:"deleted"`
	}{Deleted: true})
	h.deps.Realtime.DisconnectUser(user.ID)
	h.closeLiveSocketsForUser(user.ID, uuid.Nil)
}

func (h *Handler) writeAccountDeletionError(w http.ResponseWriter, action string, err error) {
	var limited service.ErrRateLimited
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", strconv.FormatInt(int64(limited.RetryAfter/time.Second), 10))
		writeError(w, http.StatusTooManyRequests, "rate_limited", limited.Error())
		return
	}
	h.writeServiceError(w, action, err,
		conflictError(service.ErrAccountDeletionBlocked, "sole_owner"),
		conflictError(service.ErrAccountDeletionChanged, "account_deletion_changed"),
		serviceError{service.ErrUserNotFound, http.StatusUnauthorized, "unauthorized", "unauthorized"})
}
