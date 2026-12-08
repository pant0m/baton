package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type queryCounter struct {
	mu      sync.Mutex
	queries []string
}

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, data.SQL)
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// count runs fn and reports the total number of statements and how many loaded issue labels.
func (c *queryCounter) count(t *testing.T, fn func()) (total, labels int) {
	t.Helper()
	c.mu.Lock()
	c.queries = nil
	c.mu.Unlock()
	fn()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, sql := range c.queries {
		if strings.Contains(sql, "ListLabelsForIssues") {
			labels++
		}
	}
	return len(c.queries), labels
}

func TestIssueLabelsLoadInOneQueryPerRead(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	cfg := f.pool.Config().Copy()
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	q := db.New(pool)
	issues := service.NewIssueService(pool, q, statusClock, f.statuses, nil)
	labels := service.NewLabelService(pool, q, statusClock)
	actor := service.Actor{Type: "member", ID: f.owner}
	var ids []uuid.UUID
	for _, name := range []string{"bug", "api", "ux"} {
		label, err := labels.Create(ctx, f.ws, actor, service.CreateLabelInput{Name: name, Color: "#123456"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, label.ID)
	}
	parent, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Parent"), LabelIDs: ids[:1], SetLabels: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(parent.Labels) != 1 || parent.Labels[0].Name != "bug" {
		t.Fatalf("created labels = %+v", parent.Labels)
	}
	parentRef := parent.ID.String()
	addChild := func() {
		t.Helper()
		_, err := issues.Create(ctx, f.ws, actor, service.IssueInput{
			Title: new("Child"), ParentID: new(pgconv.UUID(parent.ID)), LabelIDs: ids, SetLabels: true,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	measure := func() (listTotal, listLabels, childTotal, childLabels int) {
		t.Helper()
		listTotal, listLabels = counter.count(t, func() {
			rows, _, err := issues.List(ctx, f.ws, service.IssueListInput{})
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if row.Labels == nil {
					t.Fatalf("issue %s has nil labels", row.ID)
				}
			}
		})
		childTotal, childLabels = counter.count(t, func() {
			rows, _, err := issues.Children(ctx, f.ws, parentRef)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if len(row.Labels) != len(ids) {
					t.Fatalf("child labels = %+v", row.Labels)
				}
			}
		})
		return
	}
	addChild()
	oneList, oneListLabels, oneChildren, oneChildLabels := measure()
	for range 5 {
		addChild()
	}
	manyList, manyListLabels, manyChildren, manyChildLabels := measure()
	if oneListLabels != 1 || manyListLabels != 1 || oneChildLabels != 1 || manyChildLabels != 1 {
		t.Errorf("label queries = list %d/%d, children %d/%d, want one each", oneListLabels, manyListLabels, oneChildLabels, manyChildLabels)
	}
	if oneList != manyList || oneChildren != manyChildren {
		t.Errorf("statements grew with issue count: list %d -> %d, children %d -> %d", oneList, manyList, oneChildren, manyChildren)
	}

	total, labelQueries := counter.count(t, func() {
		issue, err := issues.Get(ctx, f.ws, parentRef)
		if err != nil || len(issue.Labels) != 1 {
			t.Fatalf("get = %+v, %v", issue.Labels, err)
		}
	})
	if labelQueries != 1 || total == 0 {
		t.Errorf("get label queries = %d of %d, want one", labelQueries, total)
	}
}

func TestIssueLabelInputValidation(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	labels := service.NewLabelService(f.pool, q, statusClock)
	actor := service.Actor{Type: "member", ID: f.owner}
	label, err := labels.Create(ctx, f.ws, actor, service.CreateLabelInput{Name: "bug", Color: "#ABCDEF"})
	if err != nil || label.Color != "#abcdef" {
		t.Fatalf("create label = %+v, %v", label, err)
	}
	// Duplicates collapse before the 20-label cap applies.
	many := make([]uuid.UUID, 0, 40)
	for range 40 {
		many = append(many, label.ID)
	}
	issue, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Dupes"), LabelIDs: many, SetLabels: true})
	if err != nil || len(issue.Labels) != 1 {
		t.Fatalf("create with duplicate labels = %+v, %v", issue.Labels, err)
	}
	distinct := make([]uuid.UUID, 21)
	for i := range distinct {
		distinct[i] = uuid.New()
	}
	_, err = issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Too many"), LabelIDs: distinct, SetLabels: true})
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != "label_ids" {
		t.Fatalf("21 labels = %v, want label_ids validation", err)
	}
	if _, err := labels.Update(ctx, f.ws, actor, uuid.New(), service.UpdateLabelInput{Name: new("x")}); !errors.Is(err, service.ErrLabelNotFound) {
		t.Fatalf("update missing label = %v", err)
	}
	if err := labels.Delete(ctx, f.ws, actor, uuid.New()); !errors.Is(err, service.ErrLabelNotFound) {
		t.Fatalf("delete missing label = %v", err)
	}
	if _, err := labels.Create(ctx, f.ws, actor, service.CreateLabelInput{Name: "BUG", Color: "#000000"}); !errors.Is(err, service.ErrLabelNameTaken) {
		t.Fatalf("duplicate label = %v", err)
	}
}

func TestConcurrentLabelDeleteLeavesNoDanglingIssueLinks(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	labels := service.NewLabelService(f.pool, q, statusClock)
	actor := service.Actor{Type: "member", ID: f.owner}
	ctx = service.WithMemberActor(ctx, f.owner)
	issue, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Race")})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		label, err := labels.Create(ctx, f.ws, actor, service.CreateLabelInput{Name: "race-" + uuid.NewString()[:8], Color: "#123456"})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			_, err := issues.Update(ctx, f.ws, issue.ID.String(), service.IssueInput{LabelIDs: []uuid.UUID{label.ID}, SetLabels: true})
			var validation service.ErrValidation
			if err != nil && !(errors.As(err, &validation) && validation.Field == "label_ids") {
				t.Errorf("round %d update = %v", i, err)
			}
		})
		wg.Go(func() {
			if err := labels.Delete(ctx, f.ws, actor, label.ID); err != nil {
				t.Errorf("round %d delete = %v", i, err)
			}
		})
		wg.Wait()
		var dangling int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM issue_labels il
			WHERE il.workspace_id = $1 AND NOT EXISTS (
				SELECT 1 FROM labels l WHERE l.workspace_id = il.workspace_id AND l.id = il.label_id)`, f.ws).Scan(&dangling); err != nil {
			t.Fatal(err)
		}
		if dangling != 0 {
			t.Fatalf("round %d left %d dangling issue labels", i, dangling)
		}
	}
}
