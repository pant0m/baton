package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	testIssueID      = "12345678-1234-1234-1234-123456789123"
	testUserID       = "12345678-1234-1234-1234-123456789456"
	testReplyID      = "12345678-1234-1234-1234-123456789789"
	testAgentID      = "12345678-1234-1234-1234-123456789aaa"
	testSquadID      = "12345678-1234-1234-1234-123456789bbb"
	testIssue        = `{"id":"` + testIssueID + `","identifier":"ALP-12","status_key":"todo","priority":"high","assignee":null,"title":"Write tests", "extra":1.0}`
	testMember       = `{"type":"member","id":"` + testUserID + `"}`
	testAgent        = `{"type":"agent","id":"` + testAgentID + `"}`
	testSquad        = `{"type":"squad","id":"` + testSquadID + `"}`
	testProfile      = `{"user":{"id":"` + testUserID + `","name":"Ada"}}`
	testBlockerID    = "12345678-1234-1234-1234-123456789def"
	testDependencies = `{"waiting_on":[` +
		`{"id":"` + testBlockerID + `","identifier":"ALP-9","status_key":"todo","state":"waiting","title":"Write API"},` +
		`{"identifier":"ALP-8","status_key":"cancelled","state":"cancelled","title":"Write docs"},` +
		`{"identifier":"ALP-7","status_key":"done","state":"satisfied","title":"Write plan"}],` +
		`"blocking":[{"identifier":"ALP-13","status_key":"in_progress","state":"waiting","title":"Review changes"}]}`
)

type expectedRequest struct {
	method, path, body, response string
	status                       int
	truncated                    bool
}

func issueTestServer(t *testing.T, requests ...expectedRequest) string {
	t.Helper()
	path := testHome(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if i >= len(requests) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(500)
			return
		}
		want := requests[i]
		if r.Method != want.method || r.URL.RequestURI() != want.path {
			t.Errorf("request %d = %s %s, want %s %s", i+1, r.Method, r.URL.RequestURI(), want.method, want.path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-Workspace-ID") != workspaceID ||
			r.Header.Get("Accept") != "application/json" {
			t.Error("request missing expected authentication, workspace or accept header")
		}
		if want.body != "" && r.Header.Get("Content-Type") != "application/json" {
			t.Error("request missing JSON content type")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != want.body {
			t.Errorf("request body = %q, %v, want %q", body, err, want.body)
		}
		if want.truncated {
			w.Header().Set("X-Baton-Truncated", "true")
		}
		if want.status != 0 {
			w.WriteHeader(want.status)
		}
		fmt.Fprint(w, want.response)
	}))
	t.Cleanup(func() {
		server.Close()
		if got := int(calls.Load()); got != len(requests) {
			t.Errorf("made %d requests, want %d", got, len(requests))
		}
	})
	writeTestConfig(t, path, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID})
	return path
}

func runIssueCLI(t *testing.T, input string, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root := NewRootCmd(Deps{Out: &stdout, Err: &stderr})
	root.SetIn(strings.NewReader(input))
	root.SetArgs(args)
	err := root.ExecuteContext(t.Context())
	if err != nil {
		root.PrintErrln(err)
	}
	return stdout.String(), stderr.String(), err
}

func expectCLIError(t *testing.T, message string, args ...string) {
	t.Helper()
	stdout, stderr, err := runIssueCLI(t, "", args...)
	if err == nil || stdout != "" || !strings.Contains(stderr, message) {
		t.Fatalf("stdout = %q, stderr = %q, error = %v, want an error containing %q only on stderr", stdout, stderr, err, message)
	}
}

func TestIssueListTableAndJSON(t *testing.T) {
	list := "[" + testIssue + "]"
	req := expectedRequest{method: "GET", path: "/api/issues?assignee=none&limit=80&project_id=none&status_key=todo&status_key=in_progress", response: `{"issues":` + list + `,"next_cursor":"some-cursor"}`}
	issueTestServer(t, req, req)
	args := []string{"issue", "list", "--status", "todo", "--status", "in_progress", "--project", "none", "--assignee", "none", "--limit", "80"}
	for _, mode := range []string{"table", "json"} {
		stdout, stderr, err := runIssueCLI(t, "", append([]string{"issue", "--output", mode}, args[1:]...)...)
		if err != nil || !strings.Contains(stderr, "--limit") || strings.Count(stderr, "\n") != 1 {
			t.Fatalf("%s stderr = %q, error = %v", mode, stderr, err)
		}
		if mode == "json" && stdout != list+"\n" {
			t.Fatalf("JSON = %q, want %q", stdout, list+"\n")
		}
		if mode == "table" && (!strings.Contains(stdout, "IDENTIFIER  STATUS  PRIORITY  ASSIGNEE  TITLE") || !strings.Contains(stdout, "ALP-12") || !strings.Contains(stdout, "Write tests")) {
			t.Fatalf("table = %q", stdout)
		}
	}
}

func TestIssueListWithNoIssuesPrintsAnEmptyTable(t *testing.T) {
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues?limit=50", response: `{"issues":[],"next_cursor":null}`})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "list")
	if err != nil || !strings.Contains(stdout, "IDENTIFIER") {
		t.Fatalf("stdout = %q, stderr = %q, error = %v", stdout, stderr, err)
	}
}

