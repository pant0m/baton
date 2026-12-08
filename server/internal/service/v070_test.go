package service_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func TestVerificationPolicyBundleAndFinishPersistence(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	// Enable code settings add_co_authored_by = false so we verify bundle mirrors workspace code settings.
	workspaces := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if _, err := workspaces.UpdateCodeSettings(ctx, f.ws, f.actor, service.UpdateWorkspaceCodeSettingsInput{
		AddCoAuthoredBy: new(false),
	}); err != nil {
		t.Fatalf("update code settings: %v", err)
	}

	// Create project and validate verification_policy rules.
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Harness Proj")})
	if err != nil {
		t.Fatal(err)
	}

	// Reject > 10 checks, bad timeout, bad max_repair_attempts.
	tooMany := make([]protocol.VerificationCheck, 11)
	for i := range tooMany {
		tooMany[i] = protocol.VerificationCheck{Name: "c", Command: "echo ok", TimeoutSeconds: 30}
	}
	repoRef := service.ResourceRefInput{URL: new("https://example.com/acme/harness.git")}
	if _, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind:               "repository",
		Label:              "Repo",
		Ref:                repoRef,
		VerificationPolicy: &protocol.VerificationPolicy{Checks: tooMany},
	}); err == nil {
		t.Fatal("expected validation error for >10 verification checks")
	}
	if _, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind:  "repository",
		Label: "Repo",
		Ref:   repoRef,
		VerificationPolicy: &protocol.VerificationPolicy{
			Checks: []protocol.VerificationCheck{{Name: "test", Command: "go test ./...", TimeoutSeconds: 2}},
		},
	}); err == nil {
		t.Fatal("expected validation error for timeout_seconds < 5")
	}
	if _, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind:  "repository",
		Label: "Repo",
		Ref:   repoRef,
		VerificationPolicy: &protocol.VerificationPolicy{
			MaxRepairAttempts: 5,
		},
	}); err == nil {
		t.Fatal("expected validation error for max_repair_attempts > 2")
	}

	// Valid verification policy (timeout 0 defaults to 120s).
	res, err := projects.AddResource(ctx, f.ws, project.ID, f.owner, service.AddProjectResourceInput{
		Kind:  "repository",
		Label: "Repo",
		Ref:   repoRef,
		VerificationPolicy: &protocol.VerificationPolicy{
			Checks:            []protocol.VerificationCheck{{Name: "unit", Command: "go test ./...", When: "on_code_change"}},
			MaxRepairAttempts: 2,
			BlockOnFailure:    true,
		},
	})
	if err != nil {
		t.Fatalf("add resource with verification policy: %v", err)
	}
	var savedPolicy protocol.VerificationPolicy
	if err := json.Unmarshal(res.VerificationPolicy, &savedPolicy); err != nil {
		t.Fatalf("unmarshal saved policy: %v", err)
	}
	if len(savedPolicy.Checks) != 1 || savedPolicy.Checks[0].TimeoutSeconds != 120 || !savedPolicy.BlockOnFailure {
		t.Fatalf("saved policy = %+v", savedPolicy)
	}

	// Install a plugin and bind it to our agent so Claim populates bundle.Plugins.
	plugins := service.NewPluginService(f.pool, f.q, statusClock)
	installed, err := plugins.InstallTemplate(ctx, f.ws, f.owner, "tdd-verification-gate", nil, false)
	if err != nil {
		t.Fatalf("install template: %v", err)
	}
	if _, err := plugins.BindPlugin(ctx, f.ws, f.agent, installed.ID, true); err != nil {
		t.Fatalf("bind plugin: %v", err)
	}

	// Create issue under project and enqueue/claim a run.
	pgProj := pgconv.UUID(project.ID)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Verify bundle"),
		ProjectID: &pgProj,
		StatusKey: new("todo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.seedRun(t, issue.ID)

	bundle, err := f.runs.Claim(ctx, f.ws, f.owner, f.claim)
	if err != nil || bundle == nil {
		t.Fatalf("claim = %v, %v", bundle, err)
	}
	if bundle.AddCoAuthoredBy {
		t.Fatal("expected AddCoAuthoredBy = false from workspace code_settings")
	}
	if bundle.Verification == nil || len(bundle.Verification.Checks) != 1 || bundle.Verification.Checks[0].Name != "unit" {
		t.Fatalf("bundle.Verification = %+v", bundle.Verification)
	}
	if len(bundle.Plugins) != 1 || bundle.Plugins[0].Name != installed.Name || len(bundle.Plugins[0].Files) == 0 {
		t.Fatalf("bundle.Plugins = %+v", bundle.Plugins)
	}

	// Finish run with verification_failed and verification check results.
	finishResp, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
		RuntimeID:   f.claim.RuntimeID,
		Generation:  f.claim.Generation,
		Outcome:     "failed",
		FailureKind: "permanent",
		FailureCode: "verification_failed",
		Verification: []protocol.VerificationCheckResult{
			{Name: "unit", Passed: false, ExitCode: 1, DurationMS: 420, Attempt: 1, OutputSnippet: "FAIL pkg/foo"},
		},
	})
	if err != nil {
		t.Fatalf("finish run: %v", err)
	}
	if finishResp.Status != "failed" {
		t.Fatalf("finish status = %q, want failed", finishResp.Status)
	}
	runRow, err := f.q.GetRun(ctx, db.GetRunParams{WorkspaceID: f.ws, ID: bundle.Run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runRow.FailureMessage, "verification") {
		t.Fatalf("failure_message = %q, want verification message", runRow.FailureMessage)
	}
	var results []protocol.VerificationCheckResult
	if err := json.Unmarshal(runRow.VerificationResults, &results); err != nil || len(results) != 1 || results[0].Name != "unit" || results[0].ExitCode != 1 {
		t.Fatalf("verification_results = %s, err=%v", string(runRow.VerificationResults), err)
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(runRow.ContextReceipt, &receipt); err != nil || len(receipt.Verification) != 1 || receipt.Verification[0].OutputSnippet != "FAIL pkg/foo" {
		t.Fatalf("context_receipt.verification = %s, err=%v", string(runRow.ContextReceipt), err)
	}
}

func TestMCPSSETransportValidationAndSnapshot(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	mcp := service.NewMCPService(f.pool, q, statusClock)
	agent, err := service.NewAgentService(f.pool, q, statusClock).Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("SSE Agent")})
	if err != nil {
		t.Fatal(err)
	}

	// SSE without URL fails validation.
	if _, err := mcp.Create(ctx, f.ws, f.owner, service.MCPInput{
		Name: new("bad-sse"), Transport: new("sse"),
	}); err == nil {
		t.Fatal("expected validation error for SSE without URL")
	}

	// SSE with valid URL and headers succeeds and is returned in agent MCP snapshot.
	srv, err := mcp.Create(ctx, f.ws, f.owner, service.MCPInput{
		Name:      new("live-sse"),
		Transport: new("sse"),
		URL:       new("https://mcp.example.test/sse"),
		Headers:   map[string]*string{"Authorization": new("Bearer tok")},
	})
	if err != nil {
		t.Fatalf("create SSE MCP: %v", err)
	}
	if srv.Transport != "sse" || len(srv.HeaderKeys) != 1 || srv.HeaderKeys[0] != "Authorization" {
		t.Fatalf("created SSE MCP = %+v", srv)
	}
	if _, err := mcp.Assign(ctx, f.ws, agent.ID, srv.ID, true); err != nil {
		t.Fatal(err)
	}
	tx, err := f.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	wsLayer, _, err := service.LoadAgentMCPLayers(ctx, q.WithTx(tx), f.ws, agent.ID)
	if err != nil || len(wsLayer) != 1 || wsLayer[0].Transport != "sse" || wsLayer[0].Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("SSE MCP snapshot = %+v, %v", wsLayer, err)
	}
}

