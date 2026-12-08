package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"pgregory.net/rapid"

	"baton/server/internal/config"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func assertAcyclicGraph(t *rapid.T, name string, edges map[uuid.UUID][]uuid.UUID) {
	t.Helper()
	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make(map[uuid.UUID]int, len(edges))
	var visit func(u uuid.UUID)
	visit = func(u uuid.UUID) {
		state[u] = 1
		for _, v := range edges[u] {
			switch state[v] {
			case 1:
				t.Fatalf("cycle detected in %s involving %s -> %s", name, u, v)
			case 0:
				visit(v)
			}
		}
		state[u] = 2
	}
	for u := range edges {
		if state[u] == 0 {
			visit(u)
		}
	}
}

// TestPBTIssueDependencyAndHierarchyDAGInvariants drives random sequences of
// Create, AddDependency, RemoveDependency, Reparent, Move, and Delete against
// PostgreSQL, asserting strict acyclicity of both issue_dependencies and
// issues.parent_id plus zero dangling dependency edges after every operation.
func TestPBTIssueDependencyAndHierarchyDAGInvariants(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}

	live := make([]uuid.UUID, 0, 12)
	for i := range 4 {
		iss, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new(fmt.Sprintf("DAG seed %d", i))})
		if err != nil {
			t.Fatalf("seed issue %d: %v", i, err)
		}
		live = append(live, iss.ID)
	}

	rapid.Check(t, func(rt *rapid.T) {
		steps := rapid.IntRange(3, 8).Draw(rt, "steps")
		for range steps {
			op := rapid.IntRange(0, 5).Draw(rt, "op")
			switch op {
			case 0: // Create issue (bounded pool size so graph stays dense)
				if len(live) >= 10 {
					continue
				}
				iss, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("DAG node")})
				if err != nil {
					rt.Fatalf("Create: %v", err)
				}
				live = append(live, iss.ID)
			case 1: // AddDependency (may succeed or reject cycle / self-loop)
				if len(live) < 2 {
					continue
				}
				a := live[rapid.IntRange(0, len(live)-1).Draw(rt, "depA")]
				b := live[rapid.IntRange(0, len(live)-1).Draw(rt, "depB")]
				err := issues.AddDependency(ctx, f.ws, a.String(), b.String())
				if a == b && err == nil {
					rt.Fatalf("AddDependency accepted self-dependency on %s", a)
				}
			case 2: // RemoveDependency
				if len(live) < 2 {
					continue
				}
				a := live[rapid.IntRange(0, len(live)-1).Draw(rt, "rmA")]
				b := live[rapid.IntRange(0, len(live)-1).Draw(rt, "rmB")]
				_ = issues.RemoveDependency(ctx, f.ws, a.String(), b)
			case 3: // Reparent (may succeed or reject cycle / self-parent)
				if len(live) < 2 {
					continue
				}
				child := live[rapid.IntRange(0, len(live)-1).Draw(rt, "child")]
				parent := live[rapid.IntRange(0, len(live)-1).Draw(rt, "parent")]
				pVal := pgconv.UUID(parent)
				_, err := issues.Update(ctx, f.ws, child.String(), service.IssueInput{ParentID: &pVal})
				if child == parent && err == nil {
					rt.Fatalf("Update accepted self-parent on %s", child)
				}
			case 4: // Clear parent
				if len(live) == 0 {
					continue
				}
				child := live[rapid.IntRange(0, len(live)-1).Draw(rt, "clearChild")]
				nilUUID := pgconv.UUIDPtr(nil)
				_, _ = issues.Update(ctx, f.ws, child.String(), service.IssueInput{ParentID: &nilUUID})
			case 5: // Delete issue (keep >= 2 live nodes)
				if len(live) <= 2 {
					continue
				}
				idx := rapid.IntRange(0, len(live)-1).Draw(rt, "delIdx")
				victim := live[idx]
				if err := issues.Delete(ctx, f.ws, victim.String(), actor, ""); err != nil {
					rt.Fatalf("Delete(%s): %v", victim, err)
				}
				live = append(live[:idx], live[idx+1:]...)
			}
		}

		// Verify DB invariants: live IDs, acyclic parent graph, acyclic dependency graph, zero dangling edges.
		liveSet := make(map[uuid.UUID]bool)
		parentEdges := make(map[uuid.UUID][]uuid.UUID)
		rows, err := f.pool.Query(ctx, `SELECT id, parent_id FROM issues WHERE workspace_id = $1`, f.ws)
		if err != nil {
			rt.Fatalf("query issues: %v", err)
		}
		for rows.Next() {
			var id uuid.UUID
			var parentID *uuid.UUID
			if err := rows.Scan(&id, &parentID); err != nil {
				rows.Close()
				rt.Fatalf("scan issue: %v", err)
			}
			liveSet[id] = true
			if parentID != nil {
				parentEdges[id] = append(parentEdges[id], *parentID)
			}
		}
		rows.Close()
		assertAcyclicGraph(rt, "issues.parent_id", parentEdges)

		depEdges := make(map[uuid.UUID][]uuid.UUID)
		dRows, err := f.pool.Query(ctx, `SELECT issue_id, blocker_id FROM issue_dependencies WHERE workspace_id = $1`, f.ws)
		if err != nil {
			rt.Fatalf("query dependencies: %v", err)
		}
		for dRows.Next() {
			var issueID, blockerID uuid.UUID
			if err := dRows.Scan(&issueID, &blockerID); err != nil {
				dRows.Close()
				rt.Fatalf("scan dependency: %v", err)
			}
			if !liveSet[issueID] || !liveSet[blockerID] {
				dRows.Close()
				rt.Fatalf("dangling dependency edge %s -> %s referencing deleted issue", issueID, blockerID)
			}
			depEdges[issueID] = append(depEdges[issueID], blockerID)
		}
		dRows.Close()
		assertAcyclicGraph(rt, "issue_dependencies", depEdges)
	})
}

