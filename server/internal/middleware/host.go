package middleware

import (
	"net"
	"net/http"

	"baton/server/internal/config"
	"baton/server/internal/httpresponse"
)

func RequireLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" && !hasLoopbackHosts(r) {
			httpresponse.Error(w, http.StatusMisdirectedRequest, "misdirected_request", "this development server only answers on a loopback host", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hasLoopbackHosts(r *http.Request) bool {
	if !isLoopbackAuthority(r.Host) {
		return false
	}
	// Next.js rewrites Host to the API target and puts the original Host here.
	for _, host := range r.Header.Values("X-Forwarded-Host") {
		if !isLoopbackAuthority(host) {
			return false
		}
	}
	return true
}

func isLoopbackAuthority(authority string) bool {
	if host, _, err := net.SplitHostPort(authority); err == nil {
		return config.IsLoopbackHost(host)
	}
	return authority == "[::1]" || config.IsLoopbackHost(authority)
}
