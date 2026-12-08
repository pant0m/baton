package handler_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func v070Request(t *testing.T, f projectFixture, method, path, data string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, data)
}

func TestV070PluginsInboxQuickActionsAutopilotsAndWorkflowDefaultHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "v070-admin@x.com", "admin")
	member, memberID := f.member(t, f.ws, "v070-member@x.com", "member")
	bystander, _ := f.member(t, f.ws, "v070-bystander@x.com", "member")

	// 1. Project resource verification_policy validation & persistence + SSE MCP server.
	projPath, _ := f.create(t, `{"name":"Harness API"}`)
	resp, body := v070Request(t, admin, http.MethodPost, "/api/projects"+projPath+"/resources",
		`{"kind":"repository","label":"Repo","ref":{"url":"https://example.com/acme/api-repo.git"},"verification_policy":{"checks":[{"name":"test","command":"go test ./...","timeout_seconds":3}]}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "verification_policy.checks")

	resp, body = v070Request(t, admin, http.MethodPost, "/api/projects"+projPath+"/resources",
		`{"kind":"repository","label":"Repo","ref":{"url":"https://example.com/acme/api-repo.git"},"verification_policy":{"checks":[{"name":"test","command":"go test ./...","timeout_seconds":60,"when":"on_code_change"}],"max_repair_attempts":1,"block_on_failure":true}}`)
	resFields := projectFields(t, resp, body, http.StatusCreated)
	if !strings.Contains(string(resFields["verification_policy"]), `"go test ./..."`) {
		t.Fatalf("verification_policy missing in resource response: %s", body)
	}

	resp, body = v070Request(t, admin, http.MethodPost, "/api/mcp-servers",
		`{"name":"sse-tools","transport":"sse","url":"https://mcp.example.test/sse"}`)
	mcpFields := projectFields(t, resp, body, http.StatusCreated)
	if string(mcpFields["transport"]) != `"sse"` {
		t.Fatalf("SSE MCP transport = %s", mcpFields["transport"])
	}

	// 2. Plugin system HTTP routes + admin-only enforcement.
	resp, body = v070Request(t, member, http.MethodGet, "/api/plugins/catalog", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"code-review-harness"`) {
		t.Fatalf("plugin catalog = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/plugins/install-template", `{"template_key":"code-review-harness"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = v070Request(t, admin, http.MethodPost, "/api/plugins/install-template", `{"template_key":"code-review-harness","auto_bind":true}`)
	installed := projectFields(t, resp, body, http.StatusCreated)
	pluginID := strings.Trim(string(installed["id"]), `"`)

	resp, body = v070Request(t, member, http.MethodGet, "/api/plugins", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, pluginID) {
		t.Fatalf("list plugins = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, admin, http.MethodPatch, "/api/plugins/"+pluginID, `{"description":"Updated harness"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"Updated harness"`) {
		t.Fatalf("patch plugin = %d %s", resp.StatusCode, body)
	}

	agentID := createAgent(t, f, `{"name":"Harness Bot"}`)
	resp, body = v070Request(t, member, http.MethodGet, "/api/agents/"+agentID+"/plugins", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, pluginID) {
		t.Fatalf("auto-bound agent plugins = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPut, "/api/agents/"+agentID+"/plugins/"+pluginID, `{"enabled":false}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = v070Request(t, admin, http.MethodPut, "/api/agents/"+agentID+"/plugins/"+pluginID, `{"enabled":false}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"enabled":false`) {
		t.Fatalf("bind plugin = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, admin, http.MethodDelete, "/api/agents/"+agentID+"/plugins/"+pluginID, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unbind plugin = %d %s", resp.StatusCode, body)
	}

	// 3. Unified Inbox HTTP routes (triggered by assigning issue to member).
	resp, body = v070Request(t, admin, http.MethodPost, "/api/issues",
		`{"title":"Assigned to member","assignee":{"type":"member","id":"`+memberID.String()+`"}}`)
	issueFields := projectFields(t, resp, body, http.StatusCreated)
	issueIdent := strings.Trim(string(issueFields["identifier"]), `"`)

	resp, body = v070Request(t, member, http.MethodGet, "/api/inbox?tab=inbox", "")
	var inboxResp struct {
		Items []struct {
			ID              string `json:"id"`
			Kind            string `json:"kind"`
			IssueIdentifier string `json:"issue_identifier"`
		} `json:"items"`
		UnreadCount int64 `json:"unread_count"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &inboxResp) != nil || inboxResp.UnreadCount != 1 || len(inboxResp.Items) != 1 {
		t.Fatalf("get inbox = %d %s", resp.StatusCode, body)
	}
	itemID := inboxResp.Items[0].ID
	if inboxResp.Items[0].Kind != "issue_assigned" || inboxResp.Items[0].IssueIdentifier != issueIdent {
		t.Fatalf("inbox item = %+v", inboxResp.Items[0])
	}

	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/read", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"read_at":"`) {
		t.Fatalf("mark inbox read = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/unread", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"read_at":null`) {
		t.Fatalf("mark inbox unread = %d %s", resp.StatusCode, body)
	}
	snoozeAt := f.server.Clock.Now().Add(time.Hour).Format(time.RFC3339)
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/snooze", `{"until":"`+snoozeAt+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snooze inbox = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/unsnooze", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unsnooze inbox = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/archive", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive inbox = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/"+itemID+"/unarchive", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unarchive inbox = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/inbox/read-all", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("read-all inbox = %d %s", resp.StatusCode, body)
	}

	// 4. Unified VCS Pull Requests + Encrypted Secret + Public Webhook.
	const vcsSecret = "http-vcs-secret"
	resp, body = v070Request(t, admin, http.MethodPatch, "/api/workspace/code-settings",
		`{"vcs_webhook_secret":"`+vcsSecret+`","on_pr_merged_status_key":"done"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"vcs_webhook_secret_configured":true`) || strings.Contains(body, vcsSecret) {
		t.Fatalf("code settings update = %d %s", resp.StatusCode, body)
	}

	resp, body = v070Request(t, member, http.MethodPost, "/api/issues/"+issueIdent+"/pull-requests",
		`{"url":"https://github.com/acme/web/pull/55"}`)
	prFields := projectFields(t, resp, body, http.StatusCreated)
	prID := strings.Trim(string(prFields["id"]), `"`)
	resp, body = v070Request(t, member, http.MethodGet, "/api/issues/"+issueIdent+"/pull-requests", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, prID) {
		t.Fatalf("list PRs = %d %s", resp.StatusCode, body)
	}

	// Public VCS webhook with workspace slug.
	var slug string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT slug FROM workspaces WHERE id = $1`, f.ws).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	hookBody := `{"action":"closed","repository":{"full_name":"acme/web"},"pull_request":{"number":56,"title":"Fix ` + issueIdent + `","body":"","html_url":"https://github.com/acme/web/pull/56","state":"closed","draft":false,"merged":true,"head":{"ref":"fix/` + issueIdent + `"}}}`
	postPublic := func(urlPath string, headers map[string]string, payload string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodPost, f.server.URL+urlPath, strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, string(b)
	}
	resp, body = postPublic("/api/vcs/webhooks/"+slug, map[string]string{
		"X-GitHub-Event":      "pull_request",
		"X-Hub-Signature-256": "sha256=bad",
	}, hookBody)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad VCS webhook sig = %d %s, want 401", resp.StatusCode, body)
	}
	mac := hmac.New(sha256.New, []byte(vcsSecret))
	mac.Write([]byte(hookBody))
	resp, body = postPublic("/api/vcs/webhooks/"+slug, map[string]string{
		"X-GitHub-Event":      "pull_request",
		"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil)),
	}, hookBody)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, issueIdent) {
		t.Fatalf("valid VCS webhook = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodDelete, "/api/issues/"+issueIdent+"/pull-requests/"+prID, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete PR = %d %s", resp.StatusCode, body)
	}

	// 5. Quick Actions HTTP routes.
	resp, body = v070Request(t, member, http.MethodPost, "/api/quick-actions", `{"name":"Triage","prompt":"Triage now"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = v070Request(t, admin, http.MethodPost, "/api/quick-actions",
		`{"name":"Triage","prompt":"Triage this issue","target_agent_id":"`+agentID+`","target_status_key":"in_progress"}`)
	qaFields := projectFields(t, resp, body, http.StatusCreated)
	qaID := strings.Trim(string(qaFields["id"]), `"`)
	resp, body = v070Request(t, member, http.MethodPost, "/api/issues/"+issueIdent+"/quick-actions/"+qaID+"/run", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"moved_status_key":"in_progress"`) {
		t.Fatalf("run quick action = %d %s", resp.StatusCode, body)
	}

	// 6. Autopilots HTTP routes (cron-preview, CRUD, manual trigger, public webhook).
	resp, body = v070Request(t, member, http.MethodGet, "/api/autopilots/cron-preview?expr=0+9+*+*+1-5&tz=UTC", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"valid":true`) {
		t.Fatalf("cron preview = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodPost, "/api/autopilots", `{"name":"Forbidden","trigger_kind":"webhook"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = v070Request(t, admin, http.MethodPost, "/api/autopilots",
		`{"name":"Webhook Bot","trigger_kind":"webhook","issue_title_template":"Hook {{payload.name}}"}`)
	apFields := projectFields(t, resp, body, http.StatusCreated)
	apID := strings.Trim(string(apFields["id"]), `"`)
	apToken := strings.Trim(string(apFields["webhook_token"]), `"`)

	resp, body = v070Request(t, admin, http.MethodPost, "/api/autopilots/"+apID+"/trigger", `{"name":"manual-check"}`)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("manual autopilot trigger = %d %s", resp.StatusCode, body)
	}
	resp, body = postPublic("/api/webhooks/autopilots/invalid-token", nil, `{"name":"x"}`)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad autopilot webhook token = %d %s, want 401", resp.StatusCode, body)
	}
	resp, body = postPublic("/api/webhooks/autopilots/"+apToken, nil, `{"name":"prod-alert"}`)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("valid autopilot webhook = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, member, http.MethodGet, "/api/autopilots/"+apID+"/runs", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"webhook"`) {
		t.Fatalf("list autopilot runs = %d %s", resp.StatusCode, body)
	}

	// 7A. Workflow default promotion HTTP route (admin only).
	resp, body = v070Request(t, admin, http.MethodPost, "/api/workflows",
		`{"name":"Custom Default","steps":[{"status_key":"todo","handler":{"type":"none"}},{"status_key":"in_progress","handler":{"type":"none"}},{"status_key":"in_review","requires_review":true,"handler":{"type":"member","id":"`+memberID.String()+`"},"back_status_key":"in_progress"},{"status_key":"done","handler":{"type":"none"}},{"status_key":"cancelled","handler":{"type":"none"}}]}`)
	wfFields := projectFields(t, resp, body, http.StatusCreated)
	wfID := strings.Trim(string(wfFields["id"]), `"`)

	resp, body = v070Request(t, member, http.MethodPost, "/api/workflows/"+wfID+"/default", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = v070Request(t, admin, http.MethodPost, "/api/workflows/"+wfID+"/default", "")
	promoted := projectFields(t, resp, body, http.StatusOK)
	if string(promoted["is_default"]) != "true" {
		t.Fatalf("promoted workflow = %s", body)
	}

	// 7B. Review cancellation HTTP permission check (unrelated bystander -> 403, admin -> 200).
	projID := strings.TrimPrefix(projPath, "/")
	resp, body = v070Request(t, admin, http.MethodPut, "/api/projects"+projPath+"/workflow", `{"workflow_id":"`+wfID+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch workflow = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, admin, http.MethodPost, "/api/issues",
		`{"title":"Review cancel check","project_id":"`+projID+`","status_key":"in_progress"}`)
	revIssue := projectFields(t, resp, body, http.StatusCreated)
	revIdent := strings.Trim(string(revIssue["identifier"]), `"`)
	resp, body = v070Request(t, admin, http.MethodPost, "/api/issues/"+revIdent+"/move",
		`{"status_key":"in_review","review_summary":"Check me"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move to in_review = %d %s", resp.StatusCode, body)
	}
	resp, body = v070Request(t, admin, http.MethodGet, "/api/issues/"+revIdent+"/reviews", "")
	var reviewsPayload struct {
		Reviews []struct {
			ID string `json:"id"`
		} `json:"reviews"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &reviewsPayload) != nil || len(reviewsPayload.Reviews) != 1 {
		t.Fatalf("list reviews = %d %s", resp.StatusCode, body)
	}
	reviewID := reviewsPayload.Reviews[0].ID

	// Unrelated bystander gets 403 forbidden when trying to cancel.
	resp, body = v070Request(t, bystander, http.MethodPost, "/api/issues/"+revIdent+"/reviews/"+reviewID+"/decision",
		`{"state":"cancelled","reason":"unauthorized cancel"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// Admin can cancel.
	resp, body = v070Request(t, admin, http.MethodPost, "/api/issues/"+revIdent+"/reviews/"+reviewID+"/decision",
		`{"state":"cancelled","reason":"admin override"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin cancel review = %d %s", resp.StatusCode, body)
	}

	// Verify run detail exposes verification_results (seeded directly via SQL for clean HTTP check).
	var issueUUID uuid.UUID
	_ = json.Unmarshal(revIssue["id"], &issueUUID)
	var agentUUID uuid.UUID
	agentUUID, _ = uuid.Parse(agentID)
	var runID uuid.UUID
	verJSON, _ := json.Marshal([]protocol.VerificationCheckResult{
		{Name: "lint", Passed: true, ExitCode: 0, DurationMS: 90, Attempt: 1},
	})
	if err := f.server.Pool.QueryRow(t.Context(), `
		INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, verification_results, evidence, evidence_checks, created_at, updated_at)
		VALUES ($1, $2, $3, 'assign', 'member', $4, 'completed', $5, 'checked', 1, $6, $6) RETURNING id`,
		f.ws, issueUUID, agentUUID, memberID, verJSON, f.server.Clock.Now()).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	resp, body = v070Request(t, member, http.MethodGet, "/api/runs/"+runID.String(), "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"verification_results":[{"name":"lint"`) {
		t.Fatalf("get run detail verification_results = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"evidence":"checked","evidence_checks":1`) {
		t.Fatalf("run detail lacks the evidence level: %s", body)
	}
	resp, body = v070Request(t, member, http.MethodGet, "/api/issues/"+revIdent+"/runs", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"evidence":"checked","evidence_checks":1`) {
		t.Fatalf("issue runs lack the evidence level = %d %s", resp.StatusCode, body)
	}
}
