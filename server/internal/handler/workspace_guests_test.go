package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
)

// guestFixture is a workspace with three projects and a guest who accepted an
// invite to two of them: shared (workspace-visible) and private.
type guestFixture struct {
	issueFixture
	guest                   projectFixture
	guestID                 uuid.UUID
	shared, hidden, private string
	pat                     string
	agent                   string
}

func newGuestFixture(t *testing.T) guestFixture {
	t.Helper()
	f := guestFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	f.agent = createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Builder","runtime_id":%q,"instructions":"secret playbook"}`, rt.ID))
	f.shared = guestProjectID(t, f, `{"name":"Client portal"}`)
	f.hidden = guestProjectID(t, f, `{"name":"Internal roadmap"}`)
	f.private = guestProjectID(t, f, `{"name":"Private launch","visibility":"private"}`)
	token := f.guestInvite(t, f.shared, f.private)
	client, csrf := loginClientForEmail(t, f.server, "guest@example.com")
	resp, body := authRequest(t, client, f.server, "POST", "/api/invites/"+token+"/accept", "", csrf)
	issueField(t, nestedFields(t, projectFields(t, resp, body, 200)["workspace"]), "role", `"guest"`)
	f.guest = projectFixture{f.server, client, csrf, f.ws}
	var id uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id FROM users WHERE email = 'guest@example.com'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.guestID = id
	return f
}

func guestProjectID(t *testing.T, f guestFixture, input string) string {
	t.Helper()
	path, _ := f.projectFixture.create(t, input)
	return strings.TrimPrefix(path, "/")
}

func (f guestFixture) guestInvite(t *testing.T, projects ...string) string {
	t.Helper()
	ids, _ := json.Marshal(projects)
	created := collaborationFields(t, f.projectFixture, "POST", "/api/workspace/invites", fmt.Sprintf(`{"role":"guest","project_ids":%s}`, ids), 201)
	url := teamModeString(t, created["invite_url"])
	return url[strings.LastIndex(url, "/invite/")+len("/invite/"):]
}

func listIDs(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var ids []string
	for _, row := range attachmentRows(t, raw) {
		ids = append(ids, fieldID(t, row["id"]))
	}
	slices.Sort(ids)
	return ids
}

