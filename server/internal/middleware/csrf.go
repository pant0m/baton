package middleware

import (
	"crypto/subtle"
	"encoding/hex"
	"net/http"

	"baton/server/internal/httpresponse"
)

func RequireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if AuthMethodFrom(r.Context()) == cookieAuth {
			cookie, err := r.Cookie(CSRFCookieName)
			header := r.Header.Get("X-CSRF-Token")
			if err != nil || header == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(header)) != 1 {
				httpresponse.Error(w, http.StatusForbidden, "csrf", "invalid CSRF token", "")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func validCSRFToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}
