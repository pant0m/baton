package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

func requireV090Validation(t *testing.T, err error, field string) {
	t.Helper()
	var validation service.ErrValidation
	if !errors.As(err, &validation) || validation.Field != field {
		t.Fatalf("error = %v, want validation for %s", err, field)
	}
}

func TestV090IssueTypesWorkflowFieldsAndOwner(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	q := db.New(f.pool)
	issues := service.NewIssueService(f.pool, q, statusClock, f.statuses, nil)
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	views := service.NewIssueViewService(f.pool, q, statusClock)
	typeWorkflow := f.create(t, workflowInput("Type workflow", "in_progress"))
	projectWorkflow := f.create(t, workflowInput("Project workflow"))
	projects := service.NewProjectService(f.pool, q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Project"), WorkflowID: &projectWorkflow.ID})
	if err != nil {
		t.Fatal(err)
	}
	other := createWorkspaceUser(t, q, "v090-other@example.com")
	if _, err := q.CreateMember(ctx, db.CreateMemberParams{WorkspaceID: f.ws, UserID: other, Role: service.RoleMember}); err != nil {
		t.Fatal(err)
	}
	unrelated := createWorkspaceUser(t, q, "v090-outside@example.com")

	builtins, err := issues.ListTypes(ctx, f.ws)
	if err != nil || len(builtins) != 3 {
		t.Fatalf("built-ins = %+v, %v", builtins, err)
	}
	for i, want := range []struct {
		key, name, color, icon, template string
		fields                           int
	}{
		{"task", "通用任务", "#64748b", "task", "", 0},
		{"bug", "缺陷", "#dc2626", "bug", "- 根因定位清晰\n- 附带回归测试用例验证修复", 2},
		{"research", "调研", "#8b5cf6", "search", "- 核心问题均有实证结论\n- 给出明确的产品或技术取舍建议", 2},
	} {
		got := builtins[i]
		if !got.IsBuiltin || got.Position != int32(i) || got.ID == uuid.Nil || got.Key != want.key || got.Name != want.name ||
			got.Color != want.color || got.Icon != want.icon || got.AcceptanceTemplate != want.template ||
			got.Fields == nil || len(got.Fields) != want.fields || got.DefaultAssignee != nil || got.WorkflowID != nil {
			t.Fatalf("built-in %d = %+v", i, got)
		}
	}
	if _, err := issues.UpdateType(ctx, f.ws, builtins[1].ID, service.IssueTypeInput{Name: new("改名")}); err != nil {
		t.Fatal(err)
	}
	again, err := issues.ListTypes(ctx, f.ws)
	if err != nil || len(again) != 3 || again[1].ID != builtins[1].ID || again[1].Name != "改名" {
		t.Fatalf("reseed changed the built-in = %+v, %v", again, err)
	}
	_, err = issues.UpdateType(ctx, f.ws, builtins[1].ID, service.IssueTypeInput{Key: new("renamed_bug")})
	requireV090Validation(t, err, "key")
	requireV090Validation(t, issues.DeleteType(ctx, f.ws, builtins[1].ID), "key")

	fields := []service.IssueTypeField{
		{Key: "impact", Name: "Impact", Kind: "select", Required: true, Options: []string{"low", "high"}},
		{Key: "notes", Name: "Notes", Kind: "textarea"},
	}
	input := service.IssueTypeInput{
		Name: new("Incident Follow-up"), Fields: &fields, WorkflowID: new(pgconv.UUID(typeWorkflow.ID)),
		SetDefaultAssignee: true, DefaultAssignee: &service.Actor{Type: service.ActorMember, ID: other},
	}
	typ, err := issues.CreateType(ctx, f.ws, input)
	if err != nil || typ.Key != "incident_follow_up" || typ.IsBuiltin || typ.Position != 3 ||
		typ.WorkflowID == nil || *typ.WorkflowID != typeWorkflow.ID || typ.DefaultAssignee == nil || typ.DefaultAssignee.ID != other {
		t.Fatalf("custom type = %+v, %v", typ, err)
	}
	duplicateName, err := issues.CreateType(ctx, f.ws, input)
	if err != nil || duplicateName.Key != "incident_follow_up_2" {
		t.Fatalf("duplicate name = %+v, %v", duplicateName, err)
	}
	_, err = issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Duplicate key"), Key: &typ.Key})
	requireV090Validation(t, err, "key")
	_, err = issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Missing workflow"), WorkflowID: new(pgconv.UUID(uuid.New()))})
	requireV090Validation(t, err, "workflow_id")
	_, err = issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Missing member"), SetDefaultAssignee: true,
		DefaultAssignee: &service.Actor{Type: service.ActorMember, ID: unrelated}})
	requireV090Validation(t, err, "default_assignee")
	_, err = issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Invalid select"), Fields: &[]service.IssueTypeField{
		{Key: "impact", Name: "Impact", Kind: "select"},
	}})
	requireV090Validation(t, err, "fields")

	base := service.IssueInput{Title: new("Typed issue"), ProjectID: new(pgconv.UUID(project.ID)), StatusKey: new("in_progress")}
	if _, err := issues.Create(ctx, f.ws, actor, base); !errors.Is(err, service.ErrStatusNotInWorkflow) {
		t.Fatalf("project workflow should reject in_progress, got %v", err)
	}
	base.IssueTypeKey = &typ.Key
	_, err = issues.Create(ctx, f.ws, actor, base)
	requireV090Validation(t, err, "custom_fields.impact")
	base.CustomFields = map[string]string{"impact": "medium"}
	_, err = issues.Create(ctx, f.ws, actor, base)
	requireV090Validation(t, err, "custom_fields.impact")
	base.CustomFields = map[string]string{"impact": "high", "notes": "Context"}
	base.OwnerID = new(pgconv.UUID(f.owner))
	issue, err := issues.Create(ctx, f.ws, actor, base)
	if err != nil || issue.IssueTypeKey != typ.Key || issue.StatusKey != "in_progress" || issue.OwnerID != pgconv.UUID(f.owner) {
		t.Fatalf("typed issue = %+v, %v", issue, err)
	}
	in := service.IssueInput{OwnerID: new(pgconv.UUID(other))}
	updated, err := issues.Update(ctx, f.ws, issue.Identifier, in)
	if err != nil || updated.OwnerID != pgconv.UUID(other) || string(updated.CustomFields) != string(issue.CustomFields) {
		t.Fatalf("owner update = %+v, %v", updated, err)
	}
	_, err = issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{OwnerID: new(pgconv.UUID(unrelated))})
	requireV090Validation(t, err, "owner_id")
	_, err = issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{CustomFields: map[string]string{"unknown": ""}})
	requireV090Validation(t, err, "custom_fields.unknown")
	updated, err = issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
		OwnerID: &pgtype.UUID{}, CustomFields: map[string]string{"impact": "low", "notes": "keep"},
	})
	var values map[string]string
	if err != nil || updated.OwnerID.Valid || json.Unmarshal(updated.CustomFields, &values) != nil ||
		!maps.Equal(values, map[string]string{"impact": "low", "notes": "keep"}) {
		t.Fatalf("clear owner or replace fields = %+v, %v", updated, err)
	}
	// Clearing a required custom field via PATCH without changing issue_type_key must fail validation.
	for _, cleared := range []map[string]string{{"impact": ""}, {"impact": "   "}, {}} {
		_, err = issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{CustomFields: cleared})
		requireV090Validation(t, err, "custom_fields.impact")
	}
	// Retiring a custom field from the type strips it from existing issues so later edits succeed.
	retainedFields := []service.IssueTypeField{fields[0]}
	if _, err := issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{Fields: &retainedFields}); err != nil {
		t.Fatal(err)
	}
	updated, err = issues.Get(ctx, f.ws, issue.Identifier)
	values = nil
	if err != nil || json.Unmarshal(updated.CustomFields, &values) != nil || !maps.Equal(values, map[string]string{"impact": "low"}) {
		t.Fatalf("retired custom field remained on issue = %+v, %v", updated, err)
	}
	updated, err = issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{CustomFields: map[string]string{"impact": "high"}})
	values = nil
	if err != nil || json.Unmarshal(updated.CustomFields, &values) != nil || !maps.Equal(values, map[string]string{"impact": "high"}) {
		t.Fatalf("edit after retiring field = %+v, %v", updated, err)
	}

	plain, err := issues.Create(ctx, f.ws, actor, service.IssueInput{Title: new("Default issue")})
	if err != nil || plain.IssueTypeKey != "task" || plain.OwnerID.Valid {
		t.Fatalf("default issue = %+v, %v", plain, err)
	}
	_, err = issues.Update(ctx, f.ws, plain.Identifier, service.IssueInput{IssueTypeKey: &typ.Key})
	requireV090Validation(t, err, "custom_fields.impact")
	listed, _, err := issues.List(ctx, f.ws, service.IssueListInput{TypeKey: typ.Key})
	if err != nil || len(listed) != 1 || listed[0].ID != issue.ID {
		t.Fatalf("type filtered issues = %+v, %v", listed, err)
	}
	view, err := views.Create(ctx, f.ws, f.owner, service.CreateIssueViewInput{
		Name: "Typed", Layout: "list", Filters: json.RawMessage(`{"type_key":"incident_follow_up"}`),
	})
	if err != nil || view.Filters.TypeKey != typ.Key {
		t.Fatalf("type filtered view = %+v, %v", view, err)
	}

	workflowEdit := workflowInput(typeWorkflow.Name)
	var stepsInUse service.ErrStepsInUse
	if _, err := f.UpdateWithRemap(ctx, f.ws, typeWorkflow.ID, workflowEdit); !errors.As(err, &stepsInUse) ||
		len(stepsInUse.Statuses) != 1 || stepsInUse.Statuses[0].IssueCount != 1 {
		t.Fatalf("type workflow edit without remap = %v", err)
	}
	workflowEdit.Remap = map[string]string{"in_progress": "todo"}
	if _, err := f.UpdateWithRemap(ctx, f.ws, typeWorkflow.ID, workflowEdit); err != nil {
		t.Fatal(err)
	}
	updated, err = issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || updated.StatusKey != "todo" {
		t.Fatalf("remapped typed issue = %+v, %v", updated, err)
	}

	renamed := "incident-follow-up"
	if _, err := issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{Key: &renamed}); err != nil {
		t.Fatal(err)
	}
	view, err = views.Get(ctx, f.ws, f.owner, view.ID)
	if err != nil || view.Filters.TypeKey != renamed {
		t.Fatalf("renamed type view = %+v, %v", view, err)
	}
	listed, _, err = issues.List(ctx, f.ws, service.IssueListInput{TypeKey: renamed})
	if err != nil || len(listed) != 1 || listed[0].ID != issue.ID {
		t.Fatalf("renamed type issues = %+v, %v", listed, err)
	}
	if err := issues.DeleteType(ctx, f.ws, typ.ID); err != nil {
		t.Fatal(err)
	}
	updated, err = issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || updated.IssueTypeKey != "task" || updated.StatusKey != "todo" {
		t.Fatalf("type fallback = %+v, %v", updated, err)
	}
	view, err = views.Get(ctx, f.ws, f.owner, view.ID)
	if err != nil || view.Filters.TypeKey != "" {
		t.Fatalf("type filter after delete = %+v, %v", view, err)
	}
}

