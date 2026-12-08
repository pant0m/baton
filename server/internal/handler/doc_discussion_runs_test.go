package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"baton/server/internal/service"
)

func TestDocumentDiscussionRunStatusAndStop(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	reader, _ := f.member(t, f.ws, "discussion-reader@example.com", "member")
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Doc agent","runtime_id":%q}`, rt.ID))
	secondID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Second doc agent","runtime_id":%q}`, rt.ID))
	doc := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs", `{"title":"Status plan"}`, http.StatusCreated)
	path := "/api/docs/" + fieldID(t, doc["id"])
	root := collaborationFields(t, f.projectFixture, http.MethodPost, path+"/comments",
		fmt.Sprintf(`{"body":"[@Agent](mention://agent/%s) [@Second](mention://agent/%s) Check the plan."}`, agentID, secondID), http.StatusCreated)
	rootID := fieldID(t, root["id"])
	runID := fieldID(t, root["run_id"])
	stopPath := "/api/chats/" + fieldID(t, root["chat_id"]) + "/runs/" + runID + "/stop"
	checkActive := func(user projectFixture, want map[string]string) map[string]string {
		t.Helper()
		response := collaborationFields(t, user, http.MethodGet, path+"/discussion-runs", "", http.StatusOK)
		var rows []struct {
			ThreadID string `json:"thread_id"`
			Run      struct{ ID, Status string }
		}
		if err := json.Unmarshal(response["runs"], &rows); err != nil || len(rows) != len(want) {
			t.Fatalf("expected %d runs: %s (%v)", len(want), response["runs"], err)
		}
		got := make(map[string]string)
		for _, row := range rows {
			if row.ThreadID != rootID {
				t.Fatalf("run belongs to thread %s, want %s", row.ThreadID, rootID)
			}
			got[row.Run.ID] = row.Run.Status
		}
		for id, status := range want {
			if id != "" && got[id] != status {
				t.Fatalf("run %s status = %q, want %q", id, got[id], status)
			}
		}
		return got
	}
	queued := checkActive(reader, map[string]string{runID: "queued", "": "queued"})
	var secondRunID string
	for id := range queued {
		if id != runID {
			secondRunID = id
		}
	}
	r, b := collaborationRequest(t, reader, http.MethodPost, stopPath, "")
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
	stopped := collaborationFields(t, f.projectFixture, http.MethodPost, stopPath, "", http.StatusOK)
	issueField(t, nestedFields(t, stopped["run"]), "status", `"cancelled"`)
	issueField(t, stopped, "restored_draft", "null")
	checkActive(reader, map[string]string{secondRunID: "queued"})
	thread := collaborationFields(t, f.projectFixture, http.MethodGet, path+"/comments?thread="+rootID, "", http.StatusOK)
	var comments []service.DocComment
	if err := json.Unmarshal(thread["comments"], &comments); err != nil || len(comments) != 1 || comments[0].ID.String() != rootID {
		t.Fatalf("stopping a run should preserve its posted discussion: %s (%v)", thread["comments"], err)
	}

	privateProject, _ := f.projectFixture.create(t, `{"name":"Private plans","visibility":"private"}`)
	collaborationFields(t, f.projectFixture, http.MethodPatch, path,
		fmt.Sprintf(`{"expected_revision":1,"project_id":%q}`, privateProject[1:]), http.StatusOK)
	r, b = collaborationRequest(t, reader, http.MethodGet, path+"/discussion-runs", "")
	assertStatusError(t, r, b, http.StatusNotFound, "not_found", "")
}
