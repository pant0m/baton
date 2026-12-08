package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

type issueReactionSummaryPayload struct {
	Emoji       string `json:"emoji"`
	Count       int    `json:"count"`
	Actors      []struct {
		Type string    `json:"type"`
		ID   uuid.UUID `json:"id"`
	} `json:"actors"`
	ReactedByMe bool `json:"reacted_by_me"`
}

func decodeIssueReactions(t *testing.T, raw json.RawMessage) []issueReactionSummaryPayload {
	t.Helper()
	var out []issueReactionSummaryPayload
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode reactions %s: %v", raw, err)
	}
	return out
}

func TestIssueReactionsEndpointsAndPermissions(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	peerFixture, peerID := f.member(t, f.ws, "issue-react-peer@example.com", "member")
	peer := issueFixture{peerFixture}

	// Owner's own issue (not the run's issue) and the run's issue.
	otherPath, otherIssue := f.create(t, `{"title":"Other Issue"}`)
	otherID := fieldID(t, otherIssue["id"])
	runIssueID := f.bundle.Issue.ID.String()
	runIssuePath := "/api/issues/" + runIssueID

	// GET issue starts with empty reactions array.
	got := f.write(t, "GET", otherPath, "", http.StatusOK)
	if reactions := decodeIssueReactions(t, got["reactions"]); len(reactions) != 0 {
		t.Fatalf("initial reactions = %+v, want empty", reactions)
	}

	// Validation: empty emoji, too long, control char, unknown JSON field.
	for _, body := range []string{`{}`, `{"emoji":""}`, `{"emoji":"   "}`, `{"emoji":"a\nb"}`, `{"emoji":"12345678901234567"}`} {
		resp, out := f.request(t, "POST", otherPath+"/reactions", body)
		assertStatusError(t, resp, out, http.StatusBadRequest, "validation", "emoji")
	}
	resp, out := f.request(t, "POST", otherPath+"/reactions", `{"emoji":"👍","extra":1}`)
	assertStatusError(t, resp, out, http.StatusBadRequest, "validation", "extra")

	// Peer toggles 👍 on; owner sees reacted_by_me=false, peer sees reacted_by_me=true.
	toggleResp := peer.write(t, "POST", otherPath+"/reactions", `{"emoji":"👍"}`, http.StatusOK)
	reactions := decodeIssueReactions(t, toggleResp["reactions"])
	if len(reactions) != 1 || reactions[0].Emoji != "👍" || reactions[0].Count != 1 || !reactions[0].ReactedByMe ||
		len(reactions[0].Actors) != 1 || reactions[0].Actors[0].Type != service.ActorMember || reactions[0].Actors[0].ID != peerID {
		t.Fatalf("after peer react = %+v", reactions)
	}
	ownerGet := f.write(t, "GET", otherPath, "", http.StatusOK)
	ownerReactions := decodeIssueReactions(t, ownerGet["reactions"])
	if len(ownerReactions) != 1 || ownerReactions[0].Count != 1 || ownerReactions[0].ReactedByMe {
		t.Fatalf("owner view of peer reaction = %+v", ownerReactions)
	}

	// Owner reacts with same emoji -> count becomes 2.
	ownerToggle := f.write(t, "POST", otherPath+"/reactions", `{"emoji":"👍"}`, http.StatusOK)
	ownerReactions = decodeIssueReactions(t, ownerToggle["reactions"])
	if len(ownerReactions) != 1 || ownerReactions[0].Count != 2 || !ownerReactions[0].ReactedByMe {
		t.Fatalf("after owner react = %+v", ownerReactions)
	}

	// Owner removes via DELETE /{emoji} (idempotent on second call).
	delResp := f.write(t, "DELETE", otherPath+"/reactions/"+url.PathEscape("👍"), "", http.StatusOK)
	ownerReactions = decodeIssueReactions(t, delResp["reactions"])
	if len(ownerReactions) != 1 || ownerReactions[0].Count != 1 || ownerReactions[0].ReactedByMe {
		t.Fatalf("after owner delete = %+v", ownerReactions)
	}
	delAgain := f.write(t, "DELETE", otherPath+"/reactions?emoji="+url.QueryEscape("👍"), "", http.StatusOK)
	ownerReactions = decodeIssueReactions(t, delAgain["reactions"])
	if len(ownerReactions) != 1 || ownerReactions[0].Count != 1 || ownerReactions[0].ReactedByMe {
		t.Fatalf("after idempotent delete = %+v", ownerReactions)
	}

	// Peer toggles off via POST.
	toggleOff := peer.write(t, "POST", otherPath+"/reactions", `{"emoji":"👍"}`, http.StatusOK)
	if len(decodeIssueReactions(t, toggleOff["reactions"])) != 0 {
		t.Fatalf("after peer toggle off = %s", toggleOff["reactions"])
	}

	// Agent run token can react on its own issue, NOT on another issue.
	resp, out = f.runRequest(t, "POST", "/api/issues"+otherPath+"/reactions", `{"emoji":"🚀"}`)
	assertStatusError(t, resp, out, http.StatusForbidden, "forbidden", "")
	resp, out = f.runRequest(t, "DELETE", "/api/issues"+otherPath+"/reactions/"+url.PathEscape("🚀"), "")
	assertStatusError(t, resp, out, http.StatusForbidden, "forbidden", "")

	resp, out = f.runRequest(t, "POST", runIssuePath+"/reactions", `{"emoji":"🚀"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run token react own issue = %d %s", resp.StatusCode, out)
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	runReactions := decodeIssueReactions(t, env["reactions"])
	if len(runReactions) != 1 || runReactions[0].Count != 1 || !runReactions[0].ReactedByMe ||
		len(runReactions[0].Actors) != 1 || runReactions[0].Actors[0].Type != service.ActorAgent ||
		runReactions[0].Actors[0].ID != f.bundle.Agent.ID {
		t.Fatalf("run token reaction = %+v", runReactions)
	}
	// Run token can delete its own reaction on its own issue.
	resp, out = f.runRequest(t, "DELETE", runIssuePath+"/reactions/"+url.PathEscape("🚀"), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run token delete own reaction = %d %s", resp.StatusCode, out)
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if len(decodeIssueReactions(t, env["reactions"])) != 0 {
		t.Fatalf("after run token delete = %s", env["reactions"])
	}

	// Delete issue cleans up issue_reactions rows.
	f.write(t, "POST", otherPath+"/reactions", `{"emoji":"🎉"}`, http.StatusOK)
	resp, out = f.request(t, "DELETE", otherPath, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete issue = %d %s", resp.StatusCode, out)
	}
	var remaining int
	if err := f.server.Pool.QueryRow(t.Context(),
		`SELECT count(*) FROM issue_reactions WHERE workspace_id = $1 AND issue_id = $2`, f.ws, otherID,
	).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("issue_reactions after issue delete = %d, err = %v", remaining, err)
	}
}

func TestIssueReactionsChiefAndChatRunAndPrivateProject(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	member, _ := f.member(t, f.ws, "issue-react-member@example.com", "member")
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())

	// Locate Chief of Staff and create a regular worker agent.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", http.MethodGet, "/api/agents", "")
	var agentsEnv struct {
		Agents []service.AgentResponse `json:"agents"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &agentsEnv) != nil || len(agentsEnv.Agents) == 0 {
		t.Fatalf("GET /api/agents = %d %s", resp.StatusCode, body)
	}
	chiefID := agentsEnv.Agents[0].ID.String()
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"ReactChatWorker","runtime_id":%q}`, rt.ID))

	publicPath, _ := f.create(t, `{"title":"Public Issue"}`)
	privateProj, _ := f.projectFixture.create(t, `{"name":"Private React Proj","visibility":"private"}`)
	privatePath, _ := f.create(t, fmt.Sprintf(`{"title":"Private Issue","project_id":%q}`, strings.TrimPrefix(privateProj, "/")))

	claimChat := func(user projectFixture, agentID, prompt string) protocol.RunExecutionBundle {
		t.Helper()
		c := collaborationFields(t, user, http.MethodPost, "/api/chats", fmt.Sprintf(`{"agent_id":%q}`, agentID), 201)
		chatID := fieldID(t, nestedFields(t, c["chat"])["id"])
		m := collaborationFields(t, user, http.MethodPost, "/api/chats/"+chatID+"/messages", fmt.Sprintf(`{"body":%q}`, prompt), 201)
		runID := fieldID(t, nestedFields(t, m["run"])["id"])
		for range 12 {
			r, b := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
			var bundle protocol.RunExecutionBundle
			if r.StatusCode != 200 || json.Unmarshal([]byte(b), &bundle) != nil {
				t.Fatalf("claim run = %d %s", r.StatusCode, b)
			}
			if bundle.Run.ID.String() == runID {
				return bundle
			}
			daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+bundle.Run.ID.String()+"/finish", protocol.FinishRunRequest{
				RuntimeID: rt.ID, Generation: rt.Generation, Outcome: "completed", FinalText: "skip",
			})
		}
		t.Fatalf("did not claim chat run %s", runID)
		return protocol.RunExecutionBundle{}
	}

	// Ordinary chat run cannot react on any issue.
	workerBundle := claimChat(f.projectFixture, workerID, "hi")
	resp, out := f.bearer(t, workerBundle.RunToken, http.MethodPost, "/api/issues"+publicPath+"/reactions", `{"emoji":"👍"}`)
	assertStatusError(t, resp, out, http.StatusForbidden, "forbidden", "")

	// Chief of Staff initiated by regular member can react on public issue, gets 404 on owner's private project issue.
	chiefBundle := claimChat(member, chiefID, "react please")
	resp, out = f.bearer(t, chiefBundle.RunToken, http.MethodPost, "/api/issues"+publicPath+"/reactions", `{"emoji":"👀"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chief react public issue = %d %s", resp.StatusCode, out)
	}
	resp, out = f.bearer(t, chiefBundle.RunToken, http.MethodPost, "/api/issues"+privatePath+"/reactions", `{"emoji":"👀"}`)
	assertStatusError(t, resp, out, http.StatusNotFound, "not_found", "")
}

