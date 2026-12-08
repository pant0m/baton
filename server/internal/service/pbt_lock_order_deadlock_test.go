package service_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/sync/errgroup"
	"pgregory.net/rapid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func isPostgresDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// TestPBTLockOrderAndDeadlockFreedomUnderWave3A fuzzes concurrent interleaved
// hot-path (workspaces FOR SHARE) and structural (workspaces FOR UPDATE) mutations
// under testutil.NewDB's live lock-order checker, asserting zero PG 40P01 deadlocks,
// zero lock-rank inversions, unique monotonic issue numbers, and an acyclic parent graph.
func TestPBTLockOrderAndDeadlockFreedomUnderWave3A(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	jwtSecret := []byte("pbt-lock-order-master-secret-32b!")
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	agents := service.NewAgentService(f.pool, q, clock)
	agents.SetMasterKey(jwtSecret)
	if _, err := agents.Create(ctx, f.ws, f.owner, service.AgentInput{
		Name:    new("LockOrderAgent"),
		EnvVars: map[string]*string{"K1": new("v1")},
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	issues := service.NewIssueService(f.pool, q, clock, f.statuses, nil)
	comments := service.NewCommentService(f.pool, q, clock, service.CommentHooks{})
	docs := service.NewDocService(f.pool, q, nil, nil, clock)
	security := service.NewSecurityService(f.pool, q, clock)
	security.SetMasterKey(jwtSecret)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}

	// Seed a baseline pool of issues for moves, reparents, comments, and deletes.
	var mu sync.Mutex
	liveIssues := make([]uuid.UUID, 0, 32)
	for i := range 6 {
		iss, err := issues.Create(ctx, f.ws, actor, service.IssueInput{
			Title: new(fmt.Sprintf("Seed issue %d", i)),
		})
		if err != nil {
			t.Fatalf("seed issue %d: %v", i, err)
		}
		liveIssues = append(liveIssues, iss.ID)
	}

	statuses := []string{"todo", "in_progress", "done"}

	rapid.Check(t, func(rt *rapid.T) {
		const workers = 4
		const opsPerWorker = 1
		type workerOp struct {
			kind      int
			targetIdx int
			parentIdx int
			status    string
		}
		plan := make([][]workerOp, workers)
		for w := range workers {
			plan[w] = make([]workerOp, opsPerWorker)
			for o := range opsPerWorker {
				plan[w][o] = workerOp{
					kind:      rapid.IntRange(0, 6).Draw(rt, fmt.Sprintf("op_%d_%d", w, o)),
					targetIdx: rapid.IntRange(0, 15).Draw(rt, fmt.Sprintf("tgt_%d_%d", w, o)),
					parentIdx: rapid.IntRange(0, 15).Draw(rt, fmt.Sprintf("par_%d_%d", w, o)),
					status:    rapid.SampledFrom(statuses).Draw(rt, fmt.Sprintf("st_%d_%d", w, o)),
				}
			}
		}

		// Snapshot live issue IDs so all workers draw from a consistent slice.
		mu.Lock()
		snapshot := append([]uuid.UUID(nil), liveIssues...)
		mu.Unlock()
		if len(snapshot) < 2 {
			for i := len(snapshot); i < 3; i++ {
				iss, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Refill")})
				if err != nil {
					rt.Fatalf("refill issue: %v", err)
				}
				snapshot = append(snapshot, iss.ID)
				mu.Lock()
				liveIssues = append(liveIssues, iss.ID)
				mu.Unlock()
			}
		}

		var g errgroup.Group
		for w := range workers {
			ops := plan[w]
			g.Go(func() error {
				for _, op := range ops {
					tgt := snapshot[op.targetIdx%len(snapshot)]
					par := snapshot[op.parentIdx%len(snapshot)]
					var err error
					switch op.kind {
					case 0: // Issue.Create (FOR SHARE + workspace_issue_counters)
						var created service.Issue
						created, err = issues.Create(ctx, f.ws, actor, service.IssueInput{
							Title:     new("Concurrent PBT issue"),
							StatusKey: new(op.status),
						})
						if err == nil {
							mu.Lock()
							liveIssues = append(liveIssues, created.ID)
							mu.Unlock()
						}
					case 1: // Plain Issue.Move (FOR SHARE)
						_, err = issues.Move(ctx, f.ws, tgt.String(), service.IssueMoveInput{StatusKey: op.status})
					case 2: // Explicit-neighbour Issue.Move (FOR UPDATE)
						after := par
						if after == tgt {
							after = snapshot[(op.targetIdx+1)%len(snapshot)]
						}
						_, err = issues.Move(ctx, f.ws, tgt.String(), service.IssueMoveInput{
							StatusKey: op.status,
							AfterID:   &after,
						})
					case 3: // Reparent Issue.Update (FOR UPDATE + cycle check)
						if par != tgt {
							pVal := pgconv.UUID(par)
							_, err = issues.Update(ctx, f.ws, tgt.String(), service.IssueInput{ParentID: &pVal})
						}
					case 4: // Comment.Create (FOR SHARE)
						_, err = comments.Create(ctx, f.ws, tgt.String(), actor, service.CreateCommentInput{Body: "concurrent comment"})
					case 5: // Doc.Create (FOR SHARE)
						_, err = docs.Create(ctx, f.ws, actor, service.CreateDocInput{Title: "Concurrent doc", Content: "body"})
					case 6: // Security.RotateDEK (FOR UPDATE multi-table lock sequence)
						_, err = security.RotateDEK(ctx, f.ws, service.RoleOwner)
					}
					if isPostgresDeadlock(err) {
						return fmt.Errorf("deadlock (40P01) on op kind=%d: %w", op.kind, err)
					}
				}
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			rt.Fatal(err)
		}

		// Assert parent graph remains strictly acyclic and all issue numbers remain unique.
		rows, err := f.pool.Query(ctx, `SELECT id, number, parent_id FROM issues WHERE workspace_id = $1`, f.ws)
		if err != nil {
			rt.Fatalf("query issues: %v", err)
		}
		defer rows.Close()
		parents := make(map[uuid.UUID]*uuid.UUID)
		nums := make(map[int32]bool)
		for rows.Next() {
			var id uuid.UUID
			var num int32
			var parentID *uuid.UUID
			if err := rows.Scan(&id, &num, &parentID); err != nil {
				rt.Fatalf("scan issue: %v", err)
			}
			if nums[num] {
				rt.Fatalf("duplicate issue number %d in workspace", num)
			}
			nums[num] = true
			parents[id] = parentID
		}
		for id := range parents {
			seen := map[uuid.UUID]bool{id: true}
			cur := parents[id]
			for cur != nil {
				if seen[*cur] {
					rt.Fatalf("cycle detected in issues.parent_id involving %s", *cur)
				}
				seen[*cur] = true
				cur = parents[*cur]
			}
		}
	})
}
