package handler_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// privateProjectFixture holds a workspace where a member keeps a private project
// and another member stays outside it. Every private record carries a marker word.
type privateProjectFixture struct {
	runAuthFixture
	outsider   projectFixture
	outsiderID uuid.UUID
	insider    projectFixture
	insiderID  uuid.UUID
	runtimeID  string

	project, issue, subIssue, run, doc, attachment, squad, agent string
	publicProject                                                string
	markers                                                      []string
}

func (p privateProjectFixture) privateIDs() []string {
	return []string{p.project, p.issue, p.subIssue, p.run, p.doc, p.attachment}
}

func newPrivateProjectFixture(t *testing.T) privateProjectFixture {
	t.Helper()
	p := privateProjectFixture{runAuthFixture: newRunAuthFixture(t)}
	p.runtimeID = p.bundle.Run.RuntimeID.String()
	p.markers = []string{"QuartzProjectMarker", "TopazIssueMarker", "JasperSubIssueMarker", "GarnetFailureMarker", "AmberDocMarker", "BerylAttachmentMarker", "CitrineCommentMarker", "OpalTranscriptMarker"}
	p.insider, p.insiderID = p.member(t, p.ws, "insider-vis@example.com", "admin")
	p.outsider, p.outsiderID = p.member(t, p.ws, "outsider-vis@example.com", "member")

	p.agent = createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisWorker","runtime_id":%q}`, p.runtimeID))
	leader := createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisLeader","runtime_id":%q}`, p.runtimeID))
	p.squad = fieldID(t, nestedFields(t, collaborationFields(t, p.projectFixture, "POST", "/api/squads", squadRequestBody("VisSquad", leader), http.StatusCreated)["squad"])["id"])
	collaborationFields(t, p.projectFixture, "PATCH", "/api/members/"+p.insiderID.String(), `{"role":"member"}`, http.StatusOK)

	p.publicProject = fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/projects", `{"name":"OpenProject","visibility":"workspace"}`, http.StatusCreated)["id"])
	p.project = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/projects", `{"name":"QuartzProjectMarker","visibility":"private"}`, http.StatusCreated)["id"])
	p.issue = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"TopazIssueMarker","project_id":%q,"status_key":"in_progress","assignee":{"type":"squad","id":%q}}`, p.project, p.squad), http.StatusCreated)["id"])
	p.subIssue = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"JasperSubIssueMarker","parent_id":%q,"status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, p.issue, p.agent), http.StatusCreated)["id"])
	if err := p.server.Pool.QueryRow(t.Context(), `SELECT id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2 AND agent_id = $3`, p.ws, p.subIssue, p.agent).Scan(&p.run); err != nil {
		t.Fatal(err)
	}
	if _, err := p.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'failed', failure_kind = 'permanent', failure_message = 'GarnetFailureMarker',
		started_at = now() - interval '1 minute', finished_at = now() WHERE workspace_id = $1 AND id = $2`, p.ws, p.run); err != nil {
		t.Fatal(err)
	}
	if _, err := p.server.Pool.Exec(t.Context(), `INSERT INTO run_events (workspace_id, run_id, seq, kind, payload, created_at)
		VALUES ($1, $2, 1, 'message', '{"type":"block","text":"OpalTranscriptMarker"}', now())`, p.ws, p.run); err != nil {
		t.Fatal(err)
	}
	p.doc = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/docs", fmt.Sprintf(`{"title":"AmberDocMarker","content":"AmberDocMarker body","project_id":%q}`, p.project), http.StatusCreated)["id"])
	p.attachment = uploadAttachment(t, p.insider, "beryl.txt", []byte("BerylAttachmentMarker"))
	collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/comments", fmt.Sprintf(`{"body":"CitrineCommentMarker","attachment_ids":[%q]}`, p.attachment), http.StatusCreated)
	finishOpenRuns(t, p.server.Pool, p.ws)
	return p
}

// finishOpenRuns completes the runs setup left queued so a later claim picks the run a test enqueues.
func finishOpenRuns(t *testing.T, pool *pgxpool.Pool, ws uuid.UUID) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE runs SET status = 'completed', finished_at = now() WHERE workspace_id = $1 AND status IN ('queued', 'claimed', 'running')`, ws); err != nil {
		t.Fatal(err)
	}
}

// chainedOutsiderRun returns the token of a run two hops into a chain the outsider started on a public issue.
func (p privateProjectFixture) chainedOutsiderRun(t *testing.T) string {
	t.Helper()
	first := createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisChainFirst","runtime_id":%q}`, p.runtimeID))
	second := createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisChainSecond","runtime_id":%q}`, p.runtimeID))
	issue := fieldID(t, collaborationFields(t, p.outsider, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"Outsider chain","project_id":%q,"status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, p.publicProject, first), http.StatusCreated)["id"])
	hop1 := p.claim(t)
	if hop1.Run.IssueID.String() != issue {
		t.Fatalf("claimed %+v, want the outsider's issue %s", hop1.Run, issue)
	}
	resp, body := p.bearer(t, hop1.RunToken, "POST", "/api/issues/"+issue+"/comments", fmt.Sprintf(`{"body":"[@VisChainSecond](mention://agent/%s) next"}`, second))
	projectFields(t, resp, body, http.StatusCreated)
	if _, err := p.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'completed' WHERE workspace_id = $1 AND id = $2`, p.ws, hop1.Run.ID); err != nil {
		t.Fatal(err)
	}
	hop2 := p.claim(t)
	if hop2.Run.AgentID.String() != second {
		t.Fatalf("claimed %+v, want the second hop", hop2.Run)
	}
	return hop2.RunToken
}
