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

	"github.com/jackc/pgx/v5"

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
	tokenTouchTimeout = 250 * time.Millisecond
)

var accessTokenPattern = regexp.MustCompile(`^bat_[0-9a-f]{40}$`)

type authContextKey struct{}

type identity struct {
	user      db.User
	method    string
	token     db.AccessToken
	expiresAt time.Time
}

type Deps struct {
	Account            *service.AccountService
	Tokens             *service.TokenService
	Config             config.Config
	Now                func() time.Time
	Logger             *slog.Logger
	SkipSessionRenewal bool
}

func UserFrom(ctx context.Context) (db.User, bool) {
	authenticated, ok := ctx.Value(authContextKey{}).(identity)
	return authenticated.user, ok
}

func AuthMethodFrom(ctx context.Context) string {
	authenticated, _ := ctx.Value(authContextKey{}).(identity)
	return authenticated.method
}

func AccessTokenFrom(ctx context.Context) (db.AccessToken, bool) {
	authenticated, _ := ctx.Value(authContextKey{}).(identity)
	return authenticated.token, authenticated.method == tokenAuth
}

func AuthExpiryFrom(ctx context.Context) time.Time {
	authenticated, _ := ctx.Value(authContextKey{}).(identity)
	return authenticated.expiresAt
}

func RequireUser(deps Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authorization := r.Header.Values("Authorization")
			if len(authorization) > 1 {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			if len(authorization) == 1 {
				header := authorization[0]
				schemeEnd := strings.IndexAny(header, " \t")
				if schemeEnd == -1 {
					schemeEnd = len(header)
				}
				if strings.EqualFold(header[:schemeEnd], "Bearer") {
					deps.requireToken(w, r, next, strings.TrimLeft(header[schemeEnd:], " "))
					return
				}
			}
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			now := deps.Now()
			id, expiresAt, err := auth.ParseSession(deps.Config.JWTSecret, cookie.Value, now)
			if err != nil {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			user, err := deps.Account.GetUserByID(r.Context(), id)
			if errors.Is(err, pgx.ErrNoRows) {
				httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
				return
			}
			if err != nil {
				deps.Logger.Error("load session user", "error", err)
				httpresponse.Error(w, http.StatusInternalServerError, "internal", "internal error", "")
				return
			}
			if !deps.SkipSessionRenewal && expiresAt.Sub(now) < deps.Config.AuthTokenTTL/2 {
				token, err := auth.SignSession(deps.Config.JWTSecret, user.ID, now, deps.Config.AuthTokenTTL)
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

			ctx := context.WithValue(r.Context(), authContextKey{}, identity{user: user, method: cookieAuth, expiresAt: expiresAt})
			next.ServeHTTP(w, r.WithContext(service.WithMemberActor(ctx, user.ID)))
		})
	}
}

func RequirePAT(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if AuthMethodFrom(r.Context()) != tokenAuth {
			httpresponse.Error(w, http.StatusForbidden, "forbidden", "daemon registration requires a personal access token", "")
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
		deps.tokenAuthError(w, err)
		return
	}
	user, err := deps.Account.GetUserByID(r.Context(), token.UserID)
	if err != nil {
		deps.tokenAuthError(w, err)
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

	ctx := context.WithValue(r.Context(), authContextKey{}, identity{user: user, method: tokenAuth, token: token, expiresAt: token.ExpiresAt.Time})
	next.ServeHTTP(w, r.WithContext(service.WithMemberActor(ctx, user.ID)))
}

func (deps Deps) tokenAuthError(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		httpresponse.Error(w, http.StatusUnauthorized, "unauthorized", "unauthorized", "")
		return
	}
	deps.Logger.Error("authenticate access token", "error", err)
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
