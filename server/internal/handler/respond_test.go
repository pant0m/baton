package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type jsonDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *jsonDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

type jsonDeadlineBody struct {
	read  func([]byte) (int, error)
	close func() error
}

func (b jsonDeadlineBody) Read(p []byte) (int, error) { return b.read(p) }
func (b jsonDeadlineBody) Close() error               { return b.close() }

func TestJSONRejectClosesBodyBeforeClearingDeadline(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		read              func([]byte) (int, error)
		status            int
	}{
		{"timeout", "application/json", func(p []byte) (int, error) { return 0, os.ErrDeadlineExceeded }, 400},
		{"invalid", "application/json", strings.NewReader("invalid").Read, 400},
		{"unsupported", "text/plain", func(p []byte) (int, error) { return 0, io.EOF }, 415},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Handler{deps: Deps{JSONReadTimeout: 30 * time.Second}}
			w := &jsonDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			r := httptest.NewRequest("POST", "/api/auth/send-code", nil)
			r.Header.Set("Content-Type", tc.contentType)
			closed := false
			beforeRequest := time.Now()
			r.Body = jsonDeadlineBody{
				read: tc.read,
				close: func() error {
					closed = true
					if w.deadline.IsZero() || !w.deadline.Before(beforeRequest) {
						t.Error("invalid body must close with a read deadline from before the request")
					}
					return nil
				},
			}
			h.sendCode(w, r)
			if w.Code != tc.status || !closed || !w.deadline.IsZero() {
				t.Errorf("status = %d, body closed = %v, final deadline = %v", w.Code, closed, w.deadline)
			}
		})
	}
}

func TestDecodeJSONRejectsUnknownFieldsOutsideDaemonRoutes(t *testing.T) {
	type request struct {
		Name string `json:"name"`
	}
	decode := func(r *http.Request) (int, request) {
		h := Handler{deps: Deps{JSONReadTimeout: 30 * time.Second}}
		w := httptest.NewRecorder()
		var dst request
		if !h.readJSON(w, r, &dst, func() { writeValidationError(w, "", "invalid request") }) {
			return w.Code, dst
		}
		return http.StatusOK, dst
	}
	newRequest := func(body string) *http.Request {
		r := httptest.NewRequest("POST", "/api/labels", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	if status, got := decode(newRequest(`{"name":"a"}`)); status != http.StatusOK || got.Name != "a" {
		t.Fatalf("known fields: %d %+v", status, got)
	}
	if status, _ := decode(newRequest(`{"name":"a","nmae":"typo"}`)); status != http.StatusBadRequest {
		t.Fatalf("unknown field on a strict route: status %d, want 400", status)
	}
	var daemonRequest *http.Request
	allowUnknownJSONFields(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { daemonRequest = r })).
		ServeHTTP(httptest.NewRecorder(), newRequest(`{"name":"a","added_by_newer_daemon":true}`))
	if status, got := decode(daemonRequest); status != http.StatusOK || got.Name != "a" {
		t.Fatalf("unknown field on a daemon protocol route: %d %+v, want it ignored", status, got)
	}
}
