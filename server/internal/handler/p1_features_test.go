package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestP1AgentGuardrailsProjectShipAndIssueCIRoutes(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)

	// 1. Agent wire JSON contract for max_run_tokens, max_run_cost_usd, doom_loop_protection.
	resp, body := agentRequest(t, f.projectFixture, "POST", "", `{"name":"Guarded Agent"}`)
	created := projectFields(t, resp, body, http.StatusCreated)
	issueField(t, created, "max_run_tokens", "null")
	issueField(t, created, "max_run_cost_usd", "null")
	issueField(t, created, "doom_loop_protection", "true")
	var agentID string
	if err := json.Unmarshal(created["id"], &agentID); err != nil {
		t.Fatal(err)
	}

	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+agentID, `{"max_run_tokens":120000,"max_run_cost_usd":3.5,"doom_loop_protection":false}`)
	patched := projectFields(t, resp, body, http.StatusOK)
	issueField(t, patched, "max_run_tokens", "120000")
	issueField(t, patched, "max_run_cost_usd", "3.5")
	issueField(t, patched, "doom_loop_protection", "false")

	// Reject negative values with 400 validation.
	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+agentID, `{"max_run_tokens":-10}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "max_run_tokens")
	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+agentID, `{"max_run_cost_usd":-1.2}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "max_run_cost_usd")

	// Clear back to null via 0 and null.
	resp, body = agentRequest(t, f.projectFixture, "PATCH", "/"+agentID, `{"max_run_tokens":0,"max_run_cost_usd":null,"doom_loop_protection":true}`)
	cleared := projectFields(t, resp, body, http.StatusOK)
	issueField(t, cleared, "max_run_tokens", "null")
	issueField(t, cleared, "max_run_cost_usd", "null")
	issueField(t, cleared, "doom_loop_protection", "true")

	// 2. Project resource auto_pr and base_branch validation.
	projPath, _ := f.projectFixture.create(t, `{"name":"Ship Project"}`)
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		"POST", "/api/projects"+projPath+"/resources",
		`{"kind":"repository","label":"Repo","ref":{"url":"https://github.com/acme/widgets.git","auto_pr":true,"base_branch":"main"}}`)
	resFields := projectFields(t, resp, body, http.StatusCreated)
	if !strings.Contains(string(resFields["ref"]), `"auto_pr":true`) || !strings.Contains(string(resFields["ref"]), `"base_branch":"main"`) {
		t.Fatalf("resource ref = %s", resFields["ref"])
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		"POST", "/api/projects"+projPath+"/resources",
		`{"kind":"repository","label":"Bad","ref":{"url":"https://github.com/acme/other.git","base_branch":"bad branch"}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "base_branch")

	// 3. Squad modes parallel_review and maker_checker via HTTP.
	for _, mode := range []string{"parallel_review", "maker_checker"} {
		resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
			"POST", "/api/squads",
			fmt.Sprintf(`{"name":"Squad %s","mode":%q,"leader_agent_id":%q}`, mode, mode, agentID))
		if resp.StatusCode != http.StatusCreated || !strings.Contains(body, fmt.Sprintf(`"mode":%q`, mode)) {
			t.Fatalf("create squad %s = %d %s", mode, resp.StatusCode, body)
		}
	}

	// 4. Inbound CI status route POST /api/issues/{issue}/ci-status (tolerates unknown CLI fields!).
	issuePath, issue := f.create(t, fmt.Sprintf(`{"title":"Ship PR","status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, agentID))
	var identifier string
	if err := json.Unmarshal(issue["identifier"], &identifier); err != nil {
		t.Fatal(err)
	}
	// Cancel initial queued run so CI failure can trigger ci_fix cleanly.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/issues"+issuePath+"/runs", "")
	runsPage := projectFields(t, resp, body, http.StatusOK)
	var runs []struct {
		ID    string `json:"id"`
		PRURL string `json:"pr_url"`
	}
	if err := json.Unmarshal(runsPage["runs"], &runs); err != nil || len(runs) != 1 {
		t.Fatalf("runs = %s", body)
	}
	workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/runs/"+runs[0].ID+"/cancel", "")

	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		"POST", "/api/issues/"+identifier+"/ci-status",
		`{"status":"failed","check_name":"go-test","summary":"FAIL pkg/foo","pr_url":"https://github.com/acme/widgets/pull/5","newer_cli_field":true}`)
	ciOut := projectFields(t, resp, body, http.StatusOK)
	issueField(t, ciOut, "ci_fix_attempt", "1")
	issueField(t, ciOut, "limit_reached", "false")
	if string(ciOut["triggered_run_id"]) == "null" {
		t.Fatalf("expected triggered_run_id, got %s", body)
	}

	// Verify pr_url was updated on the earlier run and is returned in RunResponse!
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "GET", "/api/runs/"+runs[0].ID, "")
	runDetail := projectFields(t, resp, body, http.StatusOK)
	issueField(t, runDetail, "pr_url", `"https://github.com/acme/widgets/pull/5"`)
}