func TestV090SummonIsAtomicAndIndependentOfIssuePlacement(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Responder team"), Mode: new("leader_dispatch"), LeaderAgentID: &f.agent,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: f.agent, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assigned := service.Actor{Type: service.ActorMember, ID: f.owner}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Source issue"), Assignee: &assigned, SetAssignee: true, StatusKey: new("in_progress"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []service.Event
	f.issues.SetPublisher(testEventPublisher(func(event service.Event) { events = append(events, event) }))
	chats.SetPublisher(testEventPublisher(func(event service.Event) { events = append(events, event) }))

	targets := []struct {
		target service.Actor
		name   string
	}{
		{service.Actor{Type: service.ActorAgent, ID: f.agent}, "Runner"},
		{service.Actor{Type: service.ActorSquad, ID: squad.ID}, "Responder team"},
	}
	prompt := strings.Repeat("字", 210)
	for i, tc := range targets {
		ref := issue.Identifier
		if i == 1 {
			ref = issue.ID.String()
		}
		got, err := f.issues.Summon(ctx, chats, f.ws, f.owner, ref, tc.target, "  "+prompt+" \n")
		if err != nil || got.Target != tc.target || got.ChatTitle != "["+issue.Identifier+"] 协助："+tc.name ||
			got.PromptPreview != strings.Repeat("字", 200) || got.InitialRunID == nil ||
			got.LatestRunID == nil || *got.InitialRunID != *got.LatestRunID || got.LatestRunStatus != "queued" {
			t.Fatalf("summon = %+v, %v", got, err)
		}
		detail, err := chats.Get(ctx, f.ws, f.owner, got.ChatID, service.ChatGetInput{})
		if err != nil || detail.Chat.Visibility != "workspace" || detail.Chat.AgentID != f.agent ||
			len(detail.Messages) != 1 || detail.Messages[0].Body != "关联任务 "+issue.Identifier+"（"+issue.Title+"）\n\n"+prompt ||
			len(detail.QueuedRuns) != 1 || detail.QueuedRuns[0].ID != *got.InitialRunID || detail.QueuedRuns[0].IssueID.Valid {
			t.Fatalf("summon chat detail = %+v, %v", detail, err)
		}
	}
	got, err := f.issues.Get(ctx, f.ws, issue.Identifier)
	if err != nil || got.StatusKey != issue.StatusKey || got.AssigneeID != issue.AssigneeID || got.AssigneeType != issue.AssigneeType {
		t.Fatalf("summon changed issue placement: %+v, %v", got, err)
	}
	rows, _, err := f.issues.Activities(ctx, f.ws, issue.Identifier)
	if err != nil || len(rows) != 3 || rows[1].Action != "issue_summoned" || rows[2].Action != "issue_summoned" {
		t.Fatalf("summon activities = %+v, %v", rows, err)
	}
	var details struct {
		SummonID, ChatID, RunID uuid.UUID
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(rows[2].Details, &payload); err != nil {
		t.Fatal(err)
	}
	for key, dst := range map[string]*uuid.UUID{"summon_id": &details.SummonID, "chat_id": &details.ChatID, "run_id": &details.RunID} {
		if err := json.Unmarshal(payload[key], dst); err != nil || *dst == uuid.Nil {
			t.Fatalf("activity %s = %s, %v", key, payload[key], err)
		}
	}
	latestID := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: details.ChatID, AgentID: f.agent, Status: "completed", CreatedAt: statusClock().Add(time.Second),
	})
	summons, err := f.issues.ListSummons(ctx, f.ws, f.owner, issue.Identifier)
	if err != nil || len(summons) != 2 {
		t.Fatalf("summon list = %+v, %v", summons, err)
	}
	for _, row := range summons {
		if row.ID == details.SummonID && (row.LatestRunID == nil || *row.LatestRunID != latestID || row.LatestRunStatus != "completed") {
			t.Fatalf("latest summon run = %+v", row)
		}
	}

	// Summon activity privacy: workspace -> private (owner vs non-owner) -> deleted chat.
	peer := createWorkspaceUser(t, f.q, "v090-summon-peer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, peer, service.RoleMember)
	ownerCtx := service.WithMemberActor(ctx, f.owner)
	peerCtx := service.WithMemberActor(ctx, peer)
	// Seed legacychat/run keys onto the stored activity row to ensure resolveSummonActivities strips them when hidden.
	if _, err := f.pool.Exec(ctx, `UPDATE issue_activities SET details = details || jsonb_build_object('chat_id', $1::text, 'run_id', $2::text)
		WHERE workspace_id=$3 AND issue_id=$4 AND action='issue_summoned' AND details->>'summon_id'=$5`,
		details.ChatID, latestID, f.ws, issue.ID, details.SummonID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := chats.Update(ownerCtx, f.ws, f.owner, details.ChatID, service.UpdateChatInput{Visibility: new("private")}); err != nil {
		t.Fatal(err)
	}
	ownerRows, _, err := f.issues.Activities(ownerCtx, f.ws, issue.Identifier)
	if err != nil || len(ownerRows) != 3 {
		t.Fatalf("owner activities = %+v, %v", ownerRows, err)
	}
	var ownerDetails map[string]any
	if err := json.Unmarshal(ownerRows[2].Details, &ownerDetails); err != nil ||
		ownerDetails["chat_id"] != details.ChatID.String() || ownerDetails["run_id"] != latestID.String() {
		t.Fatalf("owner private summon activity = %+v, %v", ownerDetails, err)
	}
	peerRows, _, err := f.issues.Activities(peerCtx, f.ws, issue.Identifier)
	if err != nil || len(peerRows) != 3 {
		t.Fatalf("peer activities = %+v, %v", peerRows, err)
	}
	var peerDetails map[string]any
	if err := json.Unmarshal(peerRows[2].Details, &peerDetails); err != nil {
		t.Fatal(err)
	}
	if _, hasChat := peerDetails["chat_id"]; hasChat {
		t.Fatalf("peer saw private summon chat_id: %+v", peerDetails)
	}
	if _, hasRun := peerDetails["run_id"]; hasRun {
		t.Fatalf("peer saw private summon run_id: %+v", peerDetails)
	}
	if peerSummons, err := f.issues.ListSummons(peerCtx, f.ws, peer, issue.Identifier); err != nil || len(peerSummons) != 1 || peerSummons[0].ID == details.SummonID {
		t.Fatalf("peer summon list leaked private summon: %+v, %v", peerSummons, err)
	}

	if _, err := f.pool.Exec(ctx, "ALTER TABLE issue_summons ADD CHECK (prompt_preview <> 'rollback candidate')"); err != nil {
		t.Fatal(err)
	}
	eventCount := len(events)
	if _, err := f.issues.Summon(ctx, chats, f.ws, f.owner, issue.Identifier, targets[0].target, "rollback candidate"); err == nil {
		t.Fatal("summon succeeded despite failing its final insert")
	}
	var chatsCount, runCount int
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM chats), (SELECT count(*) FROM runs)").Scan(&chatsCount, &runCount); err != nil {
		t.Fatal(err)
	}
	if chatsCount != 2 || runCount != 3 || len(events) != eventCount {
		t.Fatalf("failed summon left chats=%d runs=%d event delta=%d", chatsCount, runCount, len(events)-eventCount)
	}

	// Deleting the summoned chat omits chat_id and run_id even for the owner.
	if err := chats.Delete(ownerCtx, f.ws, f.owner, details.ChatID); err != nil {
		t.Fatal(err)
	}
	ownerRows, _, err = f.issues.Activities(ownerCtx, f.ws, issue.Identifier)
	if err != nil || len(ownerRows) != 3 {
		t.Fatalf("owner activities after chat delete = %+v, %v", ownerRows, err)
	}
	ownerDetails = nil
	if err := json.Unmarshal(ownerRows[2].Details, &ownerDetails); err != nil {
		t.Fatal(err)
	}
	if _, hasChat := ownerDetails["chat_id"]; hasChat {
		t.Fatalf("deleted summon chat_id remained: %+v", ownerDetails)
	}
	if _, hasRun := ownerDetails["run_id"]; hasRun {
		t.Fatalf("deleted summon run_id remained: %+v", ownerDetails)
	}
	summonsAfterDelete, err := f.issues.ListSummons(ownerCtx, f.ws, f.owner, issue.Identifier)
	if err != nil || len(summonsAfterDelete) != 1 {
		t.Fatalf("summons after chat delete = %+v, %v", summonsAfterDelete, err)
	}
	survivingChatID := summonsAfterDelete[0].ChatID

	if err := f.issues.Delete(ctx, f.ws, issue.Identifier, f.actor, service.RoleOwner); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM issue_summons WHERE workspace_id=$1 AND issue_id=$2", f.ws, issue.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("summon cleanup count = %d, %v", count, err)
	}
	if _, err := chats.Get(ctx, f.ws, f.owner, survivingChatID, service.ChatGetInput{}); err != nil {
		t.Fatalf("associated chat after deleting issue = %v", err)
	}
}

