package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

// sharingFixture is a workspace where a regular member's daemon registered one machine with two CLIs.
type sharingFixture struct {
	workflowFixture
	q                                       *db.Queries
	runtimes                                *service.RuntimeService
	agents                                  *service.AgentService
	machineOwner, teammate, outsider, admin service.Viewer
	claude, codex                           service.Runtime
	boot                                    uuid.UUID
}

func newSharingFixture(t *testing.T) sharingFixture {
	t.Helper()
	f := sharingFixture{workflowFixture: newWorkflowFixture(t), boot: uuid.New()}
	f.q = db.New(f.pool)
	clock := func() time.Time { return statusNow }
	f.runtimes = service.NewRuntimeService(f.pool, f.q, clock)
	f.agents = service.NewAgentService(f.pool, f.q, clock)
	for _, member := range []struct {
		viewer *service.Viewer
		email  string
		role   string
	}{
		{&f.machineOwner, "machine-owner@example.com", service.RoleMember},
		{&f.teammate, "teammate@example.com", service.RoleMember},
		{&f.outsider, "outsider@example.com", service.RoleMember},
		{&f.admin, "runtime-admin@example.com", service.RoleAdmin},
	} {
		id := createWorkspaceUser(t, f.q, member.email)
		testutil.AddWorkspaceMember(t, f.pool, f.ws, id, member.role)
		*member.viewer = service.Viewer{UserID: id, Role: member.role}
	}
	out := f.register(t, "Laptop")
	f.claude, f.codex = out[0], out[1]
	return f
}

func (f sharingFixture) registration(machineName string, kinds ...string) service.RegisterRuntimesInput {
	if len(kinds) == 0 {
		kinds = []string{"claude", "codex"}
	}
	in := service.RegisterRuntimesInput{
		MachineID: "laptop:sharing", MachineName: machineName, BootID: f.boot, DaemonSecret: "sharing-daemon-secret",
	}
	for _, kind := range kinds {
		in.Runtimes = append(in.Runtimes, service.RegisterRuntimeInput{CLIKind: kind})
	}
	return in
}

// register returns the machine's runtimes in CLI kind order.
func (f sharingFixture) register(t *testing.T, machineName string, kinds ...string) []service.Runtime {
	t.Helper()
	out, err := f.runtimes.Register(t.Context(), f.ws, f.machineOwner.UserID, f.registration(machineName, kinds...))
	if err != nil {
		t.Fatalf("register machine: %v", err)
	}
	slices.SortFunc(out.Runtimes, func(a, b service.Runtime) int { return strings.Compare(a.CLIKind, b.CLIKind) })
	return out.Runtimes
}

func (f sharingFixture) share(t *testing.T, mode string, users ...uuid.UUID) []service.Runtime {
	t.Helper()
	out, err := f.runtimes.UpdateSharing(t.Context(), f.ws, f.claude.ID, f.machineOwner, service.UpdateRuntimeSharingInput{SharingMode: mode, SharedUserIDs: users})
	if err != nil {
		t.Fatalf("share machine %s: %v", mode, err)
	}
	return out
}

// visible lists the fixture machine's runtimes viewer can see.
func (f sharingFixture) visible(t *testing.T, viewer service.Viewer) []service.Runtime {
	t.Helper()
	rows, err := f.runtimes.ListForViewer(t.Context(), f.ws, viewer)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(rows, func(rt service.Runtime) bool { return rt.MachineID != f.claude.MachineID })
}

func (f sharingFixture) sharedRows(t *testing.T, user uuid.UUID) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM runtime_shared_members WHERE workspace_id = $1 AND user_id = $2", f.ws, user).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func expectValidationField(t *testing.T, err error, field string) {
	t.Helper()
	var invalid service.ErrValidation
	if !errors.As(err, &invalid) || invalid.Field != field {
		t.Fatalf("error = %v, want validation on %s", err, field)
	}
}

