package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/auth"
	"baton/server/internal/config"
	"baton/server/internal/httpresponse"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

const (
	SessionCookieName = "baton_session"
	CSRFCookieName    = "baton_csrf"
	cookieAuth        = "cookie"
	tokenAuth         = "token"
	runTokenAuth      = "run_token"
	tokenTouchTimeout = 250 * time.Millisecond
)

var accessTokenPattern = regexp.MustCompile(`^bat_[0-9a-f]{40}$`)

type authContextKey struct{}
type setupTokenContextKey struct{}

type UserPrincipal struct {
	user      db.User
	method    string
	sessionID uuid.UUID
	token     db.AccessToken
	expiresAt time.Time
}

type Deps struct {
	Account            *service.AccountService
	Tokens             *service.TokenService
	SetupTokens        *service.SetupTokenService
	Runs               *service.RunService
	Config             config.Config
	Now                func() time.Time
	Logger             *slog.Logger
	SkipSessionRenewal bool
}

func UserFrom(ctx context.Context) (db.User, bool) {
	authenticated, ok := ctx.Value(authContextKey{}).(UserPrincipal)
	return authenticated.user, ok
}

func AuthMethodFrom(ctx context.Context) string {
	if _, ok := RunPrincipalFrom(ctx); ok {
		return runTokenAuth
	}
	authenticated, _ := ctx.Value(authContextKey{}).(UserPrincipal)
	return authenticated.method
}

func AccessTokenFrom(ctx context.Context) (db.AccessToken, bool) {
	authenticated, _ := ctx.Value(authContextKey{}).(UserPrincipal)
	return authenticated.token, authenticated.method == tokenAuth
}

func AuthExpiryFrom(ctx context.Context) time.Time {
	authenticated, _ := ctx.Value(authContextKey{}).(UserPrincipal)
	return authenticated.expiresAt
}

func SessionIDFrom(ctx context.Context) (uuid.UUID, bool) {
	authenticated, ok := ctx.Value(authContextKey{}).(UserPrincipal)
	return authenticated.sessionID, ok && authenticated.method == cookieAuth && authenticated.sessionID != uuid.Nil
}

type RunPrincipal = service.RunPrincipal

func RunPrincipalFrom(ctx context.Context) (RunPrincipal, bool) {
	return service.RunPrincipalFrom(ctx)
}

func RequireUser(deps Deps) func(http.Handler) http.Handler {
	return deps.requirePrincipal(false, "this endpoint requires a personal login; run tokens cannot call it")
}

func SetupTokenFrom(ctx context.Context) (service.SetupTokenPrincipal, bool) {
	principal, ok := ctx.Value(setupTokenContextKey{}).(service.SetupTokenPrincipal)
	return principal, ok
}

func RequireSetupToken(deps Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			plain, bearer := bearerToken(r)
			if !bearer || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(plain, service.DaemonSetupTokenPrefix) {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			principal, err := deps.SetupTokens.Authenticate(r.Context(), plain)
			switch {
			case errors.Is(err, service.ErrInvalidSetupToken):
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
			case err != nil:
				if r.Context().Err() == nil {
					deps.Logger.Error("authenticate daemon setup token", "error", err)
				}
				httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
			default:
				ctx := context.WithValue(r.Context(), setupTokenContextKey{}, principal)
				next.ServeHTTP(w, r.WithContext(ctx))
			}
		})
	}
}

func RequireActor(deps Deps) func(http.Handler) http.Handler {
	return deps.requirePrincipal(true, "")
}

func bearerToken(r *http.Request) (string, bool) {
	header := r.Header.Get("Authorization")
	schemeEnd := strings.IndexAny(header, " \t")
	if schemeEnd == -1 {
		schemeEnd = len(header)
	}
	return strings.TrimLeft(header[schemeEnd:], " \t"), strings.EqualFold(header[:schemeEnd], "Bearer")
}

// RejectRunToken keeps restricted bearer credentials off public endpoints.
func RejectRunToken(deps Deps) func(http.Handler) http.Handler {
	return RejectRunTokenWithMessage(deps, "this endpoint requires a personal login; run tokens cannot call it")
}

