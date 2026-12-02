package handler_test

import (
	"fmt"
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
