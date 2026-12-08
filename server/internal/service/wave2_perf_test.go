package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestWave2BatchIngestEventsConflictAndSingleNotification(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	var events []service.Event
	f.runs.SetPublisher(testEventPublisher(func(ev service.Event) {
		events = append(events, ev)
	}))

	runID := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	f.mustClaim(t, runID)
	events = nil

	batch := make([]protocol.RunEventItem, 50)
	for i := range batch {
		batch[i] = protocol.RunEventItem{
			Seq:     int64(i + 1),
			Kind:    "message",
			Payload: json.RawMessage(fmt.Sprintf(`{"index":%d}`, i+1)),
		}
	}
	res, err := f.runs.IngestEvents(ctx, f.ws, f.owner, runID, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: batch,
	})
	if err != nil {
		t.Fatalf("batch ingest: %v", err)
	}
	if res.Inserted != 50 || res.AckedSeq != 50 {
		t.Fatalf("batch ingest response = %+v, want inserted=50 acked_seq=50", res)
	}
	var eventCreated []service.RunEventCreated
	for _, ev := range events {
		if ev.Type == service.EventRunEventCreated {
			eventCreated = append(eventCreated, ev.Value.(service.RunEventCreated))
		}
	}
	if len(eventCreated) != 1 || eventCreated[0].Seq != 50 {
		t.Fatalf("published run_event:created = %+v, want 1 event with seq=50", eventCreated)
	}

	// Idempotent replay of the full 50-event batch inserts 0 rows and publishes 0 events.
	events = nil
	res, err = f.runs.IngestEvents(ctx, f.ws, f.owner, runID, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: batch,
	})
	if err != nil || res.Inserted != 0 || res.AckedSeq != 50 {
		t.Fatalf("idempotent replay = %+v, %v", res, err)
	}
	if len(events) != 0 {
		t.Fatalf("idempotent replay published %d events, want 0", len(events))
	}

	// Intra-batch conflict on a brand-new seq rolls back cleanly.
	_, err = f.runs.IngestEvents(ctx, f.ws, f.owner, runID, protocol.EventsBatchRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 51, Kind: "message", Payload: json.RawMessage(`{"v":1}`)},
			{Seq: 51, Kind: "message", Payload: json.RawMessage(`{"v":2}`)},
		},
	})
	if !errors.Is(err, service.ErrEventSequenceConflict) {
		t.Fatalf("intra-batch conflict err = %v, want ErrEventSequenceConflict", err)
	}
	page, err := f.runs.ListEvents(ctx, f.ws, runID, 50, 10)
	if err != nil || len(page.Events) != 0 {
		t.Fatalf("rolled-back conflict leaked events: %+v, %v", page, err)
	}
}

func TestWave2IndexedIssueListCursorPaginationAndVisibility(t *testing.T) {
	f := newRunFixture(t)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ctx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	outsiderID := addPhase3Member(t, f, "wave2-outsider@example.test", service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsiderID), outsiderID, service.RoleMember)

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	privProj, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Private Indexed"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatalf("create private project: %v", err)
	}

	var publicIDs []uuid.UUID
	for i := range 5 {
		iss, err := f.issues.Create(ctx, f.ws, ownerActor, service.IssueInput{
			Title:     new(fmt.Sprintf("Indexed task %d", i+1)),
			StatusKey: new("todo"),
		})
		if err != nil {
			t.Fatalf("create public issue %d: %v", i, err)
		}
		publicIDs = append(publicIDs, iss.ID)
	}
	privIssue, err := f.issues.Create(ctx, f.ws, ownerActor, service.IssueInput{
		Title:     new("Hidden indexed task"),
		StatusKey: new("todo"),
		ProjectID: new(pgconv.UUID(privProj.ID)),
	})
	if err != nil {
		t.Fatalf("create private issue: %v", err)
	}

	for _, tc := range []struct {
		name       string
		statusKeys []string
		sort       string
		order      string
	}{
		{name: "board_position", statusKeys: []string{"todo"}, sort: "position", order: ""},
		{name: "updated_desc", sort: "updated", order: "desc"},
		{name: "created_desc", sort: "created", order: "desc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []uuid.UUID
			cursor := ""
			for range 10 {
				page, next, err := f.issues.List(ctx, f.ws, service.IssueListInput{
					StatusKeys: tc.statusKeys,
					Sort:       tc.sort,
					Order:      tc.order,
					Limit:      2,
					Cursor:     cursor,
				})
				if err != nil {
					t.Fatalf("owner page cursor=%q: %v", cursor, err)
				}
				for _, item := range page {
					if slices.Contains(seen, item.ID) {
						t.Fatalf("duplicate issue %s across cursor pages", item.ID)
					}
					seen = append(seen, item.ID)
				}
				if next == nil {
					break
				}
				cursor = *next
			}
			if len(seen) != 6 || !slices.Contains(seen, privIssue.ID) {
				t.Fatalf("owner paginated ids = %d (contains private=%v), want 6", len(seen), slices.Contains(seen, privIssue.ID))
			}

			outList, _, err := f.issues.List(outsiderCtx, f.ws, service.IssueListInput{
				StatusKeys: tc.statusKeys,
				Sort:       tc.sort,
				Order:      tc.order,
				Limit:      50,
			})
			if err != nil {
				t.Fatalf("outsider list: %v", err)
			}
			if len(outList) != len(publicIDs) {
				t.Fatalf("outsider list len = %d, want %d", len(outList), len(publicIDs))
			}
			for _, item := range outList {
				if item.ID == privIssue.ID {
					t.Fatalf("outsider leaked private issue %s", privIssue.ID)
				}
			}
		})
	}
}

