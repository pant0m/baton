package handler

import (
	"baton/server/internal/config"
	"baton/server/internal/service"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCollabControlRefusalAndFallback(t *testing.T) {
	code := 400
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Collab-Secret") != "secret" {
			t.Error("missing control credential")
		}
		w.WriteHeader(code)
	}))
	defer upstream.Close()
	h := &Handler{deps: Deps{Config: config.Config{CollabURL: upstream.URL, CollabSecret: "secret"}, Now: time.Now}}
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), service.Actor{}); err == nil {
		t.Fatal("accepted refusal")
	}
	code = 503
	if err := h.collabControl(t.Context(), "flush", uuid.New(), uuid.New(), service.Actor{}); err != nil {
		t.Fatal(err)
	}
}
