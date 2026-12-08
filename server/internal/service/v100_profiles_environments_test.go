package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

type fakeEnvRPCHub struct {
	connected bool
	handler   func(method string, params json.RawMessage) protocol.RPCResponsePayload
}

func (h *fakeEnvRPCHub) IsConnected(protocol.RuntimeTarget) bool {
	return h.connected
}

func (h *fakeEnvRPCHub) CallRPC(_ context.Context, _ protocol.RuntimeTarget, method string, params json.RawMessage, _ time.Duration) (protocol.RPCResponsePayload, error) {
	if !h.connected {
		return protocol.RPCResponsePayload{}, protocol.ErrRuntimeOffline
	}
	return h.handler(method, params), nil
}

func TestV100RuntimeProfilesSecurityImmutabilityAndDaemonResolve(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	now := statusNow
	profiles := service.NewRuntimeProfileService(f.pool, f.q, func() time.Time { return now })
	profiles.Runs = f.runs
	publisher := &testutil.RecordingPublisher{}
	profiles.SetPublisher(publisher)

	member := createWorkspaceUser(t, f.q, "v100-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
	admin := createWorkspaceUser(t, f.q, "v100-admin@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, admin, service.RoleAdmin)

	kinds := agent.EngineKinds()
	if len(kinds) < 2 {
		t.Fatalf("expected at least 2 engine kinds, got %v", kinds)
	}
	familyA, familyB := kinds[0], kinds[1]

	daemonSecret := "v100-daemon-secret-0123456789abcdef"
	runtimesSvc := service.NewRuntimeService(f.pool, f.q, func() time.Time { return now })
	regOut, err := runtimesSvc.Register(ctx, f.ws, f.owner, service.RegisterRuntimesInput{
		MachineID:    "devbox:01",
		MachineName:  "DevBox",
		BootID:       uuid.New(),
		DaemonSecret: daemonSecret,
		Runtimes:     []service.RegisterRuntimeInput{{CLIKind: familyA, CLIVersion: "1.0"}},
	})
	if err != nil || len(regOut.Runtimes) != 1 {
		t.Fatalf("register base runtime: %+v, %v", regOut, err)
	}

	secretVal := "sk-super-secret-profile-token-999"
	endpointVal := "https://gateway.internal/v1"
	validIn := service.CreateRuntimeProfileInput{
		MachineID:      "devbox:01",
		Name:           "Corp Gateway",
		Slug:           "corp_gw",
		ProtocolFamily: familyA,
		CommandPath:    "/usr/local/bin/corp-wrapper",
		FixedArgs:      []string{"--profile", "enterprise"},
		EnvOverrides: map[string]*string{
			"CORP_API_KEY":  &secretVal,
			"CORP_BASE_URL": &endpointVal,
		},
		Description: "Internal gateway wrapper",
	}

	// Regular member cannot create.
	if _, err := profiles.Create(ctx, f.ws, member, validIn); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("member create = %v, want ErrForbidden", err)
	}

	// Unknown protocol family rejected.
	badFamily := validIn
	badFamily.ProtocolFamily = "nonexistent_engine_xyz"
	requireV090Validation(t, func() error { _, e := profiles.Create(ctx, f.ws, f.owner, badFamily); return e }(), "protocol_family")

	// Dangerous env_overrides keys rejected case-insensitively.
	for _, badKey := range []string{"PATH", "path", "LD_PRELOAD", "ld_library_path", "DYLD_INSERT_LIBRARIES", "BATON_RUN_TOKEN", "baton_secret"} {
		badEnv := validIn
		badEnv.EnvOverrides = map[string]*string{badKey: &secretVal}
		requireV090Validation(t, func() error { _, e := profiles.Create(ctx, f.ws, f.owner, badEnv); return e }(), "env_overrides")
	}

	// Dangerous command_path rejected.
	for _, badCmd := range []string{"", "   ", "/bin/foo\nbar", "/bin/foo\x00bar"} {
		badIn := validIn
		badIn.CommandPath = badCmd
		requireV090Validation(t, func() error { _, e := profiles.Create(ctx, f.ws, f.owner, badIn); return e }(), "command_path")
	}

	// Admin can create; response exposes sorted env_keys and never leaks secret values.
	created, err := profiles.Create(ctx, f.ws, admin, validIn)
	if err != nil {
		t.Fatalf("admin create profile: %v", err)
	}
	if created.RuntimeKey != "prof_corp_gw" || created.Slug != "corp_gw" || !created.Enabled {
		t.Fatalf("unexpected created profile: %+v", created)
	}
	if !slices.Equal(created.EnvKeys, []string{"CORP_API_KEY", "CORP_BASE_URL"}) {
		t.Fatalf("env_keys = %v, want sorted keys", created.EnvKeys)
	}
	rawJSON, _ := json.Marshal(created)
	if bytesContainsString(rawJSON, secretVal) {
		t.Fatalf("member-facing RuntimeProfile leaked secret value: %s", rawJSON)
	}

	// Duplicate slug rejected with ErrRuntimeProfileSlugConflict.
	if _, err := profiles.Create(ctx, f.ws, f.owner, validIn); !errors.Is(err, service.ErrRuntimeProfileSlugConflict) {
		t.Fatalf("duplicate slug = %v, want ErrRuntimeProfileSlugConflict", err)
	}

	// Second profile on another machine to verify machine scoping.
	otherProfile, err := profiles.Create(ctx, f.ws, f.owner, service.CreateRuntimeProfileInput{
		MachineID:      "otherbox:02",
		Name:           "Other Box Profile",
		Slug:           "other_box",
		ProtocolFamily: familyB,
		CommandPath:    "/opt/other/cli",
	})
	if err != nil {
		t.Fatalf("create second profile: %v", err)
	}

	// Regular member can List and Get.
	listed, err := profiles.List(ctx, f.ws)
	if err != nil || len(listed) != 2 {
		t.Fatalf("member list = %+v, %v", listed, err)
	}

	// Slug and protocol_family are immutable on Update; member cannot Update.
	if _, err := profiles.Update(ctx, f.ws, member, created.ID, service.UpdateRuntimeProfileInput{Name: new("Nope")}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("member update = %v, want ErrForbidden", err)
	}
	requireV090Validation(t, func() error {
		_, e := profiles.Update(ctx, f.ws, f.owner, created.ID, service.UpdateRuntimeProfileInput{Slug: new("renamed_slug")})
		return e
	}(), "slug")
	requireV090Validation(t, func() error {
		_, e := profiles.Update(ctx, f.ws, f.owner, created.ID, service.UpdateRuntimeProfileInput{ProtocolFamily: &familyB})
		return e
	}(), "protocol_family")

	// Update env_overrides merges and nil deletes key while preserving untouched secret.
	updated, err := profiles.Update(ctx, f.ws, f.owner, created.ID, service.UpdateRuntimeProfileInput{
		Name:         new("Corp Gateway v2"),
		EnvOverrides: map[string]*string{"CORP_BASE_URL": nil},
	})
	if err != nil || updated.Name != "Corp Gateway v2" || !slices.Equal(updated.EnvKeys, []string{"CORP_API_KEY"}) {
		t.Fatalf("update profile = %+v, %v", updated, err)
	}

	// ResolveForDaemon verifies daemon_secret in constant time and scopes strictly to machine_id.
	if _, err := profiles.ResolveForDaemon(ctx, f.ws, f.owner, service.RoleOwner, protocol.ResolveDaemonRuntimeProfilesRequest{
		MachineID:    "devbox:01",
		DaemonSecret: "wrong-daemon-secret-0123456789abcdef",
	}); !errors.Is(err, service.ErrRuntimeForbidden) {
		t.Fatalf("wrong daemon secret = %v, want ErrRuntimeForbidden", err)
	}
	if _, err := profiles.ResolveForDaemon(ctx, f.ws, member, service.RoleMember, protocol.ResolveDaemonRuntimeProfilesRequest{
		MachineID:    "devbox:01",
		DaemonSecret: daemonSecret,
	}); !errors.Is(err, service.ErrRuntimeForbidden) {
		t.Fatalf("wrong machine owner = %v, want ErrRuntimeForbidden", err)
	}
	resolved, err := profiles.ResolveForDaemon(ctx, f.ws, f.owner, service.RoleOwner, protocol.ResolveDaemonRuntimeProfilesRequest{
		MachineID:    "devbox:01",
		DaemonSecret: daemonSecret,
	})
	if err != nil || len(resolved) != 1 || resolved[0].ID != created.ID || resolved[0].RuntimeKey != "prof_corp_gw" ||
		resolved[0].EnvOverrides["CORP_API_KEY"] != secretVal || len(resolved[0].EnvOverrides) != 1 {
		t.Fatalf("resolved daemon profiles = %+v, %v", resolved, err)
	}
	if resolved[0].ID == otherProfile.ID {
		t.Fatal("leaked profile from another machine")
	}

	// Register prof_corp_gw runtime on devbox:01, bind an agent, create an active run -> Delete must return ErrRuntimeInUse.
	boot2 := regOut.Runtimes[0].BootID
	regProfOut, err := runtimesSvc.Register(ctx, f.ws, f.owner, service.RegisterRuntimesInput{
		MachineID:    "devbox:01",
		MachineName:  "DevBox",
		BootID:       boot2,
		DaemonSecret: daemonSecret,
		Runtimes: []service.RegisterRuntimeInput{
			{CLIKind: familyA, CLIVersion: "1.0"},
			{CLIKind: "prof_corp_gw", CLIVersion: "1.0"},
		},
	})
	if err != nil || len(regProfOut.Runtimes) != 2 {
		t.Fatalf("register profile runtime = %+v, %v", regProfOut, err)
	}
	var profRuntimeID uuid.UUID
	for _, rt := range regProfOut.Runtimes {
		if rt.CLIKind == "prof_corp_gw" {
			profRuntimeID = rt.ID
		}
	}
	issue := f.createRunIssue(t, "todo")
	activeRunID := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws,
		IssueID:     issue.ID,
		AgentID:     f.agent,
		RuntimeID:   profRuntimeID,
		Status:      "running",
		CreatedAt:   now,
	})
	if err := profiles.Delete(ctx, f.ws, f.owner, created.ID); !errors.Is(err, service.ErrRuntimeInUse) {
		t.Fatalf("delete profile with active run = %v, want ErrRuntimeInUse", err)
	}

	// Complete run and advance clock past online window -> Delete removes offline prof_corp_gw runtime and profile.
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET status = 'completed' WHERE id = $1", activeRunID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := profiles.Delete(ctx, f.ws, member, created.ID); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("member delete = %v, want ErrForbidden", err)
	}
	if err := profiles.Delete(ctx, f.ws, f.owner, created.ID); err != nil {
		t.Fatalf("owner delete idle profile = %v", err)
	}
	if _, err := f.q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: f.ws, ID: profRuntimeID}); err == nil {
		t.Fatal("expected offline profile runtime row to be deleted")
	}
	var sawProfileEvent bool
	for _, ev := range publisher.Drain() {
		if ev.Type == service.EventRuntimeProfileChanged {
			sawProfileEvent = true
		}
	}
	if !sawProfileEvent {
		t.Fatal("expected EventRuntimeProfileChanged to be published")
	}
}