// RejectRunTokenWithMessage authenticates run and setup tokens on endpoints
// outside the run allowlist and refuses active run tokens with message.
func RejectRunTokenWithMessage(deps Deps, message string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, bearer := bearerToken(r)
			if bearer && (strings.HasPrefix(raw, "bat_run_") || strings.HasPrefix(raw, service.DaemonSetupTokenPrefix)) {
				deps.requirePrincipal(false, message)(next).ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (deps Deps) requirePrincipal(allowRun bool, runDeniedMessage string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authorization := r.Header.Values("Authorization")
			if len(authorization) > 1 {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			if raw, bearer := bearerToken(r); bearer {
				if strings.HasPrefix(raw, "bat_run_") {
					deps.requireRunToken(w, r, next, raw, allowRun, runDeniedMessage)
				} else {
					deps.requireToken(w, r, next, raw)
				}
				return
			}
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			now := deps.Now()
			id, sid, expiresAt, err := auth.ParseSessionWithID(deps.Config.JWTSecret, cookie.Value, now)
			if err != nil {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			if sid != uuid.Nil {
				err := deps.Account.ValidateSession(r.Context(), id, sid, now)
				if errors.Is(err, service.ErrSessionNotFound) {
					httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
					return
				}
				if err != nil {
					if r.Context().Err() == nil {
						deps.Logger.Error("load session user", "error", err)
					}
					httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
					return
				}
			}
			user, err := deps.Account.GetUserByID(r.Context(), id)
			if errors.Is(err, service.ErrUserNotFound) {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			if err != nil {
				if r.Context().Err() == nil {
					deps.Logger.Error("load session user", "error", err)
				}
				httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
				return
			}
			if !deps.SkipSessionRenewal && expiresAt.Sub(now) < deps.Config.AuthTokenTTL/2 {
				if sid != uuid.Nil {
					if err := deps.Account.RenewSession(r.Context(), user.ID, sid, now, now.Add(deps.Config.AuthTokenTTL)); err != nil {
						if r.Context().Err() == nil {
							deps.Logger.Error("renew session", "error", err)
						}
						httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
						return
					}
				}
				token, err := auth.SignSessionWithID(deps.Config.JWTSecret, user.ID, sid, now, deps.Config.AuthTokenTTL)
				if err != nil {
					deps.Logger.Error("renew session", "error", err)
					httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
					return
				}
				var csrfToken string
				if csrf, err := r.Cookie(CSRFCookieName); err == nil && validCSRFToken(csrf.Value) {
					csrfToken = csrf.Value
				} else {
					csrfToken, err = NewCSRFToken()
					if err != nil {
						deps.Logger.Error("generate CSRF token", "error", err)
						httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
						return
					}
				}
				SetAuthCookie(w, deps.Config, SessionCookieName, token, now)
				SetAuthCookie(w, deps.Config, CSRFCookieName, csrfToken, now)
			}

			ctx := context.WithValue(r.Context(), authContextKey{}, UserPrincipal{user: user, method: cookieAuth, sessionID: sid, expiresAt: expiresAt})
			next.ServeHTTP(w, r.WithContext(service.WithMemberActor(ctx, user.ID)))
		})
	}
}

func RequirePAT(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if AuthMethodFrom(r.Context()) != tokenAuth {
			httpresponse.Error(w, http.StatusForbidden, "forbidden", "daemon requests require a personal access token", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func RequireSession(message string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if AuthMethodFrom(r.Context()) != cookieAuth {
				httpresponse.Error(w, http.StatusForbidden, "session_required", message, "")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (deps Deps) requireToken(w http.ResponseWriter, r *http.Request, next http.Handler, plain string) {
	if !accessTokenPattern.MatchString(plain) {
		httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
		return
	}

	token, err := deps.Tokens.GetUsable(r.Context(), auth.HashAccessToken(plain), deps.Now())
	if err != nil {
		deps.tokenAuthError(w, r, err)
		return
	}
	user, err := deps.Account.GetUserByID(r.Context(), token.UserID)
	if err != nil {
		deps.tokenAuthError(w, r, err)
		return
	}

	// Join the concurrent touch before returning so server shutdown can safely close the pool.
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), tokenTouchTimeout)
		defer cancel()
		if err := deps.Tokens.Touch(ctx, token.ID); err != nil {
			deps.Logger.Warn("update access token last used time", "error", err)
		}
	}()
	defer func() { <-done }()

	ctx := context.WithValue(r.Context(), authContextKey{}, UserPrincipal{user: user, method: tokenAuth, token: token, expiresAt: token.ExpiresAt.Time})
	next.ServeHTTP(w, r.WithContext(service.WithMemberActor(ctx, user.ID)))
}

func (deps Deps) tokenAuthError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, service.ErrAccessTokenNotFound) || errors.Is(err, service.ErrUserNotFound) {
		httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
		return
	}
	if r.Context().Err() == nil {
		deps.Logger.Error("authenticate access token", "error", err)
	}
	httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
}

func SetAuthCookie(w http.ResponseWriter, cfg config.Config, name, value string, now time.Time) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Expires:  now.Add(cfg.AuthTokenTTL),
		MaxAge:   int(cfg.AuthTokenTTL / time.Second),
		HttpOnly: name == SessionCookieName,
		Secure:   cfg.AppURL.Scheme == "https",
		SameSite: http.SameSiteLaxMode,
	}
	if value == "" {
		cookie.Expires = time.Unix(0, 0)
		cookie.MaxAge = -1

		// A logout can follow a renewal in the same response.
		header := w.Header()
		header["Set-Cookie"] = slices.DeleteFunc(header.Values("Set-Cookie"), func(prior string) bool {
			return strings.HasPrefix(prior, name+"=")
		})
	}
	http.SetCookie(w, cookie)
}

func (deps Deps) requireRunToken(w http.ResponseWriter, r *http.Request, next http.Handler, raw string, allowRun bool, deniedMessage string) {
	run, err := deps.Runs.AuthenticateRunToken(r.Context(), raw)
	switch {
	case errors.Is(err, service.ErrInvalidRunToken):
		httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
	case err != nil:
		if r.Context().Err() == nil {
			deps.Logger.Error("authenticate run token", "error", err)
		}
		httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
	case !allowRun:
		if deniedMessage == "" {
			deniedMessage = "this endpoint requires a personal login; run tokens cannot call it"
		}
		httpresponse.Error(w, http.StatusForbidden, "forbidden", deniedMessage, "")
	default:
		next.ServeHTTP(w, r.WithContext(service.WithRunPrincipal(r.Context(), run, raw)))
	}
}
