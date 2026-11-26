package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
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
)

type authContextKey struct{}

type identity struct {
	user   db.User
	method string
}

type Deps struct {
	Account *service.AccountService
	Config  config.Config
	Now     func() time.Time
	Logger  *slog.Logger
}

func UserFrom(ctx context.Context) (db.User, bool) {
	authenticated, ok := ctx.Value(authContextKey{}).(identity)
	return authenticated.user, ok
}

func AuthMethodFrom(ctx context.Context) string {
	authenticated, _ := ctx.Value(authContextKey{}).(identity)
	return authenticated.method
}

func RequireUser(deps Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			if expiresAt.Sub(now) < deps.Config.AuthTokenTTL/2 {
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

			ctx := context.WithValue(r.Context(), authContextKey{}, identity{user: user, method: cookieAuth})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func SetAuthCookie(w http.ResponseWriter, cfg config.Config, name, value string, now time.Time) {
	appURL, _ := url.Parse(cfg.AppURL)
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		Expires:  now.Add(cfg.AuthTokenTTL),
		MaxAge:   int(cfg.AuthTokenTTL / time.Second),
		HttpOnly: name == SessionCookieName,
		Secure:   appURL != nil && appURL.Scheme == "https",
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
