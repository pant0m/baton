package service_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	dbpkg "baton/server/pkg/db"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func TestSoftDeleteWorkspace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	svc := service.NewWorkspaceService(pool, q, func() time.Time { return now })
	owner := createWorkspaceUser(t, q, "owner@example.com")
	input := service.CreateWorkspaceInput{Name: "Acme", Slug: "acme"}
	ws, err := svc.Create(ctx, owner, input)
	if err != nil {
		t.Fatal(err)
	}
	admin, member := uuid.New(), uuid.New()
	testutil.AddWorkspaceMember(t, pool, ws.ID, admin, "admin")
	testutil.AddWorkspaceMember(t, pool, ws.ID, member, "member")

	calls := 0
	svc.OnWorkspaceDeleted = func(id uuid.UUID) {
		calls++
		deleted, err := q.IsWorkspaceDeleted(ctx, id)
		if id != ws.ID || err != nil || !deleted {
			t.Errorf("deletion hook before committed tombstone: %s, %v, %v", id, deleted, err)
		}
	}
	for _, tc := range []struct {
		name string
		run  func() error
		want error
	}{
		{"admin", func() error { return svc.Delete(ctx, ws.ID, admin) }, service.ErrForbidden},
		{"member", func() error { return svc.Delete(ctx, ws.ID, member) }, service.ErrForbidden},
		{"outsider", func() error { return svc.Delete(ctx, ws.ID, uuid.New()) }, service.ErrNotMember},
		{"run", func() error {
			runCtx := service.WithRunPrincipal(ctx, service.RunPrincipal{WorkspaceID: ws.ID}, "baton_run_test")
			return svc.Delete(runCtx, ws.ID, owner)
		}, service.ErrRunForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, tc.want) {
				t.Fatalf("Delete() = %v, want %v", err, tc.want)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("rejected deletes called hook %d times", calls)
	}
	if err := svc.Delete(ctx, ws.ID, owner); err != nil || calls != 1 {
		t.Fatalf("owner Delete() = %v, hook calls = %d", err, calls)
	}
	var deletedAt, updatedAt time.Time
	if err := pool.QueryRow(ctx, "SELECT deleted_at, updated_at FROM workspaces WHERE id=$1", ws.ID).Scan(&deletedAt, &updatedAt); err != nil ||
		!deletedAt.Equal(now) || !updatedAt.Equal(now) {
		t.Fatalf("delete timestamps = %v, %v, %v", deletedAt, updatedAt, err)
	}
	if _, _, err := svc.GetForMember(ctx, ws.ID, owner); !errors.Is(err, service.ErrNotMember) {
		t.Fatalf("GetForMember() = %v", err)
	}
	if _, err := svc.GetForRun(ctx, service.RunPrincipal{WorkspaceID: ws.ID}); !errors.Is(err, service.ErrNotMember) {
		t.Fatalf("GetForRun() = %v", err)
	}
	if _, err := q.GetWorkspaceBySlug(ctx, ws.Slug); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetWorkspaceBySlug() = %v", err)
	}
	if list, err := q.ListWorkspacesForUser(ctx, owner); err != nil || len(list) != 0 {
		t.Fatalf("ListWorkspacesForUser() = %v, %v", list, err)
	}
	if err := svc.Delete(ctx, ws.ID, owner); !errors.Is(err, service.ErrWorkspaceNotFound) || calls != 1 {
		t.Fatalf("repeated Delete() = %v, hook calls = %d", err, calls)
	}
	if replacement, err := svc.Create(ctx, owner, input); err != nil || replacement.ID == ws.ID {
		t.Fatalf("create with released slug: %v, %v", replacement.ID, err)
	}
}