func sortedIDs(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func TestGuestInviteValidation(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectFixture.create(t, `{"name":"Portal"}`)
	project = strings.TrimPrefix(project, "/")
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = uuid.NewString()
	}
	many, _ := json.Marshal(tooMany)
	for _, tc := range []struct{ body, field string }{
		{`{"role":"guest"}`, "project_ids"},
		{`{"role":"guest","project_ids":[]}`, "project_ids"},
		{fmt.Sprintf(`{"role":"guest","project_ids":[%q]}`, uuid.NewString()), "project_ids"},
		{fmt.Sprintf(`{"role":"guest","project_ids":%s}`, many), "project_ids"},
		{fmt.Sprintf(`{"role":"member","project_ids":[%q]}`, project), "project_ids"},
	} {
		resp, body := collaborationRequest(t, f.projectFixture, "POST", "/api/workspace/invites", tc.body)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	created := collaborationFields(t, f.projectFixture, "POST", "/api/workspace/invites", fmt.Sprintf(`{"role":"guest","project_ids":[%q,%q]}`, project, project), 201)
	invite := nestedFields(t, created["invite"])
	issueField(t, invite, "role", `"guest"`)
	issueField(t, invite, "project_ids", fmt.Sprintf(`[%q]`, project))
	listed := collaborationFields(t, f.projectFixture, "GET", "/api/workspace/invites", "", 200)
	issueField(t, attachmentRows(t, listed["invites"])[0], "project_ids", fmt.Sprintf(`[%q]`, project))
}

func TestGuestSeesOnlyGrantedProjects(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	members := collaborationFields(t, f.projectFixture, "GET", "/api/members", "", 200)
	for _, row := range attachmentRows(t, members["members"]) {
		switch fieldID(t, row["user_id"]) {
		case f.guestID.String():
			issueField(t, row, "role", `"guest"`)
			issueField(t, row, "project_count", "2")
		default:
			if _, ok := row["project_count"]; ok {
				t.Errorf("member row reports project_count: %v", row)
			}
		}
	}

	projects := collaborationFields(t, f.guest, "GET", "/api/projects", "", 200)
	if got, want := listIDs(t, projects["projects"]), sortedIDs(f.shared, f.private); !slices.Equal(got, want) {
		t.Fatalf("guest projects = %v, want %v", got, want)
	}
	resp, body := collaborationRequest(t, f.guest, "GET", "/api/projects/"+f.hidden, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	collaborationFields(t, f.guest, "GET", "/api/projects/"+f.private, "", 200)

	shared, _ := f.create(t, fmt.Sprintf(`{"title":"Portal bug zebra","project_id":%q}`, f.shared))
	hidden, _ := f.create(t, fmt.Sprintf(`{"title":"Roadmap zebra","project_id":%q}`, f.hidden))
	loose, _ := f.create(t, `{"title":"Workspace zebra"}`)
	issues := collaborationFields(t, f.guest, "GET", "/api/issues", "", 200)
	if got := listIDs(t, issues["issues"]); !slices.Equal(got, []string{strings.TrimPrefix(shared, "/")}) {
		t.Fatalf("guest issues = %v", got)
	}
	for _, path := range []string{hidden, loose} {
		resp, body := collaborationRequest(t, f.guest, "GET", "/api/issues"+path, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
		resp, body = collaborationRequest(t, f.guest, "GET", "/api/issues"+path+"/comments", "")
		assertStatusError(t, resp, body, 404, "not_found", "")
	}

	sharedDoc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", fmt.Sprintf(`{"title":"Portal zebra notes","project_id":%q}`, f.shared), 201)
	looseDoc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{"title":"Workspace zebra notes"}`, 201)
	docs := collaborationFields(t, f.guest, "GET", "/api/docs", "", 200)
	if got := listIDs(t, docs["docs"]); !slices.Equal(got, []string{fieldID(t, sharedDoc["id"])}) {
		t.Fatalf("guest docs = %v", got)
	}
	resp, body = collaborationRequest(t, f.guest, "GET", "/api/docs/"+fieldID(t, looseDoc["id"]), "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	search := collaborationFields(t, f.guest, "GET", "/api/search?q=zebra", "", 200)
	for _, row := range attachmentRows(t, search["results"]) {
		if title := string(row["title"]); strings.Contains(title, "Roadmap") || strings.Contains(title, "Workspace") {
			t.Errorf("guest search leaked %s", title)
		}
	}
	if len(attachmentRows(t, search["results"])) != 2 {
		t.Errorf("guest search = %s", search["results"])
	}

	resp, body = collaborationRequest(t, f.guest, "POST", "/api/issues", `{"title":"No project"}`)
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	resp, body = collaborationRequest(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Hidden","project_id":%q}`, f.hidden))
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	created := collaborationFields(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Guest report","project_id":%q}`, f.private), 201)
	path := "/api/issues/" + fieldID(t, created["id"])
	resp, body = collaborationRequest(t, f.guest, "PATCH", path, `{"project_id":null}`)
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	resp, body = collaborationRequest(t, f.guest, "PATCH", path, fmt.Sprintf(`{"project_id":%q}`, f.hidden))
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	collaborationFields(t, f.guest, "PATCH", path, fmt.Sprintf(`{"project_id":%q,"title":"Moved report"}`, f.shared), 200)
	collaborationFields(t, f.guest, "POST", path+"/move", `{"status_key":"in_progress"}`, 200)
	resp, body = collaborationRequest(t, f.guest, "POST", "/api/docs", `{"title":"Loose guest doc"}`)
	assertStatusError(t, resp, body, 400, "validation", "project_id")
	collaborationFields(t, f.guest, "POST", "/api/docs", fmt.Sprintf(`{"title":"Guest doc","project_id":%q}`, f.shared), 201)
}

func TestGuestCannotInvokeAgents(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	squad := collaborationFields(t, f.projectFixture, "POST", "/api/squads", squadRequestBody("Crew", f.agent), 201)
	squadID := fieldID(t, nestedFields(t, squad["squad"])["id"])
	for _, assignee := range []string{
		fmt.Sprintf(`{"type":"agent","id":%q}`, f.agent),
		fmt.Sprintf(`{"type":"squad","id":%q}`, squadID),
	} {
		resp, body := collaborationRequest(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Delegate","project_id":%q,"assignee":%s}`, f.shared, assignee))
		assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")
	}
	issue := collaborationFields(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Plain","project_id":%q}`, f.shared), 201)
	path := "/api/issues/" + fieldID(t, issue["id"])
	resp, body := collaborationRequest(t, f.guest, "PATCH", path, fmt.Sprintf(`{"assignee":{"type":"agent","id":%q}}`, f.agent))
	assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")

	mentions := []string{
		fmt.Sprintf(`[@Builder](mention://agent/%s) please`, f.agent),
		fmt.Sprintf(`[@Crew](mention://squad/%s) please`, squadID),
		`[@all](mention://all/all) please`,
	}
	for _, text := range mentions {
		resp, body = collaborationRequest(t, f.guest, "POST", path+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(text)))
		assertStatusError(t, resp, body, 403, "guest_mention_forbidden", "")
		if !strings.Contains(body, "guests cannot mention agents, squads, or everyone") {
			t.Errorf("mention error message = %s", body)
		}
		resp, body = collaborationRequest(t, f.guest, "PATCH", path, fmt.Sprintf(`{"description":%s}`, jsonString(text)))
		assertStatusError(t, resp, body, 403, "guest_mention_forbidden", "")
		resp, body = collaborationRequest(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Mention","project_id":%q,"description":%s}`, f.shared, jsonString(text)))
		assertStatusError(t, resp, body, 403, "guest_mention_forbidden", "")
	}
	resp, body = collaborationRequest(t, f.guest, "POST", path+"/comments", fmt.Sprintf(`{"body":"look","steer_agent_id":%q}`, f.agent))
	assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")

	// An issue a member gave to an agent: the guest's comment is kept for people.
	assigned, _ := f.create(t, fmt.Sprintf(`{"title":"Agent work","project_id":%q,"assignee":{"type":"agent","id":%q}}`, f.shared, f.agent))
	countRuns := func() int {
		t.Helper()
		var n int
		if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM runs WHERE workspace_id = $1", f.ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := countRuns()
	if before == 0 {
		t.Fatal("member assignment queued no run")
	}
	posted := collaborationFields(t, f.guest, "POST", "/api/issues"+assigned+"/comments", `{"body":"Any update?"}`, 201)
	issueField(t, posted, "triggered_runs", "[]")
	issueField(t, nestedFields(t, posted["comment"]), "is_note", "true")
	if got := countRuns(); got != before {
		t.Fatalf("guest comment changed runs from %d to %d", before, got)
	}
	resp, body = collaborationRequest(t, f.guest, "PATCH", "/api/issues"+assigned, `{"title":"Agent work, renamed"}`)
	projectFields(t, resp, body, 200)
	resp, body = collaborationRequest(t, f.guest, "PATCH", "/api/comments/"+fieldID(t, nestedFields(t, posted["comment"])["id"]),
		fmt.Sprintf(`{"body":%s,"revision":1}`, jsonString(mentions[0])))
	assertStatusError(t, resp, body, 403, "guest_mention_forbidden", "")

	// A workflow step owned by an agent cannot be entered by a guest.
	project, _ := f.projectWithWorkflow(t, fmt.Sprintf(`{"name":"Agent steps","steps":[
		{"status_key":"todo"},{"status_key":"in_progress","handler":{"type":"agent","id":%q}},
		{"status_key":"done"},{"status_key":"cancelled"}]}`, f.agent))
	resp, body = collaborationRequest(t, f.projectFixture, "PUT", "/api/members/"+f.guestID.String()+"/projects", fmt.Sprintf(`{"project_ids":[%q,%q]}`, f.shared, project))
	projectFields(t, resp, body, 200)
	stepped := collaborationFields(t, f.guest, "POST", "/api/issues", fmt.Sprintf(`{"title":"Stepped","project_id":%q}`, project), 201)
	resp, body = collaborationRequest(t, f.guest, "POST", "/api/issues/"+fieldID(t, stepped["id"])+"/move", `{"status_key":"in_progress"}`)
	assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")
	if got := countRuns(); got != before {
		t.Fatalf("guest actions changed runs from %d to %d", before, got)
	}

	doc := collaborationFields(t, f.guest, "POST", "/api/docs", fmt.Sprintf(`{"title":"Spec","project_id":%q}`, f.shared), 201)
	docPath := "/api/docs/" + fieldID(t, doc["id"])
	for _, text := range mentions {
		resp, body = collaborationRequest(t, f.guest, "POST", docPath+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(text)))
		assertStatusError(t, resp, body, 403, "guest_mention_forbidden", "")
	}
	resp, body = collaborationRequest(t, f.guest, "POST", docPath+"/comments", fmt.Sprintf(`{"body":"hi","mention_agent_id":%q}`, f.agent))
	assertStatusError(t, resp, body, 403, "guest_agent_forbidden", "")
	thread := collaborationFields(t, f.projectFixture, "POST", docPath+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(mentions[0])), 201)
	agentTurns := countRuns()
	if agentTurns == before {
		t.Fatal("member doc mention queued no discussion run")
	}
	collaborationFields(t, f.guest, "POST", docPath+"/comments", fmt.Sprintf(`{"body":"Thanks","parent_id":%q}`, fieldID(t, thread["id"])), 201)
	if got := countRuns(); got != agentTurns {
		t.Fatalf("guest reply in an agent thread changed runs from %d to %d", agentTurns, got)
	}
}

func TestGuestForbiddenSurfaces(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/chats", ""},
		{"POST", "/api/chats", `{}`},
		{"GET", "/api/chats/summary", ""},
		{"POST", "/api/agents", `{"name":"Nope"}`},
		{"PATCH", "/api/agents/" + f.agent, `{"name":"Nope"}`},
		{"POST", "/api/squads", `{}`},
		{"GET", "/api/squads", ""},
		{"GET", "/api/squads/" + uuid.NewString(), ""},
		{"GET", "/api/agents/" + f.agent, ""},
		{"GET", "/api/agents/" + f.agent + "/skills", ""},
		{"GET", "/api/runtimes", ""},
		{"GET", "/api/autopilots", ""},
		{"GET", "/api/skills", ""},
		{"GET", "/api/mcp-servers", ""},
		{"GET", "/api/plugins", ""},
		{"GET", "/api/webhooks", ""},
		{"PATCH", "/api/workspace", `{"name":"Nope"}`},
		{"GET", "/api/workspace/code-settings", ""},
		{"POST", "/api/projects", `{"name":"Nope"}`},
		{"PATCH", "/api/projects/" + f.shared, `{"name":"Nope"}`},
		{"POST", "/api/projects/" + f.shared + "/archive", ""},
		{"DELETE", "/api/projects/" + f.shared, ""},
		{"GET", "/api/projects/" + f.shared + "/resources", ""},
		{"GET", "/api/issue-views", ""},
		{"GET", "/api/runs", ""},
		{"GET", "/api/usage/summary", ""},
		{"GET", "/api/dashboard/summary", ""},
		{"GET", "/api/workspace/invites", ""},
		{"PUT", "/api/members/" + f.guestID.String() + "/projects", `{"project_ids":[]}`},
	} {
		resp, body := collaborationRequest(t, f.guest, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s = %d %s, want 403", tc.method, tc.path, resp.StatusCode, body)
		}
	}
}

func TestGuestDirectoryFollowsProjectGrants(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	otherAgent := createAgent(t, f.projectFixture, `{"name":"Internal builder"}`)
	f.create(t, fmt.Sprintf(`{"title":"Internal","project_id":%q,"assignee":{"type":"agent","id":%q}}`, f.hidden, otherAgent))
	visible, _ := f.create(t, fmt.Sprintf(`{"title":"Client issue","project_id":%q,"assignee":{"type":"agent","id":%q}}`, f.shared, f.agent))
	runAgent := createAgent(t, f.projectFixture, `{"name":"Past runner"}`)
	testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, AgentID: uuid.MustParse(runAgent), IssueID: uuid.MustParse(strings.TrimPrefix(visible, "/")), CreatedAt: time.Now(),
	})
	agents := collaborationFields(t, f.guest, "GET", "/api/agents?include_archived=true", "", 200)
	if got := listIDs(t, agents["agents"]); !slices.Equal(got, sortedIDs(f.agent, runAgent)) {
		t.Errorf("guest agent identities = %v", got)
	}
	for _, row := range attachmentRows(t, agents["agents"]) {
		issueField(t, row, "instructions", `""`)
		issueField(t, row, "runtime_id", "null")
	}
	_, hiddenGuest := f.member(t, f.ws, "elsewhere@example.com", "guest")
	_, partner := f.member(t, f.ws, "partner@example.com", "guest")
	_, full := f.member(t, f.ws, "teammate@example.com", "member")
	for _, grant := range []struct {
		id      uuid.UUID
		project string
	}{{hiddenGuest, f.hidden}, {partner, f.shared}} {
		collaborationFields(t, f.projectFixture, "PUT", "/api/members/"+grant.id.String()+"/projects",
			fmt.Sprintf(`{"project_ids":[%q]}`, grant.project), 200)
	}
	var ids []string
	listed := collaborationFields(t, f.guest, "GET", "/api/members", "", 200)
	for _, row := range attachmentRows(t, listed["members"]) {
		ids = append(ids, fieldID(t, row["user_id"]))
	}
	if slices.Contains(ids, hiddenGuest.String()) || !slices.Contains(ids, partner.String()) ||
		!slices.Contains(ids, full.String()) || !slices.Contains(ids, f.guestID.String()) {
		t.Errorf("guest-visible members = %v", ids)
	}
}