func TestV100IssueEnvironmentsLifecycleLogsFallbackAndCleanup(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	now := statusNow

	hub := &fakeEnvRPCHub{
		connected: true,
		handler: func(method string, params json.RawMessage) protocol.RPCResponsePayload {
			switch method {
			case protocol.RPCEnvironmentListSpecs:
				raw, _ := json.Marshal(protocol.EnvironmentListSpecsResponse{
					Specs: []protocol.DeclaredEnvironmentSpec{
						{Name: "web", Label: "Web App", Kind: "web", Command: "npm run dev", Port: 3000},
					},
				})
				return protocol.RPCResponsePayload{OK: true, Result: raw}
			case protocol.RPCEnvironmentControl:
				var req protocol.EnvironmentControlRequest
				_ = json.Unmarshal(params, &req)
				state := "starting"
				if req.Action == "stop" {
					state = "stopped"
				}
				started := now
				raw, _ := json.Marshal(protocol.EnvironmentControlResponse{
					Environment: protocol.IssueEnvironmentSnapshot{
						IssueID:      req.IssueID,
						LocalKey:     req.Name,
						Name:         req.Name,
						Label:        "Web App",
						Kind:         "web",
						URL:          "http://127.0.0.1:3000",
						Port:         3000,
						State:        state,
						LogExcerpt:   "booting server...",
						Controllable: true,
						StartedAt:    &started,
					},
				})
				return protocol.RPCResponsePayload{OK: true, Result: raw}
			case protocol.RPCEnvironmentLogs:
				raw, _ := json.Marshal(protocol.EnvironmentLogsResponse{
					Logs:      "live ring-buffer log line 1\nline 2\n",
					Truncated: true,
				})
				return protocol.RPCResponsePayload{OK: true, Result: raw}
			default:
				return protocol.RPCResponsePayload{Error: &protocol.RPCError{Code: "unknown_method"}}
			}
		},
	}

	skillsSvc := service.NewSkillService(f.pool, f.q, func() time.Time { return now })
	daemonRPC := service.NewDaemonRPCService(f.q, hub, skillsSvc, func() time.Time { return now })
	runtimesSvc := service.NewRuntimeService(f.pool, f.q, func() time.Time { return now })
	envSvc := service.NewIssueEnvironmentService(f.pool, f.q, daemonRPC, runtimesSvc, func() time.Time { return now })
	pub := &testutil.RecordingPublisher{}
	envSvc.SetPublisher(pub)

	rtID := testutil.InsertRuntime(t, f.pool, f.ws, f.owner, now)
	issue := f.createRunIssue(t, "todo")

	// List discovers specs from daemon RPC when online.
	listed, err := envSvc.List(ctx, f.ws, issue.Identifier)
	if err != nil || len(listed.Environments) != 0 || len(listed.Specs) != 1 || listed.Specs[0].Name != "web" {
		t.Fatalf("initial list = %+v, %v", listed, err)
	}

	// Run principals are forbidden from controlling environments.
	runCtx := service.WithRunPrincipal(ctx, service.RunPrincipal{
		RunID: uuid.New(), AgentID: f.agent, IssueID: issue.ID, WorkspaceID: f.ws, Scope: "issue",
	}, "bat_run_test")
	if _, err := envSvc.Control(runCtx, f.ws, issue.Identifier, service.Actor{Type: service.ActorAgent, ID: f.agent}, service.ControlIssueEnvironmentInput{
		Action: "start", Name: "web",
	}); !errors.Is(err, service.ErrRunForbidden) {
		t.Fatalf("run principal control = %v, want ErrRunForbidden", err)
	}

	// Member starts environment.
	startedEnv, err := envSvc.Control(ctx, f.ws, issue.Identifier, f.actor, service.ControlIssueEnvironmentInput{
		Action:    "start",
		Name:      "web",
		RuntimeID: &rtID,
	})
	if err != nil || startedEnv.State != "starting" || startedEnv.Port != 3000 || startedEnv.URL != "http://127.0.0.1:3000" {
		t.Fatalf("start environment = %+v, %v", startedEnv, err)
	}

	// Daemon reports transition to running.
	reportedEnv, err := envSvc.ReportFromDaemon(ctx, f.ws, f.owner, issue.ID.String(), protocol.ReportIssueEnvironmentRequest{
		RuntimeID:  rtID,
		Generation: 1,
		Environment: protocol.IssueEnvironmentSnapshot{
			IssueID:      issue.ID,
			LocalKey:     "web",
			Name:         "web",
			Label:        "Web App",
			Kind:         "web",
			URL:          "http://127.0.0.1:3000",
			Port:         3000,
			State:        "running",
			LogExcerpt:   "ready on 3000",
			Controllable: true,
		},
	})
	if err != nil || reportedEnv.State != "running" || reportedEnv.ID != startedEnv.ID {
		t.Fatalf("daemon report running = %+v, %v", reportedEnv, err)
	}

	// Live logs via RPC when daemon is online.
	liveLogs, err := envSvc.GetLogs(ctx, f.ws, issue.Identifier, startedEnv.ID)
	if err != nil || !liveLogs.Truncated || liveLogs.Logs != "live ring-buffer log line 1\nline 2\n" {
		t.Fatalf("live logs = %+v, %v", liveLogs, err)
	}

	// Fallback to stored log_excerpt when daemon goes offline!
	hub.connected = false
	now = now.Add(2 * time.Minute)
	fallbackLogs, err := envSvc.GetLogs(ctx, f.ws, issue.Identifier, startedEnv.ID)
	if err != nil || fallbackLogs.Truncated || fallbackLogs.Logs != "ready on 3000" {
		t.Fatalf("offline fallback logs = %+v, %v", fallbackLogs, err)
	}

	// Deleting the issue cleans up issue_environments rows.
	if err := f.issues.Delete(ctx, f.ws, issue.Identifier, f.actor, service.RoleOwner); err != nil {
		t.Fatalf("delete issue: %v", err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM issue_environments WHERE issue_id = $1", issue.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected 0 issue_environments after issue delete, got %d (%v)", count, err)
	}
}

func bytesContainsString(b []byte, sub string) bool {
	return len(sub) > 0 && slices.ContainsFunc([]string{string(b)}, func(s string) bool {
		return len(s) >= len(sub) && indexString(s, sub) >= 0
	})
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