func TestPurgeDeletedWorkspace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewDB(t)
	q := db.New(pool)
	svc := service.NewWorkspaceService(pool, q, time.Now)
	owner := createWorkspaceUser(t, q, "purger@example.com")
	create := func(slug string) uuid.UUID {
		t.Helper()
		ws, err := svc.Create(ctx, owner, service.CreateWorkspaceInput{Name: slug, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		return ws.ID
	}
	ws, other := create("acme"), create("other")
	agent, workflow, project, issue, comment, chat, folder, channel := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed %s: %v", sql, err)
		}
	}
	exec("INSERT INTO agents (workspace_id, created_by, id, name, created_at, updated_at) VALUES ($1,$2,$3,'Agent',now(),now())", ws, owner, agent)
	exec("INSERT INTO workflows (workspace_id, id, name, created_at, updated_at) VALUES ($1,$2,'Flow',now(),now())", ws, workflow)
	exec("INSERT INTO project_folders (workspace_id, id, name, position, created_by, created_at, updated_at) VALUES ($1,gen_random_uuid(),'Folder',0,$2,now(),now())", ws, owner)
	exec("INSERT INTO projects (workspace_id, id, creator_id, workflow_id, name, creator_type, created_at, updated_at) VALUES ($1,$2,$3,$4,'Project','member',now(),now())", ws, project, owner, workflow)
	exec("INSERT INTO project_subscribers (workspace_id, project_id, user_id, created_at) VALUES ($1,$2,$3,now())", ws, project, owner)
	exec("INSERT INTO project_activities (workspace_id, project_id, actor_type, actor_id, action, created_at) VALUES ($1,$2,'member',$3,'project_archived',now())", ws, project, owner)
	exec("INSERT INTO issues (workspace_id, creator_id, id, number, title, status_key, priority, creator_type, position, created_at, updated_at) VALUES ($1,$2,$3,1,'Issue','todo','none','member',0,now(),now())", ws, owner, issue)
	exec("INSERT INTO issue_reactions (workspace_id, issue_id, actor_type, actor_id, emoji, created_at) VALUES ($1,$2,'member',$3,'👍',now())", ws, issue, owner)
	exec("INSERT INTO issue_properties (workspace_id, name, kind, options, created_by) VALUES ($1,'Severity','select','[\"High\"]',$2), ($1,'Retired','text','[]',$2)", ws, owner)
	exec("UPDATE issue_properties SET archived_at = now() WHERE workspace_id = $1 AND name = 'Retired'", ws)
	exec("UPDATE issues SET property_values = jsonb_build_object((SELECT id::text FROM issue_properties WHERE workspace_id = $1 AND name = 'Severity'), 'High') WHERE workspace_id = $1 AND id = $2", ws, issue)
	exec("INSERT INTO issue_collab_states (workspace_id, issue_id, revision) VALUES ($1,$2,1)", ws, issue)
	exec("INSERT INTO comments (workspace_id, author_id, issue_id, id, author_type, body, created_at, updated_at) VALUES ($1,$2,$3,$4,'member','Comment',now(),now())", ws, owner, issue, comment)
	exec("INSERT INTO attachments (workspace_id, uploader_id, issue_id, comment_id, id, uploader_type, filename, storage_key, created_at, bound_at) VALUES ($1,$2,$3,$4,gen_random_uuid(),'member','bound.txt','files/bound',now(),now())", ws, owner, issue, comment)
	exec("INSERT INTO attachments (workspace_id, uploader_id, id, uploader_type, filename, storage_key, created_at) VALUES ($1,$2,gen_random_uuid(),'member','upload.txt','files/upload',now()), ($3,$2,gen_random_uuid(),'member','other.txt','files/other',now())", ws, owner, other)
	exec("INSERT INTO attachment_file_deletions (id, workspace_id, storage_key, created_at) VALUES(gen_random_uuid(),$1,'files/previous',now())", ws)
	exec("INSERT INTO chats (workspace_id, owner_user_id, agent_id, id, title, created_at, updated_at) VALUES ($1,$2,$3,$4,'Chat',now(),now())", ws, owner, agent, chat)
	exec("INSERT INTO chat_pinned_agents (workspace_id, user_id, agent_id, position, created_at) VALUES ($1,$2,$3,0,now())", ws, owner, agent)
	exec("INSERT INTO runtime_shared_members (workspace_id, runtime_id, user_id) VALUES ($1,gen_random_uuid(),$2)", ws, owner)
	exec("INSERT INTO doc_folders (workspace_id, created_by_id, id, name, created_by_type, created_at, updated_at) VALUES ($1,$2,$3,'Folder','member',now(),now())", ws, owner, folder)
	exec("INSERT INTO docs (workspace_id, created_by_id, updated_by_id, folder_id, title, created_by_type, updated_by_type, created_at, updated_at) VALUES ($1,$2,$2,$3,'Doc','member','member',now(),now())", ws, owner, folder)
	exec("INSERT INTO labels (workspace_id, name, color) VALUES ($1,'Label','#123456')", ws)
	exec("INSERT INTO squads (workspace_id, created_by, leader_agent_id, name, mode, created_at, updated_at) VALUES ($1,$2,$3,'Squad','leader_dispatch',now(),now())", ws, owner, agent)
	exec("INSERT INTO skills (workspace_id, created_by, name, content, source_kind, created_at, updated_at) VALUES ($1,$2,'Skill','','manual',now(),now())", ws, owner)
	exec(`INSERT INTO skill_revisions (workspace_id, skill_id, revision, source_kind, name, content, content_sha256, created_by_type, created_by_id)
		SELECT workspace_id, id, 1, 'create', name, content, repeat('a', 64), 'member', $2 FROM skills WHERE workspace_id = $1`, ws, owner)
	exec(`INSERT INTO agent_prompt_revisions (workspace_id, agent_id, revision, source_kind, instructions, content_sha256, created_by_type, created_by_id)
		VALUES ($1,$2,1,'baseline','Old notes',repeat('b', 64),'member',$3)`, ws, agent, owner)
	exec("INSERT INTO mcp_servers (workspace_id, created_by, name, normalized_name, transport, created_at, updated_at) VALUES ($1,$2,'MCP','mcp','stdio',now(),now())", ws, owner)
	exec("INSERT INTO plugins (workspace_id, created_by, name) VALUES ($1,$2,'Plugin')", ws, owner)
	exec("INSERT INTO runs (workspace_id, triggered_by_id, agent_id, issue_id, status, trigger_kind, triggered_by_type, created_at, updated_at) VALUES ($1,$2,$3,$4,'queued','assign','member',now(),now())", ws, owner, agent, issue)
	exec(`INSERT INTO run_events (workspace_id, run_id, seq, kind, payload, created_at)
		SELECT r.workspace_id, r.id, seq, 'status', '{}', now()
		FROM runs r CROSS JOIN generate_series(1, 120) seq WHERE r.workspace_id = $1`, ws)
	exec("INSERT INTO wakeups (workspace_id, created_by_id, agent_id, issue_id, created_by_type, prompt, fire_at, created_at, updated_at) VALUES ($1,$2,$3,$4,'member','Wake',now(),now(),now())", ws, owner, agent, issue)
	exec("INSERT INTO autopilots (workspace_id, created_by, name, trigger_kind, enabled, next_run_at) VALUES ($1,$2,'Auto','schedule',true,now())", ws, owner)
	exec("INSERT INTO workspace_invites (workspace_id, invited_by, role, token_hash, token_prefix, expires_at) VALUES ($1,$2,'member','hash','inv',now())", ws, owner)
	exec("INSERT INTO agent_messaging_channels (workspace_id, owner_user_id, agent_id, id, provider) VALUES ($1,$2,$3,$4,'weixin')", ws, owner, agent, channel)
	exec("INSERT INTO im_binding_codes (workspace_id, channel_id, sender_id, token_hash, expires_at) VALUES ($1,$2,'sender','hash',now())", ws, channel)
	exec("INSERT INTO im_sender_bindings (workspace_id, channel_id, sender_id, user_id, created_at) VALUES ($1,$2,'sender',$3,now())", ws, channel, owner)
	exec("INSERT INTO message_issue_drafts (workspace_id, user_id, channel_id, provider, external_thread_key, title, description, created_at, expires_at) VALUES ($1,$2,$3,'weixin','thread','Title','',now(),now())", ws, owner, channel)
	exec("INSERT INTO im_inbound_dedup (workspace_id, channel_id, event_key, created_at) VALUES ($1,$2,'event',now())", ws, channel)

	pullRequest := db.UpsertIssuePullRequestParams{
		WorkspaceID: ws, IssueID: issue, Provider: "github", RepoFullName: "acme/repo",
		Number: 42, Url: "https://github.com/acme/repo/pull/42", State: "open", CiStatus: "unknown",
		LinkSource: "auto", CreatedAt: time.Now(),
	}
	if _, err := q.UpsertIssuePullRequest(ctx, pullRequest); err != nil {
		t.Fatal(err)
	}

	if err := svc.PurgeDeletedWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetWorkspaceByID(ctx, ws); err != nil {
		t.Fatalf("purge touched active workspace: %v", err)
	}
	finishWrite := svc.TrackWorkspaceWrite(ws)
	if err := svc.Delete(ctx, ws, owner); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeDeletedWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}
	if deleted, err := q.IsWorkspaceDeleted(ctx, ws); err != nil || !deleted {
		t.Fatalf("purge raced a workspace write: %v, %v", deleted, err)
	}
	finishWrite()
	if _, err := q.UpsertIssuePullRequest(ctx, pullRequest); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("workspace deletion allowed a stale PR webhook write: %v", err)
	}

	if rows, err := q.ListWakeupCandidates(ctx, time.Now()); err != nil || len(rows) != 0 {
		t.Fatalf("deleted workspace wakeups were eligible: %v, %v", rows, err)
	}
	if rows, err := q.ListDueAutopilots(ctx, pgconv.Timestamptz(time.Now())); err != nil || len(rows) != 0 {
		t.Fatalf("deleted workspace autopilots were eligible: %v, %v", rows, err)
	}

	// Simulate a committed purge step followed by a worker restart.
	if _, err := dbpkg.PurgeWorkspaceBatch(ctx, pool, ws, dbpkg.WorkspacePurgeStep{Table: "issues", OrderBy: "id", Limit: 500}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeDeletedWorkspaces(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.PurgeDeletedWorkspace(ctx, ws); err != nil {
		t.Fatalf("repeat purge: %v", err)
	}

	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name = 'workspace_id'
		  AND table_name <> 'attachment_file_deletions' ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatalf("read workspace schema: %v, %v", tables, err)
	}
	for _, table := range tables {
		var found bool
		stmt := "SELECT EXISTS (SELECT 1 FROM " + pgx.Identifier{"public", table}.Sanitize() + " WHERE workspace_id = $1)"
		if err := pool.QueryRow(ctx, stmt, ws).Scan(&found); err != nil || found {
			t.Errorf("remaining workspace data in %s: %v, %v", table, found, err)
		}
	}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM workspaces WHERE id=$1)", ws).Scan(&exists); err != nil || exists {
		t.Fatalf("workspace tombstone not purged: %v, %v", exists, err)
	}
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM im_inbound_dedup WHERE workspace_id=$1 AND channel_id=$2)", ws, channel).Scan(&exists); err != nil || exists {
		t.Fatalf("workspace messaging dedup not purged: %v, %v", exists, err)
	}
	var keys []string
	if err := pool.QueryRow(ctx, "SELECT array_agg(storage_key ORDER BY storage_key) FROM attachment_file_deletions WHERE workspace_id=$1", ws).Scan(&keys); err != nil ||
		!slices.Equal(keys, []string{"files/bound", "files/previous", "files/upload"}) {
		t.Fatalf("attachment outbox = %v, %v", keys, err)
	}
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM attachments WHERE workspace_id=$1 AND storage_key='files/other')", other).Scan(&exists); err != nil || !exists {
		t.Fatalf("another workspace's upload was purged: %v, %v", exists, err)
	}
}
