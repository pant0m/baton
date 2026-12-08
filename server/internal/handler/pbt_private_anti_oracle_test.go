package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"pgregory.net/rapid"
)

func responseErrorCode(body string) string {
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		return ""
	}
	if parsed.Error.Code != "" {
		return parsed.Error.Code
	}
	return parsed.Code
}

// TestPBTPrivateProjectAntiOracleEquivalence verifies that across randomly chosen
// outsider actors (ordinary member, non-owner admin, guest scoped to a public
// project, and chained outsider run token) and private-project read/write routes,
// probing a real private resource ID is indistinguishable in HTTP status and error
// code from probing a fresh non-existent UUID, and never leaks any private marker.
func TestPBTPrivateProjectAntiOracleEquivalence(t *testing.T) {
	t.Parallel()
	p := newPrivateProjectFixture(t)
	runToken := p.chainedOutsiderRun(t)

	// Add a guest scoped strictly to the public project.
	invite := collaborationFields(t, p.projectFixture, http.MethodPost, "/api/workspace/invites",
		fmt.Sprintf(`{"role":"guest","project_ids":[%q]}`, p.publicProject), http.StatusCreated)
	inviteURL := teamModeString(t, invite["invite_url"])
	inviteTok := inviteURL[strings.LastIndex(inviteURL, "/invite/")+len("/invite/"):]
	guestClient, guestCSRF := loginClientForEmail(t, p.server, "guest-pbt-oracle@example.com")
	resp, body := authRequest(t, guestClient, p.server, http.MethodPost, "/api/invites/"+inviteTok+"/accept", "", guestCSRF)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("accept guest invite: %d %s", resp.StatusCode, body)
	}
	guest := projectFixture{server: p.server, client: guestClient, csrf: guestCSRF, ws: p.ws}

	type actorKind struct {
		name string
		call func(t *testing.T, method, path, body string) (*http.Response, string)
	}
	actors := []actorKind{
		{name: "member", call: func(t *testing.T, m, path, b string) (*http.Response, string) {
			return collaborationRequest(t, p.outsider, m, path, b)
		}},
		{name: "outsider_admin", call: func(t *testing.T, m, path, b string) (*http.Response, string) {
			return collaborationRequest(t, p.outsiderAdmin, m, path, b)
		}},
		{name: "guest", call: func(t *testing.T, m, path, b string) (*http.Response, string) {
			return collaborationRequest(t, guest, m, path, b)
		}},
		{name: "chained_run", call: func(t *testing.T, m, path, b string) (*http.Response, string) {
			return p.bearer(t, runToken, m, path, b)
		}},
	}

	type routeProbe struct {
		name        string
		method      string
		privatePath string
		missingPath func(missing string) string
		body        string
	}
	probes := []routeProbe{
		{"get_project", http.MethodGet, "/api/projects/" + p.project, func(m string) string { return "/api/projects/" + m }, ""},
		{"patch_project", http.MethodPatch, "/api/projects/" + p.project, func(m string) string { return "/api/projects/" + m }, `{"name":"Tampered"}`},
		{"delete_project", http.MethodDelete, "/api/projects/" + p.project, func(m string) string { return "/api/projects/" + m }, ""},
		{"get_issue", http.MethodGet, "/api/issues/" + p.issue, func(m string) string { return "/api/issues/" + m }, ""},
		{"patch_issue", http.MethodPatch, "/api/issues/" + p.issue, func(m string) string { return "/api/issues/" + m }, `{"title":"Tampered"}`},
		{"delete_issue", http.MethodDelete, "/api/issues/" + p.issue, func(m string) string { return "/api/issues/" + m }, ""},
		{"post_issue_comment", http.MethodPost, "/api/issues/" + p.issue + "/comments", func(m string) string { return "/api/issues/" + m + "/comments" }, `{"body":"probe"}`},
		{"get_issue_comments", http.MethodGet, "/api/issues/" + p.issue + "/comments", func(m string) string { return "/api/issues/" + m + "/comments" }, ""},
		{"get_doc", http.MethodGet, "/api/docs/" + p.doc, func(m string) string { return "/api/docs/" + m }, ""},
		{"patch_doc", http.MethodPatch, "/api/docs/" + p.doc, func(m string) string { return "/api/docs/" + m }, `{"title":"Tampered"}`},
		{"delete_doc", http.MethodDelete, "/api/docs/" + p.doc, func(m string) string { return "/api/docs/" + m }, ""},
		{"get_doc_comments", http.MethodGet, "/api/docs/" + p.doc + "/comments", func(m string) string { return "/api/docs/" + m + "/comments" }, ""},
		{"post_doc_comment", http.MethodPost, "/api/docs/" + p.doc + "/comments", func(m string) string { return "/api/docs/" + m + "/comments" }, `{"body":"probe"}`},
		{"get_run", http.MethodGet, "/api/runs/" + p.run, func(m string) string { return "/api/runs/" + m }, ""},
		{"get_run_events", http.MethodGet, "/api/runs/" + p.run + "/events", func(m string) string { return "/api/runs/" + m + "/events" }, ""},
		{"get_attachment", http.MethodGet, "/api/attachments/" + p.attachment, func(m string) string { return "/api/attachments/" + m }, ""},
		{"get_unbound_attachment", http.MethodGet, "/api/attachments/" + p.unboundAttachment, func(m string) string { return "/api/attachments/" + m }, ""},
		{"get_deliverable", http.MethodGet, "/api/deliverables/" + p.deliverable, func(m string) string { return "/api/deliverables/" + m }, ""},
		{"get_autopilot", http.MethodGet, "/api/autopilots/" + p.autopilot, func(m string) string { return "/api/autopilots/" + m }, ""},
		{"delete_autopilot", http.MethodDelete, "/api/autopilots/" + p.autopilot, func(m string) string { return "/api/autopilots/" + m }, ""},
		{"delete_wakeup", http.MethodDelete, "/api/wakeups/" + p.wakeup, func(m string) string { return "/api/wakeups/" + m }, ""},
		{"delete_pr", http.MethodDelete, "/api/issues/" + p.issue + "/pull-requests/" + p.pr, func(m string) string { return "/api/issues/" + m + "/pull-requests/" + m }, ""},
	}

	rapid.Check(t, func(rt *rapid.T) {
		actor := rapid.SampledFrom(actors).Draw(rt, "actor")
		probe := rapid.SampledFrom(probes).Draw(rt, "probe")
		missing := uuid.NewString()

		privResp, privBody := actor.call(t, probe.method, probe.privatePath, probe.body)
		missResp, missBody := actor.call(t, probe.method, probe.missingPath(missing), probe.body)

		if privResp.StatusCode != missResp.StatusCode {
			rt.Fatalf("existence oracle on %s %s as %s: private=%d (%s) vs missing=%d (%s)",
				probe.method, probe.name, actor.name, privResp.StatusCode, privBody, missResp.StatusCode, missBody)
		}
		if responseErrorCode(privBody) != responseErrorCode(missBody) {
			rt.Fatalf("error code oracle on %s %s as %s: private=%q vs missing=%q",
				probe.method, probe.name, actor.name, privBody, missBody)
		}
		if privResp.StatusCode >= 200 && privResp.StatusCode < 300 {
			rt.Fatalf("outsider %s unexpectedly succeeded (%d) on %s %s", actor.name, privResp.StatusCode, probe.method, probe.name)
		}
		assertNoPrivateData(t, p, actor.name+" "+probe.name, withoutEcho(probe.privatePath, privBody))

		// Search probes using slices of private markers must never leak private matches.
		marker := rapid.SampledFrom(p.markers).Draw(rt, "marker")
		query := marker[:min(len(marker), rapid.IntRange(4, len(marker)).Draw(rt, "prefixLen"))]
		searchPath := "/api/search?q=" + url.QueryEscape(query)
		_, searchBody := actor.call(t, http.MethodGet, searchPath, "")
		// /api/search echoes the caller's own "query" string; inspect "results" for any private leakage.
		var searchResp struct {
			Results json.RawMessage `json:"results"`
		}
		if err := json.Unmarshal([]byte(searchBody), &searchResp); err == nil && len(searchResp.Results) > 0 {
			assertNoPrivateData(t, p, actor.name+" search "+query, string(searchResp.Results))
		} else {
			assertNoPrivateData(t, p, actor.name+" search "+query, strings.ReplaceAll(searchBody, query, ""))
		}
	})

	// Confirm insider's private records survived all outsider mutation probes completely untouched.
	projFields := collaborationFields(t, p.insider, http.MethodGet, "/api/projects/"+p.project, "", http.StatusOK)
	if !strings.Contains(fmt.Sprint(projFields["name"]), "QuartzProjectMarker") {
		t.Fatalf("private project was mutated: %+v", projFields)
	}
	issueFields := collaborationFields(t, p.insider, http.MethodGet, "/api/issues/"+p.issue, "", http.StatusOK)
	if !strings.Contains(fmt.Sprint(issueFields["title"]), "TopazIssueMarker") {
		t.Fatalf("private issue was mutated: %+v", issueFields)
	}
	docFields := collaborationFields(t, p.insider, http.MethodGet, "/api/docs/"+p.doc, "", http.StatusOK)
	if !strings.Contains(fmt.Sprint(docFields["title"]), "AmberDocMarker") {
		t.Fatalf("private doc was mutated: %+v", docFields)
	}
}
