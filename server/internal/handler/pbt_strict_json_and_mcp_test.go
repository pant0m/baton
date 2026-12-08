package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"pgregory.net/rapid"
)

// TestPBTStrictJSONBrowserRoutesRejectUnknownFields verifies the repository contract
// that browser JSON write routes reject unknown JSON fields with HTTP 400 and code
// "validation" across randomized extra keys and value shapes.
func TestPBTStrictJSONBrowserRoutesRejectUnknownFields(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)

	type writeRoute struct {
		name   string
		method string
		path   string
		base   map[string]any
	}
	strictRoutes := []writeRoute{
		{"create_project", http.MethodPost, "/api/projects", map[string]any{"name": "StrictProj"}},
		{"create_label", http.MethodPost, "/api/labels", map[string]any{"name": "strict-label", "color": "#2563eb"}},
		{"create_status", http.MethodPost, "/api/statuses", map[string]any{"name": "StrictStatus", "category": "started"}},
		{"create_quick_action", http.MethodPost, "/api/quick-actions", map[string]any{"name": "StrictQA", "body": "hello"}},
		{"create_issue_view", http.MethodPost, "/api/issue-views", map[string]any{"name": "StrictView", "filters": map[string]any{}}},
		{"create_agent", http.MethodPost, "/api/agents", map[string]any{"name": "StrictAgent"}},
		{"create_skill", http.MethodPost, "/api/skills", map[string]any{"name": "strict-skill", "content": "instructions"}},
		{"create_webhook", http.MethodPost, "/api/webhooks", map[string]any{"name": "StrictHook", "target_url": "https://example.com/hook", "events": []string{"issue.created"}}},
	}

	rapid.Check(t, func(rt *rapid.T) {
		route := rapid.SampledFrom(strictRoutes).Draw(rt, "route")
		extraKey := rapid.StringMatching(`unknown_[a-z0-9_]{3,14}`).Draw(rt, "extraKey")
		extraVal := rapid.OneOf(
			rapid.Map(rapid.String(), func(s string) any { return s }),
			rapid.Map(rapid.IntRange(-1000, 1000), func(n int) any { return n }),
			rapid.Map(rapid.Bool(), func(b bool) any { return b }),
			rapid.Just[any](map[string]any{"nested": true}),
			rapid.Just[any]([]any{1, "two"}),
			rapid.Just[any](nil),
		).Draw(rt, "extraVal")

		payload := make(map[string]any, len(route.base)+1)
		for k, v := range route.base {
			payload[k] = v
		}
		payload[extraKey] = extraVal
		raw, err := json.Marshal(payload)
		if err != nil {
			rt.Fatalf("marshal payload: %v", err)
		}

		resp, body := collaborationRequest(t, f, route.method, route.path, string(raw))
		if resp.StatusCode != http.StatusBadRequest {
			rt.Fatalf("%s accepted unknown field %q: status=%d body=%s", route.name, extraKey, resp.StatusCode, body)
		}
		if code := responseErrorCode(body); code != "validation" {
			rt.Fatalf("%s unknown field %q returned code=%q, want validation (body=%s)", route.name, extraKey, code, body)
		}
	})

	// CLI-compatible routes marked allowUnknownJSONFields must tolerate unknown future fields.
	cliRoutes := []writeRoute{
		{"cli_create_issue", http.MethodPost, "/api/issues", map[string]any{"title": "CompatIssue"}},
		{"cli_create_doc", http.MethodPost, "/api/docs", map[string]any{"title": "CompatDoc", "content": "hi"}},
	}
	for _, route := range cliRoutes {
		payload := make(map[string]any, len(route.base)+1)
		for k, v := range route.base {
			payload[k] = v
		}
		payload["future_cli_field"] = "tolerated"
		raw, _ := json.Marshal(payload)
		resp, body := collaborationRequest(t, f, route.method, route.path, string(raw))
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s rejected unknown CLI field: status=%d body=%s", route.name, resp.StatusCode, body)
		}
	}
}