func TestV090WorkloadFindsLatestVisibleRun(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	other := uuid.New()
	at := statusClock()
	issue := f.createRunIssue(t, "todo")
	issueRun := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, IssueID: issue.ID, AgentID: f.agent, Status: "completed", CreatedAt: at,
	})
	shared := testutil.InsertChat(t, f.pool, f.ws, f.owner, f.agent)
	if _, err := f.pool.Exec(ctx, "UPDATE chats SET visibility='workspace' WHERE id=$1", shared); err != nil {
		t.Fatal(err)
	}
	sharedRun := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: shared, AgentID: f.agent, Status: "queued", CreatedAt: at.Add(time.Minute),
	})
	private := testutil.InsertChat(t, f.pool, f.ws, other, f.agent)
	finished := at.Add(3 * time.Minute)
	privateRun := testutil.InsertRun(t, f.pool, testutil.SeedRun{
		WorkspaceID: f.ws, ChatID: private, AgentID: f.agent, Status: "failed", CreatedAt: at.Add(2 * time.Minute), FinishedAt: &finished,
	})
	if _, err := f.pool.Exec(ctx, "UPDATE runs SET failure_kind='permanent', failure_message='unfiltered runtime diagnostic' WHERE id=$1", privateRun); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		caller, id, chatID uuid.UUID
		status             string
		count              int64
	}{
		{uuid.Nil, issueRun, uuid.Nil, "completed", 1},
		{f.owner, sharedRun, shared, "queued", 2},
		{other, privateRun, private, "failed", 3},
	} {
		rows, err := f.agents.Workload(ctx, f.ws, tc.caller)
		index := slices.IndexFunc(rows, func(row db.ListAgentWorkloadRow) bool { return row.AgentID == f.agent })
		if err != nil || index < 0 {
			t.Fatalf("workload for %s = %+v, %v", tc.caller, rows, err)
		}
		w := rows[index]
		if w.LastRunID != pgconv.UUID(tc.id) || w.LastRunChatID != pgconv.NonNilUUID(tc.chatID) || w.LastRunStatus != tc.status || w.RunCount != tc.count || w.MachineName == "" || w.CliKind == "" {
			t.Fatalf("workload for %s = %+v, want %s %s (%d runs)", tc.caller, w, tc.id, tc.status, tc.count)
		}
		if tc.id == privateRun {
			if w.LastRunFailureKind != "permanent" || w.LastRunFailureMessage != "run failed (permanent error)" ||
				!w.LastRunFinishedAt.Valid || !w.LastRunFinishedAt.Time.Equal(finished) {
				t.Fatalf("private failure metadata = %+v", w)
			}
		} else if w.LastRunFailureKind != "" || w.LastRunFailureMessage != "" || w.LastRunFinishedAt.Valid {
			t.Fatalf("private failure leaked for %s: %+v", tc.caller, w)
		}
	}
}

