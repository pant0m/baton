package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/protocol"
)

func TestRunDetailMarksDoneChecksThatPassedBeforeTheWork(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	agent := createAgent(t, f.projectFixture, `{"name":"Marker"}`)
	_, issue := f.create(t, `{"title":"Checked","done_checks":[{"name":"unit","command":"make test"},{"name":"lint","command":"make lint"}]}`)
	issueID := fieldID(t, issue["id"])
	seed := func(after time.Duration, results ...protocol.VerificationCheckResult) string {
		t.Helper()
		encoded, err := json.Marshal(results)
		if err != nil {
			t.Fatal(err)
		}
		at := f.server.Clock.Now().Add(after)
		var id uuid.UUID
		if err := f.server.Pool.QueryRow(t.Context(), `
			INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type, triggered_by_id, status, verification_results, claimed_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'assign', 'agent', $3, 'completed', $4, $5, $5, $5) RETURNING id`,
			f.ws, issueID, agent, encoded, at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	issueResult := func(name string, passed, baseline bool, attempt int) protocol.VerificationCheckResult {
		return protocol.VerificationCheckResult{
			Name: name, Passed: passed, Attempt: attempt, Source: protocol.VerificationSourceIssue, Baseline: baseline,
		}
	}
	first := seed(time.Hour,
		issueResult("unit", false, true, 0), issueResult("lint", true, true, 0),
		issueResult("unit", true, false, 1), issueResult("lint", true, false, 1))
	// A later run has no baseline rows of its own; lint still passed before the issue's work started.
	second := seed(2*time.Hour,
		issueResult("unit", true, false, 1), issueResult("lint", true, false, 1),
		protocol.VerificationCheckResult{Name: "lint", Passed: true, Attempt: 1})

	marked := func(runID string) []map[string]json.RawMessage {
		t.Helper()
		resp, body := collaborationRequest(t, f.projectFixture, http.MethodGet, "/api/runs/"+runID, "")
		var results []map[string]json.RawMessage
		if err := json.Unmarshal(projectFields(t, resp, body, http.StatusOK)["verification_results"], &results); err != nil {
			t.Fatal(err)
		}
		return results
	}
	for _, tc := range []struct {
		run  string
		want []string
	}{
		{first, []string{"false", "true", "false", "true"}},
		{second, []string{"false", "true", "false"}},
	} {
		results := marked(tc.run)
		if len(results) != len(tc.want) {
			t.Fatalf("run %s returned %d results, want %d", tc.run, len(results), len(tc.want))
		}
		for i, row := range results {
			if got := string(row["passed_at_baseline"]); got != tc.want[i] {
				t.Errorf("run %s result %d (%s) passed_at_baseline = %s, want %s", tc.run, i, row["name"], got, tc.want[i])
			}
		}
	}
}
