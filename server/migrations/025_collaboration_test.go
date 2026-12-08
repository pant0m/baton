package migrations_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

func TestCollaborationMigratesPopulatedPlan3(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	legacy := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if name >= "023_" || !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		data, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		legacy[name] = &fstest.MapFile{Data: data}
	}
	if applied, err := migrations.Up(ctx, pool, legacy); err != nil || len(applied) != 22 {
		t.Fatalf("migrate through 022 = %v, %v", applied, err)
	}
	exec := func(t *testing.T, sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("execute SQL: %v\n%s", err, sql)
		}
	}
	exec(t, `
		WITH saved AS (
			INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind, triggered_by_type,
			    triggered_by_id, status, created_at, updated_at)
			VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), 'assign', 'member',
			    gen_random_uuid(), 'running', now(), now())
			RETURNING *
		)
		INSERT INTO run_tokens (workspace_id, run_id, agent_id, issue_id, token_hash, expires_at, created_at)
		SELECT workspace_id, id, agent_id, issue_id, 'legacy', now() + interval '1 hour', now() FROM saved;
	`)
	plan4 := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if name >= "026_" {
			continue
		}
		data, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		plan4[name] = &fstest.MapFile{Data: data}
	}
	versions := []string{"023_squads", "024_chats", "025_runs_collaboration_and_steering"}
	if applied, err := migrations.Up(ctx, pool, plan4); err != nil || !slices.Equal(applied, versions) {
		t.Fatalf("upgrade from 022 = %v, %v", applied, err)
	}
	var mode, scope string
	var bound bool
	err = pool.QueryRow(ctx, `
		SELECT r.run_mode, t.scope, r.issue_id = t.issue_id AND r.chat_id IS NULL AND t.chat_id IS NULL
		FROM runs r JOIN run_tokens t ON t.workspace_id = r.workspace_id AND t.run_id = r.id
		WHERE t.token_hash = 'legacy'`).Scan(&mode, &scope, &bound)
	if err != nil || mode != "json" || scope != "issue" || !bound {
		t.Fatalf("upgraded run mode, token scope, issue binding = %q, %q, %t, %v", mode, scope, bound, err)
	}

	exec(t, `
		INSERT INTO runs (workspace_id, issue_id, agent_id, trigger_kind,
			triggered_by_type, triggered_by_id, status, created_at, updated_at)
		SELECT workspace_id, issue_id, agent_id, 'assign', 'member', triggered_by_id, 'queued', now(), now() FROM runs;
		DELETE FROM runs WHERE status = 'queued';
		INSERT INTO squads (workspace_id, name, mode, leader_agent_id, created_by, created_at, updated_at)
		SELECT workspace_id, 'Test squad', 'direct_handoff', agent_id, triggered_by_id, now(), now() FROM runs;
		INSERT INTO squad_members (workspace_id, squad_id, member_type, member_id, position, created_at)
		SELECT workspace_id, id, 'agent', leader_agent_id, 0, now() FROM squads;
		INSERT INTO squad_handoffs (workspace_id, issue_id, squad_id, from_agent_id, to_type, to_id, outcome, created_at)
		SELECT r.workspace_id, r.issue_id, s.id, r.agent_id, 'agent', r.agent_id, 'leader_intervention', now()
		FROM runs r JOIN squads s USING (workspace_id);
		INSERT INTO chats (workspace_id, owner_user_id, agent_id, title, created_at, updated_at)
		SELECT workspace_id, triggered_by_id, agent_id, 'Test chat', now(), now() FROM runs;
		INSERT INTO chat_messages (workspace_id, chat_id, turn_seq, role, author_type, author_id, body, status, created_at, updated_at)
		SELECT workspace_id, id, 1, 'user', 'member', owner_user_id, 'Test message', 'committed', now(), now() FROM chats;
		INSERT INTO run_inputs (workspace_id, run_id, kind, source_comment_id, author_type, author_id, body, status, created_at, updated_at)
		SELECT workspace_id, id, 'initial_comment', gen_random_uuid(), 'member', triggered_by_id, 'Test input', 'pending', now(), now()
		FROM runs;
	`)

	for _, tc := range []struct {
		constraint string
		sql        string
	}{
		{"squads_mode_check", "UPDATE squads SET mode = 'invalid'"},
		{"squad_members_member_type_check", "UPDATE squad_members SET member_type = 'invalid'"},
		{"squad_handoffs_to_type_check", "UPDATE squad_handoffs SET to_type = 'invalid'"},
		{"squad_handoffs_outcome_check", "UPDATE squad_handoffs SET outcome = 'invalid'"},
		{"chat_messages_role_check", "UPDATE chat_messages SET role = 'invalid'"},
		{"chat_messages_author_type_check", "UPDATE chat_messages SET author_type = 'invalid'"},
		{"chat_messages_status_check", "UPDATE chat_messages SET status = 'invalid'"},
		{"runs_run_mode_check", "UPDATE runs SET run_mode = 'invalid'"},
		{"runs_trigger_kind_check", "UPDATE runs SET trigger_kind = 'invalid'"},
		{"runs_issue_chat_check", "UPDATE runs SET issue_id = NULL"},
		{"runs_issue_chat_check", "UPDATE runs SET chat_turn_seq = 1"},
		{"runs_issue_chat_check", "UPDATE runs SET chat_id = gen_random_uuid()"},
		{"runs_issue_chat_check", `INSERT INTO runs (workspace_id, chat_id, agent_id, trigger_kind,
			triggered_by_type, triggered_by_id, status, created_at, updated_at)
			SELECT workspace_id, id, agent_id, 'chat', 'member', owner_user_id, 'queued', now(), now() FROM chats`},
		{"run_tokens_scope_binding_check", "UPDATE run_tokens SET scope = 'invalid'"},
		{"run_tokens_scope_binding_check", "UPDATE run_tokens SET scope = 'chat'"},
		{"run_tokens_scope_binding_check", "UPDATE run_tokens SET issue_id = NULL"},
		{"run_tokens_scope_binding_check", "UPDATE run_tokens SET chat_id = gen_random_uuid()"},
		{"run_tokens_scope_binding_check", "UPDATE run_tokens SET scope = 'chat', issue_id = NULL"},
		{"run_inputs_kind_check", "UPDATE run_inputs SET kind = 'invalid'"},
		{"run_inputs_squad_role_check", "UPDATE run_inputs SET squad_role = 'invalid'"},
		{"run_inputs_status_check", "UPDATE run_inputs SET status = 'invalid'"},
		{"run_inputs_source_check", "UPDATE run_inputs SET source_comment_id = NULL"},
		{"run_inputs_source_check", "UPDATE run_inputs SET source_chat_message_id = gen_random_uuid()"},
		{"run_inputs_source_check", "UPDATE run_inputs SET kind = 'steer_chat'"},
		{"run_inputs_fallback_check", "UPDATE run_inputs SET status = 'fallback_queued'"},
		{"run_inputs_fallback_check", "UPDATE run_inputs SET fallback_run_id = gen_random_uuid()"},
	} {
		_, err := pool.Exec(ctx, tc.sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != tc.constraint {
			t.Errorf("%s: expected check %s, got %v", tc.sql, tc.constraint, err)
		}
	}
	refused := func(t *testing.T, version string) {
		t.Helper()
		reverted, err := migrations.Down(ctx, pool, plan4, 1)
		var pgErr *pgconn.PgError
		if len(reverted) != 0 || !errors.As(err, &pgErr) || pgErr.Code != "P0001" ||
			!strings.Contains(pgErr.Message, "cannot revert migration "+version[:3]) {
			t.Fatalf("guarded rollback for %s = %v, %v", version, reverted, err)
		}
		var stillApplied bool
		err = pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM schema_migrations WHERE version = $1)`, version).Scan(&stillApplied)
		if err != nil || !stillApplied {
			t.Fatalf("%s recorded after refused rollback = %t, %v", version, stillApplied, err)
		}
	}
	// Keep the rollback cases independent so each guard predicate is exercised.
	t.Run("run inputs", func(t *testing.T) { refused(t, versions[2]) })
	exec(t, "DELETE FROM run_inputs")
	for _, tc := range []struct {
		name   string
		insert string
		remove string
	}{
		{
			"chat run with a legacy trigger",
			`INSERT INTO runs (workspace_id, chat_id, chat_turn_seq, agent_id, trigger_kind, triggered_by_type,
			    triggered_by_id, status, run_mode, created_at, updated_at)
			SELECT workspace_id, id, 1, agent_id, 'assign', 'member', owner_user_id, 'running', 'json', now(), now()
			FROM chats`,
			"DELETE FROM runs WHERE chat_id IS NOT NULL",
		},
		{
			"chat token with no chat run",
			`INSERT INTO run_tokens (workspace_id, run_id, agent_id, chat_id, scope, token_hash, expires_at, created_at)
			SELECT workspace_id, gen_random_uuid(), agent_id, id, 'chat', 'chat-token', now() + interval '1 hour', now()
			FROM chats`,
			"DELETE FROM run_tokens WHERE scope = 'chat'",
		},
		{"RPC mode", "UPDATE runs SET run_mode = 'rpc'", "UPDATE runs SET run_mode = 'json'"},
		{"squad binding", "UPDATE runs SET squad_id = gen_random_uuid()", "UPDATE runs SET squad_id = NULL"},
		{"workflow step", "UPDATE runs SET workflow_step = 'todo'", "UPDATE runs SET workflow_step = ''"},
		{"trigger context", `UPDATE runs SET trigger_context = '{"source":"test"}'`, "UPDATE runs SET trigger_context = '{}'"},
		{"guest flag", "UPDATE runs SET is_guest = true", "UPDATE runs SET is_guest = false"},
		{"steerable flag", "UPDATE runs SET steerable = true", "UPDATE runs SET steerable = false"},
		{
			"non-legacy issue trigger",
			"UPDATE runs SET trigger_kind = 'workflow'",
			"UPDATE runs SET trigger_kind = 'assign'",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, tc.insert)
			defer exec(t, tc.remove)
			refused(t, versions[2])
		})
	}
	down := func(version string) {
		t.Helper()
		if reverted, err := migrations.Down(ctx, pool, schema.FS, 1); err != nil || !slices.Equal(reverted, []string{version}) {
			t.Fatalf("revert %s = %v, %v", version, reverted, err)
		}
	}

	down(versions[2])
	exec(t, "DELETE FROM chats")
	t.Run("chat messages", func(t *testing.T) { refused(t, versions[1]) })
	exec(t, "DELETE FROM chat_messages")
	exec(t, `INSERT INTO agent_chat_sessions (workspace_id, chat_id, owner_user_id, agent_id, runtime_id, session_id, updated_at)
		SELECT workspace_id, gen_random_uuid(), triggered_by_id, agent_id, gen_random_uuid(), 'session', now() FROM runs`)
	t.Run("chat sessions", func(t *testing.T) { refused(t, versions[1]) })
	exec(t, "DELETE FROM agent_chat_sessions")
	exec(t, `INSERT INTO chats (workspace_id, owner_user_id, agent_id, title, created_at, updated_at)
		SELECT workspace_id, triggered_by_id, agent_id, 'Test chat', now(), now() FROM runs`)
	t.Run("chats", func(t *testing.T) { refused(t, versions[1]) })
	exec(t, "DELETE FROM chats")

	down(versions[1])
	exec(t, "DELETE FROM squads; DELETE FROM squad_members")
	t.Run("squad handoffs", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM squad_handoffs")
	exec(t, `INSERT INTO squad_members (workspace_id, squad_id, member_type, member_id, position, created_at)
		SELECT workspace_id, gen_random_uuid(), 'agent', agent_id, 0, now() FROM runs`)
	t.Run("squad members", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM squad_members")
	exec(t, `INSERT INTO squads (workspace_id, name, mode, leader_agent_id, created_by, created_at, updated_at)
		SELECT workspace_id, 'Test squad', 'direct_handoff', agent_id, triggered_by_id, now(), now() FROM runs`)
	t.Run("squads", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM squads")
	exec(t, `INSERT INTO issues (workspace_id, number, title, status_key, priority, assignee_type, assignee_id,
			creator_type, creator_id, position, created_at, updated_at)
		SELECT workspace_id, 1, 'Squad issue', 'todo', 'none', 'squad', gen_random_uuid(),
			'member', triggered_by_id, 0, now(), now() FROM runs`)
	t.Run("squad issue assignment", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM issues")
	exec(t, `INSERT INTO workflow_steps (workspace_id, workflow_id, status_key, position, handler_type, handler_id)
		SELECT workspace_id, gen_random_uuid(), 'todo', 0, 'squad', gen_random_uuid() FROM runs`)
	t.Run("squad workflow handler", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM workflow_steps")
	exec(t, `INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, author_squad_id, author_is_guest,
			created_at, updated_at)
		SELECT workspace_id, issue_id, 'agent', agent_id, 'Guest comment', gen_random_uuid(), true, now(), now() FROM runs`)
	t.Run("comment squad context", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM comments")
	exec(t, `INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, client_op_id, created_at, updated_at)
		SELECT workspace_id, issue_id, 'member', triggered_by_id, 'Human note', 'comment-op', now(), now() FROM runs`)
	t.Run("comment operation receipt", func(t *testing.T) { refused(t, versions[0]) })
	exec(t, "DELETE FROM comments")
	down(versions[0])
	err = pool.QueryRow(ctx, `
		SELECT r.issue_id = t.issue_id AND r.status = 'running'
		FROM runs r JOIN run_tokens t ON t.workspace_id = r.workspace_id AND t.run_id = r.id
		WHERE t.token_hash = 'legacy'`).Scan(&bound)
	if err != nil || !bound {
		t.Fatalf("legacy run and token survived rollback = %t, %v", bound, err)
	}
}