func TestProjectLeadMustBeTransferredBeforeRemoval(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	lead, leadID := f.member(t, f.ws, "lead@example.com", "member")
	project, _ := f.projectFixture.create(t, fmt.Sprintf(`{"name":"Private","visibility":"private","lead":{"type":"member","id":%q}}`, leadID))
	path := "/api/projects" + project
	for _, actor := range []projectFixture{lead, f.projectFixture} {
		resp, body := collaborationRequest(t, actor, "DELETE", path+"/members/"+leadID.String(), "")
		assertStatusError(t, resp, body, http.StatusConflict, "project_lead_active", "")
	}
	collaborationFields(t, f.projectFixture, "PATCH", path, `{"lead":null}`, 200)
	resp, body := collaborationRequest(t, f.projectFixture, "DELETE", path+"/members/"+leadID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove former lead = %d %s", resp.StatusCode, body)
	}
}

func TestGuestRunsHideMachineDetails(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	issue, _ := f.create(t, fmt.Sprintf(`{"title":"Agent task","project_id":%q}`, f.shared))
	issueID := strings.TrimPrefix(issue, "/")
	runtimeID := uuid.New()
	run := testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, AgentID: uuid.MustParse(f.agent), IssueID: uuid.MustParse(issueID), RuntimeID: runtimeID,
		Status: "failed", CreatedAt: f.server.Clock.Now().Add(-time.Minute),
	})
	checkedRun := testutil.InsertRun(t, f.server.Pool, testutil.SeedRun{
		WorkspaceID: f.ws, AgentID: uuid.MustParse(f.agent), IssueID: uuid.MustParse(issueID), RuntimeID: runtimeID,
		Status: "completed", CreatedAt: f.server.Clock.Now().Add(-30 * time.Second),
	})
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET branch_name = 'baton/abc-1', failure_message = 'git worktree add /Users/alice/work/abc failed',
		failure_kind = 'workspace_setup', effective_model = 'frontier-x', evidence = 'check_failed', evidence_checks = 0 WHERE id = $1`, run); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET branch_name = 'baton/abc-2', effective_model = 'frontier-x',
		evidence = 'checked', evidence_checks = 2 WHERE id = $1`, checkedRun); err != nil {
		t.Fatal(err)
	}
	member := collaborationFields(t, f.projectFixture, "GET", "/api/issues"+issue+"/runs", "", 200)
	if !strings.Contains(string(member["runs"]), "baton/abc-1") {
		t.Fatalf("member runs lack branch: %s", member["runs"])
	}
	guest := collaborationFields(t, f.guest, "GET", "/api/issues"+issue+"/runs", "", 200)
	rows := attachmentRows(t, guest["runs"])
	if len(rows) != 2 {
		t.Fatalf("guest runs = %s", guest["runs"])
	}
	issueField(t, rows[0], "status", `"completed"`)
	issueField(t, rows[0], "evidence", `"checked"`)
	issueField(t, rows[0], "evidence_checks", `2`)
	issueField(t, rows[1], "status", `"failed"`)
	issueField(t, rows[1], "failure_kind", `"workspace_setup"`)
	issueField(t, rows[1], "evidence", `"check_failed"`)
	issueField(t, rows[1], "evidence_checks", `0`)
	for _, leak := range []string{"/Users/alice", "baton/abc-1", "baton/abc-2", runtimeID.String(), "frontier-x"} {
		if strings.Contains(string(guest["runs"]), leak) {
			t.Errorf("guest runs expose %q: %s", leak, guest["runs"])
		}
	}
	for _, suffix := range []string{"", "/events", "/export"} {
		resp, body := collaborationRequest(t, f.guest, "GET", "/api/runs/"+run.String()+suffix, "")
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	hidden, _ := f.create(t, fmt.Sprintf(`{"title":"Hidden task","project_id":%q}`, f.hidden))
	resp, body := collaborationRequest(t, f.guest, "GET", "/api/issues"+hidden+"/runs", "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestGuestProjectGrantsAndPromotion(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	path := "/api/members/" + f.guestID.String() + "/projects"
	got := collaborationFields(t, f.projectFixture, "GET", path, "", 200)
	want, _ := json.Marshal(sortedIDs(f.shared, f.private))
	issueField(t, got, "project_ids", string(want))

	admin, adminID := f.member(t, f.ws, "admin@example.com", "admin")
	member, memberID := f.member(t, f.ws, "member@example.com", "member")
	resp, body := collaborationRequest(t, member, "PUT", path, `{"project_ids":[]}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = collaborationRequest(t, admin, "PUT", path, fmt.Sprintf(`{"project_ids":[%q]}`, uuid.NewString()))
	assertStatusError(t, resp, body, 400, "validation", "project_ids")
	resp, body = collaborationRequest(t, admin, "PUT", path, `{}`)
	assertStatusError(t, resp, body, 400, "validation", "project_ids")
	resp, body = collaborationRequest(t, admin, "GET", "/api/members/"+memberID.String()+"/projects", "")
	assertStatusError(t, resp, body, 409, "member_not_guest", "")
	resp, body = collaborationRequest(t, admin, "PUT", "/api/members/"+adminID.String()+"/projects", `{"project_ids":[]}`)
	assertStatusError(t, resp, body, 409, "member_not_guest", "")

	replaced := collaborationFields(t, admin, "PUT", path, fmt.Sprintf(`{"project_ids":[%q,%q]}`, f.hidden, f.hidden), 200)
	issueField(t, replaced, "project_ids", fmt.Sprintf("[%q]", f.hidden))
	projects := collaborationFields(t, f.guest, "GET", "/api/projects", "", 200)
	if ids := listIDs(t, projects["projects"]); !slices.Equal(ids, []string{f.hidden}) {
		t.Fatalf("guest projects after grant = %v", ids)
	}

	// Project leads manage their members, not a guest's access.
	lead := collaborationFields(t, member, "POST", "/api/projects", `{"name":"Member project"}`, 201)
	leadProject := fieldID(t, lead["id"])
	resp, body = collaborationRequest(t, member, "POST", "/api/projects/"+leadProject+"/members", fmt.Sprintf(`{"user_id":%q}`, f.guestID))
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = collaborationRequest(t, member, "PATCH", "/api/projects/"+leadProject, fmt.Sprintf(`{"lead":{"type":"member","id":%q}}`, f.guestID))
	assertStatusError(t, resp, body, 400, "validation", "lead")

	resp, body = collaborationRequest(t, admin, "PATCH", "/api/members/"+memberID.String(), `{"role":"guest"}`)
	assertStatusError(t, resp, body, 400, "validation", "role")
	promoted := collaborationFields(t, admin, "PATCH", "/api/members/"+f.guestID.String(), `{"role":"member"}`, 200)
	issueField(t, nestedFields(t, promoted["member"]), "role", `"member"`)
	projects = collaborationFields(t, f.guest, "GET", "/api/projects", "", 200)
	if ids := listIDs(t, projects["projects"]); !slices.Contains(ids, f.shared) || !slices.Contains(ids, leadProject) {
		t.Fatalf("promoted member projects = %v", ids)
	}
	collaborationFields(t, f.guest, "GET", "/api/chats", "", 200)
	resp, body = collaborationRequest(t, admin, "GET", path, "")
	assertStatusError(t, resp, body, 409, "member_not_guest", "")
}

func TestDepartureImpactPermissionsAndCounts(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	_, target := f.member(t, f.ws, "departing@example.com", "member")
	admin, _ := f.member(t, f.ws, "admin@example.com", "admin")
	other, _ := f.member(t, f.ws, "other@example.com", "member")
	rt := testutil.InsertRuntime(t, f.server.Pool, f.ws, target, time.Now())
	testutil.InsertAgent(t, f.server.Pool, f.ws, target, rt, "Workspace agent", false)
	private := testutil.InsertAgent(t, f.server.Pool, f.ws, target, rt, "Personal agent", false)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE agents SET visibility='private' WHERE workspace_id=$1 AND id=$2", f.ws, private); err != nil {
		t.Fatal(err)
	}
	path := "/api/members/" + target.String() + "/departure-impact"
	for _, actor := range []projectFixture{f.projectFixture, admin} {
		got := collaborationFields(t, actor, "GET", path, "", 200)
		issueField(t, got, "runtimes", "1")
		issueField(t, got, "workspace_agents", "1")
		issueField(t, got, "private_agents", "1")
	}
	for _, actor := range []projectFixture{other, f.guest} {
		resp, body := collaborationRequest(t, actor, "GET", path, "")
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	self := collaborationFields(t, f.guest, "GET", "/api/members/"+f.guestID.String()+"/departure-impact", "", 200)
	for _, key := range []string{"autopilots", "workflows", "pending_reviews", "squads", "private_agents", "runtimes", "workspace_agents", "cancelled_runs", "private_views", "shared_views", "private_quick_actions", "app_connections"} {
		issueField(t, self, key, "0")
	}
}

func TestRemovedGuestLosesProjectAccess(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	resp, body := collaborationRequest(t, f.projectFixture, "DELETE", "/api/members/"+f.guestID.String(), "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove guest = %d %s", resp.StatusCode, body)
	}
	var rows int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM project_members WHERE workspace_id = $1 AND user_id = $2", f.ws, f.guestID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("project access rows after removal = %d, %v", rows, err)
	}
	// Leaving the only workspace signed the guest out; they sign in again to accept.
	if resp, _ := authRequest(t, f.guest.client, f.server, "GET", "/api/me", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("removed guest GET /api/me = %d, want 401", resp.StatusCode)
	}
	f.guest.client, f.guest.csrf = loginClientForEmail(t, f.server, "guest@example.com")
	token := f.guestInvite(t, f.hidden)
	resp, body = authRequest(t, f.guest.client, f.server, "POST", "/api/invites/"+token+"/accept", "", f.guest.csrf)
	projectFields(t, resp, body, 200)
	projects := collaborationFields(t, f.guest, "GET", "/api/projects", "", 200)
	if ids := listIDs(t, projects["projects"]); !slices.Equal(ids, []string{f.hidden}) {
		t.Fatalf("re-invited guest projects = %v", ids)
	}
}

func TestGuestSeesOnlyFoldersOfTheirProjects(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	folder := func(name, project string) string {
		t.Helper()
		created := collaborationFields(t, f.projectFixture, "POST", "/api/project-folders", fmt.Sprintf(`{"name":%q}`, name), 201)
		id := fieldID(t, created["id"])
		collaborationFields(t, f.projectFixture, "PATCH", "/api/projects/"+project, fmt.Sprintf(`{"folder_id":%q}`, id), 200)
		return id
	}
	client := folder("Client work", f.shared)
	folder("Internal", f.hidden)
	listed := collaborationFields(t, f.guest, "GET", "/api/project-folders", "", 200)
	if ids := listIDs(t, listed["folders"]); !slices.Equal(ids, []string{client}) {
		t.Fatalf("guest folders = %v, want only %s", ids, client)
	}
	resp, body := collaborationRequest(t, f.guest, "POST", "/api/project-folders", `{"name":"Mine"}`)
	assertStatusError(t, resp, body, 403, "forbidden", "")
}

func TestGuestDownloadsDeliverablesOfTheirProjectsOnly(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	link := func(project string) string {
		t.Helper()
		issue, _ := f.create(t, fmt.Sprintf(`{"title":"Delivered","project_id":%q}`, project))
		deliverable := collaborationFields(t, f.projectFixture, "POST", "/api/issues"+issue+"/deliverables",
			`{"slot_key":"dashboard","title":"Dashboard","external_url":"https://staging.example.test/dashboard"}`, 201)
		return f.server.URL + "/api/deliverables/" + fieldID(t, deliverable["id"]) + "/download"
	}
	shared, hidden := link(f.shared), link(f.hidden)
	resp, _ := rawAuthedGetNoRedirect(t, f.guest.client, shared, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("guest download in a granted project = %d", resp.StatusCode)
	}
	resp, body := rawAuthedGetNoRedirect(t, f.guest.client, hidden, nil)
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Location") != "" {
		t.Fatalf("guest download in another project = %d %s", resp.StatusCode, body)
	}
	resp, _ = rawAuthedGetNoRedirect(t, f.client, hidden, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("owner download = %d", resp.StatusCode)
	}
}

func TestGuestRealtimeCarriesOnlyTheirProjects(t *testing.T) {
	t.Parallel()
	f := newGuestFixture(t)
	conn := openRealtime(t, f.guest)
	collaborationFields(t, f.projectFixture, "PATCH", "/api/projects/"+f.hidden, `{"name":"Secret codename"}`, 200)
	hidden, _ := f.create(t, fmt.Sprintf(`{"title":"Hidden launch","project_id":%q}`, f.hidden))
	shared, _ := f.create(t, fmt.Sprintf(`{"title":"Shared fix","project_id":%q}`, f.shared))
	var frames []string
	sawShared := false
	for !sawShared {
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, frame, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read after %s: %v", frames, err)
		}
		frames = append(frames, string(frame))
		sawShared = strings.Contains(string(frame), `"type":"activity:created"`) && strings.Contains(string(frame), strings.TrimPrefix(shared, "/"))
	}
	for _, frame := range frames {
		for _, leak := range []string{"Secret codename", "Hidden launch", strings.TrimPrefix(hidden, "/")} {
			if strings.Contains(frame, leak) {
				t.Errorf("guest frame leaks %q: %s", leak, frame)
			}
		}
	}
	if !strings.Contains(strings.Join(frames, "\n"), `{"type":"project:updated","workspace_id":"`+f.ws.String()) {
		t.Errorf("guest missed the project refresh hint: %s", frames)
	}
}
