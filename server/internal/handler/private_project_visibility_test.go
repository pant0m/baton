package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// assertLooksMissing checks that a response about a hidden record matches the
// response about a record that does not exist, and names none of the hidden data.
func assertLooksMissing(t *testing.T, p privateProjectFixture, label string, hidden, missing *http.Response, hiddenBody, missingBody string) {
	t.Helper()
	if hidden.StatusCode != missing.StatusCode || hiddenBody != missingBody {
		t.Errorf("%s: hidden record answered %d %s, a missing one %d %s", label, hidden.StatusCode, hiddenBody, missing.StatusCode, missingBody)
	}
	assertNoPrivateData(t, p, label, hiddenBody)
}

func assertNoPrivateData(t *testing.T, p privateProjectFixture, label, body string) {
	t.Helper()
	for _, word := range append(p.markers, p.privateIDs()...) {
		if strings.Contains(body, word) {
			t.Errorf("%s returned %q: %s", label, word, body)
		}
	}
}

func TestRunComparisonFollowsIssueVisibility(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	own := fieldID(t, collaborationFields(t, p.outsider, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"Own work","project_id":%q,"assignee":{"type":"agent","id":%q}}`, p.publicProject, p.agent), http.StatusCreated)["id"])
	var ownRun string
	if err := p.server.Pool.QueryRow(t.Context(), `SELECT id::text FROM runs WHERE workspace_id = $1 AND issue_id = $2`, p.ws, own).Scan(&ownRun); err != nil {
		t.Fatal(err)
	}
	missing := uuid.NewString()
	for _, pair := range [][2]string{{ownRun, p.run}, {p.run, ownRun}, {p.run, p.run}} {
		hidden, hiddenBody := collaborationRequest(t, p.outsider, "GET", "/api/runs/compare?left="+pair[0]+"&right="+pair[1], "")
		left, right := pair[0], pair[1]
		if left == p.run {
			left = missing
		}
		if right == p.run {
			right = missing
		}
		absent, absentBody := collaborationRequest(t, p.outsider, "GET", "/api/runs/compare?left="+left+"&right="+right, "")
		assertLooksMissing(t, p, "compare "+pair[0]+" "+pair[1], hidden, absent, hiddenBody, absentBody)
	}
	resp, body := collaborationRequest(t, p.insider, "GET", "/api/runs/compare?left="+ownRun+"&right="+p.run, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("project member compare = %d %s", resp.StatusCode, body)
	}
}

func TestSquadGraphsShowOnlyVisibleIssues(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	resp, body := collaborationRequest(t, p.outsider, "GET", "/api/squads/"+p.squad+"/active-graph", "")
	var graph struct {
		Graphs []json.RawMessage `json:"graphs"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &graph) != nil || len(graph.Graphs) != 0 {
		t.Fatalf("outsider squad graph = %d %s", resp.StatusCode, body)
	}
	assertNoPrivateData(t, p, "squad graph", body)
	resp, body = collaborationRequest(t, p.insider, "GET", "/api/squads/"+p.squad+"/active-graph", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "JasperSubIssueMarker") {
		t.Fatalf("project member squad graph = %d %s", resp.StatusCode, body)
	}

	// A public parent whose sub-issue sits in the private project.
	parent := fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"Open parent","project_id":%q,"status_key":"in_progress","assignee":{"type":"squad","id":%q}}`, p.publicProject, p.squad), http.StatusCreated)["id"])
	fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/issues", fmt.Sprintf(`{"title":"Open child","parent_id":%q}`, parent), http.StatusCreated)["id"])
	hiddenChild := fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues", fmt.Sprintf(
		`{"title":"OnyxHiddenChildMarker","parent_id":%q,"project_id":%q}`, parent, p.project), http.StatusCreated)["id"])
	p.markers = append(p.markers, "OnyxHiddenChildMarker", hiddenChild)
	for _, path := range []string{"/api/squads/" + p.squad + "/active-graph", "/api/issues/" + parent + "/subtask-graph", "/api/issues/" + parent + "/children"} {
		resp, body = collaborationRequest(t, p.outsider, "GET", path, "")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Open child") {
			t.Fatalf("outsider %s = %d %s", path, resp.StatusCode, body)
		}
		assertNoPrivateData(t, p, path, body)
	}
}

func TestAgentWorkloadCountsOnlyVisibleRuns(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	read := func(body string) map[string]json.RawMessage {
		var out struct {
			Agents []map[string]json.RawMessage `json:"agents"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("workload body %s: %v", body, err)
		}
		for _, row := range out.Agents {
			if strings.Trim(string(row["agent_id"]), `"`) == p.agent {
				return row
			}
		}
		t.Fatalf("workload has no row for the agent: %s", body)
		return nil
	}
	resp, body := collaborationRequest(t, p.outsider, "GET", "/api/agents/workload", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("workload = %d %s", resp.StatusCode, body)
	}
	row := read(body)
	if string(row["run_count"]) != "0" || string(row["last_run_id"]) != "null" || strings.Trim(string(row["last_run_status"]), `"`) != "" {
		t.Errorf("outsider workload row = %v", row)
	}
	assertNoPrivateData(t, p, "workload", body)

	token := p.chainedOutsiderRun(t)
	resp, body = p.bearer(t, token, "GET", "/api/agents/workload", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chained workload = %d %s", resp.StatusCode, body)
	}
	assertNoPrivateData(t, p, "chained workload", body)

	resp, body = collaborationRequest(t, p.insider, "GET", "/api/agents/workload", "")
	if row := read(body); resp.StatusCode != http.StatusOK || strings.Trim(string(row["last_run_id"]), `"`) != p.run {
		t.Errorf("project member workload row = %v", row)
	}
}

