package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func TestProjectWriteAndResourceCLI(t *testing.T) {
	projectID := uuid.NewString()
	resourceID := uuid.NewString()
	localResID := uuid.NewString()
	leadID := uuid.NewString()
	machineID := uuid.NewString()

	projectJSON := `{"id":"` + projectID + `","name":"Core Platform","status":"in_progress","priority":"high","icon":"rocket","description":"Backend rewrite"}`
	updatedJSON := `{"id":"` + projectID + `","name":"Core Platform v2","status":"completed","priority":"urgent","icon":"rocket","description":"Shipped"}`
	repoResourceJSON := `{"id":"` + resourceID + `","project_id":"` + projectID + `","kind":"repository","label":"Main Repo","ref":{"url":"https://github.com/acme/core.git","git_ref":"main","auto_pr":true,"base_branch":"main"}}`
	localResourceJSON := `{"id":"` + localResID + `","project_id":"` + projectID + `","kind":"local_directory","label":"Local Checkout","ref":{"machine_id":"` + machineID + `","path":"/Users/dev/core","mode":"worktree"}}`

	issueTestServer(t,
		expectedRequest{
			method:   "POST",
			path:     "/api/projects",
			body:     `{"description":"Backend rewrite","icon":"rocket","lead":{"id":"` + leadID + `","type":"member"},"name":"Core Platform","priority":"high","status":"in_progress"}`,
			status:   201,
			response: projectJSON,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/projects/" + projectID,
			response: projectJSON,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/projects/" + projectID,
			response: projectJSON,
		},
		expectedRequest{
			method:   "PATCH",
			path:     "/api/projects/" + projectID,
			body:     `{"description":"Shipped","name":"Core Platform v2","priority":"urgent","status":"completed"}`,
			response: updatedJSON,
		},
		expectedRequest{
			method:   "POST",
			path:     "/api/projects/" + projectID + "/resources",
			body:     `{"kind":"repository","label":"Main Repo","ref":{"auto_pr":true,"base_branch":"main","git_ref":"main","url":"https://github.com/acme/core.git"}}`,
			status:   201,
			response: repoResourceJSON,
		},
		expectedRequest{
			method:   "POST",
			path:     "/api/projects/" + projectID + "/resources",
			body:     `{"kind":"local_directory","label":"Local Checkout","ref":{"machine_id":"` + machineID + `","mode":"worktree","path":"/Users/dev/core"}}`,
			status:   201,
			response: localResourceJSON,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/projects/" + projectID + "/resources",
			response: `{"resources":[` + repoResourceJSON + `,` + localResourceJSON + `]}`,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/projects/" + projectID + "/resources",
			response: `{"resources":[` + repoResourceJSON + `]}`,
		},
	)

	stdout, stderr, err := runIssueCLI(t, "",
		"project", "create",
		"--name", "Core Platform",
		"--description", "Backend rewrite",
		"--status", "in_progress",
		"--priority", "high",
		"--icon", "rocket",
		"--lead-member", leadID,
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != projectJSON+"\n" {
		t.Fatalf("project create json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "project", "get", projectID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Platform") || !strings.Contains(stdout, "Description: Backend rewrite") {
		t.Fatalf("project get table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "project", "get", projectID, "--output", "json")
	if err != nil || stderr != "" || stdout != projectJSON+"\n" {
		t.Fatalf("project get json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"project", "update", projectID,
		"--name", "Core Platform v2",
		"--description", "Shipped",
		"--status", "completed",
		"--priority", "urgent",
	)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Core Platform v2") || !strings.Contains(stdout, "completed") {
		t.Fatalf("project update table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"project", "resource", "add", projectID,
		"--kind", "repository",
		"--url", "https://github.com/acme/core.git",
		"--git-ref", "main",
		"--label", "Main Repo",
		"--auto-pr",
		"--base-branch", "main",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != repoResourceJSON+"\n" {
		t.Fatalf("project resource add repo = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"project", "resource", "add", projectID,
		"--kind", "local_directory",
		"--machine-id", machineID,
		"--path", "/Users/dev/core",
		"--mode", "worktree",
		"--label", "Local Checkout",
	)
	if err != nil || stderr != "" || !strings.Contains(stdout, "local_directory") || !strings.Contains(stdout, "/Users/dev/core (worktree)") {
		t.Fatalf("project resource add local = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "project", "resource", "list", projectID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Main Repo") || !strings.Contains(stdout, "Local Checkout") {
		t.Fatalf("project resource list table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "project", "resource", "list", projectID, "--output", "json")
	if err != nil || stderr != "" || stdout != "["+repoResourceJSON+"]\n" {
		t.Fatalf("project resource list json = %q, %q, %v", stdout, stderr, err)
	}

	// Validation errors (no HTTP calls made).
	expectCLIError(t, "at least one field", "project", "update", projectID)
	expectCLIError(t, "--url is required", "project", "resource", "add", projectID, "--kind", "repository")
	expectCLIError(t, "--machine-id is required", "project", "resource", "add", projectID, "--kind", "local_directory", "--path", "/tmp")
	expectCLIError(t, "--mode must be", "project", "resource", "add", projectID, "--kind", "local_directory", "--machine-id", machineID, "--path", "/tmp", "--mode", "bogus")
}

func TestAgentGetCreateAndUpdateCLI(t *testing.T) {
	agentID := uuid.NewString()
	runtimeID := uuid.NewString()
	instructionsFile := filepath.Join(t.TempDir(), "instructions.md")
	if err := os.WriteFile(instructionsFile, []byte("Review Go diffs carefully."), 0600); err != nil {
		t.Fatal(err)
	}

	createdJSON := `{"id":"` + agentID + `","name":"Go Reviewer","description":"Audits Go PRs","instructions":"Review Go diffs carefully.","runtime_id":"` + runtimeID + `","model":"claude-sonnet-4-6","thinking_level":"high","max_concurrency":3,"archived_at":null}`
	updatedJSON := `{"id":"` + agentID + `","name":"Go Reviewer v2","description":"Audits Go PRs","instructions":"New prompt","runtime_id":null,"model":"gpt-5","thinking_level":"medium","max_concurrency":3,"archived_at":null}`
	runtimesResp := `{"runtimes":[{"id":"` + runtimeID + `","machine_name":"dev-mac"}]}`

	issueTestServer(t,
		expectedRequest{
			method:   "POST",
			path:     "/api/agents",
			body:     `{"description":"Audits Go PRs","instructions":"Review Go diffs carefully.","max_concurrency":3,"model":"claude-sonnet-4-6","name":"Go Reviewer","runtime_id":"` + runtimeID + `","thinking_level":"high","visibility":"private"}`,
			status:   201,
			response: createdJSON,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/agents/" + agentID,
			response: createdJSON,
		},
		expectedRequest{
			method:   "GET",
			path:     "/api/runtimes",
			response: runtimesResp,
		},
		expectedRequest{
			method:   "PATCH",
			path:     "/api/agents/" + agentID,
			body:     `{"instructions":"New prompt","model":"gpt-5","name":"Go Reviewer v2","runtime_id":null,"thinking_level":"medium","visibility":"workspace"}`,
			response: updatedJSON,
		},
	)

	stdout, stderr, err := runIssueCLI(t, "",
		"agent", "create",
		"--name", "Go Reviewer",
		"--description", "Audits Go PRs",
		"--instructions-file", instructionsFile,
		"--runtime", runtimeID,
		"--model", "claude-sonnet-4-6",
		"--thinking-level", "high",
		"--visibility", "private",
		"--max-concurrency", "3",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != createdJSON+"\n" {
		t.Fatalf("agent create json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "", "agent", "get", agentID)
	if err != nil || stderr != "" || !strings.Contains(stdout, "Go Reviewer") || !strings.Contains(stdout, "dev-mac") || !strings.Contains(stdout, "Instructions: Review Go diffs carefully.") {
		t.Fatalf("agent get table = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"agent", "update", agentID,
		"--name", "Go Reviewer v2",
		"--instructions", "New prompt",
		"--runtime", "none",
		"--model", "gpt-5",
		"--thinking-level", "medium",
		"--visibility", "workspace",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != updatedJSON+"\n" {
		t.Fatalf("agent update json = %q, %q, %v", stdout, stderr, err)
	}

	expectCLIError(t, "at least one field", "agent", "update", agentID)
	expectCLIError(t, "--runtime must be", "agent", "create", "--name", "Bad", "--runtime", "not-a-uuid")
}

func TestSquadCreateAndUpdateCLI(t *testing.T) {
	squadID := uuid.NewString()
	leaderID := uuid.NewString()
	makerID := uuid.NewString()
	humanID := uuid.NewString()
	instFile := filepath.Join(t.TempDir(), "squad.md")
	if err := os.WriteFile(instFile, []byte("Ship small verified PRs."), 0600); err != nil {
		t.Fatal(err)
	}

	squadJSON := `{"id":"` + squadID + `","name":"Delivery Squad","description":"Builds features","instructions":"Ship small verified PRs.","mode":"maker_checker","leader_agent_id":"` + leaderID + `","archived_at":null,"members":[{"member_type":"agent","member_id":"` + leaderID + `","role":"Checker","position":0,"is_leader":true},{"member_type":"agent","member_id":"` + makerID + `","role":"Maker","position":1,"is_leader":false}]}`
	updatedJSON := `{"id":"` + squadID + `","name":"Review Squad","description":"Parallel audits","instructions":"Review thoroughly","mode":"parallel_review","leader_agent_id":"` + leaderID + `","archived_at":null,"members":[{"member_type":"agent","member_id":"` + leaderID + `","role":"Synth","position":0,"is_leader":true},{"member_type":"member","member_id":"` + humanID + `","role":"Security","position":1,"is_leader":false}]}`

	issueTestServer(t,
		expectedRequest{
			method:   "POST",
			path:     "/api/squads",
			body:     `{"description":"Builds features","instructions":"Ship small verified PRs.","leader_agent_id":"` + leaderID + `","members":[{"member_type":"agent","member_id":"` + leaderID + `","role":"Checker"},{"member_type":"agent","member_id":"` + makerID + `","role":"Maker"}],"mode":"maker_checker","name":"Delivery Squad"}`,
			status:   201,
			response: `{"squad":` + squadJSON + `}`,
		},
		expectedRequest{
			method:   "PATCH",
			path:     "/api/squads/" + squadID,
			body:     `{"description":"Parallel audits","instructions":"Review thoroughly","members":[{"member_type":"agent","member_id":"` + leaderID + `","role":"Synth"},{"member_type":"member","member_id":"` + humanID + `","role":"Security"}],"mode":"parallel_review","name":"Review Squad"}`,
			response: `{"squad":` + updatedJSON + `}`,
		},
	)

	stdout, stderr, err := runIssueCLI(t, "",
		"squad", "create",
		"--name", "Delivery Squad",
		"--description", "Builds features",
		"--instructions-file", instFile,
		"--mode", "maker_checker",
		"--leader", leaderID,
		"--member", "agent:"+leaderID+":Checker",
		"--member", "agent:"+makerID+":Maker",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != squadJSON+"\n" {
		t.Fatalf("squad create json = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"squad", "update", squadID,
		"--name", "Review Squad",
		"--description", "Parallel audits",
		"--instructions", "Review thoroughly",
		"--mode", "parallel_review",
		"--member", "agent:"+leaderID+":Synth",
		"--member", "member:"+humanID+":Security",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != updatedJSON+"\n" {
		t.Fatalf("squad update json = %q, %q, %v", stdout, stderr, err)
	}

	expectCLIError(t, "at least one field", "squad", "update", squadID)
	expectCLIError(t, "--mode must be", "squad", "create", "--name", "Bad", "--leader", leaderID, "--mode", "invalid")
	expectCLIError(t, "invalid --member", "squad", "create", "--name", "Bad", "--leader", leaderID, "--member", "badspec")
}

func TestIssueCreateSquadFlagAndBodyFile(t *testing.T) {
	bodyFile := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(bodyFile, []byte("smoke body\n"), 0600); err != nil {
		t.Fatal(err)
	}
	squadIssue := `{"id":"` + testIssueID + `","identifier":"ALP-13","title":"Smoke test","description":"smoke body\n","status_key":"todo","priority":"low","assignee":` + testSquad + `}`

	issueTestServer(t,
		expectedRequest{
			method:   "POST",
			path:     "/api/issues",
			body:     `{"assignee":` + testSquad + `,"description":"smoke body\n","priority":"low","project_id":"` + otherWorkspaceID + `","title":"Smoke test"}`,
			status:   201,
			response: squadIssue,
		},
		expectedRequest{
			method:   "POST",
			path:     "/api/issues",
			body:     `{"assignee":` + testSquad + `,"title":"Squad alias"}`,
			status:   201,
			response: squadIssue,
		},
	)

	stdout, stderr, err := runIssueCLI(t, "",
		"issue", "create",
		"--title", "Smoke test",
		"--body-file", bodyFile,
		"--project", otherWorkspaceID,
		"--assignee-squad", testSquadID,
		"--priority", "low",
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != squadIssue+"\n" {
		t.Fatalf("issue create --assignee-squad --body-file = %q, %q, %v", stdout, stderr, err)
	}

	stdout, stderr, err = runIssueCLI(t, "",
		"issue", "create",
		"--title", "Squad alias",
		"--squad", testSquadID,
		"--output", "json",
	)
	if err != nil || stderr != "" || stdout != squadIssue+"\n" {
		t.Fatalf("issue create --squad = %q, %q, %v", stdout, stderr, err)
	}

	expectCLIError(t, "choose at most one", "issue", "create", "--title", "Conflict", "--assignee", "none", "--assignee-squad", testSquadID)
	expectCLIError(t, "choose one source for description", "issue", "create", "--title", "Conflict", "--description", "a", "--body-file", bodyFile)
}

func TestSetupAndDaemonAllWorkspacesCLI(t *testing.T) {
	t.Run("setup --all-workspaces persists AllWorkspaces with multiple workspaces", func(t *testing.T) {
		cfgPath := testHome(t)
		t.Setenv("BATON_TOKEN", testToken)
		srv := profileServer(t, testToken, multipleWorkspaceProfile, nil)

		out, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv, "--all-workspaces", "--no-start")
		if err != nil {
			t.Fatalf("setup --all-workspaces --no-start: %v (out=%q)", err, out)
		}
		if !strings.Contains(out, "Configured all workspaces") {
			t.Fatalf("unexpected output: %q", out)
		}
		saved := readTestConfig(t, cfgPath)
		if !saved.AllWorkspaces || saved.WorkspaceID != workspaceID {
			t.Fatalf("expected AllWorkspaces=true and default workspaceID, got %+v", saved)
		}
	})

	t.Run("single-workspace setup saves AllWorkspaces=true while --workspace clears it", func(t *testing.T) {
		cfgPath := testHome(t)
		t.Setenv("BATON_TOKEN", testToken)
		srv := profileServer(t, testToken, singleWorkspaceProfile, nil)

		if _, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv, "--no-start"); err != nil {
			t.Fatalf("single-workspace setup: %v", err)
		}
		if saved := readTestConfig(t, cfgPath); !saved.AllWorkspaces {
			t.Fatalf("expected AllWorkspaces=true on default single-workspace setup, got %+v", saved)
		}

		if _, err := runCLI(t.Context(), Deps{}, "", "setup", "--server-url", srv, "--workspace", "alpha", "--no-start"); err != nil {
			t.Fatalf("explicit --workspace setup: %v", err)
		}
		if saved := readTestConfig(t, cfgPath); saved.AllWorkspaces {
			t.Fatalf("expected AllWorkspaces=false when --workspace is explicitly passed, got %+v", saved)
		}
	})

	t.Run("daemon start --all-workspaces registers every workspace from /api/me without WorkspaceID", func(t *testing.T) {
		cfgPath := testHome(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		binary := filepath.Join(t.TempDir(), "fake-pi")
		if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] && printf '1.6.1\\n'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BATON_PI_BINARY", binary)

		var mu sync.Mutex
		registered := make(map[string]bool)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/me":
				_, _ = w.Write([]byte(multipleWorkspaceProfile))
			case "/api/daemon/register":
				ws := r.Header.Get("X-Workspace-ID")
				mu.Lock()
				registered[ws] = true
				both := registered[workspaceID] && registered[otherWorkspaceID]
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(protocol.RegisterResponse{Runtimes: []protocol.RegisteredRuntime{{ID: uuid.New(), Generation: 1}}})
				if both {
					cancel()
				}
			case "/api/daemon/runs/claim":
				w.WriteHeader(http.StatusNoContent)
			case "/api/daemon/ws":
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer server.Close()

		writeTestConfig(t, cfgPath, Config{ServerURL: server.URL, Token: testToken, WorkspaceID: ""})
		_, err := runCLI(ctx, Deps{}, "", "daemon", "start", "--all-workspaces", "--machine-name=multi-box", "--browse-root="+t.TempDir())
		if err != nil {
			t.Fatalf("daemon start --all-workspaces failed: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if !registered[workspaceID] || !registered[otherWorkspaceID] {
			t.Fatalf("expected both workspaces registered, got %+v", registered)
		}
	})
}

func TestAgentNamedUsersCLI(t *testing.T) {
	agent, first, second := uuid.NewString(), uuid.NewString(), uuid.NewString()
	ids := `["` + first + `","` + second + `"]`
	source := `{"id":"` + agent + `","name":"Source","visibility":"members","shared_user_ids":` + ids + `}`
	get := expectedRequest{method: "GET", path: "/api/agents/" + agent, response: source}
	issueTestServer(t,
		expectedRequest{method: "POST", path: "/api/agents", body: `{"name":"Source","shared_user_ids":` + ids + `,"visibility":"members"}`, status: 201, response: source},
		expectedRequest{method: "PATCH", path: "/api/agents/" + agent, body: `{"shared_user_ids":[]}`, response: source},
		get, expectedRequest{method: "POST", path: "/api/agents", body: `{"name":"Copy","shared_user_ids":` + ids + `,"visibility":"members"}`, status: 201, response: source},
		get, expectedRequest{method: "POST", path: "/api/agents", body: `{"name":"Other","shared_user_ids":["` + second + `"],"visibility":"members"}`, status: 201, response: source},
		get, expectedRequest{method: "POST", path: "/api/agents", body: `{"name":"Private","visibility":"private"}`, status: 201, response: source},
	)
	for _, args := range [][]string{
		{"agent", "create", "--name", "Source", "--visibility", "members", "--shared-users", first + "," + second},
		{"agent", "update", agent, "--shared-users="},
		{"agent", "copy", agent, "--name", "Copy", "--copy-skills=false"},
		{"agent", "copy", agent, "--name", "Other", "--shared-users", second, "--copy-skills=false"},
		{"agent", "copy", agent, "--name", "Private", "--visibility", "private", "--copy-skills=false"},
	} {
		if _, stderr, err := runIssueCLI(t, "", append(args, "--output", "json")...); err != nil {
			t.Fatalf("%v: %s %v", args, stderr, err)
		}
	}
	expectCLIError(t, "--shared-users must contain user UUIDs", "agent", "update", agent, "--shared-users", "invalid")
}