func TestIssueCreateSendsExpectedBody(t *testing.T) {
	file := filepath.Join(t.TempDir(), "description.txt")
	if err := os.WriteFile(file, []byte("from file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	issueTestServer(t,
		expectedRequest{method: "POST", path: "/api/issues", body: `{"title":"Write tests"}`, response: testIssue, status: 201},
		expectedRequest{method: "POST", path: "/api/issues", body: `{"assignee":null,"description":"from file\n","project_id":null,"title":"Write tests"}`, response: testIssue, status: 201},
		expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue},
		expectedRequest{method: "POST", path: "/api/issues", body: `{"assignee":` + testMember + `,"description":"from stdin\n","parent_id":"` + testIssueID + `","priority":"high","project_id":"` + otherWorkspaceID + `","status_key":"todo","title":"Write tests"}`, response: testIssue, status: 201},
		expectedRequest{method: "POST", path: "/api/issues", body: `{"description":"","parent_id":"` + testIssueID + `","title":"Write tests"}`, response: testIssue, status: 201},
	)
	for _, flags := range [][]string{
		{},
		{"--description-file", file, "--project", "none", "--assignee", "none"},
		{"--assignee", "member:" + testUserID, "--project", otherWorkspaceID, "--parent", "ALP-12", "--status", "todo", "--priority", "high", "-"},
		{"--description", "", "--parent", testIssueID},
	} {
		args := append([]string{"issue", "create", "--title", "Write tests", "--output", "json"}, flags...)
		stdout, stderr, err := runIssueCLI(t, "from stdin\n", args...)
		if err != nil || stderr != "" || stdout != testIssue+"\n" {
			t.Fatalf("create = %q, %q, %v", stdout, stderr, err)
		}
	}
}

