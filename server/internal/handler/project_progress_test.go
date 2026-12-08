package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestProjectProgressEndpointAndVisibility(t *testing.T) {
	t.Parallel()
	f := runAuthFixture{issueFixture: newIssueFixture(t)}
	outsider, _ := f.member(t, f.ws, "progress-outsider@example.com", "member")
	allowed, allowedID := f.member(t, f.ws, "progress-member@example.com", "member")

	// Create a private project owned by workspace owner.
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/projects", `{"name":"Secret Initiative","visibility":"private"}`)
	projID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])

	// Add allowed member to private project.
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/projects/"+projID+"/members", fmt.Sprintf(`{"user_id":%q,"role":"member"}`, allowedID))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add project member = %d %s", resp.StatusCode, body)
	}

	// Create two issues, advance 14 days, complete one issue.
	i1Path, _ := f.create(t, fmt.Sprintf(`{"title":"Task 1","project_id":%q}`, projID))
	_, _ = f.create(t, fmt.Sprintf(`{"title":"Task 2","project_id":%q}`, projID))
	f.server.Clock.Advance(14 * 24 * time.Hour)
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
		"/api/issues"+i1Path+"/move", `{"status_key":"done"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move issue done = %d %s", resp.StatusCode, body)
	}

	// Outsider cannot read private project progress -> 404.
	resp, body = outsider.request(t, http.MethodGet, "/"+projID+"/progress", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// Allowed member can read private project progress -> 200 with 26 weekly points and a forecast.
	resp, body = allowed.request(t, http.MethodGet, "/"+projID+"/progress", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET progress as member = %d %s", resp.StatusCode, body)
	}
	var payload struct {
		Points []struct {
			WeekStart string `json:"week_start"`
			Scope     int64  `json:"scope"`
			Completed int64  `json:"completed"`
		} `json:"points"`
		ForecastCompletionDate *string  `json:"forecast_completion_date"`
		WeeklyCompletionRate   *float64 `json:"weekly_completion_rate"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("decode progress: %v (%s)", err, body)
	}
	if len(payload.Points) != 26 {
		t.Fatalf("points len = %d, want 26", len(payload.Points))
	}
	last := payload.Points[len(payload.Points)-1]
	if last.Scope != 2 || last.Completed != 1 {
		t.Fatalf("last point = %+v, want scope=2 completed=1", last)
	}
	if payload.ForecastCompletionDate == nil || payload.WeeklyCompletionRate == nil || *payload.WeeklyCompletionRate <= 0 {
		t.Fatalf("expected non-null forecast, got date=%v rate=%v", payload.ForecastCompletionDate, payload.WeeklyCompletionRate)
	}
}
