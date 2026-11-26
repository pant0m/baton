package handler

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/auth"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

type userResponse struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
	Name  string    `json:"name"`
}

func toUserResponse(user db.User) userResponse {
	return userResponse{ID: user.ID, Email: user.Email, Name: user.Name}
}

type sendCodeRequest struct {
	Email string `json:"email"`
}

type sendCodeResponse struct {
	Sent      bool   `json:"sent"`
	ExpiresIn int    `json:"expires_in"`
	DevCode   string `json:"dev_code,omitempty"`
}

func (h *Handler) sendCode(w http.ResponseWriter, r *http.Request) {
	var input sendCodeRequest
	if !readJSON(w, r, &input) {
		writeValidationError(w, "email", "expected a JSON object with an email")
		return
	}
	devCode, err := h.account.SendCode(r.Context(), input.Email)
	if err != nil {
		var validation service.ErrValidation
		var limited service.ErrRateLimited
		switch {
		case errors.As(err, &validation):
			writeValidationError(w, validation.Field, validation.Message)
		case errors.Is(err, service.ErrSignupNotAllowed):
			writeError(w, http.StatusForbidden, "signup_not_allowed", err.Error())
		case errors.As(err, &limited):
			w.Header().Set("Retry-After", strconv.FormatInt(int64(limited.RetryAfter/time.Second), 10))
			writeError(w, http.StatusTooManyRequests, "rate_limited", limited.Error())
		default:
			h.internalError(w, "send verification code", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, sendCodeResponse{
		Sent: true, ExpiresIn: int(service.CodeTTL / time.Second), DevCode: devCode,
	})
}

type verifyCodeRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

type verifyCodeResponse struct {
	User  userResponse `json:"user"`
	IsNew bool         `json:"is_new"`
}

func (h *Handler) verifyCode(w http.ResponseWriter, r *http.Request) {
	var input verifyCodeRequest
	if !readJSON(w, r, &input) {
		writeError(w, http.StatusUnauthorized, "invalid_code", service.ErrInvalidCode.Error())
		return
	}
	user, isNew, err := h.account.VerifyCode(r.Context(), input.Email, input.Code)
	if errors.Is(err, service.ErrInvalidCode) {
		writeError(w, http.StatusUnauthorized, "invalid_code", service.ErrInvalidCode.Error())
		return
	}
	if err != nil {
		h.internalError(w, "verify code", err)
		return
	}

	now := h.deps.Now()
	cfg := h.deps.Config
	token, err := auth.SignSession(cfg.JWTSecret, user.ID, now, cfg.AuthTokenTTL)
	if err != nil {
		h.internalError(w, "sign session", err)
		return
	}
	var csrf [32]byte
	if _, err := rand.Read(csrf[:]); err != nil {
		h.internalError(w, "generate CSRF token", err)
		return
	}
	middleware.SetAuthCookie(w, cfg, middleware.SessionCookieName, token, now)
	middleware.SetAuthCookie(w, cfg, middleware.CSRFCookieName, hex.EncodeToString(csrf[:]), now)
	writeJSON(w, http.StatusOK, verifyCodeResponse{User: toUserResponse(user), IsNew: isNew})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	now := h.deps.Now()
	cfg := h.deps.Config
	middleware.SetAuthCookie(w, cfg, middleware.SessionCookieName, "", now)
	middleware.SetAuthCookie(w, cfg, middleware.CSRFCookieName, "", now)
	w.WriteHeader(http.StatusNoContent)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := decoder.Decode(dst); err != nil {
		return false
	}
	return decoder.Decode(new(json.RawMessage)) == io.EOF
}

func (h *Handler) internalError(w http.ResponseWriter, action string, err error) {
	h.deps.Logger.Error(action, "error", err)
	writeError(w, http.StatusInternalServerError, "internal", "internal error")
}
