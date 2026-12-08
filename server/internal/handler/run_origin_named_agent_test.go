package handler_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// A run that leads to a run of an agent shared with named members keeps the
// agent as the trigger: access to the agent follows the member who started the
// chain, acting in a member's name does not.
func TestChainedRunOfNamedAgentFollowsOriginMember(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	finishOpenRuns(t, f.server.Pool, f.ws)
	member, memberID := f.member(t, f.ws, "named-origin@example.com", "member")
	rt := f.bundle.Run.RuntimeID.String()
	first := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"NamedChainFirst","runtime_id":%q}`, rt))
	named := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"NamedChainShared","visibility":"members","shared_user_ids":[%q],"runtime_id":%q}`, memberID, rt))
	share := func(users string) {
		t.Helper()
		collaborationFields(t, f.projectFixture, "PATCH", "/api/agents/"+named, `{"shared_user_ids":[`+users+`]}`, http.StatusOK)
	}
	complete := func(id uuid.UUID) {
		t.Helper()
		if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, f.ws, id); err != nil {
			t.Fatal(err)
		}
	}
	// chain starts a member issue for the first agent, which mentions the shared agent.
	chain := func(title string) (issue string, queued uuid.UUID) {
		t.Helper()
		issue = fieldID(t, collaborationFields(t, member, "POST", "/api/issues", fmt.Sprintf(
			`{"title":%q,"status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, title, first), http.StatusCreated)["id"])
		hop1 := f.claim(t)
		resp, body := f.bearer(t, hop1.RunToken, "POST", "/api/issues/"+issue+"/comments", fmt.Sprintf(`{"body":"[@NamedChainShared](mention://agent/%s) go"}`, named))
		projectFields(t, resp, body, http.StatusCreated)
		if err := f.server.Pool.QueryRow(t.Context(), `SELECT id FROM runs WHERE workspace_id = $1 AND agent_id = $2 AND issue_id = $3 AND status = 'queued'`, f.ws, named, issue).Scan(&queued); err != nil {
			t.Fatalf("queued run of the shared agent: %v", err)
		}
		complete(hop1.Run.ID)
		return issue, queued
	}

	issue, queued := chain("Named chain")
	var triggerType, triggerID, origin string
	var appUser *string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT triggered_by_type, triggered_by_id::text, COALESCE(origin_user_id::text, ''), app_user_id::text FROM runs WHERE workspace_id = $1 AND id = $2`, f.ws, queued).
		Scan(&triggerType, &triggerID, &origin, &appUser); err != nil {
		t.Fatal(err)
	}
	if triggerType != "agent" || triggerID != first || origin != memberID.String() || appUser != nil {
		t.Fatalf("chained run trigger = %s %s, origin %s, app user %v; want agent %s, origin %s, no app user", triggerType, triggerID, origin, appUser, first, memberID)
	}

	// The chained run works while the origin member may use the agent, without the member's personal powers.
	hop2 := f.claim(t)
	if hop2.Run.ID != queued {
		t.Fatalf("claimed %s, want %s", hop2.Run.ID, queued)
	}
	resp, body := f.bearer(t, hop2.RunToken, "GET", "/api/issues/"+issue, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chained run reading its issue = %d %s", resp.StatusCode, body)
	}
	resp, body = f.bearer(t, hop2.RunToken, "GET", "/api/runs/"+queued.String(), "")
	if fields := projectFields(t, resp, body, http.StatusOK); string(fields["triggered_by_type"]) != `"agent"` {
		t.Fatalf("chained run trigger as read back: %s", body)
	}
	resp, body = f.bearer(t, hop2.RunToken, "GET", "/api/inbox", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Losing access stops a running chained run ...
	share("")
	resp, body = f.bearer(t, hop2.RunToken, "GET", "/api/issues/"+issue, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("chained run after the origin lost the agent = %d %s", resp.StatusCode, body)
	}
	complete(hop2.Run.ID)
	share(fmt.Sprintf("%q", memberID))

	// ... and a queued one.
	_, pending := chain("Revoked before claim")
	share("")
	resp, body = f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", fmt.Sprintf(`{"runtime_id":%q,"generation":%d}`, rt, f.bundle.Run.Generation), f.ws.String())
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("claim after the origin lost the agent = %d %s", resp.StatusCode, body)
	}
	assertRunEnded(t, f, pending, "failed", "agent_access_revoked")
	share(fmt.Sprintf("%q", memberID))

	// The origin member leaving the workspace stops a queued chained run.
	_, afterLeave := chain("Origin leaves")
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/members/"+memberID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove origin member = %d %s", resp.StatusCode, body)
	}
	assertRunEnded(t, f, afterLeave, "cancelled", "trigger_member_removed")
}

func assertRunEnded(t *testing.T, f runAuthFixture, id uuid.UUID, status, reason string) {
	t.Helper()
	var gotStatus, gotReason string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT status, failure_message FROM runs WHERE workspace_id = $1 AND id = $2`, f.ws, id).Scan(&gotStatus, &gotReason); err != nil {
		t.Fatal(err)
	}
	if gotStatus != status || gotReason != reason {
		t.Errorf("run %s = %s %q, want %s %q", id, gotStatus, gotReason, status, reason)
	}
}
