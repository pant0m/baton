package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func TestChatPinnedAgentsLifecycleLimitAndReorder(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	agents := service.NewAgentService(f.pool, q, clock)
	chats := service.NewChatService(f.pool, q, clock)
	ownerCtx := service.WithMemberActor(ctx, f.owner)

	peer := uuid.New()
	testutil.AddWorkspaceMember(t, f.pool, f.ws, peer, service.RoleMember)
	peerCtx := service.WithMemberActor(ctx, peer)

	// Create 9 workspace-visible agents, 1 archived agent, and 1 private agent owned by owner.
	var created []uuid.UUID
	for i := range 9 {
		ag, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{
			Name: new(fmt.Sprintf("Agent %d", i+1)),
		})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, ag.ID)
	}
	archivedAg, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{Name: new("Archived Agent")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agents.Archive(ownerCtx, f.ws, archivedAg.ID); err != nil {
		t.Fatal(err)
	}
	privVis := service.AgentVisibilityPrivate
	privateAg, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{
		Name:       new("Private Agent"),
		Visibility: &privVis,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-existent, archived, and another member's private agents cannot be pinned.
	if _, _, err := chats.PinAgent(ownerCtx, f.ws, f.owner, uuid.New()); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("pin missing agent = %v, want ErrAgentNotFound", err)
	}
	if _, _, err := chats.PinAgent(ownerCtx, f.ws, f.owner, archivedAg.ID); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("pin archived agent = %v, want ErrAgentNotFound", err)
	}
	if _, _, err := chats.PinAgent(peerCtx, f.ws, peer, privateAg.ID); !errors.Is(err, service.ErrAgentNotFound) {
		t.Fatalf("peer pin private agent = %v, want ErrAgentNotFound", err)
	}
	// Non-member cannot pin or list.
	if _, err := chats.ListPinnedAgents(ctx, f.ws, uuid.New()); !errors.Is(err, service.ErrNotMember) {
		t.Fatalf("outsider list = %v, want ErrNotMember", err)
	}
	if _, _, err := chats.PinAgent(ctx, f.ws, uuid.New(), created[0]); !errors.Is(err, service.ErrNotMember) {
		t.Fatalf("outsider pin = %v, want ErrNotMember", err)
	}

	// Owner can pin their own private agent + 7 workspace agents = 8 total.
	ownPrivPin, wasCreated, err := chats.PinAgent(ownerCtx, f.ws, f.owner, privateAg.ID)
	if err != nil || !wasCreated || ownPrivPin.Position != 0 {
		t.Fatalf("pin own private agent = %+v, created=%t, err=%v", ownPrivPin, wasCreated, err)
	}
	for i := range 7 {
		pin, c, err := chats.PinAgent(ownerCtx, f.ws, f.owner, created[i])
		if err != nil || !c || pin.Position != int32(i+1) {
			t.Fatalf("pin %d = %+v, created=%t, err=%v", i, pin, c, err)
		}
	}

	// Re-pinning an already pinned agent at the 8-pin cap is idempotent.
	dupPin, wasCreated, err := chats.PinAgent(ownerCtx, f.ws, f.owner, created[0])
	if err != nil || wasCreated || dupPin.Position != 1 {
		t.Fatalf("idempotent pin at cap = %+v, created=%t, err=%v", dupPin, wasCreated, err)
	}

	// 9th distinct pin fails with ErrChatPinnedAgentLimit.
	if _, _, err := chats.PinAgent(ownerCtx, f.ws, f.owner, created[7]); !errors.Is(err, service.ErrChatPinnedAgentLimit) {
		t.Fatalf("9th pin = %v, want ErrChatPinnedAgentLimit", err)
	}

	// Unpinning frees a slot and unpinning an absent agent is idempotent.
	if err := chats.UnpinAgent(ownerCtx, f.ws, f.owner, created[0]); err != nil {
		t.Fatalf("unpin = %v", err)
	}
	if err := chats.UnpinAgent(ownerCtx, f.ws, f.owner, created[0]); err != nil {
		t.Fatalf("repeat unpin = %v", err)
	}
	if _, wasCreated, err := chats.PinAgent(ownerCtx, f.ws, f.owner, created[7]); err != nil || !wasCreated {
		t.Fatalf("pin after unpin = created=%t, err=%v", wasCreated, err)
	}

	// Reorder validation: missing, extra, or duplicate IDs are rejected with field=agent_ids.
	list, err := chats.ListPinnedAgents(ownerCtx, f.ws, f.owner)
	if err != nil || len(list) != 8 {
		t.Fatalf("list pinned = %d, err=%v", len(list), err)
	}
	ids := make([]uuid.UUID, len(list))
	for i, row := range list {
		ids[i] = row.AgentID
	}
	for name, bad := range map[string][]uuid.UUID{
		"missing":   ids[:7],
		"duplicate": append(slices.Clone(ids[:7]), ids[0]),
		"extra":     append(slices.Clone(ids), created[8]),
	} {
		var valErr service.ErrValidation
		if _, err := chats.ReorderPinnedAgents(ownerCtx, f.ws, f.owner, bad); !errors.As(err, &valErr) || valErr.Field != "agent_ids" {
			t.Fatalf("reorder %s = %v, want validation on agent_ids", name, err)
		}
	}

	// Valid reorder persists exact 0..N-1 positions.
	reversed := slices.Clone(ids)
	slices.Reverse(reversed)
	reordered, err := chats.ReorderPinnedAgents(ownerCtx, f.ws, f.owner, reversed)
	if err != nil || len(reordered) != len(reversed) {
		t.Fatalf("reorder = %d, err=%v", len(reordered), err)
	}
	for i, row := range reordered {
		if row.AgentID != reversed[i] || row.Position != int32(i) {
			t.Fatalf("reordered[%d] = (%s, %d), want (%s, %d)", i, row.AgentID, row.Position, reversed[i], i)
		}
	}
}