func TestRuntimeMachineRenameSurvivesRegistration(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	for _, name := range []string{"", "   ", strings.Repeat("名", 81), "Lap\ttop"} {
		_, err := f.runtimes.RenameMachine(ctx, f.ws, f.claude.ID, f.machineOwner, name)
		expectValidationField(t, err, "machine_name")
	}
	if _, err := f.runtimes.RenameMachine(ctx, f.ws, f.claude.ID, f.teammate, "Mine now"); !errors.Is(err, service.ErrRuntimeManageForbidden) {
		t.Fatalf("teammate rename = %v", err)
	}
	if _, err := f.runtimes.RenameMachine(ctx, f.ws, uuid.New(), f.admin, "Missing"); !errors.Is(err, service.ErrRuntimeNotFound) {
		t.Fatalf("rename unknown runtime = %v", err)
	}
	runCtx := service.WithRunPrincipal(ctx, service.RunPrincipal{WorkspaceID: f.ws}, "baton_run_test")
	if _, err := f.runtimes.RenameMachine(runCtx, f.ws, f.claude.ID, f.machineOwner, "From a run"); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("run token rename = %v", err)
	}

	renamed, err := f.runtimes.RenameMachine(ctx, f.ws, f.codex.ID, f.machineOwner, "  Work laptop ")
	if err != nil || len(renamed) != 2 {
		t.Fatalf("owner rename = %+v, %v", renamed, err)
	}
	for _, rt := range renamed {
		if rt.MachineName != "Work laptop" || rt.ReportedMachineName != "Laptop" {
			t.Fatalf("renamed runtime = %+v", rt)
		}
	}
	if _, err := f.runtimes.RenameMachine(ctx, f.ws, f.claude.ID, f.admin, "Team laptop"); err != nil {
		t.Fatalf("admin rename = %v", err)
	}

	// The daemon restarts with its own name and a CLI installed meanwhile.
	in := f.registration("laptop.local", "claude", "codex", "pi")
	in.BootID = uuid.New()
	generation := f.claude.Generation
	in.ExpectedGeneration = &generation
	out, err := f.runtimes.Register(ctx, f.ws, f.machineOwner.UserID, in)
	if err != nil || len(out.Runtimes) != 3 {
		t.Fatalf("re-register = %+v, %v", out, err)
	}
	for _, rt := range out.Runtimes {
		if rt.MachineName != "Team laptop" || rt.ReportedMachineName != "laptop.local" {
			t.Fatalf("registered runtime lost the machine name: %+v", rt)
		}
	}
	for _, rt := range f.visible(t, f.outsider) {
		if rt.MachineName != "Team laptop" {
			t.Fatalf("listed runtime = %+v", rt)
		}
	}
}

