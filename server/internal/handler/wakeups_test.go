package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

func TestConditionWakeupHTTPContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, issue := f.create(t, `{"title":"Watched issue"}`)
	agent := createAgent(t, f.projectFixture, `{"name":"Wakeup agent"}`)
	created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agent), 201)
	chatID := fieldID(t, nestedFields(t, created["chat"])["id"])
	path := "/api/chats/" + chatID
	resp, body := collaborationRequest(t, f.projectFixture, "POST", path+"/wakeups",
		`{"prompt":"Report back","delay_minutes":10,"conditon":{"type":"children_done"}}`)
	assertStatusError(t, resp, body, 400, "validation", "conditon")
	for _, tc := range []struct{ condition, field string }{
		{`{"type":"run_finished","run_id":"invalid"}`, "condition.run_id"},
		{`{"type":"run_finished","issue":"ACM-1","outcomes":["success"]}`, "condition.outcomes"},
		{`{"type":"periodic","interval_minutes":60}`, "fire_at"},
		{`{"type":"issue_status","issue":"ACM-1","statuses":["missing"]}`, "condition.statuses"},
		{`{"type":"pull_request","issue":"ACM-1","pr_states":["open"]}`, "condition.pr_states"},
	} {
		resp, body := collaborationRequest(t, f.projectFixture, "POST", path+"/wakeups", fmt.Sprintf(`{"prompt":"Report back","condition":%s}`, tc.condition))
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	wakeup := collaborationFields(t, f.projectFixture, "POST", path+"/wakeups", fmt.Sprintf(
		`{"prompt":"Report back","condition":{"type":"issue_status","issue":%s,"statuses":["todo"]}}`, issue["identifier"]), 201)
	id := fieldID(t, wakeup["id"])
	issueField(t, wakeup, "kind", `"condition"`)
	issueField(t, wakeup, "fired_reason", `""`)
	issueField(t, wakeup, "observed", `""`)
	issueField(t, wakeup, "created_run_id", "null")
	condition := nestedFields(t, wakeup["condition"])
	assertWorkflowKeys(t, condition, "type", "issue_id", "issue_identifier", "issue_title", "statuses", "pr_states", "run_id", "member_id",
		"agent_id", "outcomes", "assignee_type", "assignee_id", "label_id", "interval_minutes", "daily_time", "time_zone")
	issueField(t, condition, "issue_id", string(issue["id"]))
	issueField(t, condition, "issue_identifier", string(issue["identifier"]))
	issueField(t, condition, "issue_title", `"Watched issue"`)
	issueField(t, condition, "statuses", `["todo"]`)
	issueField(t, condition, "pr_states", "[]")

	checkPending := func(want string) map[string]json.RawMessage {
		t.Helper()
		list := collaborationFields(t, f.projectFixture, "GET", "/api/chats", "", 200)
		listItem := attachmentRows(t, list["chats"])[0]
		issueField(t, listItem, "id", jsonString(chatID))
		issueField(t, listItem, "pending_wakeups", want)
		detail := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
		issueField(t, nestedFields(t, detail["chat"]), "pending_wakeups", want)
		return detail
	}
	checkPending("1")
	pool := f.server.Pool
	service.NewWakeupService(pool, db.New(pool), nil, f.server.Clock.Now, nil).RunDueOnce(t.Context())
	detail := checkPending("0")
	message := attachmentRows(t, detail["messages"])[0]
	issueField(t, message, "wakeup_id", jsonString(id))
	issueRule := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+fieldID(t, issue["id"])+"/wakeups",
		fmt.Sprintf(`{"agent_id":%q,"prompt":"Check next hour","delay_minutes":60}`, agent), 201)
	checkBoard := func(pending bool) {
		t.Helper()
		list := collaborationFields(t, f.projectFixture, "GET", "/api/issues", "", 200)
		for _, item := range attachmentRows(t, list["issues"]) {
			if string(item["id"]) == string(issue["id"]) {
				if pending {
					issueField(t, item, "has_pending_wakeup", "true")
				} else if _, exists := item["has_pending_wakeup"]; exists {
					t.Fatalf("issue still has a pending rule: %s", item["has_pending_wakeup"])
				}
				return
			}
		}
		t.Fatal("watched issue missing from list")
	}
	checkBoard(true)
	collaborationFields(t, f.projectFixture, "DELETE", "/api/wakeups/"+fieldID(t, issueRule["id"]), "", 200)
	checkBoard(false)
}

func TestIssueRunWakeupCreationScope(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	in := `{"prompt":"Report back","condition":{"type":"children_done"}}`
	resp, body := f.runRequest(t, http.MethodPost, f.issuePath+"/wakeups", in)
	wakeup := projectFields(t, resp, body, http.StatusCreated)
	issueField(t, wakeup, "created_run_id", jsonString(f.bundle.Run.ID.String()))
	issueField(t, wakeup, "created_by_id", jsonString(f.bundle.Run.AgentID.String()))
	id := fieldID(t, wakeup["id"])
	memberRule := collaborationFields(t, f.projectFixture, "POST", f.issuePath+"/wakeups", `{"prompt":"Member instruction","delay_minutes":60}`, 201)
	memberID := fieldID(t, memberRule["id"])
	resp, body = f.runRequest(t, http.MethodPatch, "/api/wakeups/"+memberID, `{"prompt":"Unauthorized edit"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = f.runRequest(t, http.MethodPatch, "/api/wakeups/"+id, `{"prompt":"Updated agent instruction"}`)
	edited := projectFields(t, resp, body, http.StatusOK)
	issueField(t, edited, "prompt", `"Updated agent instruction"`)
	issueField(t, nestedFields(t, wakeup["condition"]), "issue_id", jsonString(f.bundle.Run.IssueID.String()))

	other, _ := f.create(t, `{"title":"Different issue"}`)
	resp, body = f.runRequest(t, http.MethodPost, "/api/issues"+other+"/wakeups", in)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	created := collaborationFields(t, f.projectFixture, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, f.bundle.Run.AgentID), 201)
	chatID := fieldID(t, nestedFields(t, created["chat"])["id"])
	resp, body = f.runRequest(t, http.MethodPost, "/api/chats/"+chatID+"/wakeups", `{"prompt":"Report back","delay_minutes":10}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
}
