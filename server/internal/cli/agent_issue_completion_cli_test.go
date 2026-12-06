package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssueStatusAndMCPReportAgentCompletionReview(t *testing.T) {
	runToken := "bat_run_" + strings.Repeat("d", 40)
	reviewerID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	redirectedJSON := fmt.Sprintf(`{
		"id": %q,
		"identifier": "ALP-12",
		"title": "Gated task",
		"status_key": "in_review",
		"priority": "high",
		"assignee": {"type": "member", "id": %q},
		"rebalanced": false,
		"completion_review": {
			"rule": "checked",
			"requested_status_key": "done",
			"status_key": "in_review",
			"reviewer": {"type": "member", "id": %q, "name": "Ada Reviewer"},
			"delivery_submitted": false,
			"next_step": "Workspace rule agent_issue_completion=checked moved ALP-12 to in_review for Ada Reviewer (member:%s) because no finished run on this issue has checked evidence. Post a delivery comment with 'baton comment add ALP-12 --body \"...\"' (or baton_add_comment) and attach it with 'baton issue status ALP-12 in_review --review-comment <comment-id>' (or baton_move_issue)."
		}
	}`, mcpTestIssueID, reviewerID, reviewerID, reviewerID)

	refusedJSON := fmt.Sprintf(`{
		"error": {
			"code": "review_required",
			"message": "workspace rule agent_issue_completion=reviewed requires member review before closing ALP-12, and this workflow has no in_review step; reviewer is Ada Reviewer (member:%s): post a delivery comment (baton comment add ALP-12 --body \"...\" or baton_add_comment) and assign the issue to member:%s (baton issue assign ALP-12 --member %s or baton_assign_issue)"
		}
	}`, reviewerID, reviewerID, reviewerID)

	pendingJSON := fmt.Sprintf(`{
		"id": %q,
		"identifier": "ALP-12",
		"title": "Gated task",
		"status_key": "in_progress",
		"priority": "high",
		"assignee": {"type": "agent", "id": %q},
		"rebalanced": false,
		"completion_review": {
			"rule": "checked",
			"requested_status_key": "done",
			"status_key": "in_progress",
			"pending": true,
			"reviewer": {"type": "member", "id": %q, "name": "Ada Reviewer"},
			"delivery_submitted": false,
			"next_step": "Workspace rule agent_issue_completion=checked recorded your request to move ALP-12 to done: ALP-12 will be completed when this run ends with passed machine checks; if the checks do not pass or none run, it will go to Ada Reviewer (member:%s) for review. Finish this run so Baton can run the checks and complete or route ALP-12."
		}
	}`, mcpTestIssueID, mcpTestAgentOnlineID, reviewerID, reviewerID)

	mode := "redirect"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/members" {
			fmt.Fprintf(w, `{"members":[{"user_id":%q,"name":"Ada Reviewer","email":"ada@example.test","role":"owner"}]}`, reviewerID)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/issues/ALP-12/move" {
			switch mode {
			case "refuse":
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(refusedJSON))
			case "pending":
				_, _ = w.Write([]byte(pendingJSON))
			default:
				_, _ = w.Write([]byte(redirectedJSON))
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	_ = testHome(t)
	t.Setenv("BATON_API_URL", server.URL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
	t.Setenv("BATON_RUN_TOKEN", runToken)

	// 1. CLI table output prints the issue in in_review plus the completion_review guidance.
	stdout, stderr, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "done")
	if err != nil || stderr != "" {
		t.Fatalf("CLI redirect = err %v stderr %q", err, stderr)
	}
	for _, want := range []string{"in_review", "agent_issue_completion=checked", "Ada Reviewer", reviewerID, "baton comment add ALP-12", "--review-comment"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("CLI table stdout %q missing %q", stdout, want)
		}
	}

	// 2. CLI JSON output preserves completion_review metadata.
	jsonOut, _, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "done", "--output", "json")
	if err != nil {
		t.Fatalf("CLI JSON redirect: %v", err)
	}
	for _, want := range []string{`"completion_review"`, `"rule": "checked"`, `"Ada Reviewer"`, reviewerID} {
		if !strings.Contains(jsonOut, want) {
			t.Fatalf("CLI JSON stdout %q missing %q", jsonOut, want)
		}
	}

	// 3. MCP baton_move_issue on redirect returns completion_review metadata and guidance text.
	mcpSrv := &mcpStdioServer{deps: Deps{}}
	res := mcpSrv.callMoveIssue(t.Context(), json.RawMessage(`{"issue":"ALP-12","status_key":"done"}`))
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("MCP redirect result = %+v", res)
	}
	mcpText := res.Content[0].Text
	for _, want := range []string{`"completion_review"`, `"checked"`, "Ada Reviewer", reviewerID, "baton_add_comment", "baton_move_issue"} {
		if !strings.Contains(mcpText, want) {
			t.Fatalf("MCP redirect text %q missing %q", mcpText, want)
		}
	}

	// 4. Refused move (no review step in workflow): both CLI and MCP surface rule, reviewer, and delivery instructions.
	mode = "refuse"
	_, errOut, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "done")
	if err == nil {
		t.Fatal("expected CLI refusal error")
	}
	combinedErr := err.Error() + " " + errOut
	for _, want := range []string{"review_required", "agent_issue_completion=reviewed", "Ada Reviewer", reviewerID, "baton comment add ALP-12"} {
		if !strings.Contains(combinedErr, want) {
			t.Fatalf("CLI refusal %q missing %q", combinedErr, want)
		}
	}

	mcpErrRes := mcpSrv.callMoveIssue(t.Context(), json.RawMessage(`{"issue":"ALP-12","status_key":"done"}`))
	if !mcpErrRes.IsError || len(mcpErrRes.Content) == 0 {
		t.Fatalf("expected MCP error result, got %+v", mcpErrRes)
	}
	for _, want := range []string{"agent_issue_completion=reviewed", "Ada Reviewer", reviewerID, "baton_add_comment", "baton_assign_issue"} {
		if !strings.Contains(mcpErrRes.Content[0].Text, want) {
			t.Fatalf("MCP refusal %q missing %q", mcpErrRes.Content[0].Text, want)
		}
	}

	// 5. Pending completion on the working run under checked: both CLI (table + JSON) and MCP show the deferred outcome and reviewer.
	mode = "pending"
	pendingOut, pendingErr, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "done")
	if err != nil || pendingErr != "" {
		t.Fatalf("CLI pending = err %v stderr %q", err, pendingErr)
	}
	for _, want := range []string{"in_progress", "passed machine checks", "Ada Reviewer", reviewerID, "Finish this run"} {
		if !strings.Contains(pendingOut, want) {
			t.Fatalf("CLI pending stdout %q missing %q", pendingOut, want)
		}
	}
	pendingJSONOut, _, err := runIssueCLI(t, "", "issue", "status", "ALP-12", "done", "--output", "json")
	if err != nil {
		t.Fatalf("CLI pending JSON: %v", err)
	}
	for _, want := range []string{`"pending": true`, `"requested_status_key": "done"`, `"status_key": "in_progress"`, `"Ada Reviewer"`} {
		if !strings.Contains(pendingJSONOut, want) {
			t.Fatalf("CLI pending JSON stdout %q missing %q", pendingJSONOut, want)
		}
	}
	mcpPendingRes := mcpSrv.callMoveIssue(t.Context(), json.RawMessage(`{"issue":"ALP-12","status_key":"done"}`))
	if mcpPendingRes.IsError || len(mcpPendingRes.Content) == 0 {
		t.Fatalf("MCP pending result = %+v", mcpPendingRes)
	}
	for _, want := range []string{`"pending": true`, "passed machine checks", "Ada Reviewer", reviewerID, "Finish this run"} {
		if !strings.Contains(mcpPendingRes.Content[0].Text, want) {
			t.Fatalf("MCP pending text %q missing %q", mcpPendingRes.Content[0].Text, want)
		}
	}
}
