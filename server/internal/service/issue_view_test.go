package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
)

const (
	viewProjectID = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e01"
	viewLabelID   = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e02"
	viewActorID   = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e03"
)

func TestParseIssueViewFiltersNormalizes(t *testing.T) {
	t.Parallel()
	raw := fmt.Sprintf(`{
		"q": "  release notes  ",
		"project_id": %q,
		"assignee": "agent:%s",
		"priority": "high",
		"label_id": %q,
		"status_keys": ["todo", "done", "todo"],
		"hidden_columns": ["cancelled", "backlog", "cancelled"]
	}`, strings.ToUpper(viewProjectID), strings.ToUpper(viewActorID), viewLabelID)
	got, err := service.ParseIssueViewFilters(json.RawMessage(raw), false)
	if err != nil {
		t.Fatal(err)
	}
	want := service.IssueViewFilters{
		Query: "release notes", ProjectID: viewProjectID, Assignee: "agent:" + viewActorID, Priority: "high",
		LabelID: viewLabelID, StatusKeys: []string{"done", "todo"}, HiddenColumns: []string{"backlog", "cancelled"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("filters = %+v, want %+v", got, want)
	}

	for _, raw := range []string{`{}`, `{"q":"   ","status_keys":[],"hidden_columns":[]}`} {
		got, err := service.ParseIssueViewFilters(json.RawMessage(raw), true)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if !reflect.DeepEqual(got, service.IssueViewFilters{StatusKeys: []string{}, HiddenColumns: []string{}}) {
			t.Errorf("%s parsed as %+v, want empty filters with empty lists", raw, got)
		}
		encoded, err := json.Marshal(got)
		if err != nil || string(encoded) != `{"status_keys":[],"hidden_columns":[]}` {
			t.Errorf("%s encoded as %s (%v), want only the two lists", raw, encoded, err)
		}
	}

	for _, value := range []string{"none", "member:" + viewActorID, "squad:" + viewActorID} {
		got, err := service.ParseIssueViewFilters(json.RawMessage(fmt.Sprintf(`{"assignee":%q,"project_id":"none"}`, value)), false)
		if err != nil || got.Assignee != value || got.ProjectID != "none" {
			t.Errorf("assignee %q parsed as %+v, %v", value, got, err)
		}
	}
}

func TestUnknownIssueViewFilterNamesTheRejectedNameAndTheValidOnes(t *testing.T) {
	t.Parallel()
	_, err := service.ParseIssueViewFilters(json.RawMessage(`{"bogus":true}`), false)
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != "filters.bogus" {
		t.Fatalf("unknown filter = %v, want a validation error on filters.bogus", err)
	}
	if !strings.Contains(validation.Message, `"bogus"`) {
		t.Errorf("message %q does not repeat the rejected name", validation.Message)
	}
	for _, name := range service.AllowedIssueViewFilters {
		if !strings.Contains(validation.Message, name) {
			t.Errorf("message %q does not list %q", validation.Message, name)
		}
	}
	// The listed names are exactly the ones the parser accepts.
	for _, name := range service.AllowedIssueViewFilters {
		_, err := service.ParseIssueViewFilters(json.RawMessage(fmt.Sprintf(`{%q:null}`, name)), false)
		if errors.As(err, &validation) && strings.Contains(validation.Message, "invalid filter ") {
			t.Errorf("listed filter %q is rejected as unknown: %v", name, err)
		}
	}
}

func TestParseIssueViewFiltersRejects(t *testing.T) {
	t.Parallel()
	keys := func(n int) string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf(`"key_%d"`, i)
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	for _, tc := range []struct {
		field, raw    string
		projectScoped bool
	}{
		{"filters", `null`, false},
		{"filters", `[]`, false},
		{"filters", `"q"`, false},
		{"filters", `{"q":"a"} {}`, false},
		{"filters.sort", `{"sort":"updated"}`, false},
		{"filters.unknown_facet", `{"unknown_facet":"member:` + viewActorID + `"}`, false},
		{"filters.creator", `{"creator":"user:` + viewActorID + `"}`, false},
		{"filters.statusKeys", `{"statusKeys":[]}`, false},
		{"filters.q", `{"q":1}`, false},
		{"filters.q", `{"q":null}`, false},
		{"filters.q", `{"q":"a\u0000b"}`, false},
		{"filters.q", fmt.Sprintf(`{"q":%q}`, strings.Repeat("界", 201)), false},
		{"filters.project_id", `{"project_id":"atlas"}`, false},
		{"filters.project_id", `{"project_id":""}`, false},
		{"filters.project_id", `{"project_id":"00000000-0000-0000-0000-000000000000"}`, false},
		{"filters.project_id", `{"project_id":"none"}`, true},
		{"filters.project_id", fmt.Sprintf(`{"project_id":%q}`, viewProjectID), true},
		{"filters.assignee", `{"assignee":"member"}`, false},
		{"filters.assignee", `{"assignee":"user:` + viewActorID + `"}`, false},
		{"filters.assignee", `{"assignee":"member:alice"}`, false},
		{"filters.assignee", `{"assignee":{"type":"member"}}`, false},
		{"filters.priority", `{"priority":"critical"}`, false},
		{"filters.priority", `{"priority":""}`, false},
		{"filters.label_id", `{"label_id":"bug"}`, false},
		{"filters.label_id", `{"label_id":["` + viewLabelID + `"]}`, false},
		{"filters.status_keys", `{"status_keys":"todo"}`, false},
		{"filters.status_keys", `{"status_keys":[1]}`, false},
		{"filters.status_keys", `{"status_keys":[""]}`, false},
		{"filters.status_keys", `{"status_keys":["In Progress"]}`, false},
		{"filters.status_keys", fmt.Sprintf(`{"status_keys":[%q]}`, strings.Repeat("a", 33)), false},
		{"filters.status_keys", `{"status_keys":` + keys(101) + `}`, false},
		{"filters.hidden_columns", `{"hidden_columns":null}`, false},
		{"filters.hidden_columns", `{"hidden_columns":["a b"]}`, false},
		{"filters.hidden_columns", `{"hidden_columns":` + keys(101) + `}`, false},
	} {
		_, err := service.ParseIssueViewFilters(json.RawMessage(tc.raw), tc.projectScoped)
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != tc.field {
			t.Errorf("%s (project scoped %v) = %v, want a validation error on %q", tc.raw, tc.projectScoped, err, tc.field)
		}
	}
	if _, err := service.ParseIssueViewFilters(json.RawMessage(`{"status_keys":`+keys(100)+`,"hidden_columns":`+keys(100)+`}`), false); err != nil {
		t.Errorf("100 keys rejected: %v", err)
	}
	if _, err := service.ParseIssueViewFilters(json.RawMessage(fmt.Sprintf(`{"q":%q}`, strings.Repeat("界", 200))), false); err != nil {
		t.Errorf("200 character query rejected: %v", err)
	}
}

func TestIssueViewRollingTimeWindows(t *testing.T) {
	t.Parallel()
	for _, window := range []string{"24h", "7d", "30d", "90d"} {
		raw := fmt.Sprintf(`{"created_window":%q,"updated_window":%q}`, window, window)
		got, err := service.ParseIssueViewFilters(json.RawMessage(raw), false)
		if err != nil {
			t.Fatalf("ParseIssueViewFilters(%s) = %v", raw, err)
		}
		if got.CreatedWindow != window || got.UpdatedWindow != window {
			t.Fatalf("windows = %+v, want %q", got, window)
		}
	}

	got, err := service.ParseIssueViewFilters(json.RawMessage(`{"created_window":"","updated_window":""}`), false)
	if err != nil {
		t.Fatalf("empty windows rejected: %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || string(encoded) != `{"status_keys":[],"hidden_columns":[]}` {
		t.Fatalf("empty windows marshaled as %s (%v), want omitted window keys", encoded, err)
	}

	for _, tc := range []struct {
		field, raw string
	}{
		{"filters.created_window", `{"created_window":"1h"}`},
		{"filters.created_window", `{"created_window":"14d"}`},
		{"filters.created_window", `{"created_window":"7D"}`},
		{"filters.created_window", `{"created_window":" 7d "}`},
		{"filters.created_window", `{"created_window":null}`},
		{"filters.created_window", `{"created_window":7}`},
		{"filters.created_window", `{"created_window":["7d"]}`},
		{"filters.updated_window", `{"updated_window":"2d"}`},
		{"filters.updated_window", `{"updated_window":"yesterday"}`},
		{"filters.updated_window", `{"updated_window":null}`},
		{"filters.updated_window", `{"updated_window":true}`},
		{"filters.updated_window", `{"updated_window":{}}`},
	} {
		_, err := service.ParseIssueViewFilters(json.RawMessage(tc.raw), false)
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != tc.field || validation.Message != "must be one of 24h, 7d, 30d, 90d" {
			t.Errorf("%s = %v, want ErrValidation{Field: %q, Message: \"must be one of 24h, 7d, 30d, 90d\"}", tc.raw, err, tc.field)
		}
	}

	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	labels := service.NewLabelService(f.pool, q, statusClock)
	label, err := labels.Create(ctx, f.ws, actor, service.CreateLabelInput{Name: "Windowed", Color: "#112233"})
	if err != nil {
		t.Fatal(err)
	}
	views := service.NewIssueViewService(f.pool, q, statusClock)
	created, err := views.Create(ctx, f.ws, f.owner, service.CreateIssueViewInput{
		Name:    "Recent activity",
		Layout:  "list",
		Filters: json.RawMessage(fmt.Sprintf(`{"label_id":%q,"created_window":"30d","updated_window":"24h"}`, label.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Filters.CreatedWindow != "30d" || created.Filters.UpdatedWindow != "24h" {
		t.Fatalf("created view filters = %+v", created.Filters)
	}
	if err := labels.Delete(ctx, f.ws, actor, label.ID); err != nil {
		t.Fatal(err)
	}
	reloaded, err := views.Get(ctx, f.ws, f.owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Filters.LabelID != "" || !reflect.DeepEqual(reloaded.Unavailable, []string{"label_id"}) {
		t.Fatalf("pruned view = %+v", reloaded)
	}
	if reloaded.Filters.CreatedWindow != "30d" || reloaded.Filters.UpdatedWindow != "24h" {
		t.Fatalf("pruneIssueViewFilters altered time windows: %+v", reloaded.Filters)
	}
}
