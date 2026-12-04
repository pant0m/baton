package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestRunTokenCanSetOnlyItsOwnChatTitle(t *testing.T) {
	f := newRunAuthFixture(t)
	createChat := func() string {
		t.Helper()
		created := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/chats",
			fmt.Sprintf(`{"agent_id":%q}`, f.bundle.Run.AgentID), http.StatusCreated)
		return "/api/chats/" + fieldID(t, nestedFields(t, created["chat"])["id"])
	}
	chat, other := createChat(), createChat()
	collaborationFields(t, f.projectFixture, http.MethodPost, chat+"/messages", `{"body":"Prepare the release"}`, http.StatusCreated)
	r, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{
		RuntimeID: f.bundle.Run.RuntimeID, Generation: f.bundle.Run.Generation,
	})
	var bundle protocol.RunExecutionBundle
	if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &bundle) != nil || bundle.Chat == nil {
		t.Fatalf("claim chat run: %d", r.StatusCode)
	}

	const title = `{"title":"Release preparation"}`
	r, body = f.bearer(t, f.bundle.RunToken, http.MethodPatch, chat+"/auto-title", title)
	assertStatusError(t, r, body, 403, "forbidden", "")
	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, other+"/auto-title", title)
	assertStatusError(t, r, body, 403, "forbidden", "")
	r, body = f.bearer(t, f.pat, http.MethodPatch, chat+"/auto-title", title, f.ws.String())
	assertStatusError(t, r, body, 403, "forbidden", "")
	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, chat+"/auto-title", title, f.otherWorkspace(t).String())
	assertStatusError(t, r, body, 403, "forbidden", "")

	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, chat+"/auto-title", `{"title":"ok","agent_id":"spoofed"}`)
	assertStatusError(t, r, body, 400, "validation", "")
	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, chat+"/auto-title", fmt.Sprintf(`{"title":%q}`, strings.Repeat("题", 21)))
	assertStatusError(t, r, body, 400, "validation", "title")
	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, chat+"/auto-title", title)
	issueField(t, projectFields(t, r, body, http.StatusOK), "updated", "true")

	r, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: bundle.Run.RuntimeID, Generation: bundle.Run.Generation, Outcome: "completed", FinalText: "Prepared.",
	})
	projectFields(t, r, body, http.StatusOK)
	r, body = f.bearer(t, bundle.RunToken, http.MethodPatch, chat+"/auto-title", title)
	assertStatusError(t, r, body, 401, "unauthorized", "")
}
