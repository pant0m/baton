package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"baton/server/internal/service"
)

const (
	viewProjectID = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e01"
	viewLabelID   = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e02"
	viewActorID   = "0b0a3c5e-1c1d-4f6a-9a39-0d4b7a6f5e03"
)

func TestParseIssueViewFiltersNormalizes(t *testing.T) {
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

func TestParseIssueViewFiltersRejects(t *testing.T) {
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
		{"filters.creator", `{"creator":"member:` + viewActorID + `"}`, false},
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
