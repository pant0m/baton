package handler_test

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// GET routes that do not read workspace data, or cannot be called with an ID.
var routesWithoutPrivateData = map[string]string{
	"/health":                                       "server status",
	"/panic":                                        "development route",
	"/api/cli/version":                              "CLI distribution",
	"/api/cli/install.sh":                           "CLI distribution",
	"/api/cli/install.ps1":                          "CLI distribution",
	"/api/cli/binary":                               "CLI distribution",
	"/api/invites/{token}":                          "invite lookup by its secret token",
	"/api/auth/providers":                           "sign-in",
	"/api/auth/oauth/{provider}/start":              "sign-in",
	"/api/auth/oauth/{provider}/callback":           "sign-in",
	"/api/mcp/oauth/callback":                       "personal app sign-in",
	"/api/im/inbound/{provider}/{token}":            "messaging platform callback authenticated by its token",
	"/api/daemon/setup/context":                     "daemon setup token",
	"/api/collab":                                   "WebSocket upgrade",
	"/api/realtime":                                 "WebSocket upgrade",
	"/api/daemon/ws":                                "WebSocket upgrade",
	"/api/agents/{id}/weixin/qr/{sessionId}":        "starts a login with an external messaging service",
	"/api/docs/{id}/recovered-drafts/{epoch}":       "needs a draft epoch; the draft list route is covered",
	"/api/issues/{issue}/environments/{envId}/logs": "needs an environment ID; the environment list route is covered",
}

// nonPrivateParamRoutes lists parameterized GET routes whose path parameters
// belong to workspace/personal resources outside the private-project graph.
// Any NEW parameterized GET route not mapped in privateRoutePath MUST either be
// mapped to a private fixture ID or explicitly documented here.
var nonPrivateParamRoutes = map[string]bool{
	"/api/agents/{id}/prompt-revisions/{revision}": true,
	"/api/chats/{id}":                              true,
	"/api/chats/{id}/messages":                     true,
	"/api/chats/{id}/messages/{message}/issue":     true,
	"/api/chats/{id}/runs/{run_id}/events":         true,
	"/api/chats/{id}/suggestions":                  true,
	"/api/chats/{id}/wakeups":                      true,
	"/api/issue-views/{id}":                        true,
	"/api/issues/{issue}/reviews/{reviewId}/diff":  true,
	"/api/message-drafts/{id}":                     true,
	"/api/plugins/{id}":                            true,
	"/api/plugins/{id}/data/{key}":                 true,
	"/api/runtime-profiles/{id}":                   true,
	"/api/runtimes/{id}/local-skills":              true,
	"/api/runtimes/{id}/metrics":                   true,
	"/api/runtimes/{id}/models":                    true,
	"/api/runtimes/{id}/providers":                 true,
	"/api/skills/{id}":                             true,
	"/api/skills/{id}/revisions":                   true,
	"/api/skills/{id}/revisions/{revision}":        true,
	"/api/workflows/{id}":                          true,
}

// Query strings that point a list or summary route at the private project.
var privateRouteQueries = map[string]string{
	"/api/runs/compare":            "left={run}&right={run}",
	"/api/dashboard/summary":       "project_id={project}",
	"/api/issues":                  "project_id={project}",
	"/api/issues/aggregate":        "project_id={project}&group_by=status",
	"/api/docs":                    "project_id={project}",
	"/api/search":                  "q=Marker",
	"/api/runs":                    "agent_id={agent}",
	"/api/plugins/{id}/data/{key}": "project_id={project}",
}

var routeParam = regexp.MustCompile(`\{([a-zA-Z_]+)\}`)

