package service_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
)

func TestIssueAggregateUsesViewerAndSavedFilters(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	private, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Private"), Visibility: new("private")})
	if err != nil {
		t.Fatal(err)
	}
	public, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Public")})
	if err != nil {
		t.Fatal(err)
	}
	property := uuid.New().String()
	filter := json.RawMessage(fmt.Sprintf(`{"q":"Page sample","property_values":{%q:["high"]}}`, property))
	for _, id := range []uuid.UUID{private.ID, public.ID, uuid.Nil} {
		in := service.IssueInput{Title: new("Page sample"), StatusKey: new("todo")}
		if id != uuid.Nil {
			p := pgconv.UUID(id)
			in.ProjectID = &p
		}
		row, err := f.issues.Create(ctx, f.ws, f.actor, in)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE issues SET property_values=$3 WHERE workspace_id=$1 AND id=$2", f.ws, row.ID, fmt.Sprintf(`{%q:["high","medium"]}`, property)); err != nil {
			t.Fatal(err)
		}
	}
	guest := addPhase3Member(t, f, "guest-pages@example.com", "guest")
	if _, err := f.pool.Exec(ctx, "INSERT INTO project_members(workspace_id,project_id,user_id,added_by) VALUES($1,$2,$3,$4)", f.ws, public.ID, guest, f.owner); err != nil {
		t.Fatal(err)
	}
	member := addPhase3Member(t, f, "member-pages@example.com", "member")
	for _, tc := range []struct {
		id   uuid.UUID
		role string
		want int64
	}{{guest, "guest", 1}, {member, "member", 2}, {f.owner, "owner", 3}} {
		viewer := service.WithViewer(ctx, tc.id, tc.role)
		for _, group := range []string{"status", "type", "label", "assignee", "property:" + property} {
			got, err := f.issues.Aggregate(viewer, f.ws, filter, nil, group)
			if err != nil || got.Total != tc.want || len(got.Groups) == 0 || got.Groups[0].Count != tc.want {
				t.Fatalf("%s %s: %+v %v", tc.role, group, got, err)
			}
			if group == "property:"+property && len(got.Groups) != 2 {
				t.Fatalf("multi-valued buckets: %+v", got)
			}
		}
	}
	upper := strings.ToUpper(property)
	filter = json.RawMessage(fmt.Sprintf(`{"q":"Page sample","property_values":{%q:["high"]}}`, upper))
	grouped, err := f.issues.Aggregate(service.WithViewer(ctx, f.owner, "owner"), f.ws, filter, nil, "property:"+upper)
	if err != nil || grouped.Total != 3 || len(grouped.Groups) != 2 {
		t.Fatalf("canonical property UUID: %+v %v", grouped, err)
	}
	got, err := f.issues.Aggregate(service.WithViewer(ctx, f.owner, "owner"), f.ws, filter, &public.ID, "")
	if err != nil || got.Total != 1 || len(got.Groups) != 0 {
		t.Fatalf("scoped total: %+v %v", got, err)
	}
}