func TestChatPinnedAgentsTransactionalCleanups(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newWorkflowFixture(t)
	q := db.New(f.pool)
	agents := service.NewAgentService(f.pool, q, statusClock)
	chats := service.NewChatService(f.pool, q, statusClock)
	workspaces := service.NewWorkspaceService(f.pool, q, statusClock)
	workspaces.Runs = service.NewRunService(f.pool, q, statusClock)

	ownerCtx := service.WithMemberActor(ctx, f.owner)
	peer := uuid.New()
	testutil.AddWorkspaceMember(t, f.pool, f.ws, peer, service.RoleMember)
	peerCtx := service.WithMemberActor(ctx, peer)

	agArchive, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{Name: new("To Archive")})
	if err != nil {
		t.Fatal(err)
	}
	agPrivate, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{Name: new("To Privatize")})
	if err != nil {
		t.Fatal(err)
	}
	agKeep, err := agents.Create(ownerCtx, f.ws, f.owner, service.AgentInput{Name: new("To Keep")})
	if err != nil {
		t.Fatal(err)
	}

	for _, u := range []struct {
		ctx context.Context
		id  uuid.UUID
	}{{ownerCtx, f.owner}, {peerCtx, peer}} {
		for _, agID := range []uuid.UUID{agArchive.ID, agPrivate.ID, agKeep.ID} {
			if _, _, err := chats.PinAgent(u.ctx, f.ws, u.id, agID); err != nil {
				t.Fatalf("seed pin: %v", err)
			}
		}
	}

	// 1. Archiving an agent removes pins atomically — rollback preserves them if a later archive hook fails.
	boom := errors.New("later archive hook failed")
	agents.OnAgentArchived = []service.AgentArchivedHook{func(context.Context, pgx.Tx, db.Agent) error { return boom }}
	if _, err := agents.Archive(ownerCtx, f.ws, agArchive.ID); !errors.Is(err, boom) {
		t.Fatalf("archive with failing hook = %v, want boom", err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM chat_pinned_agents WHERE workspace_id=$1 AND agent_id=$2", f.ws, agArchive.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("pins after rolled-back archive = %d, %v", count, err)
	}
	agents.OnAgentArchived = nil
	if _, err := agents.Archive(ownerCtx, f.ws, agArchive.ID); err != nil {
		t.Fatalf("archive = %v", err)
	}
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM chat_pinned_agents WHERE workspace_id=$1 AND agent_id=$2", f.ws, agArchive.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pins after archive = %d, %v", count, err)
	}

	// 2. Making an agent private removes other members' pins in the same tx while keeping creator's pin.
	privVis := service.AgentVisibilityPrivate
	if _, err := agents.Update(ownerCtx, f.ws, agPrivate.ID, service.AgentInput{Visibility: &privVis}); err != nil {
		t.Fatalf("make agent private = %v", err)
	}
	var ownerHasPriv, peerHasPriv bool
	if err := f.pool.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM chat_pinned_agents WHERE workspace_id=$1 AND user_id=$2 AND agent_id=$4),
		EXISTS(SELECT 1 FROM chat_pinned_agents WHERE workspace_id=$1 AND user_id=$3 AND agent_id=$4)`,
		f.ws, f.owner, peer, agPrivate.ID).Scan(&ownerHasPriv, &peerHasPriv); err != nil {
		t.Fatal(err)
	}
	if !ownerHasPriv || peerHasPriv {
		t.Fatalf("after privatize: ownerHasPriv=%t (want true), peerHasPriv=%t (want false)", ownerHasPriv, peerHasPriv)
	}

	// 3. Member leaving the workspace removes their remaining pins in the same tx without touching owner's pins.
	if err := workspaces.RemoveMember(peerCtx, f.ws, peer, peer); err != nil {
		t.Fatalf("peer leave workspace = %v", err)
	}
	var peerPins, ownerPins int
	if err := f.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM chat_pinned_agents WHERE workspace_id=$1 AND user_id=$2),
		(SELECT count(*) FROM chat_pinned_agents WHERE workspace_id=$1 AND user_id=$3)`,
		f.ws, peer, f.owner).Scan(&peerPins, &ownerPins); err != nil {
		t.Fatal(err)
	}
	if peerPins != 0 || ownerPins != 2 {
		t.Fatalf("after peer leave: peerPins=%d (want 0), ownerPins=%d (want 2)", peerPins, ownerPins)
	}
}