func TestV090ProjectlessTypeWorkflowHandoffAndDeletionGuard(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	input := workflowInput("Type handoff")
	for i := range input.Steps {
		if input.Steps[i].StatusKey == "todo" {
			input.Steps[i].Handler = service.StepHandler{Type: service.ActorAgent, ID: &f.agent}
			input.Steps[i].Instructions = "Follow the type workflow"
		}
	}
	workflow := f.workflowFixture.create(t, input)
	typ, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Dispatch"), WorkflowID: new(pgconv.UUID(workflow.ID))})
	if err != nil {
		t.Fatal(err)
	}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("No project"), IssueTypeKey: &typ.Key})
	if err != nil || issue.ProjectID.Valid || issue.AssigneeID != pgconv.UUID(f.agent) {
		t.Fatalf("projectless workflow issue = %+v, %v", issue, err)
	}
	var step string
	var snapshot []byte
	var details struct {
		WorkflowID   uuid.UUID `json:"workflow_id"`
		Instructions string    `json:"step_instructions"`
	}
	if err := f.pool.QueryRow(ctx, "SELECT workflow_step, trigger_context FROM runs WHERE issue_id=$1", issue.ID).Scan(&step, &snapshot); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(snapshot, &details); err != nil || details.WorkflowID != workflow.ID ||
		details.Instructions != "Follow the type workflow" || step != "todo" {
		t.Fatalf("workflow dispatch snapshot = %s %s, %v", step, snapshot, err)
	}
	advance := service.IssueInput{StatusKey: new("in_progress")}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, advance); !errors.Is(err, service.ErrStatusNotInWorkflow) {
		t.Fatalf("in_progress under type workflow = %v", err)
	}
	if err := f.WorkflowService.Delete(ctx, f.ws, workflow.ID); !errors.Is(err, service.ErrWorkflowInUse) {
		t.Fatalf("delete bound workflow = %v", err)
	}
	if _, err := f.issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{WorkflowID: &pgtype.UUID{}}); err != nil {
		t.Fatal(err)
	}
	if err := f.WorkflowService.Delete(ctx, f.ws, workflow.ID); err != nil {
		t.Fatal(err)
	}
	updated, err := f.issues.Update(ctx, f.ws, issue.Identifier, advance)
	if err != nil || updated.StatusKey != "in_progress" || updated.IssueTypeKey != typ.Key {
		t.Fatalf("issue after workflow fallback = %+v, %v", updated, err)
	}
}

