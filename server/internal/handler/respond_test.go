package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/service"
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

func TestReadCollaborationJSONDecodeErrors(t *testing.T) {
	type payload struct {
		Name  string    `json:"name"`
		Count int32     `json:"count"`
		ID    uuid.UUID `json:"id"`
		Tags  []string  `json:"tags"`
	}

	cases := []struct {
		name      string
		body      string
		wantField string
		mustHave  []string
		forbid    []string
	}{
		{
			name:      "unknown field names field without echoing value",
			body:      `{"name":"ok","bogus_field":"do-not-echo-secret"}`,
			wantField: "bogus_field",
			mustHave:  []string{"unknown JSON field", "bogus_field"},
			forbid:    []string{"do-not-echo-secret"},
		},
		{
			name:      "type mismatch for integer names field and expected type",
			body:      `{"count":"do-not-echo-secret"}`,
			wantField: "count",
			mustHave:  []string{"count", "integer", "string"},
			forbid:    []string{"do-not-echo-secret"},
		},
		{
			name:      "integer overflow does not echo literal number",
			body:      `{"count":98765432109876543210}`,
			wantField: "count",
			mustHave:  []string{"count", "integer"},
			forbid:    []string{"98765432109876543210"},
		},
		{
			name:      "type mismatch for array names field and expected type",
			body:      `{"tags":123}`,
			wantField: "tags",
			mustHave:  []string{"tags", "array", "number"},
		},
		{
			name:      "type mismatch for UUID names field and UUID type",
			body:      `{"id":true}`,
			wantField: "id",
			mustHave:  []string{"id", "UUID", "boolean"},
		},
		{
			name:      "syntax error reports byte offset without echoing body",
			body:      `{"name": bad_secret_token}`,
			wantField: "",
			mustHave:  []string{"syntax", "offset 10"},
			forbid:    []string{"bad_secret_token"},
		},
		{
			name:      "empty body explains JSON object expected",
			body:      ``,
			wantField: "",
			mustHave:  []string{"empty", "JSON"},
		},
		{
			name:      "trailing JSON value rejected clearly",
			body:      `{"name":"first"}{"name":"second"}`,
			wantField: "",
			mustHave:  []string{"single JSON value"},
			forbid:    []string{"first", "second"},
		},
	}

	h := Handler{deps: Deps{JSONReadTimeout: 30 * time.Second}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/test", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			var dst payload
			if h.readCollaborationJSON(w, r, &dst, 64<<10) {
				t.Fatalf("readCollaborationJSON(%q) succeeded, want validation error", tc.body)
			}
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", w.Code, w.Body.String())
			}
			var env struct {
				Error struct {
					Code    string `json:"code"`
					Field   string `json:"field"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode error response %s: %v", w.Body.String(), err)
			}
			if env.Error.Code != "validation" {
				t.Errorf("code = %q, want validation", env.Error.Code)
			}
			if env.Error.Field != tc.wantField {
				t.Errorf("field = %q, want %q (message = %q)", env.Error.Field, tc.wantField, env.Error.Message)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(env.Error.Message, want) {
					t.Errorf("message = %q, missing %q", env.Error.Message, want)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(env.Error.Message, bad) {
					t.Errorf("message = %q, must not echo %q", env.Error.Message, bad)
				}
			}
		})
	}
}

func TestReadResourceIDNamesResourceKindAndNonUUID(t *testing.T) {
	cases := []struct {
		name     string
		pattern  string
		param    string
		raw      string
		sentinel error
		mustHave []string
	}{
		{
			name:     "squad non-UUID via readResourceID",
			pattern:  "/api/squads/{id}",
			param:    "id",
			raw:      "frontend-squad",
			mustHave: []string{"squad", "frontend-squad", "UUID"},
		},
		{
			name:     "chat message non-UUID via readResourceID",
			pattern:  "/api/chats/{id}/messages/{message}",
			param:    "message",
			raw:      "msg-1",
			mustHave: []string{"chat message", "msg-1", "UUID"},
		},
		{
			name:     "workspace member nil UUID via readResourceID",
			pattern:  "/api/members/{user_id}/overview",
			param:    "user_id",
			raw:      uuid.Nil.String(),
			mustHave: []string{"workspace member", "non-nil UUID"},
		},
		{
			name:     "run non-UUID via readResourceIDWith",
			pattern:  "/api/runs/{id}",
			param:    "id",
			raw:      "BAT-1",
			sentinel: service.ErrRunNotFound,
			mustHave: []string{"run", "BAT-1", "UUID"},
		},
		{
			name:     "doc non-UUID via readResourceIDWith",
			pattern:  "/api/docs/{id}",
			param:    "id",
			raw:      "architecture-notes",
			sentinel: service.ErrDocNotFound,
			mustHave: []string{"document", "architecture-notes", "UUID"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := chi.NewRouter()
			router.Get(tc.pattern, func(w http.ResponseWriter, r *http.Request) {
				if tc.sentinel != nil {
					readResourceIDWith(w, r, tc.param, tc.sentinel)
				} else {
					readResourceID(w, r, tc.param)
				}
			})
			target := strings.ReplaceAll(tc.pattern, "{"+tc.param+"}", tc.raw)
			target = strings.ReplaceAll(target, "{id}", uuid.NewString())
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body = %s", w.Code, w.Body.String())
			}
			var env struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode %s: %v", w.Body.String(), err)
			}
			if env.Error.Code != "not_found" {
				t.Errorf("code = %q, want not_found", env.Error.Code)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(env.Error.Message, want) {
					t.Errorf("message = %q, missing %q", env.Error.Message, want)
				}
			}
		})
	}
}
