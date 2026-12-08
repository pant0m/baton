package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestChangedIssueActivities(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	person := service.Actor{Type: "member", ID: id}
	assigned := db.Issue{
		AssigneeType: pgconv.Text(person.Type),
		AssigneeID:   pgconv.UUID(id),
	}
	linked := db.Issue{ParentID: assigned.AssigneeID, ProjectID: assigned.AssigneeID}
	dated := db.Issue{StartDate: pgtype.Date{Valid: true, Time: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)},
		DueDate: pgtype.Date{Valid: true, Time: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)}}
	for _, tc := range []struct {
		name   string
		before *db.Issue
		after  db.Issue
		change service.IssueActivityContext
		want   string
	}{
		{"create", nil, assigned, service.IssueActivityContext{Handoff: &person}, `[{"action":"created","details":{}}]`},
		{"ignored fields", &db.Issue{Position: 1}, db.Issue{Position: 2, Revision: 7}, service.IssueActivityContext{}, `[]`},
		{"description", &db.Issue{Description: "before"}, db.Issue{Description: "after"}, service.IssueActivityContext{}, `[{"action":"description_changed","details":{}}]`},
		{"date change and clear", &dated, db.Issue{StartDate: dated.DueDate}, service.IssueActivityContext{},
			`[{"action":"start_date_changed","details":{"from":"2026-11-27","to":"2026-12-05"}},{"action":"due_date_changed","details":{"from":"2026-12-05","to":null}}]`},
		{"detach", &linked, db.Issue{}, service.IssueActivityContext{},
			`[{"action":"parent_changed","details":{"from":"10000000-0000-0000-0000-000000000001","to":null}},{"action":"project_changed","details":{"from":"10000000-0000-0000-0000-000000000001","to":null}}]`},
		{"clear assignee", &assigned, db.Issue{}, service.IssueActivityContext{},
			`[{"action":"assignee_changed","details":{"from":{"type":"member","id":"10000000-0000-0000-0000-000000000001"},"to":null}}]`},
		{"set assignee", &db.Issue{}, assigned, service.IssueActivityContext{},
			`[{"action":"assignee_changed","details":{"from":null,"to":{"type":"member","id":"10000000-0000-0000-0000-000000000001"}}}]`},
		{"project remap", &db.Issue{StatusKey: "todo"}, db.Issue{StatusKey: "done", ProjectID: linked.ProjectID},
			service.IssueActivityContext{StatusReason: service.IssueActivityReasonProjectMove},
			`[{"action":"status_changed","details":{"from":"todo","to":"done","reason":"project_move"}},{"action":"project_changed","details":{"from":null,"to":"10000000-0000-0000-0000-000000000001"}}]`},
		{"handoff", &db.Issue{StatusKey: "todo"}, db.Issue{StatusKey: "done", AssigneeType: assigned.AssigneeType, AssigneeID: assigned.AssigneeID},
			service.IssueActivityContext{Handoff: &person},
			`[{"action":"status_changed","details":{"from":"todo","to":"done","handoff":{"type":"member","id":"10000000-0000-0000-0000-000000000001","from":null}}}]`},
		{"handoff to current assignee", &db.Issue{StatusKey: "todo", AssigneeType: assigned.AssigneeType, AssigneeID: assigned.AssigneeID},
			db.Issue{StatusKey: "done", AssigneeType: assigned.AssigneeType, AssigneeID: assigned.AssigneeID}, service.IssueActivityContext{Handoff: &person},
			`[{"action":"status_changed","details":{"from":"todo","to":"done"}}]`},
		{"all fields in order", &db.Issue{StatusKey: "todo", Priority: "none", Title: "Before"},
			db.Issue{StatusKey: "done", AssigneeType: assigned.AssigneeType, AssigneeID: assigned.AssigneeID, Priority: "high", Title: "After", Description: "New", StartDate: dated.StartDate, DueDate: dated.DueDate, ParentID: linked.ParentID, ProjectID: linked.ProjectID},
			service.IssueActivityContext{},
			`[{"action":"status_changed","details":{"from":"todo","to":"done"}},{"action":"assignee_changed","details":{"from":null,"to":{"type":"member","id":"10000000-0000-0000-0000-000000000001"}}},{"action":"priority_changed","details":{"from":"none","to":"high"}},{"action":"title_changed","details":{"from":"Before","to":"After"}},{"action":"description_changed","details":{}},{"action":"start_date_changed","details":{"from":null,"to":"2026-11-27"}},{"action":"due_date_changed","details":{"from":null,"to":"2026-12-05"}},{"action":"parent_changed","details":{"from":null,"to":"10000000-0000-0000-0000-000000000001"}},{"action":"project_changed","details":{"from":null,"to":"10000000-0000-0000-0000-000000000001"}}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changes := service.ChangedIssueActivities(tc.before, tc.after, tc.change)
			if len(changes) == 0 && tc.want == "[]" {
				return
			}
			got, err := json.Marshal(changes)
			if err != nil || string(got) != tc.want {
				t.Errorf("changes = %s, %v, want %s", got, err, tc.want)
			}
		})
	}
}

func TestReassignmentRecordsNamesForEachAssigneeType(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	primary := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Primary", nil)
	relief := createTestSquad(t, squads, f.ws, f.owner, f.agent, "Relief", nil)
	issue := f.createRunIssue(t, "todo")
	from := ""
	for _, next := range []struct {
		actor service.Actor
		name  string
	}{
		{service.Actor{Type: "member", ID: f.owner}, "Workspace creator"},
		{service.Actor{Type: "agent", ID: f.agent}, "Runner"},
		{service.Actor{Type: "squad", ID: primary.ID}, primary.Name},
		{service.Actor{Type: "squad", ID: relief.ID}, relief.Name},
	} {
		_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &next.actor, SetAssignee: true})
		if err != nil {
			t.Fatal(err)
		}
		var fromName, toName string
		err = f.pool.QueryRow(ctx, `SELECT coalesce(details->>'from_name',''), coalesce(details->>'to_name','')
			FROM issue_activities WHERE workspace_id = $1 AND issue_id = $2 AND action = 'assignee_changed'
			AND details->'to'->>'id' = $3`, f.ws, issue.ID, next.actor.ID.String()).Scan(&fromName, &toName)
		if err != nil || fromName != from || toName != next.name {
			t.Errorf("assignee names = %q → %q, %v, want %q → %q", fromName, toName, err, from, next.name)
		}
		from = next.name
	}
}