func TestV090TypeWorkflowMigrationUsesEachIssuesFallback(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	typWorkflow := f.create(t, workflowInput("Override", "in_progress"))
	projectWorkflow := f.create(t, workflowInput("Narrow project"))
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Narrow"), WorkflowID: &projectWorkflow.ID})
	if err != nil {
		t.Fatal(err)
	}
	typ, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{
		Name: new("Override"), WorkflowID: new(pgconv.UUID(typWorkflow.ID)),
	})
	if err != nil {
		t.Fatal(err)
	}
	makeIssue := func(projectID *pgtype.UUID) service.Issue {
		t.Helper()
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("In progress"), IssueTypeKey: &typ.Key, ProjectID: projectID, StatusKey: new("in_progress"),
		})
		if err != nil {
			t.Fatal(err)
		}
		return issue
	}
	inProject := makeIssue(new(pgconv.UUID(project.ID)))
	projectless := makeIssue(nil)
	assertCount := func(err error) {
		t.Helper()
		var conflict service.ErrStepsInUse
		want := []service.StepUsage{{StatusKey: "in_progress", IssueCount: 1}}
		if !errors.As(err, &conflict) || !slices.Equal(conflict.Statuses, want) {
			t.Fatalf("workflow conflict = %+v, %v", conflict, err)
		}
	}
	assertCount(f.issues.DeleteType(ctx, f.ws, typ.ID))
	_, err = f.issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{WorkflowID: &pgtype.UUID{}})
	assertCount(err)
	mapping := map[string]string{"in_progress": "todo"}
	_, err = f.issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{WorkflowID: &pgtype.UUID{}, Remap: mapping})
	if err != nil {
		t.Fatal(err)
	}
	assertPlacement := func(ref, status, key string) {
		t.Helper()
		issue, err := f.issues.Get(ctx, f.ws, ref)
		if err != nil || issue.StatusKey != status || issue.IssueTypeKey != key {
			t.Fatalf("issue %s status/type = %s/%s, %v, want %s/%s", ref, issue.StatusKey, issue.IssueTypeKey, err, status, key)
		}
	}
	assertPlacement(inProject.Identifier, "todo", typ.Key)
	assertPlacement(projectless.Identifier, "in_progress", typ.Key)
	if _, err := f.issues.UpdateType(ctx, f.ws, typ.ID, service.IssueTypeInput{WorkflowID: new(pgconv.UUID(typWorkflow.ID))}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, inProject.Identifier, service.IssueInput{StatusKey: new("in_progress")}); err != nil {
		t.Fatal(err)
	}
	// Switching a project's workflow only counts/migrates issues without a type-level workflow override.
	wideProjectWorkflow := f.create(t, workflowInput("Wide project", "in_progress"))
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, service.RoleOwner, &wideProjectWorkflow.ID, nil); err != nil {
		t.Fatal(err)
	}
	plainInProject, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title: new("Plain in project"), ProjectID: new(pgconv.UUID(project.ID)), StatusKey: new("in_progress"),
	})
	if err != nil {
		t.Fatal(err)
	}
	missing, err := f.PreviewProjectWorkflow(ctx, f.ws, project.ID, &projectWorkflow.ID)
	if err != nil || !slices.Equal(missing, []service.StepUsage{{StatusKey: "in_progress", IssueCount: 1}}) {
		t.Fatalf("project preview with typed override = %+v, %v", missing, err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, service.RoleOwner, &projectWorkflow.ID, mapping); err != nil {
		t.Fatal(err)
	}
	assertPlacement(plainInProject.Identifier, "todo", service.DefaultIssueTypeKey)
	assertPlacement(inProject.Identifier, "in_progress", typ.Key)

	// Editing the type workflow with remap covers both projectless and in-project typed issues.
	narrowType := workflowInput(typWorkflow.Name)
	var stepsInUse service.ErrStepsInUse
	if _, err := f.UpdateWithRemap(ctx, f.ws, typWorkflow.ID, narrowType); !errors.As(err, &stepsInUse) ||
		!slices.Equal(stepsInUse.Statuses, []service.StepUsage{{StatusKey: "in_progress", IssueCount: 2}}) {
		t.Fatalf("type workflow edit count = %+v, %v", stepsInUse, err)
	}
	narrowType.Remap = mapping
	if _, err := f.UpdateWithRemap(ctx, f.ws, typWorkflow.ID, narrowType); err != nil {
		t.Fatal(err)
	}
	assertPlacement(inProject.Identifier, "todo", typ.Key)
	assertPlacement(projectless.Identifier, "todo", typ.Key)
	// Restore in_progress on typWorkflow and move both typed issues back to test DeleteType remap.
	if _, err := f.UpdateWithRemap(ctx, f.ws, typWorkflow.ID, workflowInput(typWorkflow.Name, "in_progress")); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{inProject.Identifier, projectless.Identifier} {
		if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{StatusKey: new("in_progress")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.issues.DeleteType(ctx, f.ws, typ.ID, mapping); err != nil {
		t.Fatal(err)
	}
	assertPlacement(inProject.Identifier, "todo", service.DefaultIssueTypeKey)
	assertPlacement(projectless.Identifier, "in_progress", service.DefaultIssueTypeKey)
}

func TestV090TypeWorkflowReviewMigration(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	reviewer := createWorkspaceUser(t, f.q, "v090-reviewer@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, service.RoleMember)
	in := workflowInput("Gate", "in_progress", "in_review")
	for i := range in.Steps {
		if step := &in.Steps[i]; step.StatusKey == "in_review" {
			step.RequiresReview = true
			step.Handler = service.StepHandler{Type: service.ActorMember, ID: &reviewer}
			step.BackStatusKey = new("in_progress")
		}
	}
	workflow := f.create(t, in)
	target := f.create(t, workflowInput("No gate"))
	projects := service.NewProjectService(f.pool, f.q, statusClock, nil)
	project, err := projects.Create(ctx, f.ws, f.owner, service.ProjectInput{Name: new("Project"), WorkflowID: &workflow.ID})
	if err != nil {
		t.Fatal(err)
	}
	newType := func(name string) service.IssueType {
		t.Helper()
		typ, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: &name, WorkflowID: new(pgconv.UUID(workflow.ID))})
		if err != nil {
			t.Fatal(err)
		}
		return typ
	}
	typ, equivalent := newType("Reviewed"), newType("Same workflow")
	makePending := func(projectID *pgtype.UUID) service.Issue {
		t.Helper()
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("Review this"), IssueTypeKey: &typ.Key, StatusKey: new("in_progress"), ProjectID: projectID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{
			StatusKey: "in_review", Delivery: service.ReviewDelivery{Summary: "Ready for review"},
		}); err != nil {
			t.Fatal(err)
		}
		return issue
	}
	issue := makePending(new(pgconv.UUID(project.ID)))
	projectless := makePending(nil)
	ref := issue.Identifier
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{
		IssueTypeKey: &equivalent.Key, SetAssignee: true, Assignee: &f.actor,
	}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("type change with pending review assignee edit = %v", err)
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{
		IssueTypeKey: &equivalent.Key, SetAssignee: true, Assignee: nil,
	}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("type change with pending review assignee clear = %v", err)
	}
	if _, err := f.issues.Update(ctx, f.ws, ref, service.IssueInput{IssueTypeKey: &equivalent.Key}); err != nil {
		t.Fatalf("same-workflow type change = %v", err)
	}
	if missing, err := f.PreviewProjectWorkflow(ctx, f.ws, project.ID, &target.ID); err != nil || len(missing) != 0 {
		t.Fatalf("preview included overridden issue: %+v, %v", missing, err)
	}
	if _, err := f.SwitchProjectWorkflow(ctx, f.ws, project.ID, service.RoleOwner, &target.ID, nil); err != nil {
		t.Fatalf("project switch included overridden issue: %v", err)
	}
	if got, err := f.issues.Get(ctx, f.ws, ref); err != nil || got.StatusKey != "in_review" || got.AssigneeID != pgconv.UUID(reviewer) {
		t.Fatalf("project switch changed overridden review: %+v, %v", got, err)
	}
	mapping := map[string]string{"in_review": "todo"}
	if _, err := f.issues.UpdateType(ctx, f.ws, equivalent.ID, service.IssueTypeInput{
		WorkflowID: &pgtype.UUID{}, Remap: mapping,
	}); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("type migration abandoned pending review: %v", err)
	}
	if err := f.issues.DeleteType(ctx, f.ws, typ.ID); !errors.Is(err, service.ErrReviewRequired) {
		t.Fatalf("type deletion abandoned projectless pending review: %v", err)
	}
	edited := workflowInput(workflow.Name, "in_progress")
	edited.Remap = mapping
	if _, err := f.UpdateWithRemap(ctx, f.ws, workflow.ID, edited); err == nil {
		t.Fatal("workflow edit abandoned pending reviews")
	}
	history, err := f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(history) != 1 || history[0].State != "pending" {
		t.Fatalf("review history = %+v, %v", history, err)
	}
	signer := service.WithMemberActor(ctx, reviewer)
	if _, err := f.issues.DecideReview(signer, f.ws, ref, service.ReviewDecision{ID: history[0].ID, State: "approved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.UpdateType(ctx, f.ws, equivalent.ID, service.IssueTypeInput{WorkflowID: &pgtype.UUID{}}); err != nil {
		t.Fatal(err)
	}
	history, err = f.issues.Reviews(ctx, f.ws, ref)
	if err != nil || len(history) != 1 || history[0].State != "approved" || !history[0].InvalidatedAt.Valid {
		t.Fatalf("approval was not invalidated: %+v, %v", history, err)
	}
	if history, err := f.issues.Reviews(ctx, f.ws, projectless.Identifier); err != nil || len(history) != 1 || history[0].State != "pending" {
		t.Fatalf("unrelated review changed: %+v, %v", history, err)
	}
}