func TestWave2PersonalizeIssueForUsersMatchesSingle(t *testing.T) {
	f := newRunFixture(t)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	memberA := addPhase3Member(t, f, "wave2-a@example.test", service.RoleMember)
	memberB := addPhase3Member(t, f, "wave2-b@example.test", service.RoleMember)

	iss, err := f.issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{
		Title:     new("Shared issue for batch personalization"),
		StatusKey: new("todo"),
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	if _, err := f.issues.MarkRead(ownerCtx, f.ws, iss.Identifier, memberA); err != nil {
		t.Fatalf("mark read memberA: %v", err)
	}
	if _, err := f.issues.SetSubscribed(ownerCtx, f.ws, iss.Identifier, memberB, true); err != nil {
		t.Fatalf("subscribe memberB: %v", err)
	}
	iss, err = f.issues.Get(ownerCtx, f.ws, iss.Identifier)
	if err != nil {
		t.Fatalf("get issue: %v", err)
	}

	users := []uuid.UUID{f.owner, memberA, memberB}
	batched := f.issues.PersonalizeIssueForUsers(t.Context(), f.ws, users, iss)
	for _, uid := range users {
		single := f.issues.PersonalizeIssueForUser(t.Context(), f.ws, uid, iss)
		got := batched[uid]
		if got.Subscribed != single.Subscribed || got.Unread != single.Unread || got.SubscribedByAgent != single.SubscribedByAgent {
			t.Fatalf("user %s mismatch: batch=(sub=%v unread=%v) single=(sub=%v unread=%v)",
				uid, got.Subscribed, got.Unread, single.Subscribed, single.Unread)
		}
	}
	if batched[memberA].Unread {
		t.Fatalf("expected memberA unread=false after MarkRead")
	}
	if !batched[memberB].Subscribed || !batched[memberB].Unread {
		t.Fatalf("expected memberB subscribed=true unread=true, got %+v", batched[memberB])
	}
}

func TestWave2DependenciesAmongFiltersPrivateIssues(t *testing.T) {
	f := newRunFixture(t)
	ownerActor := service.Actor{Type: service.ActorMember, ID: f.owner}
	ownerCtx := service.WithViewer(service.WithMemberActor(t.Context(), f.owner), f.owner, service.RoleOwner)
	outsiderID := addPhase3Member(t, f, "wave2-dep-out@example.test", service.RoleMember)
	outsiderCtx := service.WithViewer(service.WithMemberActor(t.Context(), outsiderID), outsiderID, service.RoleMember)

	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	privProj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{
		Name:       new("Private Dep Project"),
		Visibility: new(service.ProjectVisibilityPrivate),
	})
	if err != nil {
		t.Fatalf("create private project: %v", err)
	}

	pub1, err := f.issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{Title: new("Public 1"), StatusKey: new("todo")})
	if err != nil {
		t.Fatal(err)
	}
	pub2, err := f.issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{Title: new("Public 2"), StatusKey: new("todo")})
	if err != nil {
		t.Fatal(err)
	}
	priv, err := f.issues.Create(ownerCtx, f.ws, ownerActor, service.IssueInput{
		Title:     new("Private Blocker"),
		StatusKey: new("todo"),
		ProjectID: new(pgconv.UUID(privProj.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.issues.AddDependency(ownerCtx, f.ws, pub2.Identifier, pub1.Identifier); err != nil {
		t.Fatalf("add public dependency: %v", err)
	}
	if err := f.issues.AddDependency(ownerCtx, f.ws, pub2.Identifier, priv.Identifier); err != nil {
		t.Fatalf("add private dependency: %v", err)
	}

	allIDs := []uuid.UUID{pub1.ID, pub2.ID, priv.ID}
	ownerEdges, err := f.issues.DependenciesAmong(ownerCtx, f.ws, allIDs)
	if err != nil || len(ownerEdges) != 2 {
		t.Fatalf("owner DependenciesAmong = %+v, %v, want 2 edges", ownerEdges, err)
	}
	outsiderEdges, err := f.issues.DependenciesAmong(outsiderCtx, f.ws, allIDs)
	if err != nil || len(outsiderEdges) != 1 || outsiderEdges[0].BlockerID != pub1.ID || outsiderEdges[0].IssueID != pub2.ID {
		t.Fatalf("outsider DependenciesAmong = %+v, %v, want only public edge", outsiderEdges, err)
	}
}
