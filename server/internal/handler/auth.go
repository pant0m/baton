package handler

import (
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/auth"
	"baton/server/internal/locale"
	"baton/server/internal/middleware"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type userResponse struct {
	ID                uuid.UUID `json:"id"`
	Email             string    `json:"email"`
	Name              string    `json:"name"`
	AboutMe           string    `json:"about_me"`
	Avatar            string    `json:"avatar"`
	InterfaceLanguage string    `json:"interface_language,omitempty"`
	Timezone          *string   `json:"timezone"`
}

func toUserResponse(user db.User) userResponse {
	return userResponse{
		ID: user.ID, Email: user.Email, Name: user.Name, AboutMe: user.AboutMe, Avatar: user.Avatar,
		InterfaceLanguage: user.InterfaceLanguage, Timezone: pgconv.PtrText(user.Timezone),
	}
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
	if !h.readJSON(w, r, &input, func() {
		writeValidationError(w, "email", "expected a JSON object with an email")
	}) {
		return
	}
	devCode, err := h.account.SendCode(r.Context(), input.Email, locale.FromAcceptLanguage(r.Header.Get("Accept-Language")))
	if err != nil {
		var validation service.ErrValidation
		var limited service.ErrRateLimited
		switch {
		case errors.As(err, &validation):
			writeValidationError(w, validation.Field, validation.Message)
		case errors.Is(err, service.ErrSignupNotAllowed):
			writeError(w, http.StatusForbidden, "signup_not_allowed", err.Error())
		case errors.Is(err, service.ErrEmailCodeLoginDisabled):
			writeError(w, http.StatusForbidden, "email_code_disabled", err.Error())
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
	if !h.readJSON(w, r, &input, func() {
		writeError(w, http.StatusUnauthorized, "invalid_code", service.ErrInvalidCode.Error())
	}) {
		return
	}
	user, isNew, err := h.account.VerifyCode(r.Context(), input.Email, input.Code)
	if errors.Is(err, service.ErrEmailCodeLoginDisabled) {
		writeError(w, http.StatusForbidden, "email_code_disabled", err.Error())
		return
	}
	var validation service.ErrValidation
	if errors.As(err, &validation) {
		writeValidationError(w, validation.Field, validation.Message)
		return
	}
	if errors.Is(err, service.ErrInvalidCode) {
		writeError(w, http.StatusUnauthorized, "invalid_code", service.ErrInvalidCode.Error())
		return
	}
	if err != nil {
		h.internalError(w, "verify code", err)
		return
	}

	if !h.issueSessionCookies(w, r, user.ID, "email", "") {
		return
	}
	writeJSON(w, http.StatusOK, verifyCodeResponse{User: toUserResponse(user), IsNew: isNew})
}

func (h *Handler) issueSessionCookies(w http.ResponseWriter, r *http.Request, userID uuid.UUID, authMethod, idToken string) bool {
	sess, err := h.account.CreateSession(r.Context(), userID, authMethod, r.UserAgent(), clientIPFromRequest(r), idToken)
	if err != nil {
		h.internalError(w, "create session", err)
		return false
	}
	now := h.deps.Now()
	cfg := h.deps.Config
	token, err := auth.SignSessionWithID(cfg.JWTSecret, userID, sess.ID, now, cfg.AuthTokenTTL)
	if err != nil {
		h.internalError(w, "sign session", err)
		return false
	}
	csrf, err := middleware.NewCSRFToken()
	if err != nil {
		h.internalError(w, "generate CSRF token", err)
		return false
	}
	middleware.SetAuthCookie(w, cfg, middleware.SessionCookieName, token, now)
	middleware.SetAuthCookie(w, cfg, middleware.CSRFCookieName, csrf, now)
	return true
}

func clientIPFromRequest(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return host
	}
	return addr
}

// logout answers 204, or 200 with end_session_url when the browser should
// also sign out of the identity provider. A client that ignores the body
// still signs out of Baton.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	user, _ := middleware.UserFrom(r.Context())
	endSessionURL := ""
	sid, hasSID := middleware.SessionIDFrom(r.Context())
	if hasSID {
		var err error
		endSessionURL, err = h.account.SignOut(r.Context(), user.ID, sid)
		if err != nil && !errors.Is(err, service.ErrSessionNotFound) {
			h.deps.Logger.Warn("revoke session on logout", "error", err)
		}
	}
	now := h.deps.Now()
	cfg := h.deps.Config
	middleware.SetAuthCookie(w, cfg, middleware.SessionCookieName, "", now)
	middleware.SetAuthCookie(w, cfg, middleware.CSRFCookieName, "", now)
	if endSessionURL != "" {
		writeJSON(w, http.StatusOK, struct {
			EndSessionURL string `json:"end_session_url"`
		}{endSessionURL})
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
	h.deps.Realtime.DisconnectUser(user.ID)
	h.closeLiveSocketsForUser(user.ID, sid)
}
