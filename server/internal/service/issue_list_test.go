package service_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestIssueListFullIdentifierRespectsBoardFilters(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestIssueListRollingTimeWindowsAndAfterCutoffs(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	issues := service.NewIssueService(f.pool, db.New(f.pool), func() time.Time { return now }, f.statuses, nil)

	createAt := func(at time.Time, title string) service.Issue {
		t.Helper()
		now = at
		issue, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: &title})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	first := createAt(base.Add(-90*24*time.Hour-time.Second), "Before 90d") // #1: excluded by 90d, updated later
	_ = createAt(base.Add(-90*24*time.Hour), "Exact 90d")                   // #2: included by 90d
	_ = createAt(base.Add(-30*24*time.Hour), "Exact 30d")                   // #3: included by 30d
	_ = createAt(base.Add(-7*24*time.Hour), "Exact 7d")                     // #4: included by 7d
	_ = createAt(base.Add(-24*time.Hour), "Exact 24h")                      // #5: included by 24h
	_ = createAt(base.Add(-time.Hour), "Recent")                            // #6: included by all

	// Update #1 at base - 12h so its created_at is >90d old while updated_at is within 24h.
	now = base.Add(-12 * time.Hour)
	if _, err := issues.Update(ctx, f.ws, first.Identifier, service.IssueInput{Priority: new("high")}); err != nil {
		t.Fatal(err)
	}
	now = base

	numbers := func(in service.IssueListInput) []int32 {
		t.Helper()
		in.Sort = "number"
		rows, _, err := issues.List(ctx, f.ws, in)
		if err != nil {
			t.Fatalf("List(%+v) = %v", in, err)
		}
		out := make([]int32, len(rows))
		for i, r := range rows {
			out[i] = r.Number
		}
		return out
	}

	for name, tc := range map[string]struct {
		in   service.IssueListInput
		want []int32
	}{
		"created_24h": {service.IssueListInput{CreatedWindow: "24h"}, []int32{5, 6}},
		"created_7d":  {service.IssueListInput{CreatedWindow: "7d"}, []int32{4, 5, 6}},
		"created_30d": {service.IssueListInput{CreatedWindow: "30d"}, []int32{3, 4, 5, 6}},
		"created_90d": {service.IssueListInput{CreatedWindow: "90d"}, []int32{2, 3, 4, 5, 6}},
		"updated_24h": {service.IssueListInput{UpdatedWindow: "24h"}, []int32{1, 5, 6}},
		"updated_7d":  {service.IssueListInput{UpdatedWindow: "7d"}, []int32{1, 4, 5, 6}},
		"combined":    {service.IssueListInput{CreatedWindow: "30d", UpdatedWindow: "24h"}, []int32{5, 6}},
		"created_max_prefers_after": {
			service.IssueListInput{CreatedWindow: "30d", CreatedAfter: pgconv.Timestamptz(base.Add(-2 * time.Hour))},
			[]int32{6},
		},
		"created_max_prefers_window": {
			service.IssueListInput{CreatedWindow: "24h", CreatedAfter: pgconv.Timestamptz(base.Add(-60 * 24 * time.Hour))},
			[]int32{5, 6},
		},
		"updated_max_prefers_after": {
			service.IssueListInput{UpdatedWindow: "30d", UpdatedAfter: pgconv.Timestamptz(base.Add(-12 * time.Hour))},
			[]int32{1, 6},
		},
		"updated_max_prefers_window": {
			service.IssueListInput{UpdatedWindow: "24h", UpdatedAfter: pgconv.Timestamptz(base.Add(-100 * 24 * time.Hour))},
			[]int32{1, 5, 6},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := numbers(tc.in); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		in    service.IssueListInput
		field string
	}{
		{service.IssueListInput{CreatedWindow: "1h"}, "created_window"},
		{service.IssueListInput{UpdatedWindow: "14d"}, "updated_window"},
	} {
		_, _, err := issues.List(ctx, f.ws, tc.in)
		var validation service.ErrValidation
		if !errors.As(err, &validation) || validation.Field != tc.field || validation.Message != "must be one of 24h, 7d, 30d, 90d" {
			t.Errorf("List(%+v) = %v, want validation on %q", tc.in, err, tc.field)
		}
	}
}