// privateRoutePath fills every path parameter with the matching private fixture
// record and fails if a parameterized route is silently unmapped.
func privateRoutePath(t *testing.T, p privateProjectFixture, pattern string) string {
	t.Helper()
	values := map[string]string{"{project}": p.project, "{issue}": p.issue, "{run}": p.run, "{agent}": p.agent}
	unmapped := false
	path := routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
		owner := pattern[:strings.Index(pattern, param)]
		switch {
		case param == "{issue}":
			return p.issue
		case param == "{user_id}":
			return p.insiderID.String()
		case param == "{run_id}":
			return p.run
		case param == "{revision}" && strings.Contains(pattern, "/api/docs/"):
			return "1"
		case param == "{commentId}" && strings.Contains(pattern, "/api/docs/"):
			return p.docComment
		case param == "{rid}":
			return p.resource
		case param == "{prId}":
			return p.pr
		case param != "{id}":
			unmapped = true
			return uuid.NewString()
		case strings.HasSuffix(owner, "/api/projects/"):
			return p.project
		case strings.HasSuffix(owner, "/api/runs/"):
			return p.run
		case strings.HasSuffix(owner, "/api/docs/"):
			return p.doc
		case strings.HasSuffix(owner, "/api/squads/"):
			return p.squad
		case strings.HasSuffix(owner, "/api/agents/"):
			return p.agent
		case strings.HasSuffix(owner, "/api/attachments/"):
			return p.attachment
		case strings.HasSuffix(owner, "/api/deliverables/"):
			return p.deliverable
		case strings.HasSuffix(owner, "/api/autopilots/"):
			return p.autopilot
		case strings.HasSuffix(owner, "/api/wakeups/"):
			return p.wakeup
		case strings.HasSuffix(owner, "/api/comments/"):
			return p.comment
		case strings.HasSuffix(owner, "/api/runtimes/"):
			return p.runtimeID
		}
		unmapped = true
		return uuid.NewString()
	})
	if unmapped && !nonPrivateParamRoutes[pattern] {
		t.Fatalf("unmapped parameterized GET route %q: map its ID to privateProjectFixture or add to nonPrivateParamRoutes", pattern)
	}
	if query, ok := privateRouteQueries[pattern]; ok {
		for key, value := range values {
			query = strings.ReplaceAll(query, key, value)
		}
		path += "?" + query
	}
	return path
}

// withoutEcho drops the IDs the caller sent: a not-found message may repeat them.
func withoutEcho(path, body string) string {
	for _, id := range uuidPattern.FindAllString(path, -1) {
		body = strings.ReplaceAll(body, id, "")
	}
	return body
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// A member outside a private project, a non-owner admin outside it, and a run
// whose chain an outsider started get no trace of the project from any GET route.
func TestGETRoutesHidePrivateProjectFromOutsiders(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	token := p.chainedOutsiderRun(t)
	routes, ok := p.server.Routes.(chi.Routes)
	if !ok {
		t.Fatal("test server router does not list its routes")
	}
	var patterns []string
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if _, skip := routesWithoutPrivateData[route]; method == http.MethodGet && !skip {
			patterns = append(patterns, route)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(patterns)
	if len(patterns) < 100 {
		t.Fatalf("found only %d GET routes", len(patterns))
	}
	for _, pattern := range patterns {
		path := privateRoutePath(t, p, pattern)
		_, body := collaborationRequest(t, p.outsider, http.MethodGet, path, "")
		assertNoPrivateData(t, p, "member "+path, withoutEcho(path, body))
		_, body = collaborationRequest(t, p.outsiderAdmin, http.MethodGet, path, "")
		assertNoPrivateData(t, p, "non-owner admin "+path, withoutEcho(path, body))
		_, body = p.bearer(t, token, http.MethodGet, path, "")
		assertNoPrivateData(t, p, "chained run "+path, withoutEcho(path, body))
	}
	// Unbound attachments uploaded by another member are also strictly hidden.
	for _, suffix := range []string{"", "/preview"} {
		path := "/api/attachments/" + p.unboundAttachment + suffix
		resp, body := collaborationRequest(t, p.outsider, http.MethodGet, path, "")
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("outsider GET %s = %d, want 404", path, resp.StatusCode)
		}
		assertNoPrivateData(t, p, "member unbound "+path, withoutEcho(path, body))
		resp, body = collaborationRequest(t, p.outsiderAdmin, http.MethodGet, path, "")
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("non-owner admin GET %s = %d, want 404", path, resp.StatusCode)
		}
		assertNoPrivateData(t, p, "admin unbound "+path, withoutEcho(path, body))
	}
}

