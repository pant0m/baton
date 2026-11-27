package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type tokenResponse struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	ExpiresAt *time.Time `json:"expires_at"`
	CreatedAt time.Time  `json:"created_at"`
}

type createTokenResponse struct {
	tokenResponse
	Token string `json:"token"`
}

type listTokenResponse struct {
	tokenResponse
	LastUsedAt *time.Time `json:"last_used_at"`
}

func tokenTimestamp(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	return &ts.Time
}

func toTokenResponse(token db.AccessToken) tokenResponse {
	return tokenResponse{
		ID: token.ID, Name: token.Name, Prefix: token.TokenPrefix,
		ExpiresAt: tokenTimestamp(token.ExpiresAt), CreatedAt: token.CreatedAt,
	}
}

func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name          string          `json:"name"`
		ExpiresInDays json.RawMessage `json:"expires_in_days"`
	}
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "name", "expected a JSON object with a name")
	}) {
		return
	}

	defaultDays := service.DefaultAccessTokenExpiryDays
	days := &defaultDays
	if len(input.ExpiresInDays) > 0 && json.Unmarshal(input.ExpiresInDays, &days) != nil {
		writeValidationError(w, "expires_in_days", "expires_in_days must be 30, 90, 365, or null")
		return
	}

	user, _ := middleware.UserFrom(r.Context())
	token, plain, err := h.tokens.Create(r.Context(), user.ID, input.Name, days)
	var validation service.ErrValidation
	switch {
	case errors.As(err, &validation):
		writeValidationError(w, validation.Field, validation.Message)
	case err != nil:
		h.internalError(w, "create access token", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, createTokenResponse{tokenResponse: toTokenResponse(token), Token: plain})
	}
}

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	tokens, err := h.tokens.List(r.Context(), user.ID)
	if err != nil {
		h.internalError(w, "list access tokens", err)
		return
	}
	response := struct {
		Tokens []listTokenResponse `json:"tokens"`
	}{Tokens: make([]listTokenResponse, 0, len(tokens))}
	for _, token := range tokens {
		response.Tokens = append(response.Tokens, listTokenResponse{
			tokenResponse: toTokenResponse(token),
			LastUsedAt:    tokenTimestamp(token.LastUsedAt),
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeValidationError(w, "id", "id must be a UUID")
		return
	}
	user, _ := middleware.UserFrom(r.Context())
	err = h.tokens.Revoke(r.Context(), user.ID, id)
	switch {
	case errors.Is(err, service.ErrAccessTokenNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		h.internalError(w, "revoke access token", err)
	default:
		h.deps.Realtime.DisconnectUser(user.ID)
		h.DaemonHub.DisconnectToken(user.ID, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) renewToken(w http.ResponseWriter, r *http.Request) {
	token, ok := middleware.AccessTokenFrom(r.Context())
	if !ok {
		writeValidationError(w, "token", "renewal requires access token authentication")
		return
	}
	expiry, err := h.tokens.Renew(r.Context(), token)
	if err != nil {
		h.internalError(w, "renew access token", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}{ExpiresAt: tokenTimestamp(expiry)})
}
