package migrations_test

import (
	"baton/server/internal/migrations"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
	db "baton/server/pkg/db/generated"
	"github.com/google/uuid"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestV120DocumentHistoryUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	// Migrations 001–057 are byte-identical to the v1.2.0 tag and checksum guarded.
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 57)); err != nil {
		t.Fatal(err)
	}
	ws, id, owner := uuid.New(), uuid.New(), uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO docs(id,workspace_id,title,content,revision,created_by_type,created_by_id,updated_by_type,updated_by_id,created_at,updated_at)
 VALUES($1,$2,'old','3',3,'member',$3,'member',$3,now(),now())`, id, ws, owner)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO doc_revisions(doc_id,workspace_id,revision,title,content,author_type,author_id,created_at)
 SELECT $1,$2,n,'old',n::text,'member',$3,now()-interval '2 days' FROM generate_series(1,3) n`, id, ws, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Up(ctx, pool, schema.FS); err != nil {
		t.Fatal(err)
	}
	if err = service.BackfillDocHistory(ctx, pool); err != nil {
		t.Fatal(err)
	}
	q := db.New(pool)
	if err = q.PruneDocIntermediateRevisions(ctx, db.PruneDocIntermediateRevisionsParams{WorkspaceID: ws, Cutoff: time.Now().Add(-24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	docs := service.NewDocService(pool, q, nil, nil, time.Now)
	history, err := docs.ListRevisions(ctx, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	var revisions []int32
	for _, r := range history {
		revisions = append(revisions, r.Revision)
	}
	if !slices.Equal(revisions, []int32{3, 2, 1}) {
		t.Errorf("history after upgrade: %v", revisions)
	}
	restored, err := docs.Rollback(ctx, ws, id, service.Actor{Type: "member", ID: owner}, service.RollbackDocInput{ExpectedRevision: 3, TargetRevision: 2})
	if err != nil || restored.Content != "2" {
		t.Fatalf("restore revision 2: %v", err)
	}
}

func TestDiscussionCarrierDowngrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through := migrationsThrough(t, 59)
	if _, err := migrations.Up(ctx, pool, through); err != nil {
		t.Fatal(err)
	}
	ws, carrier, ordinary, owner, agent := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO chats(id,workspace_id,owner_user_id,agent_id,title,doc_id,created_at,updated_at)
 VALUES($1,$3,$4,$5,'carrier',gen_random_uuid(),now(),now()),($2,$3,$4,$5,'ordinary',NULL,now(),now())`, carrier, ordinary, ws, owner, agent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Down(ctx, pool, through, 1); err != nil {
		t.Fatal(err)
	}
	var keptCarrier, keptOrdinary bool
	if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM chats WHERE id=$1),EXISTS(SELECT FROM chats WHERE id=$2)", carrier, ordinary).Scan(&keptCarrier, &keptOrdinary); err != nil {
		t.Fatal(err)
	}
	if keptCarrier || !keptOrdinary {
		t.Fatalf("downgrade retained carrier=%v ordinary=%v", keptCarrier, keptOrdinary)
	}
}

func TestDocUpgradeLockBounds(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"058_doc_history.up.sql", "059_doc_discussions.up.sql", "060_doc_reply_notices.up.sql", "061_doc_revision_pins.up.sql", "062_doc_attachment_references.up.sql", "063_doc_collab.up.sql"} {
		data, err := schema.FS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sql := strings.ToLower(string(data))
		if strings.Contains(sql, "alter table chats") && strings.Contains(sql, "update doc_comments") {
			t.Error("chat schema lock spans backfill")
		}
		if !strings.Contains(sql, "set local statement_timeout") {
			t.Errorf("%s migration has no time bound", file)
		}
	}
}