func TestRuntimeSharingControlsWhoSeesTheMachine(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	for _, viewer := range []service.Viewer{f.machineOwner, f.teammate, f.outsider, f.admin, {}} {
		rows := f.visible(t, viewer)
		if len(rows) != 2 || rows[0].SharingMode != service.RuntimeSharingWorkspace || len(rows[0].SharedUserIDs) != 0 {
			t.Fatalf("default sharing for %+v = %+v", viewer, rows)
		}
	}

	if _, err := f.runtimes.UpdateSharing(ctx, f.ws, f.claude.ID, f.teammate, service.UpdateRuntimeSharingInput{SharingMode: service.RuntimeSharingPrivate}); !errors.Is(err, service.ErrRuntimeManageForbidden) {
		t.Fatalf("teammate sharing change = %v", err)
	}
	otherWorkspaceUser := createWorkspaceUser(t, f.q, "elsewhere@example.com")
	for _, tc := range []struct {
		in    service.UpdateRuntimeSharingInput
		field string
	}{
		{service.UpdateRuntimeSharingInput{SharingMode: "everyone"}, "sharing_mode"},
		{service.UpdateRuntimeSharingInput{SharingMode: service.RuntimeSharingPrivate, SharedUserIDs: []uuid.UUID{f.teammate.UserID}}, "shared_user_ids"},
		{service.UpdateRuntimeSharingInput{SharingMode: service.RuntimeSharingMembers, SharedUserIDs: []uuid.UUID{otherWorkspaceUser}}, "shared_user_ids"},
		{service.UpdateRuntimeSharingInput{SharingMode: service.RuntimeSharingMembers, SharedUserIDs: []uuid.UUID{uuid.Nil}}, "shared_user_ids"},
	} {
		_, err := f.runtimes.UpdateSharing(ctx, f.ws, f.claude.ID, f.machineOwner, tc.in)
		expectValidationField(t, err, tc.field)
	}

	// The owner's own ID and repeats are dropped; the list applies to every runtime on the machine.
	shared := f.share(t, service.RuntimeSharingMembers, f.teammate.UserID, f.machineOwner.UserID, f.teammate.UserID)
	if len(shared) != 2 {
		t.Fatalf("shared runtimes = %+v", shared)
	}
	for _, rt := range shared {
		if rt.SharingMode != service.RuntimeSharingMembers || !slices.Equal(rt.SharedUserIDs, []uuid.UUID{f.teammate.UserID}) {
			t.Fatalf("shared runtime = %+v", rt)
		}
	}
	for _, manager := range []service.Viewer{f.machineOwner, f.admin} {
		rows := f.visible(t, manager)
		if len(rows) != 2 || !slices.Equal(rows[1].SharedUserIDs, []uuid.UUID{f.teammate.UserID}) {
			t.Fatalf("manager %+v sees %+v", manager, rows)
		}
	}
	if rows := f.visible(t, f.teammate); len(rows) != 2 || rows[0].SharingMode != service.RuntimeSharingMembers || len(rows[0].SharedUserIDs) != 0 {
		t.Fatalf("listed member sees %+v", rows)
	}
	if rows := f.visible(t, f.outsider); len(rows) != 0 {
		t.Fatalf("unlisted member sees %+v", rows)
	}

	// A CLI installed later joins with the machine's sharing.
	added := f.register(t, "Laptop", "claude", "codex", "pi")
	if pi := added[2]; pi.CLIKind != "pi" || pi.SharingMode != service.RuntimeSharingMembers {
		t.Fatalf("new CLI sharing = %+v", pi)
	}
	if got := f.sharedRows(t, f.teammate.UserID); got != 3 {
		t.Fatalf("teammate share rows = %d, want 3", got)
	}

	if _, err := f.runtimes.UpdateSharing(ctx, f.ws, f.codex.ID, f.admin, service.UpdateRuntimeSharingInput{SharingMode: service.RuntimeSharingPrivate}); err != nil {
		t.Fatalf("admin makes machine private: %v", err)
	}
	if got := f.sharedRows(t, f.teammate.UserID); got != 0 {
		t.Fatalf("private machine kept %d share rows", got)
	}
	if rows := f.visible(t, f.teammate); len(rows) != 0 {
		t.Fatalf("private machine visible to teammate: %+v", rows)
	}
	if rows := f.visible(t, f.machineOwner); len(rows) != 3 || rows[0].SharingMode != service.RuntimeSharingPrivate {
		t.Fatalf("owner sees %+v", rows)
	}
	if rows := f.visible(t, service.Viewer{}); len(rows) != 0 {
		t.Fatalf("anonymous viewer sees a private machine: %+v", rows)
	}
	f.share(t, service.RuntimeSharingWorkspace)
	if rows := f.visible(t, f.outsider); len(rows) != 3 {
		t.Fatalf("workspace machine hidden: %+v", rows)
	}
}

