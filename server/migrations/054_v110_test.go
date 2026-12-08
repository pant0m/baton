package migrations_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestV110CrossHarnessHandoffMigration054RoundTrips(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 53)); err != nil {
		t.Fatalf("migrate to 053: %v", err)
	}

	wsID := uuid.New()
	userID := uuid.New()
	agent1ID := uuid.New()
	agent2ID := uuid.New()
	runtime1ID := uuid.New()
	runtime2ID := uuid.New()
	chatID := uuid.New()
	issueID := uuid.New()
	c1ID, c2ID, c3ID := uuid.New(), uuid.New(), uuid.New()
	completedChatRunID := uuid.New()
	baseTime := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	// Seed pre-054 chat, completed chat run, and agent_chat_sessions row to verify synced_turn_seq backfill.
	if _, err := pool.Exec(ctx, `
		INSERT INTO chats (id, workspace_id, owner_user_id, agent_id, title, next_turn_seq, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'Multi-Agent Chat', 6, $5, $5)`,
		chatID, wsID, userID, agent1ID, baseTime); err != nil {
		t.Fatalf("insert pre-054 chat: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO runs (
			id, workspace_id, chat_id, chat_turn_seq, agent_id, runtime_id,
			trigger_kind, triggered_by_type, triggered_by_id, status,
			created_at, updated_at, finished_at
		) VALUES ($1, $2, $3, 5, $4, $5, 'chat', 'member', $6, 'completed', $7, $7, $7)`,
		completedChatRunID, wsID, chatID, agent1ID, runtime1ID, userID, baseTime); err != nil {
		t.Fatalf("insert pre-054 completed chat run: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_chat_sessions (workspace_id, chat_id, owner_user_id, agent_id, runtime_id, session_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'sess-agent-1', $6)`,
		wsID, chatID, userID, agent1ID, runtime1ID, baseTime); err != nil {
		t.Fatalf("insert pre-054 agent_chat_sessions: %v", err)
	}

	// Seed pre-054 issue, comments, and agent_issue_sessions to verify issue_seq & activity_seq backfill.
	if _, err := pool.Exec(ctx, `
		INSERT INTO issues (id, workspace_id, number, title, status_key, priority, creator_type, creator_id, position, revision, created_at, updated_at)
		VALUES ($1, $2, 1, 'Migration Issue', 'todo', 'none', 'member', $3, 1000, 1, $4, $4)`,
		issueID, wsID, userID, baseTime); err != nil {
		t.Fatalf("insert pre-054 issue: %v", err)
	}
	for i, cid := range []uuid.UUID{c1ID, c2ID, c3ID} {
		ts := baseTime.Add(time.Duration(i+1) * time.Minute)
		if _, err := pool.Exec(ctx, `
			INSERT INTO comments (id, workspace_id, issue_id, author_type, author_id, body, created_at, updated_at)
			VALUES ($1, $2, $3, 'member', $4, 'Comment body', $5, $5)`,
			cid, wsID, issueID, userID, ts); err != nil {
			t.Fatalf("insert pre-054 comment %d: %v", i+1, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_issue_sessions (workspace_id, agent_id, issue_id, runtime_id, session_id, updated_at)
		VALUES ($1, $2, $3, $4, 'issue-sess-1', $5)`,
		wsID, agent1ID, issueID, runtime1ID, baseTime); err != nil {
		t.Fatalf("insert pre-054 agent_issue_sessions: %v", err)
	}

	schema := migrationsThrough(t, 54)
	want := []string{"054_v110_cross_harness_handoff"}

	applied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(applied, want) {
		t.Fatalf("up 054 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 054 = %v, want none", got)
	}

	// Verify synced_turn_seq backfill on agent_chat_sessions.
	var syncedTurnSeq int64
	if err := pool.QueryRow(ctx, `SELECT synced_turn_seq FROM agent_chat_sessions WHERE chat_id = $1 AND agent_id = $2`, chatID, agent1ID).Scan(&syncedTurnSeq); err != nil {
		t.Fatalf("read synced_turn_seq: %v", err)
	}
	if syncedTurnSeq != 5 {
		t.Fatalf("synced_turn_seq = %d, want 5", syncedTurnSeq)
	}

	// Verify composite PK (chat_id, agent_id) allows multiple agents per chat.
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_chat_sessions (workspace_id, chat_id, owner_user_id, agent_id, runtime_id, session_id, synced_turn_seq, updated_at)
		VALUES ($1, $2, $3, $4, $5, 'sess-agent-2', 9, $6)`,
		wsID, chatID, userID, agent2ID, runtime2ID, baseTime.Add(10*time.Minute)); err != nil {
		t.Fatalf("insert second agent_chat_sessions row: %v", err)
	}

	// Verify issue_seq and activity_seq backfill.
	var activitySeq int64
	if err := pool.QueryRow(ctx, `SELECT activity_seq FROM issues WHERE id = $1`, issueID).Scan(&activitySeq); err != nil {
		t.Fatalf("read issue activity_seq: %v", err)
	}
	if activitySeq != 3 {
		t.Fatalf("issue activity_seq = %d, want 3", activitySeq)
	}
	for i, cid := range []uuid.UUID{c1ID, c2ID, c3ID} {
		var seq int64
		if err := pool.QueryRow(ctx, `SELECT issue_seq FROM comments WHERE id = $1`, cid).Scan(&seq); err != nil {
			t.Fatalf("read comment issue_seq: %v", err)
		}
		if seq != int64(i+1) {
			t.Fatalf("comment %d issue_seq = %d, want %d", i+1, seq, i+1)
		}
	}

	// Insert peer_ask, peer_reply, and checkpoint_continue runs, run_inputs, and peer_asks rows.
	askerRunID := uuid.New()
	targetRunID := uuid.New()
	replyRunID := uuid.New()
	contRunID := uuid.New()
	for _, r := range []struct {
		id      uuid.UUID
		agentID uuid.UUID
		kind    string
		hop     int16
		summary string
	}{
		{askerRunID, agent1ID, "assign", 0, ""},
		{targetRunID, agent2ID, "peer_ask", 0, ""},
		{replyRunID, agent1ID, "peer_reply", 0, ""},
		{contRunID, agent1ID, "checkpoint_continue", 2, "Milestone 1 done"},
	} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO runs (
				id, workspace_id, issue_id, agent_id, runtime_id,
				trigger_kind, triggered_by_type, triggered_by_id, status,
				context_seq, continuation_summary, continuation_fresh_session, continuation_hop,
				created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, 'agent', $4, 'queued', 3, $7, $8, $9, $10, $10)`,
			r.id, wsID, issueID, r.agentID, runtime1ID, r.kind, r.summary, r.hop > 0, r.hop, baseTime); err != nil {
			t.Fatalf("insert %s run: %v", r.kind, err)
		}
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO run_inputs (id, workspace_id, run_id, kind, source_comment_id, author_type, author_id, body, status, created_at, updated_at)
		VALUES
			($1, $3, $4, 'peer_ask', $6, 'agent', $8, 'Need schema advice', 'pending', $10, $10),
			($2, $3, $5, 'peer_reply', $7, 'agent', $9, 'Use composite key', 'pending', $10, $10)`,
		uuid.New(), uuid.New(), wsID, targetRunID, replyRunID, c1ID, c2ID, agent1ID, agent2ID, baseTime); err != nil {
		t.Fatalf("insert peer_ask/peer_reply run_inputs: %v", err)
	}

	peerAskID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO peer_asks (
			id, workspace_id, issue_id, asker_agent_id, asker_run_id, target_agent_id,
			ask_comment_id, depth, client_op_id, status, resolution, target_run_id,
			expires_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 0, 'op-1', 'pending', '', $8, $9, $10, $10)`,
		peerAskID, wsID, issueID, agent1ID, askerRunID, agent2ID, c1ID, targetRunID, baseTime.Add(time.Hour), baseTime); err != nil {
		t.Fatalf("insert peer_asks: %v", err)
	}

	// Self-ask check constraint must reject asker_agent_id = target_agent_id.
	if _, err := pool.Exec(ctx, `
		INSERT INTO peer_asks (
			workspace_id, issue_id, asker_agent_id, asker_run_id, target_agent_id,
			ask_comment_id, expires_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $3, $5, $6, $7, $7)`,
		wsID, issueID, agent1ID, askerRunID, c3ID, baseTime.Add(time.Hour), baseTime); err == nil {
		t.Fatal("expected peer_asks_not_self check constraint failure")
	}

	// Revert 054 and verify clean downgrade (deduplicating agent_chat_sessions & remapping kinds).
	reverted, err := migrations.Down(ctx, pool, schema, 1)
	if err != nil || !slices.Equal(reverted, want) {
		t.Fatalf("down 054 = %v, %v", reverted, err)
	}

	var peerAsksDropped bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('peer_asks') IS NULL`).Scan(&peerAsksDropped); err != nil || !peerAsksDropped {
		t.Fatalf("peer_asks dropped = %v, %v", peerAsksDropped, err)
	}

	var sessionCount int
	var survivingAgent uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_chat_sessions WHERE chat_id = $1`, chatID).Scan(&sessionCount); err != nil {
		t.Fatal(err)
	}
	if sessionCount != 1 {
		t.Fatalf("agent_chat_sessions count after down = %d, want 1", sessionCount)
	}
	if err := pool.QueryRow(ctx, `SELECT agent_id FROM agent_chat_sessions WHERE chat_id = $1`, chatID).Scan(&survivingAgent); err != nil {
		t.Fatal(err)
	}
	if survivingAgent != agent2ID {
		t.Fatalf("surviving agent_chat_sessions agent = %v, want %v (latest updated_at)", survivingAgent, agent2ID)
	}

	var remappedTrigger string
	if err := pool.QueryRow(ctx, `SELECT trigger_kind FROM runs WHERE id = $1`, contRunID).Scan(&remappedTrigger); err != nil || remappedTrigger != "followup" {
		t.Fatalf("downgraded checkpoint_continue trigger_kind = %q, %v; want followup", remappedTrigger, err)
	}

	// Re-apply 054 cleanly.
	reapplied, err := migrations.Up(ctx, pool, schema)
	if err != nil || !slices.Equal(reapplied, want) {
		t.Fatalf("re-apply 054 = %v, %v", reapplied, err)
	}
}
