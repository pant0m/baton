package handler

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/service"
)

const (
	oauthStateCookieName = "baton_oauth_state"
	oauthStateTTL        = 10 * time.Minute
)

func safeOAuthNextPath(raw string) string {
	next := strings.TrimSpace(raw)
	if next == "" || len(next) > 512 || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	if strings.ContainsFunc(next, unicode.IsControl) {
		return "/"
	}
	pathOnly, _, _ := strings.Cut(next, "?")
	if pathOnly == "/login" || pathOnly == "/login/" {
		return "/"
	}
	return next
}

func (h *Handler) getAuthProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.account.AuthProviders())
}

func (h *Handler) startOAuth(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	if provider != "github" && provider != "oidc" {
		writeError(w, http.StatusNotFound, "not_found", "unknown OAuth provider")
		return
	}
	var nonceBytes [16]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		h.internalError(w, "generate OAuth state nonce", err)
		return
	}
	now := h.deps.Now()
	cfg := h.deps.Config
	nextPath := safeOAuthNextPath(r.URL.Query().Get("next"))
	stateToken, err := auth.SignOAuthState(cfg.JWTSecret, provider, hex.EncodeToString(nonceBytes[:]), nextPath, now, oauthStateTTL)
	if err != nil {
		h.internalError(w, "sign OAuth state", err)
		return
	}
	redirectURI := config.Origin(cfg.AppURL) + "/api/auth/oauth/" + provider + "/callback"
	authURL, err := h.account.StartOAuthURL(r.Context(), provider, redirectURI, stateToken)
	switch {
	case errors.Is(err, service.ErrOAuthProviderNotConfigured):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrOAuthExchangeFailed):
		writeError(w, http.StatusBadGateway, "oauth_error", err.Error())
	case err != nil:
		h.internalError(w, "start OAuth login", err)
	default:
		setOAuthStateCookie(w, cfg, stateToken, now)
		http.Redirect(w, r, authURL, http.StatusFound)
	}
}

func (h *Handler) callbackOAuth(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	if provider != "github" && provider != "oidc" {
		writeError(w, http.StatusNotFound, "not_found", "unknown OAuth provider")
		return
	}
	now := h.deps.Now()
	cfg := h.deps.Config
	setOAuthStateCookie(w, cfg, "", now)

	queryState := strings.TrimSpace(r.URL.Query().Get("state"))
	stateCookie, cookieErr := r.Cookie(oauthStateCookieName)
	if cookieErr != nil || queryState == "" ||
		subtle.ConstantTimeCompare([]byte(stateCookie.Value), []byte(queryState)) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_oauth_state", "invalid or expired OAuth state")
		return
	}
	_, nextPath, err := auth.ParseOAuthState(cfg.JWTSecret, queryState, provider, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_oauth_state", "invalid or expired OAuth state")
		return
	}
	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		writeError(w, http.StatusUnauthorized, "oauth_denied", "OAuth authorization was denied")
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeValidationError(w, "code", "authorization code is required")
		return
	}

	redirectURI := config.Origin(cfg.AppURL) + "/api/auth/oauth/" + provider + "/callback"
	user, err := h.account.ExchangeAndLoginOAuth(r.Context(), provider, code, redirectURI)
	switch {
	case errors.Is(err, service.ErrOAuthProviderNotConfigured):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, service.ErrSignupNotAllowed):
		writeError(w, http.StatusForbidden, "signup_not_allowed", err.Error())
	case errors.Is(err, service.ErrOAuthExchangeFailed):
		writeError(w, http.StatusUnauthorized, "oauth_failed", err.Error())
	case err != nil:
		h.internalError(w, "complete OAuth callback", err)
	default:
		if !h.issueSessionCookies(w, r, user.ID, provider) {
			return
		}
		http.Redirect(w, r, config.Origin(cfg.AppURL)+safeOAuthNextPath(nextPath), http.StatusFound)
	}
}

func setOAuthStateCookie(w http.ResponseWriter, cfg config.Config, value string, now time.Time) {
	cookie := &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    value,
		Path:     "/",
		Expires:  now.Add(oauthStateTTL),
		MaxAge:   int(oauthStateTTL / time.Second),
		HttpOnly: true,
		Secure:   cfg.AppURL.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	}
	if value == "" {
		cookie.Expires = time.Unix(0, 0)
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}
