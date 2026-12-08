package service_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
)

func TestIssueAggregateUsesViewerAndSavedFilters(t *testing.T) {
	t.Parallel()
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
	labels := service.NewLabelService(f.pool, f.q, statusClock)
	var labelIDs []uuid.UUID
	for _, name := range []string{"Planning", "Delivery"} {
		label, err := labels.Create(ctx, f.ws, f.actor, service.CreateLabelInput{Name: name, Color: "#123456"})
		if err != nil {
			t.Fatal(err)
		}
		labelIDs = append(labelIDs, label.ID)
	}
	property := uuid.New().String()
	filter := json.RawMessage(fmt.Sprintf(`{"q":"Page sample","property_values":{%q:["high"]}}`, property))
	for _, id := range []uuid.UUID{private.ID, public.ID, uuid.Nil} {
		in := service.IssueInput{Title: new("Page sample"), StatusKey: new("todo"), Assignee: &f.actor, SetAssignee: true, LabelIDs: labelIDs, SetLabels: true}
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
		for group, keys := range map[string][]string{
			"status": {"todo"}, "type": {"task"}, "assignee": {"member:" + f.owner.String()},
			"label": {labelIDs[0].String(), labelIDs[1].String()}, "property:" + property: {"high", "medium"},
		} {
			got, err := f.issues.Aggregate(viewer, f.ws, filter, nil, group)
			counts := make(map[string]int64)
			for _, bucket := range got.Groups {
				counts[bucket.Key] = bucket.Count
			}
			want := make(map[string]int64)
			for _, key := range keys {
				want[key] = tc.want
			}
			if err != nil || got.Total != tc.want || !maps.Equal(counts, want) {
				t.Fatalf("%s %s: %+v %v; want total %d, groups %v", tc.role, group, got, err, tc.want, want)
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
