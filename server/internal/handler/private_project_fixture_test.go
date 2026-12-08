package handler_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// privateProjectFixture holds a workspace where a member keeps a private project
// and another member (plus a non-owner admin) stays outside it. Every private record carries a marker word.
type privateProjectFixture struct {
	runAuthFixture
	outsider        projectFixture
	outsiderID      uuid.UUID
	outsiderAdmin   projectFixture
	outsiderAdminID uuid.UUID
	insider         projectFixture
	insiderID       uuid.UUID
	runtimeID       string

	project, issue, subIssue, run, doc, attachment, unboundAttachment, deliverableAttachment, squad, agent string
	comment, docComment, deliverable, autopilot, wakeup, resource, pr               string
	publicProject                                                                   string
	markers                                                                         []string
}

func (p privateProjectFixture) privateIDs() []string {
	ids := []string{p.project, p.issue, p.subIssue, p.run, p.doc, p.attachment}
	for _, extra := range []string{p.unboundAttachment, p.deliverableAttachment, p.comment, p.docComment, p.deliverable, p.autopilot, p.wakeup, p.resource, p.pr} {
		if extra != "" {
			ids = append(ids, extra)
		}
	}
	return ids
}

func newPrivateProjectFixture(t *testing.T) privateProjectFixture {
	t.Helper()
	p := privateProjectFixture{runAuthFixture: newRunAuthFixture(t)}
	p.runtimeID = p.bundle.Run.RuntimeID.String()
	p.markers = []string{
		"QuartzProjectMarker", "TopazIssueMarker", "JasperSubIssueMarker", "GarnetFailureMarker",
		"AmberDocMarker", "BerylAttachmentMarker", "CitrineCommentMarker", "OpalTranscriptMarker",
		"PearlUnboundMarker", "PeridotDocCommentMarker", "RubyDeliverableMarker", "SapphireAutopilotMarker",
		"EmeraldWakeupMarker", "TurquoiseResourceMarker", "ObsidianPRMarker",
	}
	p.insider, p.insiderID = p.member(t, p.ws, "insider-vis@example.com", "admin")
	p.outsider, p.outsiderID = p.member(t, p.ws, "outsider-vis@example.com", "member")
	p.outsiderAdmin, p.outsiderAdminID = p.member(t, p.ws, "outsider-admin-vis@example.com", "admin")

	p.agent = createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisWorker","runtime_id":%q}`, p.runtimeID))
	leader := createAgent(t, p.projectFixture, fmt.Sprintf(`{"name":"VisLeader","runtime_id":%q}`, p.runtimeID))
	p.squad = fieldID(t, nestedFields(t, collaborationFields(t, p.projectFixture, "POST", "/api/squads", squadRequestBody("VisSquad", leader), http.StatusCreated)["squad"])["id"])

	p.publicProject = fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/projects", `{"name":"OpenProject","visibility":"workspace"}`, http.StatusCreated)["id"])
	p.project = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/projects", `{"name":"QuartzProjectMarker","visibility":"private"}`, http.StatusCreated)["id"])
	p.autopilot = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/autopilots", fmt.Sprintf(
		`{"name":"SapphireAutopilotMarker","trigger_kind":"schedule","cron_expression":"0 9 * * *","timezone":"UTC","project_id":%q,"assignee_type":"agent","assignee_id":%q,"issue_title_template":"SapphireAutopilotMarker task"}`, p.project, p.agent), http.StatusCreated)["id"])
	collaborationFields(t, p.projectFixture, "PATCH", "/api/members/"+p.insiderID.String(), `{"role":"member"}`, http.StatusOK)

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
	p.docComment = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/docs/"+p.doc+"/comments", `{"body":"PeridotDocCommentMarker"}`, http.StatusCreated)["id"])
	p.attachment = uploadAttachment(t, p.insider, "beryl.txt", []byte("BerylAttachmentMarker"))
	p.unboundAttachment = uploadAttachment(t, p.insider, "pearl.txt", []byte("PearlUnboundMarker"))
	p.comment = fieldID(t, nestedFields(t, collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/comments", fmt.Sprintf(`{"body":"CitrineCommentMarker","attachment_ids":[%q]}`, p.attachment), http.StatusCreated)["comment"])["id"])
	p.deliverableAttachment = uploadAttachment(t, p.insider, "ruby.txt", []byte("RubyDeliverableMarker"))
	p.deliverable = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/deliverables", fmt.Sprintf(
		`{"title":"RubyDeliverableMarker","attachment_id":%q}`, p.deliverableAttachment), http.StatusCreated)["id"])
	p.wakeup = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/wakeups", fmt.Sprintf(
		`{"agent_id":%q,"delay_minutes":60,"prompt":"EmeraldWakeupMarker"}`, p.agent), http.StatusCreated)["id"])
	p.resource = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/projects/"+p.project+"/resources",
		`{"kind":"repository","ref":{"url":"https://github.com/acme/turquoise.git"},"label":"TurquoiseResourceMarker"}`, http.StatusCreated)["id"])
	p.pr = fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/pull-requests",
		`{"url":"https://github.com/acme/private-repo/pull/42","title":"ObsidianPRMarker"}`, http.StatusCreated)["id"])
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