func TestUsageAnalyticsCountsOnlyVisibleRuns(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	runCount := func(f projectFixture, path string) int64 {
		resp, body := collaborationRequest(t, f, "GET", path, "")
		var out struct {
			Totals struct {
				RunCount int64 `json:"run_count"`
			} `json:"totals"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("%s = %d %s", path, resp.StatusCode, body)
		}
		assertNoPrivateData(t, p, path, body)
		if f.client == p.outsider.client && strings.Contains(body, p.agent) {
			t.Errorf("%s lists the agent that only ran in the private project: %s", path, body)
		}
		return out.Totals.RunCount
	}
	for _, rangeKey := range []string{"7d", "30d", "all"} {
		usage := runCount(p.outsider, "/api/usage/summary?scope=issue&range="+rangeKey)
		if rangeKey != "all" {
			if dashboard := runCount(p.outsider, "/api/dashboard/summary?range="+rangeKey); usage != dashboard {
				t.Errorf("range %s: usage counts %d runs, the dashboard %d", rangeKey, usage, dashboard)
			}
		}
	}
	if outsider, insider := runCount(p.outsider, "/api/usage/summary"), runCount(p.insider, "/api/usage/summary"); outsider >= insider {
		t.Errorf("outsider counts %d runs, project member %d", outsider, insider)
	}
}

func TestProjectRoutesAnswerHiddenLikeMissing(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	missing := uuid.NewString()
	for _, sub := range []string{"", "/activities", "/progress", "/members", "/resources", "/subscription", "/workflow-preview"} {
		hidden, hiddenBody := collaborationRequest(t, p.outsider, "GET", "/api/projects/"+p.project+sub, "")
		absent, absentBody := collaborationRequest(t, p.outsider, "GET", "/api/projects/"+missing+sub, "")
		assertLooksMissing(t, p, "project"+sub, hidden, absent, hiddenBody, absentBody)
		absent, absentBody = collaborationRequest(t, p.projectFixture, "GET", "/api/projects/"+missing+sub, "")
		if absent.StatusCode != http.StatusNotFound {
			t.Errorf("owner reading missing project%s = %d %s", sub, absent.StatusCode, absentBody)
		}
	}
	for _, query := range []string{"/api/dashboard/summary?project_id=", "/api/plugins/" + uuid.NewString() + "/data/k?project_id="} {
		hidden, hiddenBody := collaborationRequest(t, p.outsider, "GET", query+p.project, "")
		absent, absentBody := collaborationRequest(t, p.outsider, "GET", query+missing, "")
		assertLooksMissing(t, p, query, hidden, absent, hiddenBody, absentBody)
	}
}

func TestRuntimeMetricsCountOnlyVisibleRuns(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	if _, err := p.server.Pool.Exec(t.Context(), `UPDATE runtimes SET sharing_mode = 'workspace' WHERE workspace_id = $1 AND id = $2`, p.ws, p.runtimeID); err != nil {
		t.Fatal(err)
	}
	runCount := func(f projectFixture) int64 {
		resp, body := collaborationRequest(t, f, "GET", "/api/runtimes/"+p.runtimeID+"/metrics?days=7", "")
		var out struct {
			Daily []struct {
				RunCount int64 `json:"run_count"`
			} `json:"daily"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("runtime metrics = %d %s", resp.StatusCode, body)
		}
		var total int64
		for _, day := range out.Daily {
			total += day.RunCount
		}
		return total
	}
	if outsider, insider := runCount(p.outsider), runCount(p.insider); outsider >= insider {
		t.Errorf("outsider counts %d runs on the runtime, project member %d", outsider, insider)
	}
}

