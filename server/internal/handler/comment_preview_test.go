package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/auth"
)

func TestCommentRoutingPreviewBusy(t *testing.T) {
	f := newRunAuthFixture(t)
	path := f.issuePath + "/comments"
	input := fmt.Sprintf(`{"body":"[@Runner](mention://agent/%s)"}`, f.bundle.Run.AgentID)
	user := f.projectFixture
	before := collaborationFields(t, user, "GET", path, "", 200)
	preview := collaborationFields(t, user, "POST", path+"/preview", input, 200)
	rows := attachmentRows(t, preview["recipients"])
	if len(rows) != 1 {
		t.Fatalf("preview recipients = %s", preview["recipients"])
	}
	issueField(t, rows[0], "id", jsonString(f.bundle.Run.AgentID.String()))
	issueField(t, rows[0], "outcome", `"busy"`)
	after := collaborationFields(t, user, "GET", path, "", 200)
	sameRealtimeJSON(t, before["comments"], after["comments"])
	resp, body := collaborationRequest(t, user, "POST", path, input)
	assertStatusError(t, resp, body, 409, "busy_runs_require_action", "")
}

func TestCommentRoutingPreviewMatchesPosting(t *testing.T) {
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "preview-member@example.com", "member")
	agent := createAgent(t, f.projectFixture, `{"name":"Writer"}`)
	leader := createAgent(t, f.projectFixture, `{"name":"Team lead"}`)
	archivedAgent := createAgent(t, f.projectFixture, `{"name":"Retired lead"}`)
	makeSquad := func(name, leader string) string {
		t.Helper()
		response := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody(name, leader), 201)
		return fieldID(t, nestedFields(t, response["squad"])["id"])
	}
	squad := makeSquad("Delivery", leader)
	archivedSquad := makeSquad("Retired squad", leader)
	leaderUnavailable := makeSquad("Without its lead", archivedAgent)
	resp, body := agentRequest(t, f.projectFixture, "POST", "/"+archivedAgent+"/archive", "")
	projectFields(t, resp, body, 200)
	resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/squads/"+archivedSquad+"/archive", "")
	projectFields(t, resp, body, 200)

	mention := func(kind, id string) string {
		return fmt.Sprintf("[@Recipient](mention://%s/%s)", kind, id)
	}
	type scenario struct {
		name, body, status, assigneeType, assignee, replyAgent, replySquad string
		recipientType, recipientID, recipientName, outcome, reason         string
		runAgent, autoAssigneeType, autoAssignee                           string
	}
	for _, tc := range []scenario{
		{name: "agent mention auto assigns and queues even without a runtime", body: mention("agent", agent),
			recipientType: "agent", recipientID: agent, recipientName: "Writer", outcome: "start", reason: "routed",
			runAgent: agent, autoAssigneeType: "agent", autoAssignee: agent},
		{name: "squad mention auto assigns and queues for the leader", body: mention("squad", squad),
			recipientType: "squad", recipientID: squad, recipientName: "Delivery", outcome: "start", reason: "routed",
			runAgent: leader, autoAssigneeType: "squad", autoAssignee: squad},
		{name: "reply wakes the agent in the thread", body: "Please continue", replyAgent: agent,
			recipientType: "agent", recipientID: agent, recipientName: "Writer", outcome: "start", reason: "routed", runAgent: agent},
		{name: "plain comment goes to the assignee", body: "More context", assigneeType: "agent", assignee: agent,
			recipientType: "agent", recipientID: agent, recipientName: "Writer", outcome: "start", reason: "routed", runAgent: agent},
		{name: "plain comment goes to the assigned squad", body: "More context", assigneeType: "squad", assignee: squad,
			recipientType: "squad", recipientID: squad, recipientName: "Delivery", outcome: "start", reason: "routed", runAgent: leader},
		{name: "backlog suppresses squad mentions", body: mention("squad", squad), status: "backlog",
			recipientType: "squad", recipientID: squad, recipientName: "Delivery", outcome: "skipped", reason: "backlog"},
		{name: "backlog suppresses the assignee", body: "More context", status: "backlog", assigneeType: "agent", assignee: agent,
			recipientType: "agent", recipientID: agent, recipientName: "Writer", outcome: "skipped", reason: "backlog"},
		{name: "archived agents are skipped", body: mention("agent", archivedAgent),
			recipientType: "agent", recipientID: archivedAgent, recipientName: "Retired lead", outcome: "skipped", reason: "archived_agent"},
		{name: "archived squad thread authors are skipped", body: "Please continue", replyAgent: archivedAgent, replySquad: leaderUnavailable,
			recipientType: "agent", recipientID: archivedAgent, recipientName: "Retired lead", outcome: "skipped", reason: "archived_agent"},
		{name: "archived squads are skipped", body: mention("squad", archivedSquad),
			recipientType: "squad", recipientID: archivedSquad, recipientName: "Retired squad", outcome: "skipped", reason: "archived_squad"},
		{name: "squads without an active leader are skipped", body: mention("squad", leaderUnavailable),
			recipientType: "squad", recipientID: leaderUnavailable, recipientName: "Without its lead", outcome: "skipped", reason: "squad_leader_unavailable"},
		{name: "note mentions are skipped", body: "/note " + mention("agent", agent),
			recipientType: "agent", recipientID: agent, recipientName: "Writer", outcome: "skipped", reason: "note"},
		{name: "unassigned issue without a mention", body: "More context"},
		{name: "unknown actor id", body: mention("squad", uuid.NewString())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			create := map[string]any{"title": tc.name}
			if tc.status != "" {
				create["status_key"] = tc.status
			}
			if tc.assignee != "" {
				create["assignee"] = map[string]string{"type": tc.assigneeType, "id": tc.assignee}
			}
			createJSON, err := json.Marshal(create)
			if err != nil {
				t.Fatal(err)
			}
			path, issue := f.create(t, string(createJSON))
			path = "/api/issues" + path
			input := map[string]string{"body": tc.body}
			if tc.replyAgent != "" {
				var rootID uuid.UUID
				var squadID *uuid.UUID
				if tc.replySquad != "" {
					squadID = new(uuid.MustParse(tc.replySquad))
				}
				err := f.server.Pool.QueryRow(t.Context(), `
					INSERT INTO comments (workspace_id, issue_id, author_type, author_id, author_squad_id, body, created_at, updated_at)
					VALUES ($1, $2, 'agent', $3, $4, 'Agent reply', $5, $5) RETURNING id
				`, f.ws, uuid.MustParse(fieldID(t, issue["id"])), uuid.MustParse(tc.replyAgent), squadID, f.server.Clock.Now()).Scan(&rootID)
				if err != nil {
					t.Fatal(err)
				}
				input["reply_to_id"] = rootID.String()
			}
			commentJSON, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := func() [][]byte {
				t.Helper()
				var state [][]byte
				for _, suffix := range []string{"", "/comments", "/runs", "/activities"} {
					resp, body := collaborationRequest(t, member, "GET", path+suffix, "")
					projectFields(t, resp, body, 200)
					state = append(state, []byte(body))
				}
				return state
			}
			before := snapshot()
			preview := collaborationFields(t, member, "POST", path+"/comments/preview", string(commentJSON), 200)
			after := snapshot()
			for i := range before {
				sameRealtimeJSON(t, before[i], after[i])
			}
			if tc.recipientID == "" {
				issueField(t, preview, "recipients", "[]")
			} else {
				recipients := attachmentRows(t, preview["recipients"])
				if len(recipients) != 1 {
					t.Fatalf("preview recipients = %s", preview["recipients"])
				}
				for field, want := range map[string]string{
					"type": tc.recipientType, "id": tc.recipientID, "name": tc.recipientName, "outcome": tc.outcome, "reason": tc.reason,
				} {
					issueField(t, recipients[0], field, jsonString(want))
				}
			}
			posted := collaborationFields(t, member, "POST", path+"/comments", string(commentJSON), 201)
			if tc.runAgent == "" {
				issueField(t, posted, "triggered_runs", "[]")
				issueField(t, posted, "run_inputs", "[]")
			} else {
				runs := attachmentRows(t, posted["triggered_runs"])
				if len(runs) != 1 {
					t.Fatalf("posting queued runs = %s", posted["triggered_runs"])
				}
				issueField(t, runs[0], "agent_id", jsonString(tc.runAgent))
				issueField(t, runs[0], "status", `"queued"`)
			}
			if tc.autoAssignee != "" {
				updated := collaborationFields(t, member, "GET", path, "", 200)
				assignee := nestedFields(t, updated["assignee"])
				issueField(t, assignee, "type", jsonString(tc.autoAssigneeType))
				issueField(t, assignee, "id", jsonString(tc.autoAssignee))
			}
		})
	}
}

