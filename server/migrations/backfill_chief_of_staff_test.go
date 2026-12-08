package migrations_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/migrations"
	"baton/server/internal/service"
	"baton/server/internal/testutil"
)

type backfilledChief struct {
	ID, CreatedBy                 uuid.UUID
	Name, Description, Visibility string
	RuntimeID                     pgtype.UUID
	ArchivedAt                    pgtype.Timestamptz
}

func TestBackfillChiefOfStaff(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	if _, err := migrations.Up(ctx, pool, migrationsThrough(t, 77)); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	workspace := func() uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO workspaces (id, name, slug, issue_prefix) VALUES ($1, 'Legacy', $2, 'LEG')`, id, id.String())
		return id
	}
	member := func(ws uuid.UUID, role string, day int) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO members (workspace_id, user_id, role, created_at) VALUES ($1,$2,$3, date '2020-01-01' + $4::int)`, ws, id, role, day)
		return id
	}
	agent := func(ws, creator uuid.UUID, name string, chief, archived bool) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO agents (id, workspace_id, name, created_by, is_chief_of_staff, archived_at, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,CASE WHEN $6 THEN now() END,now(),now())`, id, ws, name, creator, chief, archived)
		return id
	}
	legacy, active, archived, collision, bothTaken, empty := workspace(), workspace(), workspace(), workspace(), workspace(), workspace()
	member(legacy, "member", 0)
	owner := member(legacy, "owner", 1)
	member(legacy, "owner", 2)
	firstRuntime := uuid.New()
	for day, id := range []uuid.UUID{firstRuntime, uuid.New()} {
		exec(`INSERT INTO runtimes (id,workspace_id,owner_user_id,machine_id,machine_name,cli_kind,daemon_secret_hash,boot_id,last_heartbeat_at,created_at,updated_at)
			VALUES ($1,$2,$3,$4,'machine','test','hash',$1,now(),date '2020-01-01' + $5::int,now())`, id, legacy, owner, id.String(), day)
	}
	activeID := agent(active, member(active, "admin", 0), "Custom", true, false)
	archivedID := agent(archived, member(archived, "owner", 0), "Archived", true, true)
	firstMember := member(collision, "member", 0)
	member(collision, "admin", 1)
	agent(collision, firstMember, "接力官", false, false)
	other := member(bothTaken, "member", 0)
	agent(bothTaken, other, "接力官", false, false)
	agent(bothTaken, other, "接力官（默认）", false, false)

	through := migrationsThrough(t, 78)
	// Generated queries also select agent columns that later migrations add.
	chiefOf := func(ws uuid.UUID) (backfilledChief, error) {
		var row backfilledChief
		err := pool.QueryRow(ctx, `SELECT id, created_by, name, description, visibility, runtime_id, archived_at FROM agents
			WHERE workspace_id = $1 AND is_chief_of_staff LIMIT 1`, ws).
			Scan(&row.ID, &row.CreatedBy, &row.Name, &row.Description, &row.Visibility, &row.RuntimeID, &row.ArchivedAt)
		return row, err
	}
	var created uuid.UUID
	for pass := range 2 {
		if _, err := migrations.Up(ctx, pool, through); err != nil {
			t.Fatal(err)
		}
		row, err := chiefOf(legacy)
		if err != nil || row.Name != service.ChiefOfStaffDefaultName || row.Description != service.ChiefOfStaffDefaultDescription ||
			row.Visibility != "workspace" || row.CreatedBy != owner || !row.RuntimeID.Valid || row.RuntimeID.Bytes != firstRuntime ||
			row.ArchivedAt.Valid || (pass == 1 && row.ID != created) {
			t.Fatalf("legacy chief = %+v, %v", row, err)
		}
		created = row.ID
		for _, tc := range []struct {
			ws, id   uuid.UUID
			archived bool
		}{{active, activeID, false}, {archived, archivedID, true}} {
			row, err := chiefOf(tc.ws)
			if err != nil || row.ID != tc.id || row.ArchivedAt.Valid != tc.archived {
				t.Fatalf("existing chief = %+v, %v", row, err)
			}
		}
		row, err = chiefOf(collision)
		if err != nil || row.Name != "接力官（默认）" || row.CreatedBy != firstMember || row.RuntimeID.Valid {
			t.Fatalf("chief with name collision = %+v, %v", row, err)
		}
		if row, err := chiefOf(bothTaken); err != nil || row.Name != "接力官（默认2）" {
			t.Fatalf("chief with both names taken = %+v, %v", row, err)
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM agents WHERE workspace_id=$1`, empty).Scan(&count); err != nil || count != 0 {
			t.Fatalf("memberless workspace has %d agents, err=%v", count, err)
		}
		if pass == 0 {
			if _, err := migrations.Down(ctx, pool, through, 1); err != nil {
				t.Fatal(err)
			}
		}
	}
}
