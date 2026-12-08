package migrations_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
)

func TestMigration067WakeupConditionsRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 66)); err != nil {
		t.Fatalf("migrate through 066: %v", err)
	}

	workspace, chat, agent, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	var pending, fired, message uuid.UUID
	for _, row := range []struct {
		status string
		id     *uuid.UUID
	}{{"pending", &pending}, {"fired", &fired}} {
		if err := pool.QueryRow(ctx, `
			INSERT INTO wakeups (workspace_id, chat_id, agent_id, created_by_type, created_by_id, prompt, fire_at, status, created_at, updated_at)
			VALUES ($1, $2, $3, 'member', $4, 'Original prompt', now(), $5, now(), now()) RETURNING id`,
			workspace, chat, agent, actor, row.status).Scan(row.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO chat_messages (workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
		VALUES ($1, $2, 1, 'user', 'member', $3, 'An existing message', 'committed', now(), now()) RETURNING id`,
		workspace, chat, actor).Scan(&message); err != nil {
		t.Fatal(err)
	}

	through := migrationsThrough(t, 67)
	checkUpgrade := func() {
		t.Helper()
		want := []string{"067_wakeup_conditions"}
		if applied, err := migrations.Up(ctx, pool, through); err != nil || !slices.Equal(applied, want) {
			t.Fatalf("upgrade = %v, %v, want %v", applied, err, want)
		}
		for _, row := range []struct {
			id     uuid.UUID
			reason string
			seen   string
		}{{pending, "", ""}, {fired, "time", "Scheduled time reached."}} {
			var kind, condition, reason, observed, prompt string
			var provenance *uuid.UUID
			err := pool.QueryRow(ctx, `SELECT kind, condition_type, fired_reason, observed, prompt, created_run_id
				FROM wakeups WHERE workspace_id=$1 AND id=$2`, workspace, row.id).
				Scan(&kind, &condition, &reason, &observed, &prompt, &provenance)
			if err != nil || kind != "time" || condition != "" || reason != row.reason || observed != row.seen || prompt != "Original prompt" || provenance != nil {
				t.Fatalf("legacy wakeup kind=%q condition=%q reason=%q observed=%q prompt=%q provenance=%v error=%v",
					kind, condition, reason, observed, prompt, provenance, err)
			}
		}
		var wakeupID *uuid.UUID
		if err := pool.QueryRow(ctx, "SELECT wakeup_id FROM chat_messages WHERE workspace_id=$1 AND id=$2", workspace, message).Scan(&wakeupID); err != nil || wakeupID != nil {
			t.Fatalf("legacy message wakeup id=%v, err=%v", wakeupID, err)
		}
	}
	checkUpgrade()
	if reverted, err := migrations.Down(ctx, pool, through, 1); err != nil || !slices.Equal(reverted, []string{"067_wakeup_conditions"}) {
		t.Fatalf("downgrade = %v, %v", reverted, err)
	}
	checkUpgrade()
}