func TestCommentRoutingPreviewMemberAuthAndInput(t *testing.T) {
	f := newRunAuthFixture(t)
	path := f.issuePath + "/comments/preview"
	resp, body := f.runRequest(t, "POST", path, `{"body":"Message"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	for _, tc := range []struct{ input, field string }{
		{`{"body":""}`, "body"},
		{`{"body":42}`, "body"},
		{`{"body":"Message","reply_to_id":"invalid"}`, "reply_to_id"},
		{`{"body":"Message","reply_to_id":null}`, "reply_to_id"},
		{`{"body":"Message","busy_actions":{}}`, "busy_actions"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			resp, body := collaborationRequest(t, f.projectFixture, "POST", path, tc.input)
			assertStatusError(t, resp, body, 400, "validation", tc.field)
		})
	}
	t.Run("personal token usage timestamp is untouched", func(t *testing.T) {
		hash := auth.HashAccessToken(f.pat)
		usedAt := func() string {
			t.Helper()
			var last string
			if err := f.server.Pool.QueryRow(t.Context(), "SELECT last_used_at::text FROM access_tokens WHERE token_hash = $1", hash).Scan(&last); err != nil {
				t.Fatal(err)
			}
			return last
		}
		before := usedAt()
		resp, body := f.bearer(t, f.pat, "POST", path, `{"body":"Message"}`, f.ws.String())
		projectFields(t, resp, body, http.StatusOK)
		if after := usedAt(); after != before {
			t.Fatalf("preview updated PAT last_used_at from %s to %s", before, after)
		}
	})
}
