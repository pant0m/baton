package handler_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAgentAndIssueJSONDecodeErrorsNameFieldAndExpectedType(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	issuePath, _ := f.create(t, `{"title":"Decode check"}`)
	agentID := createAgent(t, f.projectFixture, `{"name":"Decode Target"}`)

	cases := []struct {
		name      string
		method    string
		path      string
		body      string
		wantField string
		mustHave  []string
		forbid    []string
	}{
		{
			name:      "POST /api/agents unknown field",
			method:    http.MethodPost,
			path:      "/api/agents",
			body:      `{"name":"Bot","bogus_field":true}`,
			wantField: "bogus_field",
			mustHave:  []string{"unknown JSON field", `"bogus_field"`},
			forbid:    []string{"expected an agent object"},
		},
		{
			name:      "PATCH /api/agents unknown field",
			method:    http.MethodPatch,
			path:      "/api/agents/" + agentID,
			body:      `{"bogus_field":1}`,
			wantField: "bogus_field",
			mustHave:  []string{"unknown JSON field", `"bogus_field"`},
			forbid:    []string{"expected an agent object"},
		},
		{
			name:      "POST /api/agents wrong type for integer",
			method:    http.MethodPost,
			path:      "/api/agents",
			body:      `{"name":"Bot","max_concurrency":"five"}`,
			wantField: "max_concurrency",
			mustHave:  []string{`"max_concurrency"`, "integer", "string"},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "POST /api/agents out-of-range integer",
			method:    http.MethodPost,
			path:      "/api/agents",
			body:      `{"name":"Bot","max_concurrency":9999999999999999999}`,
			wantField: "max_concurrency",
			mustHave:  []string{`"max_concurrency"`, "integer"},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "PATCH /api/agents wrong type on raw field",
			method:    http.MethodPatch,
			path:      "/api/agents/" + agentID,
			body:      `{"max_run_tokens":"many"}`,
			wantField: "max_run_tokens",
			mustHave:  []string{`"max_run_tokens"`, "integer", "string"},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "PATCH /api/agents wrong type on boolean raw field",
			method:    http.MethodPatch,
			path:      "/api/agents/" + agentID,
			body:      `{"doom_loop_protection":"yes"}`,
			wantField: "doom_loop_protection",
			mustHave:  []string{`"doom_loop_protection"`, "boolean", "string"},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "PATCH /api/agents wrong type on custom_args",
			method:    http.MethodPatch,
			path:      "/api/agents/" + agentID,
			body:      `{"custom_args":"--fast"}`,
			wantField: "custom_args",
			mustHave:  []string{`"custom_args"`, "array of strings", "string"},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "PATCH /api/agents nested unknown field in fallback_routes",
			method:    http.MethodPatch,
			path:      "/api/agents/" + agentID,
			body:      fmt.Sprintf(`{"fallback_routes":[{"bogus":1}]}`),
			wantField: "fallback_routes",
			mustHave:  []string{"unknown JSON field", `"bogus"`, `"fallback_routes"`},
			forbid:    []string{"invalid agent field"},
		},
		{
			name:      "PATCH /api/issues wrong type string field",
			method:    http.MethodPatch,
			path:      "/api/issues" + issuePath,
			body:      `{"title":123}`,
			wantField: "title",
			mustHave:  []string{`"title"`, "string", "number"},
			forbid:    []string{"invalid value for title"},
		},
		{
			name:      "PATCH /api/issues null on non-nullable string field",
			method:    http.MethodPatch,
			path:      "/api/issues" + issuePath,
			body:      `{"title":null}`,
			wantField: "title",
			mustHave:  []string{`"title"`, "string", "null"},
			forbid:    []string{"invalid value for title"},
		},
		{
			name:      "PATCH /api/issues wrong type integer field",
			method:    http.MethodPatch,
			path:      "/api/issues" + issuePath,
			body:      `{"revision":"abc"}`,
			wantField: "revision",
			mustHave:  []string{`"revision"`, "integer", "string"},
			forbid:    []string{"invalid value for revision"},
		},
		{
			name:      "PATCH /api/issues wrong type boolean field",
			method:    http.MethodPatch,
			path:      "/api/issues" + issuePath,
			body:      `{"defer_start":"yes"}`,
			wantField: "defer_start",
			mustHave:  []string{`"defer_start"`, "boolean", "string"},
			forbid:    []string{"invalid value for defer_start"},
		},
		{
			name:      "PATCH /api/issues wrong type object field",
			method:    http.MethodPatch,
			path:      "/api/issues" + issuePath,
			body:      `{"custom_fields":["bad"]}`,
			wantField: "custom_fields",
			mustHave:  []string{`"custom_fields"`, "JSON object", "array"},
			forbid:    []string{"invalid value for custom_fields"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, respBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, tc.method, tc.path, tc.body)
			assertStatusError(t, resp, respBody, http.StatusBadRequest, "validation", tc.wantField)
			msg := errorMessageFromBody(t, respBody)
			for _, sub := range tc.mustHave {
				if !strings.Contains(msg, sub) {
					t.Errorf("message = %q, missing %q", msg, sub)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(msg, bad) {
					t.Errorf("message = %q, must not contain %q", msg, bad)
				}
			}
		})
	}
}