func TestV090IssueTypeDefaultAssigneeActiveActorInvariants(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	squads := service.NewSquadService(f.pool, f.q, statusClock)

	createAgentID := func(name string) uuid.UUID {
		t.Helper()
		resp, err := f.agents.Create(ctx, f.ws, f.owner, service.AgentInput{Name: &name})
		if err != nil {
			t.Fatal(err)
		}
		return resp.ID
	}
	directAgent := createAgentID("Direct assignee")
	squadLeader := createAgentID("Squad leader")
	archivedAgent := createAgentID("Archived agent")
	if _, err := f.agents.Archive(ctx, f.ws, archivedAgent); err != nil {
		t.Fatal(err)
	}

	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Active squad"), Mode: new("leader_dispatch"), LeaderAgentID: &squadLeader,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: squadLeader, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	archivedSquadResp, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Archived squad"), Mode: new("leader_dispatch"), LeaderAgentID: &directAgent,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: directAgent, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := squads.Archive(ctx, f.ws, archivedSquadResp.ID); err != nil {
		t.Fatal(err)
	}
	leaderArchivedAgent := createAgentID("Soon archived leader")
	leaderArchivedSquad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Leader archived squad"), Mode: new("leader_dispatch"), LeaderAgentID: &leaderArchivedAgent,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: leaderArchivedAgent, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Archive(ctx, f.ws, leaderArchivedAgent); err != nil {
		t.Fatal(err)
	}

	baseType, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Base type")})
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []service.Actor{
		{Type: service.ActorAgent, ID: archivedAgent},
		{Type: service.ActorSquad, ID: archivedSquadResp.ID},
		{Type: service.ActorSquad, ID: leaderArchivedSquad.ID},
	} {
		in := service.IssueTypeInput{Name: new("Rejected default"), SetDefaultAssignee: true, DefaultAssignee: &actor}
		_, err := f.issues.CreateType(ctx, f.ws, in)
		requireV090Validation(t, err, "default_assignee")
		_, err = f.issues.UpdateType(ctx, f.ws, baseType.ID, service.IssueTypeInput{SetDefaultAssignee: true, DefaultAssignee: &actor})
		requireV090Validation(t, err, "default_assignee")
	}

	agentType, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{
		Name: new("Agent default"), SetDefaultAssignee: true, DefaultAssignee: &service.Actor{Type: service.ActorAgent, ID: directAgent},
	})
	if err != nil {
		t.Fatal(err)
	}
	squadType, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{
		Name: new("Squad default"), SetDefaultAssignee: true, DefaultAssignee: &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	anotherSquad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Direct squad"), Mode: new("leader_dispatch"), LeaderAgentID: &f.agent,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: f.agent, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	directSquadType, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{
		Name: new("Direct squad default"), SetDefaultAssignee: true, DefaultAssignee: &service.Actor{Type: service.ActorSquad, ID: anotherSquad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Default assignee applies on issue creation when assignee is omitted.
	autoAssigned, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Auto assigned"), IssueTypeKey: &agentType.Key})
	if err != nil || autoAssigned.AssigneeType.String != service.ActorAgent || autoAssigned.AssigneeID != pgconv.UUID(directAgent) {
		t.Fatalf("default agent assignment = %+v, %v", autoAssigned, err)
	}

	var mu sync.Mutex
	var changedTypeIDs []uuid.UUID
	recordTypeEvents := testEventPublisher(func(event service.Event) {
		if event.Type == service.EventIssueTypeChanged {
			if id, ok := event.Value.(uuid.UUID); ok {
				mu.Lock()
				changedTypeIDs = append(changedTypeIDs, id)
				mu.Unlock()
			}
		}
	})
	f.agents.SetPublisher(recordTypeEvents)
	squads.SetPublisher(recordTypeEvents)

	// Archiving directAgent clears agentType; archiving squadLeader clears squadType (via leader); archiving anotherSquad clears directSquadType.
	if _, err := f.agents.Archive(ctx, f.ws, directAgent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.Archive(ctx, f.ws, squadLeader); err != nil {
		t.Fatal(err)
	}
	if _, err := squads.Archive(ctx, f.ws, anotherSquad.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{agentType.ID, squadType.ID, directSquadType.ID} {
		row, err := f.q.GetIssueType(ctx, db.GetIssueTypeParams{WorkspaceID: f.ws, ID: id})
		if err != nil || row.DefaultAssigneeType.Valid || row.DefaultAssigneeID.Valid {
			t.Fatalf("type %s still has default assignee after archive: %+v, %v", id, row, err)
		}
		if !slices.Contains(changedTypeIDs, id) {
			t.Fatalf("missing EventIssueTypeChanged for %s in %v", id, changedTypeIDs)
		}
	}
}

func TestV090PublishIssueBundleCustomFields(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Bundle source"})
	if err != nil {
		t.Fatal(err)
	}
	newSourceMessage := func() uuid.UUID {
		t.Helper()
		sent, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
			Body: "Plan tasks", ClientOpID: uuid.NewString(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return sent.Message.ID
	}

	fields := []service.IssueTypeField{
		{Key: "severity", Name: "Severity", Kind: "select", Required: true, Options: []string{"sev1", "sev2"}},
		{Key: "component", Name: "Component", Kind: "text"},
	}
	incident, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{Name: new("Incident"), Fields: &fields})
	if err != nil {
		t.Fatal(err)
	}

	msg1 := newSourceMessage()
	// Missing required custom field on parent type.
	_, err = f.issues.PublishIssueBundle(ctx, f.ws, f.owner, chat.ID, service.PublishIssueBundleInput{
		SourceMessageID: msg1, Title: "Missing severity", IssueTypeKey: &incident.Key,
		Subtasks: []service.BundleSubtaskInput{{Title: "Subtask A"}},
	})
	requireV090Validation(t, err, "custom_fields.severity")

	// Unknown field key rejected.
	_, err = f.issues.PublishIssueBundle(ctx, f.ws, f.owner, chat.ID, service.PublishIssueBundleInput{
		SourceMessageID: msg1, Title: "Unknown field", IssueTypeKey: &incident.Key,
		CustomFields: map[string]*string{"severity": new("sev1"), "extra": new("nope")},
	})
	requireV090Validation(t, err, "custom_fields.extra")

	// Valid bundle with custom type on parent and default task subtasks.
	res, err := f.issues.PublishIssueBundle(ctx, f.ws, f.owner, chat.ID, service.PublishIssueBundleInput{
		SourceMessageID: msg1,
		Title:           "Production incident",
		IssueTypeKey:    &incident.Key,
		CustomFields:    map[string]*string{"severity": new("sev1"), "component": new("auth")},
		Subtasks:        []service.BundleSubtaskInput{{Title: "Mitigate"}, {Title: "Postmortem", DependsOnIndices: []int{0}}},
	})
	if err != nil || res.Parent.IssueTypeKey != incident.Key || len(res.Subtasks) != 2 || res.DependenciesCreated != 1 {
		t.Fatalf("published typed bundle = %+v, %v", res, err)
	}
	var parentMap map[string]string
	if err := json.Unmarshal(res.Parent.CustomFields, &parentMap); err != nil ||
		!maps.Equal(parentMap, map[string]string{"severity": "sev1", "component": "auth"}) {
		t.Fatalf("parent custom fields = %s, %v", res.Parent.CustomFields, err)
	}
	for _, sub := range res.Subtasks {
		if sub.IssueTypeKey != service.DefaultIssueTypeKey || string(sub.CustomFields) != "{}" {
			t.Fatalf("subtask type/fields = %s / %s", sub.IssueTypeKey, sub.CustomFields)
		}
	}

	// Add a required field to built-in "task" and verify subtask validation + routing of task fields.
	types, err := f.issues.ListTypes(ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	var taskTypeID uuid.UUID
	for _, item := range types {
		if item.Key == service.DefaultIssueTypeKey {
			taskTypeID = item.ID
		}
	}
	taskFields := []service.IssueTypeField{{Key: "team", Name: "Team", Kind: "text", Required: true}}
	if _, err := f.issues.UpdateType(ctx, f.ws, taskTypeID, service.IssueTypeInput{Fields: &taskFields}); err != nil {
		t.Fatal(err)
	}

	msg2 := newSourceMessage()
	// With subtasks, missing required "task" field fails validation.
	_, err = f.issues.PublishIssueBundle(ctx, f.ws, f.owner, chat.ID, service.PublishIssueBundleInput{
		SourceMessageID: msg2,
		Title:           "Needs task team",
		IssueTypeKey:    &incident.Key,
		CustomFields:    map[string]*string{"severity": new("sev2")},
		Subtasks:        []service.BundleSubtaskInput{{Title: "Subtask needing team"}},
	})
	requireV090Validation(t, err, "custom_fields.team")

	// Providing both parent field ("severity") and task field ("team") routes each to its applicable issue!
	res2, err := f.issues.PublishIssueBundle(ctx, f.ws, f.owner, chat.ID, service.PublishIssueBundleInput{
		SourceMessageID: msg2,
		Title:           "Incident with task field",
		IssueTypeKey:    &incident.Key,
		CustomFields:    map[string]*string{"severity": new("sev2"), "team": new("platform")},
		Subtasks:        []service.BundleSubtaskInput{{Title: "Subtask with team"}},
	})
	if err != nil {
		t.Fatalf("bundle with split parent/subtask fields: %v", err)
	}
	parentMap = nil
	var subMap map[string]string
	if err := json.Unmarshal(res2.Parent.CustomFields, &parentMap); err != nil || !maps.Equal(parentMap, map[string]string{"severity": "sev2"}) {
		t.Fatalf("split parent fields = %s, %v", res2.Parent.CustomFields, err)
	}
	if err := json.Unmarshal(res2.Subtasks[0].CustomFields, &subMap); err != nil || !maps.Equal(subMap, map[string]string{"team": "platform"}) {
		t.Fatalf("split subtask fields = %s, %v", res2.Subtasks[0].CustomFields, err)
	}
}

func TestV090MemberRemovalSerializesReferenceWrites(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 15*time.Second)
	defer cancel()
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	var mu sync.Mutex
	var events []service.Event
	ws.SetPublisher(testEventPublisher(func(event service.Event) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	}))

	for round := range 6 {
		member := createWorkspaceUser(t, f.q, fmt.Sprintf("v090-removed-%d@example.test", round))
		testutil.AddWorkspaceMember(t, f.pool, f.ws, member, service.RoleMember)
		defaultInput := service.IssueTypeInput{
			Name: new(fmt.Sprintf("Member default %d", round)),
			SetDefaultAssignee: true,
			DefaultAssignee:    &service.Actor{Type: service.ActorMember, ID: member},
		}
		typ, err := f.issues.CreateType(ctx, f.ws, defaultInput)
		if err != nil {
			t.Fatal(err)
		}
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new(fmt.Sprintf("Owned %d", round)), OwnerID: new(pgconv.UUID(member)),
		})
		if err != nil {
			t.Fatal(err)
		}
		otherIssue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new(fmt.Sprintf("Assigning owner %d", round)),
		})
		if err != nil {
			t.Fatal(err)
		}

		start, results := make(chan struct{}), make(chan error, 5)
		go func() {
			<-start
			results <- ws.RemoveMember(ctx, f.ws, f.owner, member)
		}()
		go func() {
			<-start
			_, err := f.issues.Update(ctx, f.ws, otherIssue.Identifier, service.IssueInput{OwnerID: new(pgconv.UUID(member))})
			results <- err
		}()
		go func() {
			<-start
			_, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
				Title: new(fmt.Sprintf("Created with owner %d", round)), OwnerID: new(pgconv.UUID(member)),
			})
			results <- err
		}()
		go func() {
			<-start
			_, err := f.issues.UpdateType(ctx, f.ws, typ.ID, defaultInput)
			results <- err
		}()
		go func() {
			<-start
			_, err := f.issues.CreateType(ctx, f.ws, service.IssueTypeInput{
				Name:               new(fmt.Sprintf("Concurrent type %d", round)),
				SetDefaultAssignee: true,
				DefaultAssignee:    &service.Actor{Type: service.ActorMember, ID: member},
			})
			results <- err
		}()
		close(start)
		for range 5 {
			var validation service.ErrValidation
			if err := <-results; err != nil && (!errors.As(err, &validation) || validation.Field != "owner_id" && validation.Field != "default_assignee") {
				t.Fatalf("round %d concurrent member change: %v", round, err)
			}
		}

		var staleOwners, staleTypes int
		if err := f.pool.QueryRow(ctx, `
			SELECT
				(SELECT count(*) FROM issues WHERE workspace_id=$1 AND owner_id=$2),
				(SELECT count(*) FROM issue_types WHERE workspace_id=$1 AND default_assignee_type='member' AND default_assignee_id=$2)`,
			f.ws, member).Scan(&staleOwners, &staleTypes); err != nil {
			t.Fatal(err)
		}
		if staleOwners != 0 || staleTypes != 0 {
			t.Fatalf("round %d left stale owners=%d stale types=%d for removed member %s", round, staleOwners, staleTypes, member)
		}
		if got, err := f.issues.Get(ctx, f.ws, issue.Identifier); err != nil || got.OwnerID.Valid {
			t.Fatalf("round %d stale owner on initial issue: %+v, %v", round, got, err)
		}
	}

	mu.Lock()
	gotEvents := slices.Clone(events)
	mu.Unlock()
	for _, kind := range []string{service.EventMemberChanged, service.EventIssueUpdated, service.EventIssueTypeChanged} {
		if !slices.ContainsFunc(gotEvents, func(event service.Event) bool { return event.Type == kind }) {
			t.Errorf("missing %s in %+v", kind, gotEvents)
		}
	}
}