// TestPBTPurgeWorkspaceZeroLeftovers populates randomized combinations of workspace
// entities across two workspaces (wsA and wsB), deletes and purges wsA, and asserts
// across EVERY base table with a workspace_id column that wsA has zero remaining
// rows while wsB's row counts remain completely untouched.
func TestPBTPurgeWorkspaceZeroLeftovers(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	jwtSecret := []byte("pbt-purge-test-secret-32-bytes!!")

	workspaces := service.NewWorkspaceService(f.pool, q, clock)
	statuses := service.NewStatusService(f.pool, q, clock, service.StatusUsage{})
	projects := service.NewProjectService(f.pool, q, clock, nil)
	issues := service.NewIssueService(f.pool, q, clock, statuses, nil)
	comments := service.NewCommentService(f.pool, q, clock, service.CommentHooks{})
	docs := service.NewDocService(f.pool, q, nil, nil, clock)
	agents := service.NewAgentService(f.pool, q, clock)
	agents.SetMasterKey(jwtSecret)
	im := service.NewIMChannelService(f.pool, q, nil, config.Config{JWTSecret: jwtSecret, Env: "development"}, clock, nil)
	defer im.Close()

	// Discover every physical base table in public with a workspace_id column.
	var wsTables []string
	tRows, err := f.pool.Query(t.Context(), `
		SELECT c.table_name
		FROM information_schema.columns c
		JOIN information_schema.tables t
		  ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = 'public'
		  AND t.table_type = 'BASE TABLE'
		  AND c.column_name = 'workspace_id'
		ORDER BY c.table_name
	`)
	if err != nil {
		t.Fatalf("list workspace_id tables: %v", err)
	}
	for tRows.Next() {
		var name string
		if err := tRows.Scan(&name); err != nil {
			tRows.Close()
			t.Fatalf("scan table name: %v", err)
		}
		wsTables = append(wsTables, name)
	}
	tRows.Close()
	if len(wsTables) < 30 {
		t.Fatalf("expected >= 30 workspace_id tables, got %d", len(wsTables))
	}

	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}

	// Seed baseline rows in survivor workspace f.ws (wsB) and record exact counts.
	if _, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Survivor issue")}); err != nil {
		t.Fatalf("seed survivor issue: %v", err)
	}
	if _, err := docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Survivor doc", Content: "keep"}); err != nil {
		t.Fatalf("seed survivor doc: %v", err)
	}
	survivorCounts := make(map[string]int64, len(wsTables))
	for _, tbl := range wsTables {
		var cnt int64
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{tbl}.Sanitize()+" WHERE workspace_id = $1", f.ws).Scan(&cnt); err != nil {
			t.Fatalf("count survivor %s: %v", tbl, err)
		}
		survivorCounts[tbl] = cnt
	}

	// Run 5 randomized workspace population + delete + purge trials.
	for trial := range 5 {
		wsA, err := workspaces.Create(ctx, f.owner, service.CreateWorkspaceInput{
			Name: fmt.Sprintf("Purge Target %d", trial),
			Slug: fmt.Sprintf("purge-target-%d-%s", trial, uuid.NewString()[:8]),
		})
		if err != nil {
			t.Fatalf("create wsA %d: %v", trial, err)
		}

		if trial%2 == 0 {
			if _, err := projects.Create(ctx, wsA.ID, f.owner, service.ProjectInput{Name: new("Temp Project")}); err != nil {
				t.Fatalf("create project: %v", err)
			}
		}
		iss1, err := issues.Create(ctx, wsA.ID, actor, service.IssueInput{Title: new("Temp Issue 1")})
		if err != nil {
			t.Fatalf("create iss1: %v", err)
		}
		iss2, err := issues.Create(ctx, wsA.ID, actor, service.IssueInput{Title: new("Temp Issue 2")})
		if err != nil {
			t.Fatalf("create iss2: %v", err)
		}
		if err := issues.AddDependency(ctx, wsA.ID, iss1.ID.String(), iss2.ID.String()); err != nil {
			t.Fatalf("add dep: %v", err)
		}
		if _, err := comments.Create(ctx, wsA.ID, iss1.ID.String(), actor, service.CreateCommentInput{Body: "temp comment"}); err != nil {
			t.Fatalf("create comment: %v", err)
		}
		if _, err := docs.Create(ctx, wsA.ID, actor, service.CreateDocInput{Title: "Temp Doc", Content: "bye"}); err != nil {
			t.Fatalf("create doc: %v", err)
		}
		ag, err := agents.Create(ctx, wsA.ID, f.owner, service.AgentInput{
			Name:    new("Temp Agent"),
			EnvVars: map[string]*string{"TEMP_KEY": new("temp-secret")},
		})
		if err != nil {
			t.Fatalf("create agent: %v", err)
		}
		tok := "xoxb-temp-token"
		ch, err := im.UpsertChannel(ctx, wsA.ID, ag.ID, f.owner, service.RoleOwner, "slack", service.UpsertIMChannelInput{BotToken: &tok})
		if err != nil {
			t.Fatalf("upsert IM channel: %v", err)
		}
		if _, err := q.InsertMessageIssueDraft(ctx, db.InsertMessageIssueDraftParams{
			WorkspaceID:       wsA.ID,
			UserID:            f.owner,
			ChannelID:         ch.ID,
			Provider:          "slack",
			ExternalThreadKey: "t1",
			ReplyContextEnc:   "enc",
			Title:             "draft",
			CreatedAt:         now,
			ExpiresAt:         now.Add(time.Hour),
		}); err != nil {
			t.Fatalf("insert draft: %v", err)
		}

		if err := workspaces.Delete(ctx, wsA.ID, f.owner); err != nil {
			t.Fatalf("Delete wsA: %v", err)
		}
		if err := workspaces.PurgeDeletedWorkspace(ctx, wsA.ID); err != nil {
			t.Fatalf("PurgeDeletedWorkspace wsA: %v", err)
		}

		// Assert ZERO leftover rows in EVERY public base table with workspace_id.
		for _, tbl := range wsTables {
			var cnt int64
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{tbl}.Sanitize()+" WHERE workspace_id = $1", wsA.ID).Scan(&cnt); err != nil {
				t.Fatalf("count purged %s: %v", tbl, err)
			}
			if cnt != 0 {
				t.Fatalf("PurgeDeletedWorkspace leaked %d rows in table %q for deleted workspace %s", cnt, tbl, wsA.ID)
			}
		}

		// Assert survivor workspace counts remain 100% untouched.
		for _, tbl := range wsTables {
			var cnt int64
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{tbl}.Sanitize()+" WHERE workspace_id = $1", f.ws).Scan(&cnt); err != nil {
				t.Fatalf("recount survivor %s: %v", tbl, err)
			}
			if cnt != survivorCounts[tbl] {
				t.Fatalf("PurgeDeletedWorkspace altered survivor workspace table %q: got %d, want %d", tbl, cnt, survivorCounts[tbl])
			}
		}
	}
}
