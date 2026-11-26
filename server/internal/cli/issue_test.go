package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	testIssueID = "12345678-1234-1234-1234-123456789123"
	testUserID  = "12345678-1234-1234-1234-123456789456"
	testReplyID = "12345678-1234-1234-1234-123456789789"
	testIssue   = `{"id":"` + testIssueID + `","identifier":"ALP-12","status_key":"todo","priority":"high","assignee":null,"title":"Write tests", "extra":1.0}`
	testMember  = `{"type":"member","id":"` + testUserID + `"}`
	testProfile = `{"user":{"id":"` + testUserID + `","name":"Ada"}}`
)

type expectedRequest struct {
	method, path, body, response string
	status                       int
	truncated                    bool
}

func issueTestServer(t *testing.T, requests ...expectedRequest) {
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
		stdout, stderr, err := runIssueCLI(t, "", append([]string{"--output", mode}, args...)...)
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
	issueTestServer(t, get, patch, patch)
	stdout, stderr, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "review")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Assignee changed from none to member:"+testUserID) {
		t.Fatalf("status table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "status", "ALP-12", "review", "--output", "json")
	if err != nil || stderr != "" || stdout != assigned+"\n" {
		t.Fatalf("status JSON = %q, %q, %v", stdout, stderr, err)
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

func TestCommentAddAndList(t *testing.T) {
	comment := `{"id":"c1","author":` + testMember + `,"body":"Nice\nwork","reply_to_id":"` + testReplyID + `","revision":1}`
	file := filepath.Join(t.TempDir(), "comment.txt")
	if err := os.WriteFile(file, []byte("from file"), 0600); err != nil {
		t.Fatal(err)
	}
	issueTestServer(t,
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"Nice\nwork","reply_to_id":"` + testReplyID + `"}`, response: comment, status: 201},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"from file"}`, response: comment, status: 201},
		expectedRequest{method: "POST", path: "/api/issues/ALP-12/comments", body: `{"body":"inline"}`, response: comment, status: 201},
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + `]}`, truncated: true},
		expectedRequest{method: "GET", path: "/api/issues/ALP-12/comments", response: `{"comments":[` + comment + `]}`},
	)
	for _, source := range [][]string{{"-", "--reply-to", testReplyID}, {"--body-file", file}, {"--body", "inline"}} {
		args := append([]string{"issue", "comment", "add", "ALP-12", "--output", "json"}, source...)
		stdout, stderr, err := runIssueCLI(t, "Nice\nwork", args...)
		if err != nil || stderr != "" || stdout != comment+"\n" {
			t.Fatalf("comment add = %q, %q, %v", stdout, stderr, err)
		}
	}
	stdout, stderr, err := runIssueCLI(t, "", "issue", "comment", "list", "ALP-12", "--output", "json")
	if err != nil || !strings.Contains(stderr, "truncated") || stdout != "["+comment+"]\n" {
		t.Fatalf("comment list JSON = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "issue", "comment", "list", "ALP-12")
	if err != nil || stderr != "" || !strings.Contains(stdout, "Nicework") || strings.Count(stdout, "\n") != 2 {
		t.Fatalf("comment list table = %q, %q, %v", stdout, stderr, err)
	}
}

func TestCommandsNeedWorkspace(t *testing.T) {
	path := testHome(t)
	writeTestConfig(t, path, Config{ServerURL: "invalid", Token: testToken})
	for _, args := range [][]string{
		{"issue", "list"}, {"issue", "get", "ALP-12"}, {"issue", "create", "--title", "New issue"},
		{"issue", "status", "ALP-12", "todo"}, {"issue", "assign", "ALP-12", "me"},
		{"issue", "comment", "add", "ALP-12", "--body", "Hi"}, {"issue", "comment", "list", "ALP-12"},
		{"status", "list"}, {"project", "list"},
	} {
		expectCLIError(t, "baton workspace use", args...)
	}
	writeTestConfig(t, path, Config{ServerURL: "invalid", WorkspaceID: workspaceID})
	expectCLIError(t, "baton login", "issue", "list")
}

func TestOutputNeverContainsToken(t *testing.T) {
	escapedToken := `\u0062` + testToken[1:]
	resource := `{"identifier":"ALP-12","title":"` + escapedToken + `", "other":"` + testToken + `"}`
	get := expectedRequest{method: "GET", path: "/api/issues/ALP-12", response: resource}
	issueTestServer(t, get, get, expectedRequest{
		method: "GET", path: "/api/issues/ALP-12", status: 400,
		response: `{"error":{"code":"validation","message":"Rejected ` + testToken + `","field":"title"}}`,
	})
	for i, mode := range []string{"table", "json", "json"} {
		stdout, stderr, err := runIssueCLI(t, "", "issue", "get", "ALP-12", "--output", mode)
		if strings.Contains(stdout+stderr+fmt.Sprint(err), testToken) || strings.Contains(stdout, escapedToken) {
			t.Fatal("CLI leaked the token")
		}
		if (err != nil) != (i == 2) {
			t.Fatalf("request %d returned %v with stderr %q", i+1, err, stderr)
		}
		if err != nil {
			if stdout != "" || !strings.Contains(stderr, "[validation]") || !strings.Contains(stderr, "title") || !strings.Contains(stderr, "Rejected [redacted]") {
				t.Fatalf("error output = %q, %q, %v", stdout, stderr, err)
			}
		} else if stderr != "" || !strings.Contains(stdout, "[redacted]") || (mode == "json" && (!json.Valid([]byte(stdout)) || !strings.Contains(stdout, `, "other":"[redacted]"`))) {
			t.Fatalf("redacted output = %q, %q", stdout, stderr)
		}
	}
}

func TestIssueTableStripsTerminalControls(t *testing.T) {
	issueTestServer(t, expectedRequest{method: "GET", path: "/api/issues?limit=50", response: `{"issues":[{"identifier":"ALP-12","status_key":"todo","priority":"high","title":"Fix\u001b[31m\runsafe\ntext\u001b]0;injected title\u0007\u009b0m"}],"next_cursor":null}`})
	stdout, stderr, err := runIssueCLI(t, "", "issue", "list")
	if err != nil || stderr != "" || strings.Count(stdout, "\n") != 2 ||
		strings.ContainsAny(stdout, "\r\x1b\u009b\x07") || !strings.HasSuffix(stdout, "Fixunsafetext\n") {
		t.Fatalf("unsafe table = %q, %q, %v", stdout, stderr, err)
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
	for _, dir := range []string{".", "../../cmd/baton"} {
		err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(name) != ".go" {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				path, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				for _, forbidden := range []string{"internal/handler", "internal/service", "internal/storage", "pkg/db"} {
					pkg := "baton/server/" + forbidden
					if path == pkg || strings.HasPrefix(path, pkg+"/") {
						t.Errorf("%s imports server package %s", name, path)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
