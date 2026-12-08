package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"baton/server/internal/realtime"
	"baton/server/internal/service"
)

func TestGuestRoutesNameRegisteredRoutes(t *testing.T) {
	t.Parallel()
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

func TestGuestRealtimeKeepsHintsAndDropsContent(t *testing.T) {
	t.Parallel()
	project := service.Project{}
	project.ID, project.Name = uuid.New(), "Internal roadmap"
	runtime := uuid.New()
	issue := uuid.New()
	for _, tc := range []struct {
		event service.Event
		want  string
	}{
		{service.Event{Type: service.EventProjectUpdated, Value: project}, `{"id":"` + project.ID.String() + `"}`},
		{service.Event{Type: service.EventRunChanged, Value: service.RunChanged{ID: issue, Scope: "issue", IssueID: &issue, RuntimeID: &runtime, Status: "running"}},
			`{"id":"` + issue.String() + `","scope":"issue","issue_id":"` + issue.String() + `","squad_id":null,"agent_id":"00000000-0000-0000-0000-000000000000","status":"running"}`},
		{service.Event{Type: service.EventLabelChanged, Value: issue}, "unchanged"},
		{service.Event{Type: service.EventIssuePropertyChanged}, "unchanged"},
		{service.Event{Type: service.EventRunInputChanged}, ""},
		{service.Event{Type: service.EventInviteChanged, Value: issue}, ""},
		{service.Event{Type: service.EventRunChanged, Value: service.RunChanged{ID: issue, Scope: "chat"}}, ""},
		{service.Event{Type: service.EventChatChanged, Shared: true}, ""},
	} {
		wire := realtime.Event{Type: tc.event.Type, Payload: "original"}
		got, ok := guestRealtimeWire(tc.event, wire)
		switch {
		case tc.want == "" && ok:
			t.Errorf("%s reached guests: %+v", tc.event.Type, got.Payload)
		case tc.want == "unchanged" && (!ok || got.Payload != "original"):
			t.Errorf("%s hint = %+v, %v", tc.event.Type, got.Payload, ok)
		case tc.want != "" && tc.want != "unchanged":
			body, err := json.Marshal(got.Payload)
			if !ok || err != nil || string(body) != tc.want {
				t.Errorf("%s guest payload = %s, %v, want %s", tc.event.Type, body, ok, tc.want)
			}
		}
	}
}