func TestIssueReactionsRealtimePersonalization(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	peerFixture, _ := f.member(t, f.ws, "react-rt-peer@example.com", "member")
	peer := issueFixture{peerFixture}
	path, issue := f.create(t, `{"title":"RT React Issue"}`)
	issueID := fieldID(t, issue["id"])

	ownerConn := openRealtime(t, f.projectFixture)
	peerConn := openRealtime(t, peer.projectFixture)

	f.write(t, "POST", path+"/reactions", `{"emoji":"🔥"}`, http.StatusOK)

	ownerEvts := expectRealtime(t, ownerConn, f.ws, service.EventIssueUpdated)
	peerEvts := expectRealtime(t, peerConn, f.ws, service.EventIssueUpdated)
	if fieldID(t, nestedFields(t, ownerEvts[0].Payload)["id"]) != issueID {
		t.Fatalf("owner event issue id mismatch: %s", ownerEvts[0].Payload)
	}
	if fieldID(t, nestedFields(t, peerEvts[0].Payload)["id"]) != issueID {
		t.Fatalf("peer event issue id mismatch: %s", peerEvts[0].Payload)
	}

	ownerReactions := decodeIssueReactions(t, nestedFields(t, ownerEvts[0].Payload)["reactions"])
	peerReactions := decodeIssueReactions(t, nestedFields(t, peerEvts[0].Payload)["reactions"])
	if len(ownerReactions) != 1 || !ownerReactions[0].ReactedByMe || ownerReactions[0].Emoji != "🔥" {
		t.Fatalf("owner realtime reactions = %+v", ownerReactions)
	}
	if len(peerReactions) != 1 || peerReactions[0].ReactedByMe || peerReactions[0].Emoji != "🔥" {
		t.Fatalf("peer realtime reactions = %+v", peerReactions)
	}
}
