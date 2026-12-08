package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestChiefDocumentDiscussionEditsAndRepliesWithoutIssue(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	roster := collaborationFields(t, f.projectFixture, http.MethodGet, "/api/agents", "", http.StatusOK)
	var agents []service.AgentResponse
	if err := json.Unmarshal(roster["agents"], &agents); err != nil || len(agents) != 1 || !agents[0].IsChiefOfStaff {
		t.Fatalf("expected the registered Chief of Staff: %s (%v)", roster["agents"], err)
	}
	chief := agents[0]
	doc := collaborationFields(t, f.projectFixture, http.MethodPost, "/api/docs",
		`{"title":"Launch plan","content":"Opening day"}`, http.StatusCreated)
	path := "/api/docs/" + fieldID(t, doc["id"])
	root := collaborationFields(t, f.projectFixture, http.MethodPost, path+"/comments",
		fmt.Sprintf(`{"body":"[@Chief](mention://agent/%s) Add a three-step plan here."}`, chief.ID), http.StatusCreated)
	runID := fieldID(t, root["run_id"])
	chatID := fieldID(t, root["chat_id"])

	r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if r.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &bundle) != nil || bundle.Run.ID.String() != runID ||
		bundle.Issue.ID != uuid.Nil || bundle.Chat == nil || bundle.Chat.ID.String() != chatID ||
		bundle.Agent.ID != chief.ID || bundle.RunToken == "" {
		t.Fatalf("expected a document discussion run: status=%d", r.StatusCode)
	}

	r, b = f.bearer(t, bundle.RunToken, http.MethodPost, "/api/issues", `{"title":"Unwanted tracking issue"}`)
	assertStatusError(t, r, b, http.StatusForbidden, "forbidden", "")
	if !bundle.Chat.DocumentDiscussion || bundle.Agent.IsChiefOfStaff || bundle.Chat.IssueCreation {
		t.Fatal("expected document discussion instructions without issue creation")
	}

	r, b = f.bearer(t, bundle.RunToken, http.MethodPost, path+"/edit",
		`{"old":"Opening day","new":"Opening day\n\n1. Prepare\n2. Open\n3. Review"}`)
	updated := projectFields(t, r, b, http.StatusOK)
	issueField(t, updated, "content", jsonString("Opening day\n\n1. Prepare\n2. Open\n3. Review"))
	r, b = f.upload(t, bundle.RunToken, "plan.png", runTestPNG)
	image := fieldID(t, projectFields(t, r, b, http.StatusCreated)["id"])
	r, b = f.bearer(t, bundle.RunToken, http.MethodPost, path+"/edit", fmt.Sprintf(`{"old":"3. Review","new":"3. Review\n\n![plan](/api/attachments/%s)"}`, image))
	projectFields(t, r, b, http.StatusOK)
	r, b = download(t, f.projectFixture, image, "")
	if r.StatusCode != http.StatusOK || b != runTestPNG {
		t.Fatalf("member reads the discussion run's image = %d %q", r.StatusCode, b)
	}
	r, b = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+runID+"/finish", protocol.FinishRunRequest{
		RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "I added the three steps.",
	})
	projectFields(t, r, b, http.StatusOK)
	thread := collaborationFields(t, f.projectFixture, http.MethodGet, path+"/comments?thread="+fieldID(t, root["id"]), "", http.StatusOK)
	var comments []service.DocComment
	if err := json.Unmarshal(thread["comments"], &comments); err != nil || len(comments) != 2 {
		t.Fatalf("expected the root and its agent reply: %s (%v)", thread["comments"], err)
	}
	var reply service.DocComment
	for _, comment := range comments {
		if comment.ParentID != nil {
			reply = comment
			break
		}
	}
	if reply.Body != "I added the three steps." || reply.AuthorType != service.ActorAgent || reply.AuthorID != chief.ID ||
		reply.ParentID == nil || reply.ParentID.String() != fieldID(t, root["id"]) || reply.RunID == nil || reply.RunID.String() != runID {
		t.Fatalf("unexpected discussion reply: %+v", reply)
	}
}
