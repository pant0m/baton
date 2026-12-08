package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
)

type sessionResponse struct {
	ID         uuid.UUID `json:"id"`
	AuthMethod string    `json:"auth_method"`
	UserAgent  string    `json:"user_agent"`
	IPAddress  string    `json:"ip_address"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

func (h *Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	currentID, _ := middleware.SessionIDFrom(r.Context())
	rows, err := h.account.ListSessions(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "list sessions", err)
		return
	}
	out := make([]sessionResponse, 0, len(rows))
	for _, row := range rows {
		out = append(out, sessionResponse{
			ID:         row.ID,
			AuthMethod: row.AuthMethod,
			UserAgent:  row.UserAgent,
			IPAddress:  row.IpAddress,
			CreatedAt:  row.CreatedAt,
			LastSeenAt: row.LastSeenAt,
			ExpiresAt:  row.ExpiresAt,
			Current:    currentID != uuid.Nil && row.ID == currentID,
		})
	}
	writeJSON(w, http.StatusOK, struct {
		Sessions []sessionResponse `json:"sessions"`
	}{Sessions: out})
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	id, ok := readValidatedID(w, r, "id", "id must be a UUID")
	if !ok {
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	err := h.account.RevokeSession(r.Context(), user.ID, id)
	switch {
	case errors.Is(err, service.ErrSessionNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		h.internalError(w, "revoke session", err)
	default:
		if currentID, ok := middleware.SessionIDFrom(r.Context()); ok && currentID == id {
			now := h.deps.Now()
			middleware.SetAuthCookie(w, h.deps.Config, middleware.SessionCookieName, "", now)
			middleware.SetAuthCookie(w, h.deps.Config, middleware.CSRFCookieName, "", now)
		}
		h.deps.Realtime.DisconnectUser(user.ID)
		h.closeLiveSocketsForUser(user.ID, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) revokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	currentID, _ := middleware.SessionIDFrom(r.Context())
	revoked, err := h.account.RevokeOtherSessions(r.Context(), user.ID, currentID)
	if err != nil {
		h.internalError(w, "revoke other sessions", err)
		return
	}
	if revoked > 0 {
		h.closeOtherLiveSocketsForUser(user.ID, currentID)
	}
	writeJSON(w, http.StatusOK, struct {
		Revoked int `json:"revoked"`
	}{Revoked: revoked})
}