func TestRuntimeSharingGuardsAgentBinding(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	f.share(t, service.RuntimeSharingPrivate)
	teammateCtx := service.WithViewer(ctx, f.teammate.UserID, f.teammate.Role)
	ref := func(id uuid.UUID) *pgtype.UUID { value := pgconv.UUID(id); return &value }

	if _, err := f.agents.Create(teammateCtx, f.ws, f.teammate.UserID, service.AgentInput{Name: new("Teammate agent"), RuntimeID: ref(f.claude.ID)}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Fatalf("bind private runtime = %v", err)
	}
	fallback := []service.FallbackRoute{{RuntimeID: f.codex.ID, OnErrors: []string{"runtime_offline"}}}
	if _, err := f.agents.Create(teammateCtx, f.ws, f.teammate.UserID, service.AgentInput{Name: new("Fallback agent"), FallbackRoutes: &fallback}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Fatalf("fallback to private runtime = %v", err)
	}
	for _, viewer := range []service.Viewer{f.machineOwner, f.admin} {
		viewerCtx := service.WithViewer(ctx, viewer.UserID, viewer.Role)
		if _, err := f.agents.Create(viewerCtx, f.ws, viewer.UserID, service.AgentInput{Name: new("Bound by " + viewer.Role + viewer.UserID.String()[:4]), RuntimeID: ref(f.claude.ID)}); err != nil {
			t.Fatalf("%s binds private runtime: %v", viewer.Role, err)
		}
	}

	adminCtx := service.WithViewer(ctx, f.admin.UserID, f.admin.Role)
	agent, err := f.agents.Create(adminCtx, f.ws, f.admin.UserID, service.AgentInput{Name: new("Shared reviewer"), RuntimeID: ref(f.claude.ID), FallbackRoutes: &fallback})
	if err != nil {
		t.Fatal(err)
	}
	// Bindings made earlier stay editable by anyone who could edit the agent.
	if _, err := f.agents.Update(teammateCtx, f.ws, agent.ID, service.AgentInput{Description: new("Edited"), RuntimeID: ref(f.claude.ID), FallbackRoutes: &fallback}); err != nil {
		t.Fatalf("edit agent on a private machine: %v", err)
	}
	swapped := []service.FallbackRoute{{RuntimeID: f.claude.ID, Model: "other", OnErrors: []string{"runtime_offline"}}}
	other, err := f.agents.Create(adminCtx, f.ws, f.admin.UserID, service.AgentInput{Name: new("Unbound reviewer")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Update(teammateCtx, f.ws, other.ID, service.AgentInput{RuntimeID: ref(f.codex.ID)}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Fatalf("rebind to private runtime = %v", err)
	}
	if _, err := f.agents.Update(teammateCtx, f.ws, other.ID, service.AgentInput{FallbackRoutes: &swapped}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Fatalf("add private fallback = %v", err)
	}

	f.share(t, service.RuntimeSharingMembers, f.teammate.UserID)
	if _, err := f.agents.Update(teammateCtx, f.ws, other.ID, service.AgentInput{RuntimeID: ref(f.codex.ID)}); err != nil {
		t.Fatalf("listed member binds machine: %v", err)
	}
	outsiderCtx := service.WithViewer(ctx, f.outsider.UserID, f.outsider.Role)
	if _, err := f.agents.Create(outsiderCtx, f.ws, f.outsider.UserID, service.AgentInput{Name: new("Outsider agent"), RuntimeID: ref(f.codex.ID)}); !errors.Is(err, service.ErrRuntimeNotShared) {
		t.Fatalf("unlisted member binds machine = %v", err)
	}
}

func TestWorkloadKeepsHealthWhenBoundRuntimeIsUnshared(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	agent, err := f.agents.Create(ctx, f.ws, f.machineOwner.UserID, service.AgentInput{
		Name: new("Dispatch"), RuntimeID: new(pgconv.UUID(f.claude.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(viewer service.Viewer, online, visible bool) {
		t.Helper()
		rows, err := f.agents.Workload(ctx, f.ws, viewer.UserID)
		i := slices.IndexFunc(rows, func(row db.ListAgentWorkloadRow) bool { return row.AgentID == agent.ID })
		if err != nil || i < 0 {
			t.Fatalf("workload missing for %s: %v", viewer.UserID, err)
		}
		row := rows[i]
		if row.Online != online || (row.MachineName != "") != visible || (row.CliKind != "") != visible {
			t.Errorf("workload for %s: online=%t machine=%q cli=%q, want online=%t visible=%t",
				viewer.UserID, row.Online, row.MachineName, row.CliKind, online, visible)
		}
	}
	f.share(t, service.RuntimeSharingPrivate)
	check(f.teammate, true, false)
	check(f.machineOwner, true, true)
	check(f.admin, true, true)
	f.share(t, service.RuntimeSharingMembers, f.teammate.UserID)
	check(f.teammate, true, true)
	check(f.outsider, true, false)
	if _, err := f.pool.Exec(ctx, "UPDATE runtimes SET last_heartbeat_at = $3 WHERE workspace_id = $1 AND id = $2",
		f.ws, f.claude.ID, statusNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	check(f.outsider, false, false)
}

// refusingHub answers every RPC with an empty object and counts the calls that reached it.
type refusingHub struct{ calls int }

func (h *refusingHub) IsConnected(protocol.RuntimeTarget) bool { return true }

func (h *refusingHub) CallRPC(context.Context, protocol.RuntimeTarget, string, json.RawMessage, time.Duration) (protocol.RPCResponsePayload, error) {
	h.calls++
	return protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{}`)}, nil
}

func TestRuntimeSharingGuardsDaemonRPCs(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	hub := &refusingHub{}
	rpc := service.NewDaemonRPCService(f.q, hub, nil, func() time.Time { return statusNow })
	f.share(t, service.RuntimeSharingPrivate)
	calls := map[string]func(context.Context) error{
		"browse dirs": func(ctx context.Context) error {
			_, err := rpc.BrowseDirs(ctx, f.ws, f.claude.ID, protocol.BrowseDirsRequest{})
			return err
		},
		"providers": func(ctx context.Context) error {
			_, err := rpc.RuntimeProviders(ctx, f.ws, f.claude.ID, false)
			return err
		},
		"local skills": func(ctx context.Context) error {
			_, err := rpc.LocalSkills(ctx, f.ws, f.claude.ID)
			return err
		},
		"import skill": func(ctx context.Context) error {
			_, err := rpc.ImportRuntimeSkill(ctx, f.ws, f.teammate.UserID, f.claude.ID, "candidate", "abort")
			return err
		},
		"generate agent": func(ctx context.Context) error {
			_, err := rpc.GenerateAgent(ctx, f.ws, f.claude.ID, service.GenerateAgentInput{Prompt: "A release reviewer"})
			return err
		},
	}
	teammateCtx := service.WithViewer(t.Context(), f.teammate.UserID, f.teammate.Role)
	for name, call := range calls {
		for label, ctx := range map[string]context.Context{"teammate": teammateCtx, "no viewer": t.Context()} {
			if err := call(ctx); !errors.Is(err, service.ErrRuntimeNotShared) {
				t.Fatalf("%s by %s = %v", name, label, err)
			}
		}
	}
	if hub.calls != 0 {
		t.Fatalf("refused RPCs reached the daemon %d times", hub.calls)
	}
	for _, viewer := range []service.Viewer{f.machineOwner, f.admin} {
		ctx := service.WithViewer(t.Context(), viewer.UserID, viewer.Role)
		if err := calls["browse dirs"](ctx); err != nil {
			t.Fatalf("%s browses own machine: %v", viewer.Role, err)
		}
	}
	f.share(t, service.RuntimeSharingMembers, f.teammate.UserID)
	if err := calls["providers"](teammateCtx); err != nil {
		t.Fatalf("listed member reads providers: %v", err)
	}
	if hub.calls != 3 {
		t.Fatalf("allowed RPCs reached the daemon %d times, want 3", hub.calls)
	}
}

func TestRuntimeSharesEndWithMembershipAndRuntime(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	f.share(t, service.RuntimeSharingMembers, f.teammate.UserID, f.outsider.UserID)
	workspaces := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err := workspaces.RemoveMember(ctx, f.ws, f.owner, f.teammate.UserID); err != nil {
		t.Fatal(err)
	}
	if teammate, outsider := f.sharedRows(t, f.teammate.UserID), f.sharedRows(t, f.outsider.UserID); teammate != 0 || outsider != 2 {
		t.Fatalf("share rows after removal: teammate %d, outsider %d", teammate, outsider)
	}

	later := service.NewRuntimeService(f.pool, f.q, func() time.Time { return statusNow.Add(time.Hour) })
	if _, err := later.Delete(ctx, f.ws, f.codex.ID); err != nil {
		t.Fatal(err)
	}
	var remaining []uuid.UUID
	if err := f.pool.QueryRow(ctx, "SELECT coalesce(array_agg(runtime_id), '{}') FROM runtime_shared_members WHERE workspace_id = $1", f.ws).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(remaining, []uuid.UUID{f.claude.ID}) {
		t.Fatalf("shares after deleting a runtime = %v", remaining)
	}
}

func TestChiefOfStaffSkipsMachinesNotSharedWithTheWorkspace(t *testing.T) {
	t.Parallel()
	f := newSharingFixture(t)
	ctx := t.Context()
	unbind := func() {
		t.Helper()
		if _, err := f.pool.Exec(ctx, "UPDATE agents SET runtime_id = NULL WHERE workspace_id = $1 AND is_chief_of_staff", f.ws); err != nil {
			t.Fatal(err)
		}
	}
	chiefRuntime := func() *uuid.UUID {
		t.Helper()
		chief, err := f.q.GetWorkspaceChiefOfStaff(ctx, f.ws)
		if err != nil {
			t.Fatal(err)
		}
		return pgconv.PtrUUID(chief.RuntimeID)
	}
	if chiefRuntime() == nil {
		t.Fatal("first registration left the Chief of Staff unbound")
	}
	unbind()
	f.share(t, service.RuntimeSharingMembers, f.teammate.UserID)
	f.register(t, "Laptop")
	if got := chiefRuntime(); got != nil {
		t.Fatalf("Chief of Staff bound to a machine shared with some members: %v", got)
	}
	f.share(t, service.RuntimeSharingWorkspace)
	f.register(t, "Laptop")
	if chiefRuntime() == nil {
		t.Fatal("Chief of Staff stayed unbound on a workspace machine")
	}
}
