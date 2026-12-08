package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestRunQuickActionReturnsTriggeredRunsAndRunInputs(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	f.pat = createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, f.pat, testDaemonRegistration())
	workerID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"QA Runner","runtime_id":%q}`, rt.ID))

	issue1Path, _ := f.create(t, `{"title":"No-agent QA target"}`)
	issue2Path, _ := f.create(t, `{"title":"Agent QA target"}`)

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		`{"name":"Plain checklist","prompt":"Check acceptance criteria"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create plain QA = %d %s", resp.StatusCode, body)
	}
	var plainQA struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &plainQA); err != nil {
		t.Fatal(err)
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		fmt.Sprintf(`{"name":"Dispatch worker","prompt":"Investigate root cause","target_agent_id":%q,"target_status_key":"in_progress"}`, workerID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create agent QA = %d %s", resp.StatusCode, body)
	}
	var agentQA struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &agentQA); err != nil {
		t.Fatal(err)
	}

	type runOut struct {
		CommentID      string           `json:"comment_id"`
		MovedStatusKey string           `json:"moved_status_key"`
		RunQueued      *bool            `json:"run_queued"`
		TriggeredRuns  *[]map[string]any `json:"triggered_runs"`
		RunInputs      *[]map[string]any `json:"run_inputs"`
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/issues/"+issue1Path[1:]+"/quick-actions/"+plainQA.ID+"/run", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run plain QA = %d %s", resp.StatusCode, body)
	}
	var plainRes runOut
	if err := json.Unmarshal([]byte(body), &plainRes); err != nil {
		t.Fatal(err)
	}
	if plainRes.RunQueued == nil || *plainRes.RunQueued {
		t.Fatalf("plain QA run_queued = %v, want false (%s)", plainRes.RunQueued, body)
	}
	if plainRes.TriggeredRuns == nil || len(*plainRes.TriggeredRuns) != 0 {
		t.Fatalf("plain QA triggered_runs = %v, want empty array (%s)", plainRes.TriggeredRuns, body)
	}
	if plainRes.RunInputs == nil || len(*plainRes.RunInputs) != 0 {
		t.Fatalf("plain QA run_inputs = %v, want empty array (%s)", plainRes.RunInputs, body)
	}

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/issues/"+issue2Path[1:]+"/quick-actions/"+agentQA.ID+"/run", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run agent QA = %d %s", resp.StatusCode, body)
	}
	var agentRes runOut
	if err := json.Unmarshal([]byte(body), &agentRes); err != nil {
		t.Fatal(err)
	}
	if agentRes.MovedStatusKey != "in_progress" {
		t.Fatalf("agent QA moved_status_key = %q, want in_progress", agentRes.MovedStatusKey)
	}
	if agentRes.RunQueued == nil || !*agentRes.RunQueued {
		t.Fatalf("agent QA run_queued = %v, want true (%s)", agentRes.RunQueued, body)
	}
	if agentRes.TriggeredRuns == nil || len(*agentRes.TriggeredRuns) != 1 {
		t.Fatalf("agent QA triggered_runs = %v, want 1 queued run (%s)", agentRes.TriggeredRuns, body)
	}
	if agentRes.RunInputs == nil || len(*agentRes.RunInputs) != 1 {
		t.Fatalf("agent QA run_inputs = %v, want 1 initial_comment input (%s)", agentRes.RunInputs, body)
	}
}

// A quick action that names the status the issue already has posts its comment and moves nothing.
func TestRunQuickActionOnIssueAlreadyInItsTargetStatus(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	issuePath, _ := f.create(t, `{"title":"Already triaged","status_key":"todo"}`)
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/quick-actions",
		`{"name":"Triage","prompt":"Note for triage","target_status_key":"todo"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create quick action = %d %s", resp.StatusCode, body)
	}
	var qa struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &qa); err != nil {
		t.Fatal(err)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/issues/"+issuePath[1:]+"/quick-actions/"+qa.ID+"/run", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run quick action on an issue already in its target status = %d %s", resp.StatusCode, body)
	}
	var out struct {
		CommentID      string `json:"comment_id"`
		MovedStatusKey string `json:"moved_status_key"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.CommentID == "" || out.MovedStatusKey != "" {
		t.Fatalf("result = %+v, want a comment and no move (%s)", out, body)
	}
}
