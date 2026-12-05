package handler

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func TestGuestRoutesNameRegisteredRoutes(t *testing.T) {
	h := New(Deps{Now: time.Now, Logger: slog.New(slog.DiscardHandler)})
	registered := map[string]bool{}
	routes, ok := h.Routes().(chi.Routes)
	if !ok {
		t.Fatal("router does not list its routes")
	}
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		registered[method+" "+route] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for route := range guestRoutes {
		if !registered[route] {
			t.Errorf("guestRoutes lists %q, which is not a route", route)
		}
	}
}