func TestAutopilotRunsShowOnlyVisibleIssues(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	autopilot := fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/autopilots", fmt.Sprintf(
		`{"name":"Private report","trigger_kind":"webhook","project_id":%q,"issue_title_template":"Report","assignee_type":"agent","assignee_id":%q}`, p.project, p.agent), http.StatusCreated)["id"])
	run := collaborationFields(t, p.projectFixture, "POST", "/api/autopilots/"+autopilot+"/trigger", `{}`, http.StatusCreated)
	issue := fieldID(t, run["issue_id"])
	p.markers = append(p.markers, issue)
	// An autopilot bound to a private project is itself hidden from outsiders (INV-05).
	resp, body := collaborationRequest(t, p.outsider, "GET", "/api/autopilots/"+autopilot+"/runs", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider private autopilot runs = %d %s, want 404", resp.StatusCode, body)
	}
	assertNoPrivateData(t, p, "autopilot runs", body)
	resp, body = collaborationRequest(t, p.insider, "GET", "/api/autopilots/"+autopilot+"/runs", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, issue) {
		t.Fatalf("project member autopilot runs = %d %s", resp.StatusCode, body)
	}
	// A workspace-level autopilot (no project_id) remains visible to outsiders,
	// while any run whose created issue is later moved into a private project stays hidden.
	sharedAP := fieldID(t, collaborationFields(t, p.projectFixture, "POST", "/api/autopilots", fmt.Sprintf(
		`{"name":"Shared report","trigger_kind":"webhook","issue_title_template":"SharedReport","assignee_type":"agent","assignee_id":%q}`, p.agent), http.StatusCreated)["id"])
	sharedRun := collaborationFields(t, p.projectFixture, "POST", "/api/autopilots/"+sharedAP+"/trigger", `{}`, http.StatusCreated)
	movedIssue := fieldID(t, sharedRun["issue_id"])
	collaborationFields(t, p.projectFixture, "PATCH", "/api/issues/"+movedIssue, fmt.Sprintf(`{"project_id":%q}`, p.project), http.StatusOK)
	p.markers = append(p.markers, movedIssue)
	resp, body = collaborationRequest(t, p.outsider, "GET", "/api/autopilots/"+sharedAP+"/runs", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("outsider shared autopilot runs = %d %s", resp.StatusCode, body)
	}
	assertNoPrivateData(t, p, "shared autopilot runs", body)
}

func TestMemberOverviewCountsOnlyVisibleActiveRuns(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	if _, err := p.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'running', finished_at = NULL WHERE workspace_id = $1 AND id = $2`, p.ws, p.run); err != nil {
		t.Fatal(err)
	}
	var creator string
	if err := p.server.Pool.QueryRow(t.Context(), `SELECT created_by::text FROM agents WHERE workspace_id = $1 AND id = $2`, p.ws, p.agent).Scan(&creator); err != nil {
		t.Fatal(err)
	}
	activeRuns := func(f projectFixture) string {
		resp, body := collaborationRequest(t, f, "GET", "/api/members/"+creator+"/overview", "")
		var out struct {
			Agents []map[string]json.RawMessage `json:"agents"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("member overview = %d %s", resp.StatusCode, body)
		}
		for _, agent := range out.Agents {
			if strings.Trim(string(agent["id"]), `"`) == p.agent {
				return string(agent["active_run_count"])
			}
		}
		t.Fatalf("member overview has no row for the agent: %s", body)
		return ""
	}
	if got := activeRuns(p.outsider); got != "0" {
		t.Errorf("outsider sees %s active runs", got)
	}
	if got := activeRuns(p.insider); got != "1" {
		t.Errorf("project member sees %s active runs", got)
	}
}

func TestDeliverableDownloadFollowsIssueVisibility(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	token := p.chainedOutsiderRun(t)
	delivery := fieldID(t, collaborationFields(t, p.insider, "POST", "/api/issues/"+p.issue+"/deliverables",
		`{"title":"Lapis","external_url":"https://example.test/LapisDeliverableMarker"}`, http.StatusCreated)["id"])
	download := func(client *http.Client, id string, headers map[string]string) (int, string) {
		resp, body := rawAuthedGetNoRedirect(t, client, p.server.URL+"/api/deliverables/"+id+"/download", headers)
		return resp.StatusCode, resp.Header.Get("Location") + string(body)
	}
	missing := uuid.NewString()
	for _, c := range []struct {
		label   string
		client  *http.Client
		headers map[string]string
	}{
		{"member", p.outsider.client, nil},
		{"member in workspace", p.outsider.client, map[string]string{"X-Workspace-ID": p.ws.String()}},
		{"chained run", http.DefaultClient, map[string]string{"Authorization": "Bearer " + token}},
	} {
		status, body := download(c.client, delivery, c.headers)
		missingStatus, missingBody := download(c.client, missing, c.headers)
		if status != missingStatus || strings.Contains(body, "Lapis") {
			t.Errorf("%s: hidden deliverable answered %d %s, a missing one %d %s", c.label, status, body, missingStatus, missingBody)
		}
	}
	if status, body := download(p.insider.client, delivery, nil); status != http.StatusFound {
		t.Errorf("project member download = %d %s", status, body)
	}
}
