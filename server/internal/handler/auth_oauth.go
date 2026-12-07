package handler

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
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

// Sign-in failures the sign-in page explains, on top of the service's
// OAuthReason values.
const (
	signInFailureCancelled     = "cancelled"
	signInFailureStateInvalid  = "state_invalid"
	signInFailureSignupBlocked = "signup_not_allowed"
	signInFailureNotConfigured = "not_configured"
	signInFailureServerError   = "server_error"
)

var providerErrorCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

// failOAuth sends the browser back to the sign-in page with a fixed code and
// logs why. Upstream text, hosts and addresses stay out of the URL; the log
// never carries the authorization code, tokens, the client secret or state.
func (h *Handler) failOAuth(w http.ResponseWriter, r *http.Request, provider, nextPath string, err error, attrs ...any) {
	reason := signInFailureServerError
	var details []any
	var oauthErr *service.OAuthError
	switch {
	case errors.As(err, &oauthErr):
		reason = oauthErr.Reason
		if oauthErr.UpstreamStatus != 0 {
			details = append(details, "upstream_status", oauthErr.UpstreamStatus)
		}
		details = append(details, "detail", oauthErr.Detail)
	case errors.Is(err, errOAuthCancelled):
		reason = signInFailureCancelled
	case errors.Is(err, errOAuthState):
		reason = signInFailureStateInvalid
	case errors.Is(err, service.ErrSignupNotAllowed):
		reason = signInFailureSignupBlocked
	case errors.Is(err, service.ErrOAuthProviderNotConfigured):
		reason = signInFailureNotConfigured
	default:
		details = append(details, "error", err)
	}
	logAttrs := append(append([]any{"provider", provider, "reason", reason}, details...), attrs...)
	if reason == signInFailureServerError {
		h.deps.Logger.Error("sign-in failed", logAttrs...)
	} else {
		h.deps.Logger.Warn("sign-in failed", logAttrs...)
	}
	query := url.Values{"error": {reason}}
	if next := safeOAuthNextPath(nextPath); next != "/" {
		query.Set("next", next)
	}
	http.Redirect(w, r, config.Origin(h.deps.Config.AppURL)+"/login?"+query.Encode(), http.StatusFound)
}

var (
	errOAuthCancelled = errors.New("the person cancelled at the provider")
	errOAuthState     = errors.New("invalid or expired OAuth state")
)

func (h *Handler) startOAuth(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	nextPath := safeOAuthNextPath(r.URL.Query().Get("next"))
	if provider != "github" && provider != "oidc" {
		h.failOAuth(w, r, "unknown", nextPath, service.ErrOAuthProviderNotConfigured)
		return
	}
	var nonceBytes [16]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		h.failOAuth(w, r, provider, nextPath, fmt.Errorf("generate OAuth state nonce: %w", err))
		return
	}
	now := h.deps.Now()
	cfg := h.deps.Config
	nonce := hex.EncodeToString(nonceBytes[:])
	stateToken, err := auth.SignOAuthState(cfg.JWTSecret, provider, nonce, nextPath, now, oauthStateTTL)
	if err != nil {
		h.failOAuth(w, r, provider, nextPath, fmt.Errorf("sign OAuth state: %w", err))
		return
	}
	redirectURI := config.Origin(cfg.AppURL) + "/api/auth/oauth/" + provider + "/callback"
	authURL, err := h.account.StartOAuthURL(r.Context(), provider, redirectURI, stateToken, auth.PKCEVerifier(cfg.JWTSecret, nonce))
	if err != nil {
		h.failOAuth(w, r, provider, nextPath, err, "step", "start")
		return
	}
	setOAuthStateCookie(w, cfg, stateToken, now)
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (h *Handler) callbackOAuth(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	now := h.deps.Now()
	cfg := h.deps.Config
	setOAuthStateCookie(w, cfg, "", now)
	if provider != "github" && provider != "oidc" {
		h.failOAuth(w, r, "unknown", "", service.ErrOAuthProviderNotConfigured)
		return
	}

	queryState := strings.TrimSpace(r.URL.Query().Get("state"))
	stateCookie, cookieErr := r.Cookie(oauthStateCookieName)
	if cookieErr != nil || queryState == "" ||
		subtle.ConstantTimeCompare([]byte(stateCookie.Value), []byte(queryState)) != 1 {
		h.failOAuth(w, r, provider, "", errOAuthState, "state_cookie", cookieErr == nil)
		return
	}
	nonce, nextPath, err := auth.ParseOAuthState(cfg.JWTSecret, queryState, provider, now)
	if err != nil {
		h.failOAuth(w, r, provider, "", errOAuthState, "state_cookie", true)
		return
	}
	if errParam := strings.TrimSpace(r.URL.Query().Get("error")); errParam != "" {
		var attrs []any
		if providerErrorCode.MatchString(errParam) {
			attrs = append(attrs, "provider_error_code", errParam)
		}
		switch errParam {
		case "access_denied":
			err = errOAuthCancelled
		case "temporarily_unavailable", "server_error":
			err = &service.OAuthError{Reason: service.OAuthReasonProviderUnavailable, Detail: "provider reported an error"}
		default:
			err = &service.OAuthError{Reason: service.OAuthReasonProviderError, Detail: "provider reported an error"}
		}
		h.failOAuth(w, r, provider, nextPath, err, attrs...)
		return
	}

	redirectURI := config.Origin(cfg.AppURL) + "/api/auth/oauth/" + provider + "/callback"
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	login, err := h.account.ExchangeAndLoginOAuth(r.Context(), provider, code, redirectURI, auth.PKCEVerifier(cfg.JWTSecret, nonce))
	if err != nil {
		h.failOAuth(w, r, provider, nextPath, err, "step", "callback")
		return
	}
	if !h.issueSessionCookies(w, r, login.User.ID, provider, login.IDToken) {
		return
	}
	http.Redirect(w, r, config.Origin(cfg.AppURL)+safeOAuthNextPath(nextPath), http.StatusFound)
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