func TestIssueGetAcceptsIdentifier(t *testing.T) {
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", "json")
	if err != nil || stderr != "" || stdout != testIssue+"\n" {
		t.Fatalf("get = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueDependencyList(t *testing.T) {
	request := expectedRequest{method: "GET", path: "/api/issues/ALP-12/dependencies", response: testDependencies}
	issueTestServer(t, request, request)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "dependency", "list", "ALP-12")
	if err != nil || stderr != "" {
		t.Fatalf("dependency list = %q, %q, %v", stdout, stderr, err)
	}
	waitingOn, blocking, ok := strings.Cut(stdout, "\nBlocking\n")
	if !ok || !strings.HasPrefix(waitingOn, "Waiting on\n") {
		t.Fatalf("dependency list sections = %q", stdout)
	}
	for _, row := range []string{"ALP-9 todo waiting Write API", "ALP-8 cancelled cancelled Write docs", "ALP-7 done satisfied Write plan"} {
		if !strings.Contains(strings.Join(strings.Fields(waitingOn), " "), row) {
			t.Errorf("prerequisites = %q, missing %q", waitingOn, row)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(blocking), " "), "ALP-13 in_progress waiting Review changes") {
		t.Errorf("dependents = %q", blocking)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "dependency", "list", "ALP-12", "--output", "json")
	if err != nil || stderr != "" || stdout != testDependencies+"\n" {
		t.Fatalf("dependency list JSON = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueDependencyAdd(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "POST", path: "/api/issues/" + testIssueID + "/dependencies", body: `{"blocker":"ALP-9"}`, status: 204},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/dependencies", body: `{"blocker":"` + testBlockerID + `"}`, status: 409,
			response: `{"error":{"code":"dependency_cycle","message":"issue dependency would form a cycle"}}`},
	)
	if stdout, stderr, err := runIssueCLI(t, "", "issue", "dependency", "add", testIssueID, "ALP-9"); err != nil || stderr != "" {
		t.Errorf("dependency add = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err := runIssueCLI(t, "", "issue", "dependency", "add", "ALP-12", testBlockerID)
	const want = "API returned HTTP 409 [dependency_cycle]: issue dependency would form a cycle"
	if err == nil || err.Error() != want || ExitCode(err) != ExitGeneral || stdout != "" || stderr != want+"\n" {
		t.Fatalf("dependency cycle = %q, %q, %v (exit %d)", stdout, stderr, err, ExitCode(err))
	}
}

func TestIssueDependencyRemove(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/issues/ALP-9", response: `{"id":"` + testBlockerID + `"}`},
		expectedRequest{method: "DELETE", path: "/api/issues/ALP-12/dependencies/" + testBlockerID, status: 204},
		expectedRequest{method: "DELETE", path: "/api/issues/ALP-12/dependencies/" + testBlockerID, status: 204},
	)
	for _, blocker := range []string{"ALP-9", testBlockerID} {
		if stdout, stderr, err := runIssueCLI(t, "", "issue", "dependency", "remove", "ALP-12", blocker); err != nil || stderr != "" {
			t.Errorf("dependency remove %s = %q, %q, %v", blocker, stdout, stderr, err)
		}
	}
}

func TestIssueCreateDependsOn(t *testing.T) {
	issueTestServer(t, expectedRequest{
		method: "POST", path: "/api/issues", status: 201, response: testIssue,
		body: `{"depends_on":["ALP-9","` + testBlockerID + `"],"title":"Write tests"}`,
	})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "create", "--title", "Write tests", "--depends-on", "ALP-9", "--depends-on", testBlockerID)
	if err != nil || stderr != "" {
		t.Fatalf("issue create with dependencies = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueGetShowsUnfinishedDependencies(t *testing.T) {
	get := expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: strings.TrimSuffix(testIssue, "}") + `,"waiting_count":2}`}
	deps := expectedRequest{method: "GET", path: get.path + "/dependencies", response: testDependencies}
	issueTestServer(t, get, deps, get, deps)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "\nWaiting on 2 prerequisites: ALP-9, ALP-8 (cancelled)\n") {
		t.Errorf("blocked issue table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", "json")
	var issue struct {
		WaitingCount int                           `json:"waiting_count"`
		WaitingOn    []struct{ Identifier string } `json:"waiting_on"`
	}
	if err != nil || stderr != "" || json.Unmarshal([]byte(stdout), &issue) != nil || issue.WaitingCount != 2 ||
		len(issue.WaitingOn) != 2 || issue.WaitingOn[0].Identifier != "ALP-9" || issue.WaitingOn[1].Identifier != "ALP-8" {
		t.Fatalf("blocked issue JSON = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueGetShowsSinglePrerequisite(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: strings.TrimSuffix(testIssue, "}") + `,"waiting_count":1}`},
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/dependencies", response: `{"waiting_on":[{"identifier":"ALP-9","state":"waiting"}]}`},
	)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "\nWaiting on 1 prerequisite: ALP-9\n") {
		t.Fatalf("blocked issue table = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueStatusMapsConflictCode(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"status_key":"review"}`, status: 409, response: `{"error":{"code":"status_not_in_workflow","message":"Status is missing"}}`},
	)
	expectCLIError(t, "[status_not_in_workflow]: Status is missing", "issue", "status", "ALP-12", "review")
}

func TestIssueStatusReportsHandoffOnlyInTable(t *testing.T) {
	assigned := strings.Replace(testIssue, `"assignee":null`, `"assignee":`+testMember, 1)
	get := expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue}
	patch := expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"status_key":"review"}`, response: assigned}
	members := expectedRequest{method: "GET", path: "/api/members", response: testMemberList}
	assignedGet := get
	assignedGet.response = assigned
	issueTestServer(t, get, patch, members, patch, assignedGet, patch, members)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "review")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Assignee changed from none to 张三") {
		t.Fatalf("status table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "status", "ALP-12", "review", "--output", "json")
	if err != nil || stderr != "" || stdout != assigned+"\n" {
		t.Fatalf("status JSON = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "status", "ALP-12", "review")
	if err != nil || stderr != "" || strings.Contains(stdout, "Assignee changed") {
		t.Fatalf("unchanged assignee = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueAssignMeResolvesCurrentUser(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/me", response: testProfile},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"assignee":` + testMember + `}`, response: testIssue},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"assignee":null}`, response: testIssue},
	)
	for _, assignee := range []string{"me", "none"} {
		stdout, stderr, err := runIssueCLI(t, "", "issue", "assign", "ALP-12", assignee, "--output", "json")
		if err != nil || stderr != "" || stdout != testIssue+"\n" {
			t.Fatalf("assign = %q, %q, %v", stdout, stderr, err)
		}
	}
}

func TestIssueListAssigneeMe(t *testing.T) {
	issueTestServer(t,
		expectedRequest{method: "GET", path: "/api/me", response: testProfile},
		expectedRequest{method: "GET", path: "/api/issues?assignee=member%3A" + testUserID + "&limit=50", response: `{"issues":[],"next_cursor":null}`},
	)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "list", "--assignee", "me", "--output", "json")
	if err != nil || stderr != "" || stdout != "[]\n" {
		t.Fatalf("list = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssuePolymorphicAssigneeAndActorNames(t *testing.T) {
	agentIssue := strings.Replace(testIssue, `"assignee":null`, `"assignee":`+testAgent, 1)
	squadIssue := strings.Replace(testIssue, `"assignee":null`, `"assignee":`+testSquad, 1)
	agentList := expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: `{"agents":[{"id":"` + testAgentID + `","name":"Builder Bot"}]}`}
	squadList := expectedRequest{method: "GET", path: "/api/squads?include_archived=true", response: `{"squads":[{"id":"` + testSquadID + `","name":"Core Squad"}]}`}
	issueTestServer(t,
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"assignee":` + testAgent + `}`, response: agentIssue},
		agentList,
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"assignee":` + testSquad + `}`, response: squadIssue},
		squadList,
		expectedRequest{method: "POST", path: "/api/issues", body: `{"assignee":` + testAgent + `,"title":"Agent task"}`, response: agentIssue, status: 201},
		expectedRequest{method: "POST", path: "/api/issues", body: `{"assignee":` + testSquad + `,"title":"Squad task"}`, response: squadIssue, status: 201},
		expectedRequest{method: "GET", path: "/api/issues?assignee=agent%3A" + testAgentID + "&limit=50", response: `{"issues":[` + agentIssue + `],"next_cursor":null}`},
		agentList,
		expectedRequest{method: "GET", path: "/api/issues?assignee=squad%3A" + testSquadID + "&limit=50", response: `{"issues":[` + squadIssue + `],"next_cursor":null}`},
		squadList,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: agentIssue},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"status_key":"review"}`, response: squadIssue},
		squadList,
		agentList,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: squadIssue},
		expectedRequest{method: "GET", path: "/api/squads?include_archived=true", response: `{"error":{"code":"internal"}}`, status: 500},
	)

	stdout, stderr, err := runIssueCLI(t, "", "issue", "assign", "ALP-12", "agent:"+testAgentID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Builder Bot") {
		t.Fatalf("assign agent table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "assign", "ALP-12", "squad:"+testSquadID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Squad") {
		t.Fatalf("assign squad table = %q, %q, %v", stdout, stderr, err)
	}
	if stdout, stderr, err := runIssueCLI(t, "", "issue", "create", "--title", "Agent task", "--assignee", "agent:"+testAgentID, "--output", "json"); err != nil || stderr != "" || stdout != agentIssue+"\n" {
		t.Fatalf("create agent = %q, %q, %v", stdout, stderr, err)
	}
	if stdout, stderr, err := runIssueCLI(t, "", "issue", "create", "--title", "Squad task", "--assignee", "squad:"+testSquadID, "--output", "json"); err != nil || stderr != "" || stdout != squadIssue+"\n" {
		t.Fatalf("create squad = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "list", "--assignee", "agent:"+testAgentID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Builder Bot") {
		t.Fatalf("list agent = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "list", "--assignee", "squad:"+testSquadID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Squad") {
		t.Fatalf("list squad = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "status", "ALP-12", "review")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Assignee changed from Builder Bot to Core Squad") {
		t.Fatalf("status handoff = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "get", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "squad:"+testSquadID) {
		t.Fatalf("squad fallback = %q, %q, %v", stdout, stderr, err)
	}
}

func TestCommentAddAndList(t *testing.T) {
	comment := `{"id":"c1","author":` + testMember + `,"body":"Nice\nwork","reply_to_id":"` + testReplyID + `","revision":1}`
	agentComment := `{"id":"c2","author":` + testAgent + `,"body":"Done","revision":1}`
	envelope := `{"comment":` + comment + `,"triggered_runs":[],"run_inputs":[]}`
	agentEnvelope := `{"comment":` + agentComment + `,"triggered_runs":[],"run_inputs":[]}`
	agentList := expectedRequest{method: "GET", path: "/api/agents?include_archived=true", response: `{"agents":[{"id":"` + testAgentID + `","name":"Builder Bot"}]}`}
	file := filepath.Join(t.TempDir(), "comment.txt")
	if err := os.WriteFile(file, []byte("from file"), 0600); err != nil {
		t.Fatal(err)
	}
	issueTestServer(t,
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"Nice\nwork","reply_to_id":"` + testReplyID + `"}`, response: envelope, status: 201},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"from file"}`, response: envelope, status: 201},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"inline"}`, response: envelope, status: 201},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"table view"}`, response: envelope, status: 201},
		expectedRequest{method: "GET", path: "/api/members", response: testMemberList},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"agent reply"}`, response: agentEnvelope, status: 201},
		agentList,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + `]}`, truncated: true},
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + "," + agentComment + `]}`},
		expectedRequest{method: "GET", path: "/api/members", response: testMemberList},
		agentList,
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + `]}`},
		expectedRequest{method: "GET", path: "/api/members", response: `{"error":{"code":"internal"}}`, status: 500},
	)
	for _, source := range [][]string{{"-", "--reply-to", testReplyID}, {"--body-file", file}, {"--body", "inline"}} {
		args := append([]string{"issue", "comment", "add", "ALP-12", "--output", "json"}, source...)
		stdout, stderr, err := runIssueCLI(t, "Nice\nwork", args...)
		if err != nil || stderr != "" || stdout != envelope+"\n" {
			t.Fatalf("comment add = %q, %q, %v", stdout, stderr, err)
		}
	}
	stdout, stderr, err := runIssueCLI(t, "", "issue", "comment", "add", "ALP-12", "--body", "table view")
	if err != nil || stderr != "" || !strings.Contains(stdout, "c1") || !strings.Contains(stdout, "张三") || !strings.Contains(stdout, "Nice work") {
		t.Fatalf("comment add member table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "comment", "add", "ALP-12", "--body", "agent reply")
	if err != nil || stderr != "" || !strings.Contains(stdout, "c2") || !strings.Contains(stdout, "Builder Bot") || !strings.Contains(stdout, "Done") {
		t.Fatalf("comment add agent table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "comment", "list", "ALP-12", "--output", "json")
	if err != nil || !strings.Contains(stderr, "truncated") || stdout != "["+comment+"]\n" {
		t.Fatalf("comment list JSON = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "comment", "list", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Nice work") || !strings.Contains(stdout, "张三") || !strings.Contains(stdout, "Builder Bot") || strings.Count(stdout, "\n") != 3 {
		t.Fatalf("comment list table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "comment", "list", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "member:"+testUserID) {
		t.Fatalf("comment list fallback = %q, %q, %v", stdout, stderr, err)
	}
}

func TestCommandsNeedWorkspace(t *testing.T) {
	path := testHome(t)
	writeTestConfig(t, path, Config{ServerURL: "invalid", Token: testToken})
	for _, args := range [][]string{
		{"issue", "list"}, {"issue", "get", "ALP-12"}, {"issue", "create", "--title", "New issue"},
		{"issue", "status", "ALP-12", "todo"}, {"issue", "assign", "ALP-12", "me"},
		{"issue", "comment", "add", "ALP-12", "--body", "Hi"}, {"issue", "comment", "list", "ALP-12"},
		{"agent", "list"}, {"runtime", "list"}, {"squad", "list"}, {"status", "list"}, {"project", "list"},
	} {
		expectCLIError(t, "baton workspace use", args...)
	}
	writeTestConfig(t, path, Config{ServerURL: "invalid", WorkspaceID: workspaceID})
	expectCLIError(t, "baton login", "issue", "list")
}

func TestOutputNeverContainsToken(t *testing.T) {
	escapedToken := `\u0062` + testToken[1:]
	value := escapedToken + " " + testToken + " " + otherToken
	issue := `{"identifier":"ALP-12","title":"` + value + `"}`
	comment := `{"id":"c1","body":"` + value + `"}`
	row := `{"name":"` + value + `"}`
	rtRow := `{"machine_name":"` + value + `"}`
	for _, tc := range []struct {
		args    []string
		request expectedRequest
	}{
		{[]string{"issue", "list"}, expectedRequest{method: "GET", path: "/api/issues?limit=50", response: `{"issues":[` + issue + "]}"}},
		{[]string{"issue", "get", "ALP-12"}, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: issue}},
		{[]string{"issue", "create", "--title", "Example"}, expectedRequest{method: "POST", path: "/api/issues", body: `{"title":"Example"}`, response: issue}},
		{[]string{"issue", "status", "ALP-12", "review"}, expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"status_key":"review"}`, response: issue}},
		{[]string{"issue", "assign", "ALP-12", "none"}, expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", body: `{"assignee":null}`, response: issue}},
		{[]string{"issue", "comment", "add", "ALP-12", "--body", "Hi"}, expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"Hi"}`, response: comment}},
		{[]string{"issue", "comment", "list", "ALP-12"}, expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + "]}"}},
		{[]string{"agent", "list"}, expectedRequest{method: "GET", path: "/api/agents", response: `{"agents":[` + row + "]}"}},
		{[]string{"runtime", "list"}, expectedRequest{method: "GET", path: "/api/runtimes", response: `{"runtimes":[` + rtRow + "]}"}},
		{[]string{"status", "list"}, expectedRequest{method: "GET", path: "/api/statuses", response: `{"statuses":[` + row + "]}"}},
		{[]string{"project", "list"}, expectedRequest{method: "GET", path: "/api/projects", response: `{"projects":[` + row + "]}"}},
	} {
		for _, mode := range []string{"table", "json"} {
			for _, fail := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/fail=%t", strings.Join(tc.args, " "), mode, fail), func(t *testing.T) {
					req := tc.request
					if fail {
						req.status = 400
						req.response = `{"error":{"code":"validation","message":"Rejected ` + value + `","field":"title"}}`
					}
					requests := []expectedRequest{req}
					if tc.args[1] == "status" && mode == "table" {
						requests = append([]expectedRequest{{method: "GET", path: req.path, response: testIssue}}, requests...)
					}
					issueTestServer(t, requests...)
					stdout, stderr, err := runIssueCLI(t, "", append(tc.args, "--output", mode)...)
					for _, token := range []string{testToken, otherToken, escapedToken} {
						if strings.Contains(stdout+stderr+fmt.Sprint(err), token) {
							t.Fatal("CLI leaked a token")
						}
					}
					if fail {
						if err == nil || stdout != "" || !strings.Contains(stderr, "[validation] (title): Rejected [REDACTED] [REDACTED] [REDACTED]") {
							t.Fatalf("error output = %q, %q, %v", stdout, stderr, err)
						}
					} else if err != nil || stderr != "" || !strings.Contains(stdout, "[REDACTED] [REDACTED] [REDACTED]") || (mode == "json" && !json.Valid([]byte(stdout))) {
						t.Fatalf("redacted output = %q, %q, %v", stdout, stderr, err)
					}
				})
			}
		}
	}
}

func TestIssueJSONPreservesOriginalBytes(t *testing.T) {
	body := `{"body":"\u000b` + testToken[1:] + "\\u001b" + otherToken[1:] + `", "z":1.0,"unknown":{"b":[1e+4, true],"a":null}}`
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: body})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", "json")
	if err != nil || stderr != "" || !json.Valid([]byte(stdout)) || stdout != body+"\n" {
		t.Fatalf("get JSON = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueJSONRedactsKeysAndValuesAtEveryDepth(t *testing.T) {
	body := `{"\u0062` + otherToken[1:] + `":0,"` + testToken + `":1,"unknown":[{"key ` + testToken + `":"\u0062` + testToken[1:] + `","nested":2,"nested":3},"` + otherToken + `"]}`
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: body})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", "json")
	// Both members survive in the output. A consumer decoding into a map sees the last value for each repeated key.
	want := `{"[REDACTED]":0,"[REDACTED]":1,"unknown":[{"key [REDACTED]":"[REDACTED]","nested":2,"nested":3},"[REDACTED]"]}` + "\n"
	if err != nil || stderr != "" || !json.Valid([]byte(stdout)) || stdout != want {
		t.Fatalf("get JSON = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueUnauthorizedLoginHints(t *testing.T) {
	for _, tc := range []struct{ name, env, want string }{
		{"saved", "", "saved login is no longer valid. Run baton login"},
		{"environment", testToken, "the BATON_TOKEN value was rejected by the server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues/ALP-12", status: 401, response: `{"error":{"code":"unauthorized"}}`})
			t.Setenv("BATON_TOKEN", tc.env)
			expectCLIError(t, tc.want, "issue", "get", "ALP-12")
		})
	}
}

const unicodeControls = "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"
const joiners = "\u200c\u200d"

func TestIssueTableStripsTerminalControls(t *testing.T) {
	title, err := json.Marshal("Fix\x1b[31m\r\nunsafe\ttext\va\fb\u0085c\u2028d\u2029e\x1b]0;injected title\x07\u009b0m" + unicodeControls + joiners)
	if err != nil {
		t.Fatal(err)
	}
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues?limit=50", response: `{"issues":[{"identifier":"ALP-12","status_key":"todo","priority":"high","title":` + string(title) + `}],"next_cursor":null}`})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "list")
	if err != nil || stderr != "" || strings.Count(stdout, "\n") != 2 ||
		strings.ContainsAny(stdout, "\r\t\x1b\u009b\x07"+unicodeControls) || !strings.HasSuffix(stdout, "Fix unsafe text a b c d e"+joiners+"\n") {
		t.Fatalf("unsafe table = %q, %q, %v", stdout, stderr, err)
	}
}

func TestAPIErrorSanitizesStderr(t *testing.T) {
	payload, err := json.Marshal(map[string]any{"error": map[string]string{
		"code":    "validation" + unicodeControls,
		"field":   "ti\x1b[31mtle" + unicodeControls,
		"message": "Denied\x1b]0;hidden\x07\na\tb\vc\fd\u0085e\u2028f\u2029" + unicodeControls + "body" + joiners,
	}})
	if err != nil {
		t.Fatal(err)
	}
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: string(payload), status: 400})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12")
	if err == nil || stdout != "" || strings.Count(stderr, "\n") != 1 || strings.ContainsAny(stderr, "\x1b\x07\t"+unicodeControls) ||
		!strings.Contains(stderr, "[validation] (title): Denied a b c d e f body"+joiners) || strings.Contains(stderr, "hidden") {
		t.Fatalf("API error output = %q, %q, %v", stdout, stderr, err)
	}
}

const testMemberList = `{"members":[{"user_id":"` + testUserID + `","name":"张三"}]}`
const cjkIssue = `{"identifier":"ALP-12","status_key":"处理中","priority":"high","assignee":` + testMember + `,"title":"检查发布流程","description":"先检查\n再发布"}`
const cjkIssueTable = "IDENTIFIER  STATUS  PRIORITY  ASSIGNEE  TITLE\nALP-12      处理中  high      张三      检查发布流程\n"

func TestIssueTableShowsMemberNamesAndDescription(t *testing.T) {
	memberList := expectedRequest{method: "GET", path: "/api/members", response: testMemberList}
	list := expectedRequest{method: "GET", path: "/api/issues?limit=50", response: `{"issues":[` + cjkIssue + "," + cjkIssue + "]}"}
	get := expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: cjkIssue}
	issueTestServer(t, list, memberList, get, memberList, get)
	_, row, _ := strings.Cut(cjkIssueTable, "\n")
	stdout, stderr, err := runIssueCLI(t, "", "issue", "list")
	if err != nil || stderr != "" || stdout != cjkIssueTable+row {
		t.Fatalf("list table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "get", "ALP-12")
	if err != nil || stderr != "" || stdout != cjkIssueTable+"\nDescription: 先检查 再发布\n" {
		t.Fatalf("get table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", "json")
	if err != nil || stderr != "" || stdout != cjkIssue+"\n" {
		t.Fatalf("get JSON = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueTableFallsBackToMemberID(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		status         int
	}{
		{"missing", `{"members":[]}`, 200},
		{"error", `{"error":{"code":"internal"}}`, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueTestServer(t,
				expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: cjkIssue},
				expectedRequest{method: "GET", path: "/api/members", response: tc.response, status: tc.status},
			)
			stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12")
			if err != nil || stderr != "" || !strings.Contains(stdout, "member:"+testUserID) {
				t.Fatalf("get table = %q, %q, %v", stdout, stderr, err)
			}
		})
	}
}

func TestTextSourceRejectsOversizeInvalidUTF8AndMissingFile(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		file              bool
	}{
		{"oversize stdin", strings.Repeat("a", (1<<20)+1), "1 MiB", false},
		{"oversize file", strings.Repeat("a", (1<<20)+1), "1 MiB", true},
		{"invalid UTF-8 stdin", "\xff", "UTF-8", false},
		{"invalid UTF-8 file", "\xff", "UTF-8", true},
		{"missing file", "", "read body file", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issueTestServer(t)
			args := []string{"issue", "comment", "add", "ALP-12", "-"}
			if tc.file {
				path := filepath.Join(t.TempDir(), "body.txt")
				if tc.input != "" {
					if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
						t.Fatal(err)
					}
				}
				args = []string{"issue", "comment", "add", "ALP-12", "--body-file", path}
			}
			stdout, stderr, err := runIssueCLI(t, tc.input, args...)
			if err == nil || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Fatalf("invalid body = %q, %q, %v", stdout, stderr, err)
			}
		})
	}
}

func TestDescriptionFileSizeLimit(t *testing.T) {
	atLimit := strings.Repeat("a", 1<<20)
	file := filepath.Join(t.TempDir(), "description.txt")
	if err := os.WriteFile(file, []byte(atLimit), 0600); err != nil {
		t.Fatal(err)
	}
	issueTestServer(t, expectedRequest{method: "POST", path: "/api/issues", body: `{"description":"` + atLimit + `","title":"Example"}`, response: testIssue})
	args := []string{"issue", "create", "--title", "Example", "--description-file", file}
	if _, stderr, err := runIssueCLI(t, "", args...); err != nil || stderr != "" {
		t.Fatalf("description at limit = %q, %v", stderr, err)
	}
	if err := os.WriteFile(file, []byte(atLimit+"a"), 0600); err != nil {
		t.Fatal(err)
	}
	expectCLIError(t, "1 MiB", args...)
}

func TestOutputFlagOnlyOnResourceGroups(t *testing.T) {
	issueTestServer(t)
	for _, args := range [][]string{{"whoami"}, {"workspace", "list"}, {"config", "get", "server_url"}, {"login", "--token"}} {
		t.Run(args[0], func(t *testing.T) {
			expectCLIError(t, "unknown flag: --output", append(args, "--output", "json")...)
		})
	}
}

func TestCommandUsageErrorsDoNotSendRequests(t *testing.T) {
	issueTestServer(t)
	expectCLIError(t, "description", "issue", "create", "--title", "Test", "--description=", "-")
	expectCLIError(t, "body", "issue", "comment", "add", "ALP-12")
	expectCLIError(t, "body", "issue", "comment", "add", "ALP-12", "--body", "Hi", "--body-file", "file")
	expectCLIError(t, "body", "issue", "comment", "add", "ALP-12", "extra")
	expectCLIError(t, "1 to 200", "issue", "list", "--limit", "0")
	expectCLIError(t, "1 to 200", "issue", "list", "--limit", "201")
	expectCLIError(t, "member:<uuid>", "issue", "assign", "ALP-12", "member:invalid")
	expectCLIError(t, "agent:<uuid>", "issue", "assign", "ALP-12", "agent:invalid")
	expectCLIError(t, "squad:<uuid>", "issue", "create", "--title", "Test", "--assignee", "squad:invalid")
	expectCLIError(t, "squad:<uuid>", "issue", "list", "--assignee", "squad:invalid")
	expectCLIError(t, "table or json", "issue", "list", "--output", "csv")
}

func TestStatusAndProjectLists(t *testing.T) {
	for _, tc := range []struct{ name, endpoint, list, header, value string }{
		{"status", "statuses", `[ {"key":"todo","name":"To do","category":"unstarted"} ]`, "KEY", "To do"},
		{"project", "projects", `[ {"id":"` + otherWorkspaceID + `","name":"Release","status":"active"} ]`, "ID", "Release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := expectedRequest{method: "GET", path: "/api/" + tc.endpoint, response: `{"` + tc.endpoint + `":` + tc.list + `}`}
			issueTestServer(t, req, req)
			stdout, stderr, err := runIssueCLI(t, "", tc.name, "list", "--output", "json")
			if err != nil || stderr != "" || stdout != tc.list+"\n" {
				t.Fatalf("JSON = %q, %q, %v", stdout, stderr, err)
			}
			stdout, stderr, err = runIssueCLI(t, "", tc.name, "list")
			if err != nil || stderr != "" || !strings.HasPrefix(stdout, tc.header) || !strings.Contains(stdout, tc.value) {
				t.Fatalf("table = %q, %q, %v", stdout, stderr, err)
			}
		})
	}
}

func TestIssueResponseFailures(t *testing.T) {
	t.Run("non-JSON", func(t *testing.T) {
		issueTestServer(t,
			expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: "<html>"},
			expectedRequest{method: "GET", path: "/api/issues/ALP-12", status: 502, response: "<html>"},
			expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: testIssue + " invalid"},
			expectedRequest{method: "GET", path: "/api/issues/ALP-12", status: 204},
		)
		for range 4 {
			expectCLIError(t, "invalid JSON", "issue", "get", "ALP-12")
		}
	})
	t.Run("network", func(t *testing.T) {
		path := testHome(t)
		server := httptest.NewServer(http.NotFoundHandler())
		server.Close()
		writeTestConfig(t, path, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: workspaceID})
		expectCLIError(t, "send API request", "issue", "get", "ALP-12")
	})
}

func TestCLIImportsOnlyHTTPClientSidePackages(t *testing.T) {
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.CommandContext(t.Context(), goTool, "list", "-deps", "-test", "./internal/cli", "./cmd/baton")
	cmd.Dir = "../.."
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list dependencies: %v\n%s", err, output)
	}
	for _, dep := range strings.Fields(string(output)) {
		for _, forbidden := range []string{"internal/handler", "internal/service", "internal/storage", "pkg/db"} {
			pkg := "baton/server/" + forbidden
			if dep == pkg || strings.HasPrefix(dep, pkg+"/") {
				t.Errorf("CLI depends on server package %s", dep)
			}
		}
	}
}

func TestRunTokenAuthIsIsolatedAndUsesAllowedRoutes(t *testing.T) {
	config := testHome(t)
	if err := os.WriteFile(config, []byte("unreadable as JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	runToken := "bat_run_" + strings.Repeat("a", 40)
	t.Setenv("BATON_TOKEN", testToken)
	t.Setenv("BATON_RUN_TOKEN", runToken)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	requests := []expectedRequest{
		{"POST", "/api/issues", `{"assignee":{"type":"squad","id":"` + testAgentID + `"},"project_id":"` + workspaceID + `","title":"child"}`, testIssue, 201, false},
		{"POST", "/api/issues", `{"project_id":null,"title":"child"}`, `{"error":{"message":"project assignment forbidden"}}`, 403, false},
		{"POST", "/api/issues/ALP-12/move", `{"status_key":"in_progress"}`, testIssue, 200, false},
		{"POST", "/api/issues", `{"priority":"high","title":"child"}`, testIssue, 201, false},
		{"POST", "/api/issues/ALP-12/comments", `{"body":"progress"}`, `{"body":"` + runToken + `"}`, 201, false},
		{"GET", "/api/issues/ALP-12", "", `{"error":{"message":"` + runToken + ` ` + testToken + `"}}`, 403, false},
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(calls.Add(1)) - 1
		if index >= len(requests) {
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(500)
			return
		}
		want := requests[index]
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != want.method || r.URL.Path != want.path || string(body) != want.body ||
			r.Header.Get("Authorization") != "Bearer "+runToken || r.Header.Get("X-Workspace-ID") != workspaceID {
			t.Errorf("unexpected run-token request %s %s %s: %v", r.Method, r.URL, body, err)
		}
		w.WriteHeader(want.status)
		fmt.Fprint(w, want.response)
	}))
	defer server.Close()
	t.Setenv("BATON_API_URL", server.URL)
	if _, _, err := runIssueCLI(t, "", "issue", "create", "--title", "child", "--project", workspaceID, "--assignee-squad", testAgentID); err != nil {
		t.Fatal(err)
	}
	expectCLIError(t, "project assignment forbidden", "issue", "create", "--title", "child", "--project", "none")
	for _, args := range [][]string{
		{"issue", "status", "ALP-12", "in_progress"},
		{"issue", "create", "--title", "child", "--priority", "high"},
		{"issue", "comment", "add", "ALP-12", "--body", "progress", "--output", "json"},
	} {
		out, errOut, err := runIssueCLI(t, "", args...)
		if err != nil || errOut != "" || out == "" || strings.Contains(out, runToken) {
			t.Fatalf("command %v: stdout %q stderr %q error %v", args, out, errOut, err)
		}
	}
	expectCLIError(t, "[REDACTED] [REDACTED]", "issue", "get", "ALP-12")
	expectCLIError(t, "--assignee me requires a personal login", "issue", "create", "--title", "child", "--assignee", "me")
	expectCLIError(t, "unavailable with BATON_RUN_TOKEN", "config", "get", "workspace_id")

	t.Setenv("BATON_WORKSPACE_ID", "")
	expectCLIError(t, "BATON_WORKSPACE_ID is required", "issue", "get", "ALP-12")
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	t.Setenv("BATON_API_URL", "file:///tmp")
	expectCLIError(t, "invalid BATON_API_URL", "issue", "get", "ALP-12")
	t.Setenv("BATON_API_URL", server.URL)
	t.Setenv("BATON_RUN_TOKEN", testToken)
	expectCLIError(t, "invalid BATON_RUN_TOKEN format", "issue", "get", "ALP-12")
	if got := calls.Load(); got != int32(len(requests)) {
		t.Fatalf("made %d requests, want %d", got, len(requests))
	}
}

func TestIssueCIReportCommand(t *testing.T) {
	respJSON := `{"comment_id":"` + testReplyID + `","triggered_run_id":"` + testAgentID + `","ci_fix_attempt":1,"limit_reached":false}`
	issueTestServer(t,
		expectedRequest{
			method:   "POST",
			path:     "/api/issues/ALP-12/ci-status",
			body:     `{"check_name":"unit-tests","pr_url":"https://github.com/acme/repo/pull/9","status":"failed","summary":"FAIL pkg/foo"}`,
			response: respJSON,
		},
		expectedRequest{
			method:   "POST",
			path:     "/api/issues/ALP-12/ci-status",
			body:     `{"status":"passed"}`,
			response: `{"comment_id":"` + testReplyID + `","triggered_run_id":null,"ci_fix_attempt":1,"limit_reached":false,"same_failure":true}`,
		},
	)

	stdout, stderr, err := runIssueCLI(t, "", "issue", "ci-report", "ALP-12",
		"--status", "failed", "--check", "unit-tests", "--summary", "FAIL pkg/foo",
		"--pr-url", "https://github.com/acme/repo/pull/9", "--output", "json")
	if err != nil || stderr != "" || stdout != respJSON+"\n" {
		t.Fatalf("ci-report json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "issue", "ci-report", "ALP-12", "--status", "passed")
	if err != nil || stderr != "" || !strings.Contains(stdout, "COMMENT ID") || !strings.Contains(stdout, "none") ||
		!strings.Contains(stdout, "SAME FAILURE") || !strings.Contains(stdout, "true") {
		t.Fatalf("ci-report table = %q, %q, %v", stdout, stderr, err)
	}

	expectCLIError(t, "--status must be passed or failed", "issue", "ci-report", "ALP-12", "--status", "running")
}

func TestIssueDoneCheckFlags(t *testing.T) {
	issueTestServer(t,
		expectedRequest{
			method: "POST", path: "/api/issues", status: 201, response: testIssue,
			body: `{"done_checks":[{"name":"unit","command":"make test"},{"name":"e2e","command":"pnpm e2e --grep \"a=b\"","timeout_seconds":300}],"title":"Write tests"}`,
		},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", response: testIssue, body: `{"done_checks":[{"name":"unit","command":"make test"}]}`},
		expectedRequest{method: "PATCH", path: "/api/issues/ALP-12", response: testIssue, body: `{"done_checks":[]}`},
	)
	for _, args := range [][]string{
		{"issue", "create", "--title", "Write tests", "--done-check", "unit=make test", "--done-check", `e2e:300=pnpm e2e --grep "a=b"`},
		{"issue", "update", "ALP-12", "--done-check", "unit=make test"},
		{"issue", "update", "ALP-12", "--clear-done-checks"},
	} {
		if stdout, stderr, err := runIssueCLI(t, "", args...); err != nil || stderr != "" {
			t.Fatalf("%v = %q, %q, %v", args, stdout, stderr, err)
		}
	}
	expectCLIError(t, "--done-check must be NAME=COMMAND or NAME:SECONDS=COMMAND", "issue", "create", "--title", "A", "--done-check", "make test")
	expectCLIError(t, "--done-check must be NAME=COMMAND or NAME:SECONDS=COMMAND", "issue", "update", "ALP-12", "--done-check", "=make test")
	expectCLIError(t, "whole number of seconds from 5 to 600", "issue", "create", "--title", "A", "--done-check", "build:abc=echo ok")
	expectCLIError(t, "NAME:SECONDS=COMMAND", "issue", "create", "--title", "A", "--done-check", "build:abc=echo ok")
	expectCLIError(t, "test:120=", "issue", "create", "--title", "A", "--done-check", "build:abc=echo ok")
	expectCLIError(t, "whole number of seconds from 5 to 600", "issue", "create", "--title", "A", "--done-check", "build:-10=echo ok")
	expectCLIError(t, "whole number of seconds from 5 to 600", "issue", "create", "--title", "A", "--done-check", "build:0=echo ok")
	expectCLIError(t, "whole number of seconds from 5 to 600", "issue", "create", "--title", "A", "--done-check", "build:=echo ok")
	expectCLIError(t, "must not contain ':'", "issue", "create", "--title", "A", "--done-check", "ci:build:120=echo ok")
	expectCLIError(t, "--done-check must be NAME=COMMAND or NAME:SECONDS=COMMAND", "issue", "create", "--title", "A", "--done-check", ":120=echo ok")
	expectCLIError(t, "choose --done-check or --clear-done-checks", "issue", "update", "ALP-12", "--done-check", "a=b", "--clear-done-checks")
}
