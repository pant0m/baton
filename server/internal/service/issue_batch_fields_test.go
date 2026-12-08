package service_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func batchUpdate(t *testing.T, f runFixture, in service.BatchIssuesInput) service.BatchIssuesResult {
	t.Helper()
	in.Action = "update"
	res, err := f.issues.Batch(service.WithMemberActor(t.Context(), f.owner), f.ws, f.actor, "owner", in)
	if err != nil {
		t.Fatalf("batch %+v: %v", in, err)
	}
	return res
}

func issueLabelIDs(issue service.Issue) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(issue.Labels))
	for _, label := range issue.Labels {
		ids = append(ids, label.ID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func TestBatchUpdateRemovesAndClearsLabels(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	labels := service.NewLabelService(f.pool, f.q, statusClock)
	newLabel := func(name string) uuid.UUID {
		t.Helper()
		l, err := labels.Create(ctx, f.ws, f.actor, service.CreateLabelInput{Name: name, Color: "#3b82f6"})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	bug, ui := newLabel("bug"), newLabel("ui")
	a, b := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	ids := []uuid.UUID{a.ID, b.ID}
	batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, AddLabelIDs: []uuid.UUID{bug, ui}})

	res := batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, RemoveLabelIDs: []uuid.UUID{bug}})
	if len(res.UpdatedIDs) != 2 {
		t.Fatalf("remove label result = %+v", res)
	}
	for _, ref := range []string{a.Identifier, b.Identifier} {
		got, err := f.issues.Get(ctx, f.ws, ref)
		if err != nil || !slices.Equal(issueLabelIDs(got), []uuid.UUID{ui}) {
			t.Fatalf("%s labels after removal = %v, %v", ref, issueLabelIDs(got), err)
		}
	}

	batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, ClearLabels: true})
	got, err := f.issues.Get(ctx, f.ws, a.Identifier)
	if err != nil || len(got.Labels) != 0 {
		t.Fatalf("labels after clear = %v, %v", issueLabelIDs(got), err)
	}

	_, err = f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{
		IssueIDs: ids, Action: "update", ClearLabels: true, AddLabelIDs: []uuid.UUID{bug},
	})
	var invalid service.ErrValidation
	if !errors.As(err, &invalid) || invalid.Field != "clear_labels" {
		t.Fatalf("clear with add = %v", err)
	}
}

func TestBatchUpdateSetsAndClearsDates(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	a, b := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")
	ids := []uuid.UUID{a.ID, b.ID}
	start, due := "2026-12-10", "2026-12-20"
	batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, StartDate: &start, DueDate: &due})
	got, err := f.issues.Get(ctx, f.ws, b.Identifier)
	if err != nil || !got.StartDate.Valid || got.StartDate.Time.Format("2006-01-02") != start || got.DueDate.Time.Format("2006-01-02") != due {
		t.Fatalf("dates after set = %+v %+v, %v", got.StartDate, got.DueDate, err)
	}

	// The date order rule of a single update still applies to each issue.
	early := "2026-12-01"
	res := batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, DueDate: &early})
	if len(res.UpdatedIDs) != 0 || len(res.Skipped) != 2 || res.Skipped[0].Code != "validation" || res.Skipped[0].Field != "due_date" {
		t.Fatalf("due before start = %+v", res)
	}

	batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: ids, ClearStartDate: true, ClearDueDate: true})
	got, err = f.issues.Get(ctx, f.ws, a.Identifier)
	if err != nil || got.StartDate.Valid || got.DueDate.Valid {
		t.Fatalf("dates after clear = %+v %+v, %v", got.StartDate, got.DueDate, err)
	}

	bad := "2026-02-30"
	_, err = f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{IssueIDs: ids, Action: "update", StartDate: &bad})
	var invalid service.ErrValidation
	if !errors.As(err, &invalid) || invalid.Field != "start_date" {
		t.Fatalf("invalid start date = %v", err)
	}
	_, err = f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{IssueIDs: ids, Action: "update", DueDate: &due, ClearDueDate: true})
	if !errors.As(err, &invalid) || invalid.Field != "due_date" {
		t.Fatalf("due date with clear = %v", err)
	}
}

func TestBatchUpdateSetsAndClearsParent(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	parent, a, b := f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo"), f.createRunIssue(t, "todo")

	// The parent itself is skipped, as a single update would refuse it.
	res := batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: []uuid.UUID{a.ID, parent.ID, b.ID}, ParentID: &parent.ID})
	if !slices.Equal(res.UpdatedIDs, []uuid.UUID{a.ID, b.ID}) || len(res.Skipped) != 1 || res.Skipped[0].ID != parent.ID {
		t.Fatalf("set parent = %+v", res)
	}
	got, err := f.issues.Get(ctx, f.ws, b.Identifier)
	if err != nil || !got.ParentID.Valid || got.ParentID.Bytes != parent.ID {
		t.Fatalf("parent after set = %+v, %v", got.ParentID, err)
	}

	// Making the parent a child of its own child would form a cycle.
	res = batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: []uuid.UUID{parent.ID}, ParentID: &a.ID})
	if len(res.Skipped) != 1 || res.Skipped[0].Code != "parent_cycle" {
		t.Fatalf("cyclic parent = %+v", res)
	}

	batchUpdate(t, f, service.BatchIssuesInput{IssueIDs: []uuid.UUID{a.ID, b.ID}, ClearParent: true})
	got, err = f.issues.Get(ctx, f.ws, a.Identifier)
	if err != nil || got.ParentID.Valid {
		t.Fatalf("parent after clear = %+v, %v", got.ParentID, err)
	}

	_, err = f.issues.Batch(ctx, f.ws, f.actor, "owner", service.BatchIssuesInput{IssueIDs: []uuid.UUID{a.ID}, Action: "update", ParentID: &parent.ID, ClearParent: true})
	var invalid service.ErrValidation
	if !errors.As(err, &invalid) || invalid.Field != "parent_id" {
		t.Fatalf("parent with clear = %v", err)
	}
}