func TestV090SummonConcurrentIssueChatAndRunWrites(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx, cancel := context.WithTimeout(service.WithMemberActor(t.Context(), f.owner), 20*time.Second)
	defer cancel()
	chats := service.NewChatService(f.pool, f.q, statusClock, f.runs)
	squads := service.NewSquadService(f.pool, f.q, statusClock)
	squad, err := squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name: new("Concurrent responder squad"), Mode: new("leader_dispatch"), LeaderAgentID: &f.agent,
		Members: &[]service.SquadMemberInput{{MemberType: service.ActorAgent, MemberID: f.agent, Role: "lead"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	issue := f.createRunIssue(t, "todo")
	chat, err := chats.Create(ctx, f.ws, f.owner, service.CreateChatInput{AgentID: f.agent, Title: "Concurrent chat"})
	if err != nil {
		t.Fatal(err)
	}
	agentTarget := service.Actor{Type: service.ActorAgent, ID: f.agent}
	squadTarget := service.Actor{Type: service.ActorSquad, ID: squad.ID}
	const rounds = 12
	runIDs := make([]uuid.UUID, rounds)
	for i := range runIDs {
		runIDs[i] = f.seedRun(t, issue.ID)
	}
	operations := map[string]func(int) error{
		"summon": func(i int) error {
			target := agentTarget
			if i%2 == 1 {
				target = squadTarget
			}
			_, err := f.issues.Summon(ctx, chats, f.ws, f.owner, issue.Identifier, target, fmt.Sprintf("Help %d", i))
			return err
		},
		"update issue": func(i int) error {
			var assignee *service.Actor
			switch i % 3 {
			case 0:
				assignee = &agentTarget
			case 1:
				assignee = &squadTarget
			}
			_, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{
				Title: new(fmt.Sprintf("Issue %d", i)), SetAssignee: true, Assignee: assignee,
			})
			return err
		},
		"write chat": func(i int) error {
			_, err := chats.SendMessage(ctx, f.ws, f.owner, chat.ID, service.SendChatMessageInput{
				Body: fmt.Sprintf("Chat message %d", i), ClientOpID: uuid.NewString(),
			})
			return err
		},
		"cancel issue run": func(i int) error {
			_, err := f.runs.CancelRun(ctx, f.ws, runIDs[i])
			return err
		},
	}
	start, results := make(chan struct{}), make(chan error, len(operations))
	for name, write := range operations {
		go func() {
			<-start
			for i := range rounds {
				if err := write(i); err != nil {
					results <- fmt.Errorf("%s, round %d: %w", name, i, err)
					return
				}
			}
			results <- nil
		}()
	}
	close(start)
	for range operations {
		if err := <-results; err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "40P01" {
				t.Errorf("PostgreSQL detected a deadlock: %v", err)
			} else {
				t.Errorf("concurrent write: %v", err)
			}
		}
	}
	summons, err := f.issues.ListSummons(ctx, f.ws, f.owner, issue.Identifier)
	if err != nil || len(summons) != rounds {
		t.Fatalf("committed summons = %d, %v, want %d", len(summons), err, rounds)
	}
}
