package handler

import (
	"io"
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
