package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

type uploadDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *uploadDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

type uploadReadFunc func([]byte) (int, error)

func (f uploadReadFunc) Read(p []byte) (int, error) { return f(p) }

func TestUploadIdleDeadlineStartsAtEachRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := &uploadDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		body := &attachmentUploadBody{
			controller: http.NewResponseController(w),
			idle:       time.Second,
			absolute:   time.Now().Add(10 * time.Second),
			body: uploadReadFunc(func(p []byte) (int, error) {
				if want := time.Now().Add(time.Second); !w.deadline.Equal(want) {
					t.Errorf("deadline at read start = %s, want %s", w.deadline, want)
				}
				p[0] = 'a'
				return 1, nil
			}),
		}
		if _, err := io.ReadFull(body, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second) // Time spent in storage between reads.
		if _, err := io.ReadFull(body, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
	})
}
