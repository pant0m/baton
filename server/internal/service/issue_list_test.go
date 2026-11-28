package service_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
)

func TestIssueListFullIdentifierRespectsBoardFilters(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	row, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Delivery note"), Priority: new("high")})
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{row.Identifier, strings.ToLower(row.Identifier), "Delivery"} {
		found, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{Query: query, Priority: "high"})
		if err != nil || len(found) != 1 || found[0].ID != row.ID {
			t.Errorf("query %q: got %v, %v", query, found, err)
		}
	}
	found, _, err := f.issues.List(ctx, f.ws, service.IssueListInput{Query: row.Identifier, Priority: "low"})
	if err != nil || len(found) != 0 {
		t.Fatalf("filtered lookup: %v, %v", found, err)
	}
}

func TestIssueListAssigneeTypeAndHistoryAcrossPages(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	archived, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("Historical")})
	if err != nil {
		t.Fatal(err)
	}
	create := func(assignee *service.Actor) uuid.UUID {
		t.Helper()
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("List fixture"), StatusKey: new("backlog"), Assignee: assignee, SetAssignee: assignee != nil,
		})
		if err != nil {
			t.Fatal(err)
		}
		return issue.ID
	}
	active := &service.Actor{Type: "agent", ID: f.agent}
	historical := &service.Actor{Type: "agent", ID: archived.ID}
	first := create(active)
	member := create(nil)
	// Polymorphic references may share the same UUID.
	if _, err := f.pool.Exec(ctx, "UPDATE issues SET assignee_type = 'member', assignee_id = $3 WHERE workspace_id = $1 AND id = $2", f.ws, member, f.agent); err != nil {
		t.Fatal(err)
	}
	old := create(historical)
	unassigned := create(nil)
	last := create(active)
	if _, err := f.agents.Archive(ctx, f.ws, archived.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind string
		id   uuid.UUID
		want []uuid.UUID
	}{
		{"agent", f.agent, []uuid.UUID{first, last}},
		{"member", f.agent, []uuid.UUID{member}},
		{"agent", archived.ID, []uuid.UUID{old}},
		{"", uuid.Nil, []uuid.UUID{unassigned}},
	} {
		in := service.IssueListInput{AssigneeType: tc.kind, AssigneeID: pgtype.UUID{Bytes: tc.id, Valid: tc.id != uuid.Nil}, WithoutAssignee: tc.id == uuid.Nil, Sort: "number", Limit: 1}
		var got []uuid.UUID
		for {
			rows, next, err := f.issues.List(ctx, f.ws, in)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				got = append(got, row.ID)
			}
			if next == nil {
				break
			}
			if len(got) >= len(tc.want) {
				t.Fatalf("%s returned extra pages after %v", tc.kind, got)
			}
			in.Cursor = *next
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s got %v, want %v", tc.kind, tc.id, got, tc.want)
		}
	}
}
