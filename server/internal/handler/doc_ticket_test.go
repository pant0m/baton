package handler_test

import (
	"baton/server/internal/config"
	"baton/server/internal/testutil"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDocTicketDisabledAfterAccessCheck(t *testing.T) {
	f := newRunAuthFixture(t)
	owner, _ := f.member(t, f.ws, "ticket-owner@example.test", "member")
	outsider, _ := f.member(t, f.ws, "ticket-outsider@example.test", "member")
	project, _ := owner.create(t, `{"name":"Secret","visibility":"private"}`)
	doc := collaborationFields(t, owner, "POST", "/api/docs", fmt.Sprintf(`{"title":"Ticket","project_id":%q}`, project[1:]), 201)
	path := "/api/docs/" + fieldID(t, doc["id"]) + "/collab-ticket"
	reply := collaborationFields(t, owner, "POST", path, "{}", 200)
	if string(reply["enabled"]) != "false" {
		t.Fatalf("disabled ticket: %v", reply)
	}
	collaborationFields(t, outsider, "POST", path, "{}", 404)
}

func TestWeakCollabSecretLeavesSoloEditingAvailable(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("solo editing contacted the sidecar")
		http.NotFound(w, r)
	}))
	defer upstream.Close()
	s := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.CollabURL = upstream.URL; cfg.CollabSecret = "short" }))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	d := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Solo","content":"first"}`, 201)
	path := "/api/docs/" + fieldID(t, d["id"])
	ticket := collaborationFields(t, f, "POST", path+"/collab-ticket", "{}", 200)
	if string(ticket["enabled"]) != "false" {
		t.Fatal("weak secret enabled ticket")
	}
	updated := collaborationFields(t, f, "PATCH", path, `{"expected_revision":1,"content":"second"}`, 200)
	if string(updated["content"]) != `"second"` {
		t.Fatalf("solo content: %s", updated["content"])
	}
}
