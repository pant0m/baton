package handler

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"baton/server/internal/service"
)

func TestWriteServiceError(t *testing.T) {
	t.Parallel()
	errDomain := errors.New("domain thing missing")
	errOther := errors.New("other")
	cases := []struct {
		name   string
		err    error
		status int
		body   string
	}{
		{"domain sentinel uses the wrapped message", fmt.Errorf("load: %w", errDomain), http.StatusNotFound,
			`{"error":{"code":"not_found","message":"load: domain thing missing"}}`},
		{"domain sentinel with a fixed message", errOther, http.StatusConflict,
			`{"error":{"code":"other_conflict","message":"fixed"}}`},
		{"validation keeps the validation code and field", fmt.Errorf("wrap: %w", service.ErrValidation{Field: "name", Message: "bad name"}),
			http.StatusBadRequest, `{"error":{"code":"validation","message":"bad name","field":"name"}}`},
		{"not a member", service.ErrNotMember, http.StatusForbidden, `{"error":{"code":"forbidden","message":"forbidden"}}`},
		{"revoked run token", fmt.Errorf("wrap: %w", service.ErrRunTokenRevoked), http.StatusUnauthorized,
			`{"error":{"code":"unauthorized","message":"unauthorized"}}`},
		{"anything else is internal", errors.New("boom"), http.StatusInternalServerError,
			`{"error":{"code":"internal","message":"internal error"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := Handler{deps: Deps{Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
			w := httptest.NewRecorder()
			h.writeServiceError(w, "test action", c.err,
				notFoundError(errDomain),
				serviceError{errOther, http.StatusConflict, "other_conflict", "fixed"},
			)
			if got := bytes.TrimSpace(w.Body.Bytes()); w.Code != c.status || string(got) != c.body {
				t.Fatalf("response = %d %s, want %d %s", w.Code, got, c.status, c.body)
			}
			if internal := c.status == http.StatusInternalServerError; internal != bytes.Contains(logs.Bytes(), []byte("test action")) {
				t.Fatalf("logged = %q; only internal errors are logged", logs.String())
			}
		})
	}
}