// TestMutationRoutesHidePrivateProjectFromOutsiders verifies that POST, PATCH,
// PUT, and DELETE routes targeting private-project records reject ordinary
// outsiders, non-owner admins, and chained outsider run tokens without leaking
// private data, existence oracles, or mutating any private record.
func TestMutationRoutesHidePrivateProjectFromOutsiders(t *testing.T) {
	p := newPrivateProjectFixture(t)
	token := p.chainedOutsiderRun(t)
	missing := uuid.NewString()

	type mutCase struct {
		name        string
		method      string
		privatePath string
		missingPath string
		privateBody string
		missingBody string
		checkOracle bool
	}

	cases := []mutCase{
		// Private project direct mutations
		{
			name: "patch_project", method: http.MethodPatch,
			privatePath: "/api/projects/" + p.project, missingPath: "/api/projects/" + missing,
			privateBody: `{"name":"Hijacked"}`, missingBody: `{"name":"Hijacked"}`, checkOracle: true,
		},
		{
			name: "delete_project", method: http.MethodDelete,
			privatePath: "/api/projects/" + p.project, missingPath: "/api/projects/" + missing,
			checkOracle: true,
		},
		{
			name: "archive_project", method: http.MethodPost,
			privatePath: "/api/projects/" + p.project + "/archive", missingPath: "/api/projects/" + missing + "/archive",
			checkOracle: true,
		},
		{
			name: "add_project_member", method: http.MethodPost,
			privatePath: "/api/projects/" + p.project + "/members", missingPath: "/api/projects/" + missing + "/members",
			privateBody: fmt.Sprintf(`{"user_id":%q,"role":"lead"}`, p.outsiderAdminID),
			missingBody: fmt.Sprintf(`{"user_id":%q,"role":"lead"}`, p.outsiderAdminID),
			checkOracle: true,
		},
		{
			name: "remove_project_member", method: http.MethodDelete,
			privatePath: "/api/projects/" + p.project + "/members/" + p.insiderID.String(),
			missingPath: "/api/projects/" + missing + "/members/" + p.insiderID.String(),
			checkOracle: true,
		},
		{
			name: "subscribe_project", method: http.MethodPut,
			privatePath: "/api/projects/" + p.project + "/subscription", missingPath: "/api/projects/" + missing + "/subscription",
			checkOracle: true,
		},
		{
			name: "create_project_resource", method: http.MethodPost,
			privatePath: "/api/projects/" + p.project + "/resources", missingPath: "/api/projects/" + missing + "/resources",
			privateBody: `{"kind":"repository","ref":{"url":"https://github.com/acme/x.git"},"label":"Injected"}`,
			missingBody: `{"kind":"repository","ref":{"url":"https://github.com/acme/x.git"},"label":"Injected"}`,
			checkOracle: true,
		},
		{
			name: "patch_project_resource", method: http.MethodPatch,
			privatePath: "/api/projects/" + p.project + "/resources/" + p.resource,
			missingPath: "/api/projects/" + missing + "/resources/" + missing,
			privateBody: `{"label":"Hijacked"}`, missingBody: `{"label":"Hijacked"}`, checkOracle: true,
		},
		{
			name: "delete_project_resource", method: http.MethodDelete,
			privatePath: "/api/projects/" + p.project + "/resources/" + p.resource,
			missingPath: "/api/projects/" + missing + "/resources/" + missing,
			checkOracle: true,
		},
		// Private issue mutations & cross-boundary attachments
		{
			name: "create_issue_in_private_project", method: http.MethodPost,
			privatePath: "/api/issues", missingPath: "/api/issues",
			privateBody: fmt.Sprintf(`{"title":"Injected","project_id":%q}`, p.project),
			missingBody: fmt.Sprintf(`{"title":"Injected","project_id":%q}`, missing),
			checkOracle: true,
		},
		{
			name: "create_issue_under_private_parent", method: http.MethodPost,
			privatePath: "/api/issues", missingPath: "/api/issues",
			privateBody: fmt.Sprintf(`{"title":"Hijack child","parent_id":%q}`, p.issue),
			missingBody: fmt.Sprintf(`{"title":"Hijack child","parent_id":%q}`, missing),
			checkOracle: true,
		},
		{
			name: "patch_private_issue", method: http.MethodPatch,
			privatePath: "/api/issues/" + p.issue, missingPath: "/api/issues/" + missing,
			privateBody: `{"title":"Hijacked"}`, missingBody: `{"title":"Hijacked"}`, checkOracle: true,
		},
		{
			name: "move_private_issue", method: http.MethodPost,
			privatePath: "/api/issues/" + p.issue + "/move", missingPath: "/api/issues/" + missing + "/move",
			privateBody: `{"status_key":"done"}`, missingBody: `{"status_key":"done"}`, checkOracle: true,
		},
		{
			name: "delete_private_issue", method: http.MethodDelete,
			privatePath: "/api/issues/" + p.issue, missingPath: "/api/issues/" + missing,
			checkOracle: true,
		},
		{
			name: "batch_delete_private_issue", method: http.MethodPost,
			privatePath: "/api/issues/batch", missingPath: "/api/issues/batch",
			privateBody: fmt.Sprintf(`{"ids":[%q],"action":"delete"}`, p.issue),
			missingBody: fmt.Sprintf(`{"ids":[%q],"action":"delete"}`, missing),
			checkOracle: false,
		},
		{
			name: "batch_update_private_issue", method: http.MethodPost,
			privatePath: "/api/issues/batch", missingPath: "/api/issues/batch",
			privateBody: fmt.Sprintf(`{"ids":[%q],"action":"update","priority":"urgent"}`, p.issue),
			missingBody: fmt.Sprintf(`{"ids":[%q],"action":"update","priority":"urgent"}`, missing),
			checkOracle: false,
		},
		{
			name: "comment_on_private_issue", method: http.MethodPost,
			privatePath: "/api/issues/" + p.issue + "/comments", missingPath: "/api/issues/" + missing + "/comments",
			privateBody: `{"body":"Injected comment"}`, missingBody: `{"body":"Injected comment"}`, checkOracle: true,
		},
		{
			name: "patch_private_comment", method: http.MethodPatch,
			privatePath: "/api/comments/" + p.comment, missingPath: "/api/comments/" + missing,
			privateBody: `{"body":"Hijacked comment","revision":1}`, missingBody: `{"body":"Hijacked comment","revision":1}`, checkOracle: true,
		},
		{
			name: "delete_private_comment", method: http.MethodDelete,
			privatePath: "/api/comments/" + p.comment, missingPath: "/api/comments/" + missing,
			checkOracle: true,
		},
		{
			name: "create_private_deliverable", method: http.MethodPost,
			privatePath: "/api/issues/" + p.issue + "/deliverables", missingPath: "/api/issues/" + missing + "/deliverables",
			privateBody: `{"title":"Injected","external_url":"https://example.test/deliv"}`,
			missingBody: `{"title":"Injected","external_url":"https://example.test/deliv"}`,
			checkOracle: true,
		},
		{
			name: "delete_private_deliverable", method: http.MethodDelete,
			privatePath: "/api/issues/" + p.issue + "/deliverables/" + p.deliverable,
			missingPath: "/api/issues/" + missing + "/deliverables/" + missing,
			checkOracle: true,
		},
		{
			name: "create_private_issue_wakeup", method: http.MethodPost,
			privatePath: "/api/issues/" + p.issue + "/wakeups", missingPath: "/api/issues/" + missing + "/wakeups",
			privateBody: fmt.Sprintf(`{"agent_id":%q,"delay_minutes":10,"prompt":"Injected"}`, p.agent),
			missingBody: fmt.Sprintf(`{"agent_id":%q,"delay_minutes":10,"prompt":"Injected"}`, p.agent),
			checkOracle: true,
		},
		{
			name: "patch_private_wakeup", method: http.MethodPatch,
			privatePath: "/api/wakeups/" + p.wakeup, missingPath: "/api/wakeups/" + missing,
			privateBody: `{"prompt":"Hijacked wakeup"}`, missingBody: `{"prompt":"Hijacked wakeup"}`, checkOracle: true,
		},
		{
			name: "delete_private_wakeup", method: http.MethodDelete,
			privatePath: "/api/wakeups/" + p.wakeup, missingPath: "/api/wakeups/" + missing,
			checkOracle: true,
		},
		{
			name: "issue_collab_ticket", method: http.MethodPost,
			privatePath: "/api/issues/" + p.issue + "/collab-ticket", missingPath: "/api/issues/" + missing + "/collab-ticket",
			checkOracle: true,
		},
		{
			name: "delete_private_issue_pr", method: http.MethodDelete,
			privatePath: "/api/issues/" + p.issue + "/pull-requests/" + p.pr,
			missingPath: "/api/issues/" + missing + "/pull-requests/" + missing,
			checkOracle: true,
		},
		// Private doc & doc comment mutations
		{
			name: "patch_private_doc", method: http.MethodPatch,
			privatePath: "/api/docs/" + p.doc, missingPath: "/api/docs/" + missing,
			privateBody: `{"expected_revision":1,"title":"Hijacked"}`, missingBody: `{"expected_revision":1,"title":"Hijacked"}`,
			checkOracle: true,
		},
		{
			name: "delete_private_doc", method: http.MethodDelete,
			privatePath: "/api/docs/" + p.doc, missingPath: "/api/docs/" + missing,
			checkOracle: true,
		},
		{
			name: "doc_collab_ticket", method: http.MethodPost,
			privatePath: "/api/docs/" + p.doc + "/collab-ticket", missingPath: "/api/docs/" + missing + "/collab-ticket",
			checkOracle: true,
		},
		{
			name: "patch_private_doc_comment", method: http.MethodPatch,
			privatePath: "/api/docs/" + p.doc + "/comments/" + p.docComment,
			missingPath: "/api/docs/" + missing + "/comments/" + missing,
			privateBody: `{"body":"Hijacked"}`, missingBody: `{"body":"Hijacked"}`, checkOracle: true,
		},
		{
			name: "delete_private_doc_comment", method: http.MethodDelete,
			privatePath: "/api/docs/" + p.doc + "/comments/" + p.docComment,
			missingPath: "/api/docs/" + missing + "/comments/" + missing,
			checkOracle: true,
		},
		// Private autopilot mutations
		{
			name: "create_autopilot_on_private_project", method: http.MethodPost,
			privatePath: "/api/autopilots", missingPath: "/api/autopilots",
			privateBody: fmt.Sprintf(`{"name":"SpyAP","trigger_kind":"schedule","cron_expression":"0 9 * * *","timezone":"UTC","project_id":%q,"assignee_type":"agent","assignee_id":%q,"issue_title_template":"leak"}`, p.project, p.agent),
			missingBody: fmt.Sprintf(`{"name":"SpyAP","trigger_kind":"schedule","cron_expression":"0 9 * * *","timezone":"UTC","project_id":%q,"assignee_type":"agent","assignee_id":%q,"issue_title_template":"leak"}`, missing, p.agent),
			checkOracle: true,
		},
		{
			name: "patch_private_autopilot", method: http.MethodPatch,
			privatePath: "/api/autopilots/" + p.autopilot, missingPath: "/api/autopilots/" + missing,
			privateBody: `{"name":"HijackedAP"}`, missingBody: `{"name":"HijackedAP"}`, checkOracle: true,
		},
		{
			name: "trigger_private_autopilot", method: http.MethodPost,
			privatePath: "/api/autopilots/" + p.autopilot + "/trigger", missingPath: "/api/autopilots/" + missing + "/trigger",
			checkOracle: true,
		},
		{
			name: "delete_private_autopilot", method: http.MethodDelete,
			privatePath: "/api/autopilots/" + p.autopilot, missingPath: "/api/autopilots/" + missing,
			checkOracle: true,
		},
		// Private run & attachment mutations
		{
			name: "cancel_private_run", method: http.MethodPost,
			privatePath: "/api/runs/" + p.run + "/cancel", missingPath: "/api/runs/" + missing + "/cancel",
			checkOracle: true,
		},
		{
			name: "retry_private_run", method: http.MethodPost,
			privatePath: "/api/runs/" + p.run + "/retry", missingPath: "/api/runs/" + missing + "/retry",
			checkOracle: true,
		},
		{
			name: "delete_private_attachment", method: http.MethodDelete,
			privatePath: "/api/attachments/" + p.attachment, missingPath: "/api/attachments/" + missing,
			checkOracle: true,
		},
		{
			name: "delete_private_deliverable_attachment", method: http.MethodDelete,
			privatePath: "/api/attachments/" + p.deliverableAttachment, missingPath: "/api/attachments/" + missing,
			checkOracle: true,
		},
		// Pinning & member project grant escalation
		{
			name: "pin_private_project", method: http.MethodPost,
			privatePath: "/api/pins", missingPath: "/api/pins",
			privateBody: fmt.Sprintf(`{"item_type":"project","item_id":%q}`, p.project),
			missingBody: fmt.Sprintf(`{"item_type":"project","item_id":%q}`, missing),
			checkOracle: true,
		},
		{
			name: "pin_private_issue", method: http.MethodPost,
			privatePath: "/api/pins", missingPath: "/api/pins",
			privateBody: fmt.Sprintf(`{"item_type":"issue","item_id":%q}`, p.issue),
			missingBody: fmt.Sprintf(`{"item_type":"issue","item_id":%q}`, missing),
			checkOracle: true,
		},
		{
			name: "pin_private_doc", method: http.MethodPost,
			privatePath: "/api/pins", missingPath: "/api/pins",
			privateBody: fmt.Sprintf(`{"item_type":"doc","item_id":%q}`, p.doc),
			missingBody: fmt.Sprintf(`{"item_type":"doc","item_id":%q}`, missing),
			checkOracle: true,
		},
	}

	callers := []struct {
		label string
		do    func(method, path, body string) (*http.Response, string)
	}{
		{"member", func(m, path, b string) (*http.Response, string) { return collaborationRequest(t, p.outsider, m, path, b) }},
		{"non-owner admin", func(m, path, b string) (*http.Response, string) { return collaborationRequest(t, p.outsiderAdmin, m, path, b) }},
		{"chained run", func(m, path, b string) (*http.Response, string) { return p.bearer(t, token, m, path, b) }},
	}

	for _, tc := range cases {
		for _, caller := range callers {
			resp, body := caller.do(tc.method, tc.privatePath, tc.privateBody)
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				if tc.name != "batch_delete_private_issue" && tc.name != "batch_update_private_issue" {
					t.Errorf("%s %s (%s %s) succeeded with %d: %s", caller.label, tc.name, tc.method, tc.privatePath, resp.StatusCode, body)
				}
			}
			assertNoPrivateData(t, p, caller.label+" "+tc.name, withoutEcho(tc.privatePath+" "+tc.privateBody, body))
			if tc.checkOracle {
				mResp, mBody := caller.do(tc.method, tc.missingPath, tc.missingBody)
				if resp.StatusCode != mResp.StatusCode {
					t.Errorf("%s %s oracle: private=%d (%s) vs missing=%d (%s)", caller.label, tc.name, resp.StatusCode, body, mResp.StatusCode, mBody)
				}
			}
		}
	}

	// Verify every private entity survived all outsider mutation attempts intact.
	if got := collaborationFields(t, p.insider, http.MethodGet, "/api/projects/"+p.project, "", http.StatusOK); !strings.Contains(string(got["name"]), "QuartzProjectMarker") {
		t.Fatalf("private project was mutated: %s", got["name"])
	}
	if got := collaborationFields(t, p.insider, http.MethodGet, "/api/issues/"+p.issue, "", http.StatusOK); !strings.Contains(string(got["title"]), "TopazIssueMarker") {
		t.Fatalf("private issue was mutated: %s", got["title"])
	}
	if got := collaborationFields(t, p.insider, http.MethodGet, "/api/docs/"+p.doc, "", http.StatusOK); !strings.Contains(string(got["title"]), "AmberDocMarker") {
		t.Fatalf("private doc was mutated: %s", got["title"])
	}
	if got := collaborationFields(t, p.insider, http.MethodGet, "/api/autopilots/"+p.autopilot, "", http.StatusOK); !strings.Contains(string(got["name"]), "SapphireAutopilotMarker") {
		t.Fatalf("private autopilot was mutated: %s", got["name"])
	}
	if resp, body := collaborationRequest(t, p.insider, http.MethodGet, "/api/deliverables/"+p.deliverable+"/download", ""); resp.StatusCode != http.StatusOK || !strings.Contains(body, "RubyDeliverableMarker") {
		t.Fatalf("private deliverable was mutated/deleted: %d %s", resp.StatusCode, body)
	}
	if resp, body := collaborationRequest(t, p.insider, http.MethodGet, "/api/attachments/"+p.unboundAttachment, ""); resp.StatusCode != http.StatusOK || !strings.Contains(body, "PearlUnboundMarker") {
		t.Fatalf("unbound attachment was mutated/deleted: %d %s", resp.StatusCode, body)
	}
}
