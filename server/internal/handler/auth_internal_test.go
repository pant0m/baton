package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/realtime"
)

type logoutRecorder struct {
	*httptest.ResponseRecorder
	onHeader func()
}

func (w logoutRecorder) WriteHeader(status int) {
	w.onHeader()
	w.ResponseRecorder.WriteHeader(status)
}

func TestLogoutWritesCookiesBeforeDisconnecting(t *testing.T) {
	t.Parallel()
	hub := realtime.NewHub()
	defer hub.Close()
	// Call the handler directly using the zero user ID returned without auth middleware.
	if _, err := hub.Reserve(uuid.New(), uuid.Nil); err != nil {
		t.Fatal(err)
	}
	h := Handler{deps: Deps{Realtime: hub, Now: time.Now}}
	recorder := httptest.NewRecorder()
	h.logout(logoutRecorder{recorder, func() {
		if hub.Count() != 1 {
			t.Error("connection already disconnected when writing logout response")
		}
		if len(recorder.Header().Values("Set-Cookie")) != 2 {
			t.Error("cookie clearing headers missing when writing logout response")
		}
	}}, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if recorder.Code != http.StatusNoContent || hub.Count() != 0 {
		t.Fatalf("logout = %d, remaining connections = %d", recorder.Code, hub.Count())
	}
}
