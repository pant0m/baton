package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"baton/server/internal/config"
)

func TestRealtimeLoopbackOriginAlias(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		env, appHost, origin string
		want                 bool
	}{
		{"development", "localhost:13000", "http://127.0.0.1:13000", true},
		{"development", "127.0.0.1:13000", "http://localhost:13000", true},
		{"development", "localhost:13000", "https://127.0.0.1:13000", false},
		{"development", "localhost:13000", "http://127.0.0.1:13001", false},
		{"development", "localhost", "http://127.0.0.1", true},
		{"development", "[::1]:13000", "http://localhost:13000", false},
		{"production", "localhost:13000", "http://127.0.0.1:13000", false},
		{"production", "127.0.0.1:13000", "http://localhost:13000", false},
		{"production", "localhost:13000", "http://localhost:13000", true},
		{"development", "localhost:13000", "http://[::1]:13000", false},
		{"development", "localhost:13000", "http://127.0.0.2:13000", false},
		{"development", "localhost:13000", "http://localhost.evil.com:13000", false},
		{"development", "localhost:13000", "http://LOCALHOST:13000", false},
		{"development", "localhost:13000", "http://localhost:13000/", false},
		{"production", "localhost:13000", "http://[::1]:13000", false},
		{"production", "localhost:13000", "http://127.0.0.2:13000", false},
		{"production", "localhost:13000", "http://localhost.evil.com:13000", false},
		{"production", "localhost:13000", "http://LOCALHOST:13000", false},
		{"production", "localhost:13000", "http://localhost:13000/", false},
	} {
		t.Run(tc.env+"/"+tc.appHost+"/"+tc.origin, func(t *testing.T) {
			h := Handler{deps: Deps{Config: config.Config{Env: tc.env, AppURL: url.URL{Scheme: "http", Host: tc.appHost}}}}
			r := httptest.NewRequest(http.MethodGet, "/api/realtime", nil)
			r.Header.Set("Origin", tc.origin)
			if got := h.realtimeOriginAllowed(r); got != tc.want {
				t.Fatalf("origin allowed = %v, want %v", got, tc.want)
			}
		})
	}
}