func TestUnifiedInboxLifecycleTabsSnoozeAndAutoHooks(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	now := statusNow
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	inbox := service.NewInboxService(f.pool, f.q, clock)
	f.issues.Inbox = inbox
	f.runs.Inbox = inbox
	comments := service.NewCommentService(f.pool, f.q, clock, service.CommentHooks{})
	comments.Inbox = inbox

	member := createWorkspaceUser(t, f.q, "inbox-member@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, member, "member")
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	memberCtx := service.WithMemberActor(t.Context(), member)

	// 1. Auto hook: assigning an issue to member creates an issue_assigned inbox item.
	issue, err := f.issues.Create(ownerCtx, f.ws, f.actor, service.IssueInput{
		Title:       new("Inbox tracked task"),
		Assignee:    &service.Actor{Type: service.ActorMember, ID: member},
		SetAssignee: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := inbox.List(memberCtx, f.ws, member, "inbox", 50)
	if err != nil || list.UnreadCount != 1 || len(list.Items) != 1 {
		t.Fatalf("inbox after assign = %+v, %v", list, err)
	}
	firstItem := list.Items[0]
	if firstItem.Kind != "issue_assigned" || firstItem.IssueIdentifier != issue.Identifier {
		t.Fatalf("first item = %+v", firstItem)
	}

	// 2. Snooze hides the issue from the inbox tab and shows it in the snoozed tab.
	advance(time.Minute)
	snoozeUntil := clock().Add(10 * time.Minute)
	if _, err := inbox.Snooze(memberCtx, f.ws, member, firstItem.ID, snoozeUntil); err != nil {
		t.Fatal(err)
	}
	snoozedList, err := inbox.List(memberCtx, f.ws, member, "snoozed", 50)
	if err != nil || len(snoozedList.Items) != 1 || snoozedList.Items[0].ID != firstItem.ID {
		t.Fatalf("snoozed tab = %+v, %v", snoozedList, err)
	}
	// An @-mention on the snoozed issue brings it back with both notifications in one row.
	advance(time.Minute)
	if _, err := comments.Create(ownerCtx, f.ws, issue.Identifier, f.actor, service.CreateCommentInput{
		Body: fmt.Sprintf("Please check this update [@Member](mention://member/%s)", member),
	}); err != nil {
		t.Fatal(err)
	}
	woken, err := inbox.List(memberCtx, f.ws, member, "inbox", 50)
	if err != nil || len(woken.Items) != 1 || woken.Items[0].Kind != "comment_mention" || woken.Items[0].ItemsCount != 2 {
		t.Fatalf("inbox after mention = %+v, %v", woken, err)
	}

	// 3. Once a new snooze expires, the issue returns on its own with returned_at set.
	if _, err := inbox.Snooze(memberCtx, f.ws, member, woken.Items[0].ID, clock().Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	advance(15 * time.Minute)
	afterReturn, err := inbox.List(memberCtx, f.ws, member, "inbox", 50)
	if err != nil || len(afterReturn.Items) != 1 || afterReturn.Items[0].ReturnedAt == nil || !afterReturn.Items[0].Unread {
		t.Fatalf("after snooze return = %+v, %v", afterReturn, err)
	}

	// 4. Isolation: owner cannot mutate member's inbox item.
	if _, err := inbox.MarkRead(ownerCtx, f.ws, f.owner, firstItem.ID); !errors.Is(err, service.ErrInboxItemNotFound) {
		t.Fatalf("expected ErrInboxItemNotFound for other user, got %v", err)
	}

	// 5. Read/unread, archive/unarchive, read-all.
	readItem, err := inbox.MarkRead(memberCtx, f.ws, member, firstItem.ID)
	if err != nil || readItem.ReadAt == nil {
		t.Fatalf("mark read = %+v, %v", readItem, err)
	}
	if unread, err := inbox.MarkUnread(memberCtx, f.ws, member, firstItem.ID); err != nil || unread.Changed != 1 {
		t.Fatalf("mark unread = %+v, %v", unread, err)
	}
	if rows, err := inbox.List(memberCtx, f.ws, member, "inbox", 50); err != nil || len(rows.Items) != 1 || !rows.Items[0].Unread {
		t.Fatalf("row after mark unread = %+v, %v", rows, err)
	}
	if _, err := inbox.Archive(memberCtx, f.ws, member, firstItem.ID); err != nil {
		t.Fatal(err)
	}
	archived, err := inbox.List(memberCtx, f.ws, member, "archived", 50)
	if err != nil || len(archived.Items) != 1 || archived.Items[0].ItemsCount != 2 {
		t.Fatalf("archived tab = %+v, %v", archived, err)
	}
	if _, err := inbox.Unarchive(memberCtx, f.ws, member, firstItem.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := inbox.MarkAllRead(memberCtx, f.ws, member); err != nil {
		t.Fatal(err)
	}
	finalList, err := inbox.List(memberCtx, f.ws, member, "inbox", 50)
	if err != nil || finalList.UnreadCount != 0 {
		t.Fatalf("expected 0 unread after read-all, got %+v, %v", finalList, err)
	}
}

func TestPluginSystemCatalogCRUDAndAutoBind(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := t.Context()
	q := db.New(f.pool)
	plugins := service.NewPluginService(f.pool, q, statusClock)
	agents := service.NewAgentService(f.pool, q, statusClock)

	catalog := plugins.Catalog()
	if len(catalog) != 5 {
		t.Fatalf("catalog count = %d, want 5", len(catalog))
	}

	// Install template with auto_bind = true.
	installed, err := plugins.InstallTemplate(ctx, f.ws, f.owner, "code-review-harness", new(true), false)
	if err != nil {
		t.Fatalf("install template: %v", err)
	}
	if !installed.AutoBind || !installed.Enabled || len(installed.Files) == 0 {
		t.Fatalf("installed = %+v", installed)
	}
	// Duplicate install conflicts on name.
	if _, err := plugins.InstallTemplate(ctx, f.ws, f.owner, "code-review-harness", nil, false); !errors.Is(err, service.ErrPluginNameConflict) {
		t.Fatalf("duplicate install err = %v, want ErrPluginNameConflict", err)
	}

	// Manual plugin with auto_bind = false should NOT auto-bind to new agents.
	manual, err := plugins.Create(ctx, f.ws, f.owner, service.CreatePluginInput{
		Name:        "custom-lint",
		Version:     "0.2.0",
		Description: "Custom lint kit",
		Enabled:     new(true),
		AutoBind:    new(false),
		Files:       []service.PluginFileInput{{RelPath: "skills/lint.md", Content: "# Lint"}},
	})
	if err != nil {
		t.Fatalf("create manual plugin: %v", err)
	}

	// Creating a new agent auto-binds ONLY enabled auto_bind plugins!
	ag, err := agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: new("AutoBind Bot")})
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := plugins.ListAgentPlugins(ctx, f.ws, ag.ID)
	if err != nil || len(bindings) != 1 || bindings[0].PluginID != installed.ID || !bindings[0].Enabled {
		t.Fatalf("auto-bound plugins = %+v, %v", bindings, err)
	}

	// Update manual plugin files & bind/unbind.
	updated, err := plugins.Update(ctx, f.ws, manual.ID, service.UpdatePluginInput{
		Version:      new("0.3.0"),
		ReplaceFiles: true,
		Files:        []service.PluginFileInput{{RelPath: "skills/v2.md", Content: "# Lint v2"}},
	})
	if err != nil || updated.Version != "0.3.0" || len(updated.Files) != 1 || updated.Files[0].RelPath != "skills/v2.md" {
		t.Fatalf("updated plugin = %+v, %v", updated, err)
	}
	if _, err := plugins.BindPlugin(ctx, f.ws, ag.ID, manual.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := plugins.UnbindPlugin(ctx, f.ws, ag.ID, manual.ID); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Delete(ctx, f.ws, installed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.Get(ctx, f.ws, installed.ID); !errors.Is(err, service.ErrPluginNotFound) {
		t.Fatalf("get deleted plugin = %v", err)
	}
}

func TestVCSPullRequestsURLParsingWebhookAndMergeTransition(t *testing.T) {
	t.Parallel()
	// 1. URL parsing across GitHub, GitLab (nested groups), Gitea.
	for _, tc := range []struct {
		raw, provider, repo string
		number              int32
	}{
		{"https://github.com/acme/baton/pull/42", "github", "acme/baton", 42},
		{"https://gitlab.com/org/sub/repo/-/merge_requests/17", "gitlab", "org/sub/repo", 17},
		{"https://git.internal.test/team/app/pulls/9", "gitea", "team/app", 9},
	} {
		parsed, err := service.ParsePullRequestURL(tc.raw)
		if err != nil || parsed.Provider != tc.provider || parsed.RepoFullName != tc.repo || parsed.Number != tc.number {
			t.Fatalf("ParsePullRequestURL(%q) = (%+v, %v)", tc.raw, parsed, err)
		}
	}

	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	jwtSecret := []byte("0123456789abcdef0123456789abcdef")

	workspaces := service.NewWorkspaceService(f.pool, f.q, statusClock)
	workspaces.SetJWTSecret(jwtSecret)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	vcs := service.NewVCSPRService(f.pool, f.q, f.issues, jwtSecret, statusClock)

	// Invalid on_pr_merged_status_key fails validation.
	if _, err := workspaces.UpdateCodeSettings(ctx, f.ws, f.actor, service.UpdateWorkspaceCodeSettingsInput{
		OnPRMergedStatusKey: new("nonexistent_status"),
	}); err == nil {
		t.Fatal("expected validation error for unknown on_pr_merged_status_key")
	}

	// Configure encrypted webhook secret + on_pr_merged_status_key = "done".
	const webhookSecret = "super-secret-vcs-key"
	settings, err := workspaces.UpdateCodeSettings(ctx, f.ws, f.actor, service.UpdateWorkspaceCodeSettingsInput{
		VCSWebhookSecret:    new(webhookSecret),
		OnPRMergedStatusKey: new("done"),
	})
	if err != nil {
		t.Fatalf("update code settings: %v", err)
	}
	if !settings.VCSWebhookSecretConfigured || settings.OnPRMergedStatusKey != "done" {
		t.Fatalf("code settings = %+v", settings)
	}

	// Create an issue in in_progress.
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:     new("Ship feature via PR"),
		StatusKey: new("in_progress"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Manual link & list.
	manual, err := vcs.LinkManual(ctx, f.ws, issue.Identifier, f.actor, service.LinkPullRequestInput{
		URL: "https://github.com/acme/baton/pull/100",
	})
	if err != nil || manual.Provider != "github" || manual.Number != 100 || manual.LinkSource != "manual" {
		t.Fatalf("manual link = %+v, %v", manual, err)
	}

	// Inbound GitHub webhook: bad signature -> ErrVCSWebhookUnauthorized.
	wsRow, err := f.q.GetWorkspaceByID(ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{
		"action": "closed",
		"repository": {"full_name": "acme/baton"},
		"pull_request": {
			"number": 202,
			"title": "Implement ` + issue.Identifier + ` feature",
			"body": "Fixes ` + issue.Identifier + `",
			"html_url": "https://github.com/acme/baton/pull/202",
			"state": "closed",
			"draft": false,
			"merged": true,
			"merged_at": "2026-04-01T12:00:00Z",
			"additions": 50,
			"deletions": 10,
			"changed_files": 3,
			"head": {"ref": "feat/` + strings.ToLower(issue.Identifier) + `-ship"}
		}
	}`)
	badHeaders := http.Header{
		"X-Github-Event":      []string{"pull_request"},
		"X-Hub-Signature-256": []string{"sha256=deadbeef"},
	}
	if _, err := vcs.HandleWebhook(t.Context(), wsRow.Slug, badHeaders, payload); !errors.Is(err, service.ErrVCSWebhookUnauthorized) {
		t.Fatalf("bad sig err = %v, want ErrVCSWebhookUnauthorized", err)
	}

	// Valid GitHub HMAC-SHA256 signature links PR, transitions issue to "done", and sends pr_merged inbox item!
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	goodHeaders := http.Header{
		"X-Github-Event":      []string{"pull_request"},
		"X-Hub-Signature-256": []string{sig},
	}
	res, err := vcs.HandleWebhook(t.Context(), wsRow.Slug, goodHeaders, payload)
	if err != nil {
		t.Fatalf("handle valid webhook: %v", err)
	}
	if !res.OK || res.Provider != "github" || len(res.LinkedIssues) != 1 || res.LinkedIssues[0] != issue.Identifier || len(res.Transitioned) != 1 {
		t.Fatalf("webhook result = %+v", res)
	}
	updatedIssue, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || updatedIssue.StatusKey != "done" {
		t.Fatalf("issue status after PR merge = %q, err=%v", updatedIssue.StatusKey, err)
	}
	prs, err := vcs.ListByIssue(ctx, f.ws, issue.Identifier)
	if err != nil || len(prs) != 2 {
		t.Fatalf("prs = %+v, %v", prs, err)
	}
	inboxRes, err := inbox.List(ctx, f.ws, f.owner, "inbox", 50)
	// Linking and merging are visible on the issue and ask nothing of a person.
	if err != nil || slices.ContainsFunc(inboxRes.Items, func(item service.InboxItemView) bool {
		return item.Kind == "pr_merged" || item.Kind == "pr_linked"
	}) {
		t.Fatalf("expected no pull request inbox items, got %+v, %v", inboxRes, err)
	}
}

func TestQuickActionsCRUDAndRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	comments.Runs = f.runs
	qaSvc := service.NewQuickActionService(f.pool, f.q, comments, f.issues, statusClock)

	// Setting both agent and squad is rejected.
	otherID := uuid.New()
	if _, err := qaSvc.Create(ctx, f.ws, f.owner, service.RoleOwner, service.CreateQuickActionInput{
		Name:          "Invalid",
		Prompt:        "Do thing",
		TargetAgentID: &f.agent,
		TargetSquadID: &otherID,
	}); err == nil {
		t.Fatal("expected validation error when both target_agent_id and target_squad_id are set")
	}

	qa, err := qaSvc.Create(ctx, f.ws, f.owner, service.RoleOwner, service.CreateQuickActionInput{
		Name:            "Ask Runner",
		Description:     "Kick off agent",
		Prompt:          "Please investigate and fix.",
		TargetAgentID:   &f.agent,
		TargetStatusKey: "in_progress",
	})
	if err != nil {
		t.Fatalf("create quick action: %v", err)
	}

	issue := f.createRunIssue(t, "todo")
	runRes, err := qaSvc.Run(ctx, f.ws, issue.Identifier, qa.ID, f.owner, f.actor)
	if err != nil {
		t.Fatalf("run quick action: %v", err)
	}
	if runRes.CommentID == uuid.Nil || runRes.MovedStatusKey != "in_progress" {
		t.Fatalf("quick action run result = %+v", runRes)
	}

	updatedIssue, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || updatedIssue.StatusKey != "in_progress" {
		t.Fatalf("issue status after quick action = %q, %v", updatedIssue.StatusKey, err)
	}
	listed, err := qaSvc.List(ctx, f.ws, f.owner)
	if err != nil || len(listed) != 1 || listed[0].UseCount != 1 {
		t.Fatalf("quick actions after run = %+v, %v", listed, err)
	}
}

func TestAutopilotCronScheduleCatchUpAndWebhookTrigger(t *testing.T) {
	t.Parallel()
	// 1. Pure-Go 5-field cron parser & preview.
	base := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	preview := service.PreviewCron("*/15 9-17 * * 1-5", "UTC", base, 3)
	if !preview.Valid || len(preview.NextRuns) != 3 {
		t.Fatalf("preview = %+v", preview)
	}
	if preview.NextRuns[0] != "2026-04-01T09:15:00Z" {
		t.Fatalf("first next run = %v", preview.NextRuns[0])
	}
	if bad := service.PreviewCron("invalid cron", "UTC", base, 3); bad.Valid || bad.Error == "" {
		t.Fatalf("expected invalid cron preview, got %+v", bad)
	}

	// 2. Schedule execution & CatchUpLatestOnly (>5m overdue skips).
	f := newRunFixture(t)
	now := base
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	setNow := func(t time.Time) {
		mu.Lock()
		now = t
		mu.Unlock()
	}

	apSvc := service.NewAutopilotService(f.pool, f.q, f.issues, clock, nil)
	ctx := service.WithMemberActor(t.Context(), f.owner)

	sched, err := apSvc.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Hourly Sweep",
		TriggerKind:              "schedule",
		CronExpression:           "0 * * * *",
		Timezone:                 "UTC",
		IssueTitleTemplate:       "Sweep {{date}}",
		IssueDescriptionTemplate: "Run by {{autopilot.name}}",
	})
	if err != nil {
		t.Fatalf("create schedule autopilot: %v", err)
	}
	if sched.NextRunAt == nil || !sched.NextRunAt.Equal(time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("sched.NextRunAt = %v", sched.NextRunAt)
	}

	// Fire within 5-minute window -> completes and creates issue!
	setNow(time.Date(2026, 4, 1, 10, 1, 0, 0, time.UTC))
	apSvc.RunDueOnce(t.Context())
	runs, err := apSvc.ListRuns(ctx, f.ws, sched.ID, 10)
	if err != nil || len(runs) != 1 || runs[0].Status != "completed" || runs[0].IssueIdentifier == "" {
		t.Fatalf("runs after due fire = %+v, %v", runs, err)
	}

	// Jump 2 hours ahead (>5m overdue) -> CatchUpLatestOnly skips without creating duplicate backlog!
	setNow(time.Date(2026, 4, 1, 13, 15, 0, 0, time.UTC))
	apSvc.RunDueOnce(t.Context())
	runs, err = apSvc.ListRuns(ctx, f.ws, sched.ID, 10)
	if err != nil || len(runs) != 2 || runs[0].Status != "skipped" {
		t.Fatalf("runs after stale catchup = %+v, %v", runs, err)
	}

	// 3. Webhook autopilot with dot-path filter & template rendering.
	hook, err := apSvc.Create(ctx, f.ws, f.owner, service.CreateAutopilotInput{
		Name:                     "Pager Alert",
		TriggerKind:              "webhook",
		PayloadFilterPath:        "alert.severity",
		PayloadFilterValue:       "critical",
		IssueTitleTemplate:       "[{{payload.alert.severity}}] {{payload.alert.title}}",
		IssueDescriptionTemplate: "Fired on {{date}}",
	})
	if err != nil || hook.WebhookToken == "" {
		t.Fatalf("create webhook autopilot = %+v, %v", hook, err)
	}

	// Mismatched filter -> skipped.
	skipRun, err := apSvc.TriggerWebhook(t.Context(), hook.WebhookToken, map[string]any{
		"alert": map[string]any{"severity": "info", "title": "Noise"},
	})
	if err != nil || skipRun.Status != "skipped" {
		t.Fatalf("mismatched webhook run = %+v, %v", skipRun, err)
	}
	// Matched filter -> completed & issue created with interpolated title!
	okRun, err := apSvc.TriggerWebhook(t.Context(), hook.WebhookToken, map[string]any{
		"alert": map[string]any{"severity": "critical", "title": "DB CPU 99%"},
	})
	if err != nil || okRun.Status != "completed" || okRun.IssueID == nil {
		t.Fatalf("matched webhook run = %+v, %v", okRun, err)
	}
	createdIssue, err := f.issues.Get(ctx, f.ws, okRun.IssueIdentifier)
	if err != nil || createdIssue.Title != "[critical] DB CPU 99%" {
		t.Fatalf("created autopilot issue = %+v, %v", createdIssue, err)
	}

	// 4. Start / Close lifecycle does not leak or race.
	bgCtx, cancel := context.WithCancel(t.Context())
	done := apSvc.Start(bgCtx)
	cancel()
	<-done
	apSvc.Close()
}

func TestWorkflowSetDefaultAndReviewCancelPermission(t *testing.T) {
	// Part A: WorkflowService.SetDefault atomic promotion.
	wfFix := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), wfFix.owner)
	origDefault := wfFix.defaultWorkflow(t)
	custom := wfFix.create(t, workflowInput("Engineering Flow", "in_progress", "in_review"))

	promoted, err := wfFix.SetDefault(ctx, wfFix.ws, custom.ID)
	if err != nil || !promoted.IsDefault || promoted.ID != custom.ID {
		t.Fatalf("SetDefault = %+v, %v", promoted, err)
	}
	defID, err := wfFix.DefaultID(ctx, wfFix.ws)
	if err != nil || defID != custom.ID {
		t.Fatalf("DefaultID = %v, want %v (err=%v)", defID, custom.ID, err)
	}
	// Old built-in Default is now is_default=false.
	oldRow, err := wfFix.Get(ctx, wfFix.ws, origDefault.ID)
	if err != nil || oldRow.IsDefault {
		t.Fatalf("old default = %+v, %v", oldRow, err)
	}
	// Promoted custom default remains editable, and cannot be deleted while default.
	edited, err := wfFix.Update(ctx, wfFix.ws, custom.ID, workflowInput("Engineering Flow v2", "in_progress", "in_review"))
	if err != nil || edited.Name != "Engineering Flow v2" || !edited.IsDefault {
		t.Fatalf("edit promoted default = %+v, %v", edited, err)
	}
	if err := wfFix.Delete(ctx, wfFix.ws, custom.ID); !errors.Is(err, service.ErrDefaultWorkflow) {
		t.Fatalf("delete active default err = %v, want ErrDefaultWorkflow", err)
	}

	// Part B: Review cancellation restricted to assigned reviewer, workspace admin/owner, or issue creator.
	f := newRunFixture(t)
	ownerCtx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "rev-cancel@example.test")
	creator := createWorkspaceUser(t, f.q, "creator-cancel@example.test")
	bystander := createWorkspaceUser(t, f.q, "bystander-cancel@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, creator, "member")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, bystander, "member")

	flow := workflowInput("Review Gate", "in_progress", "in_review")
	for i := range flow.Steps {
		if flow.Steps[i].StatusKey == "in_review" {
			flow.Steps[i].RequiresReview = true
			flow.Steps[i].Handler = service.StepHandler{Type: "member", ID: &reviewer}
			flow.Steps[i].BackStatusKey = new("in_progress")
		}
	}
	wf := f.create(t, flow)
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	proj, err := projects.Create(ownerCtx, f.ws, f.owner, service.ProjectInput{Name: new("Gate Proj")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SwitchProjectWorkflow(ownerCtx, f.ws, proj.ID, "owner", &wf.ID, nil); err != nil {
		t.Fatal(err)
	}
	pgProj := pgconv.UUID(proj.ID)

	openReviewRound := func(title string) (string, uuid.UUID) {
		t.Helper()
		creatorCtx := service.WithMemberActor(t.Context(), creator)
		creatorActor := service.Actor{Type: service.ActorMember, ID: creator}
		issue, err := f.issues.Create(creatorCtx, f.ws, creatorActor, service.IssueInput{
			Title: new(title), ProjectID: &pgProj, StatusKey: new("in_progress"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(creatorCtx, f.ws, issue.Identifier, service.IssueMoveInput{
			StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Ready"},
		}); err != nil {
			t.Fatal(err)
		}
		reviews, err := f.issues.Reviews(creatorCtx, f.ws, issue.Identifier)
		if err != nil || len(reviews) != 1 {
			t.Fatalf("reviews = %+v, %v", reviews, err)
		}
		return issue.Identifier, reviews[0].ID
	}

	// Bystander (ordinary member, neither creator nor reviewer) is FORBIDDEN from cancelling.
	ref1, rev1 := openReviewRound("Bystander blocked")
	bystanderCtx := service.WithMemberActor(t.Context(), bystander)
	if _, err := f.issues.DecideReview(bystanderCtx, f.ws, ref1, service.ReviewDecision{
		ID: rev1, State: "cancelled", Reason: "Trying to cancel",
	}); !errors.Is(err, service.ErrReviewForbidden) {
		t.Fatalf("bystander cancel err = %v, want ErrReviewForbidden", err)
	}

	// Issue creator CAN cancel.
	creatorCtx := service.WithMemberActor(t.Context(), creator)
	if _, err := f.issues.DecideReview(creatorCtx, f.ws, ref1, service.ReviewDecision{
		ID: rev1, State: "cancelled", Reason: "Withdrawing submission",
	}); err != nil {
		t.Fatalf("creator cancel err = %v", err)
	}

	// Assigned reviewer CAN cancel.
	ref2, rev2 := openReviewRound("Reviewer allowed")
	reviewerCtx := service.WithMemberActor(t.Context(), reviewer)
	if _, err := f.issues.DecideReview(reviewerCtx, f.ws, ref2, service.ReviewDecision{
		ID: rev2, State: "cancelled", Reason: "Superseded",
	}); err != nil {
		t.Fatalf("reviewer cancel err = %v", err)
	}

	// Workspace owner CAN cancel.
	ref3, rev3 := openReviewRound("Owner allowed")
	if _, err := f.issues.DecideReview(ownerCtx, f.ws, ref3, service.ReviewDecision{
		ID: rev3, State: "cancelled", Reason: "Admin override",
	}); err != nil {
		t.Fatalf("owner cancel err = %v", err)
	}
}
