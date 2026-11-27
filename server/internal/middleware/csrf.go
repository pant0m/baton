package middleware

import (
	"crypto/rand"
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
		method := AuthMethodFrom(r.Context())
		if method != tokenAuth && method != runTokenAuth {
			cookie, err := r.Cookie(CSRFCookieName)
			header := r.Header.Get("X-CSRF-Token")
			if method == "" || err != nil || !validCSRFToken(header) || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(header)) != 1 {
				httpresponse.Error(w, http.StatusForbidden, "csrf", "invalid CSRF token", "")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func NewCSRFToken() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func validCSRFToken(token string) bool {
	if len(token) != 64 {
		return false
	}
	_, err := hex.DecodeString(token)
	return err == nil
}
