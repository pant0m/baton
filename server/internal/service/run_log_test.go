package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestRunEventAcknowledgementReplayAndPaging(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	run := f.seedRun(t, f.createRunIssue(t, "todo").ID)
	f.mustClaim(t, run)
	event := func(seq int64, kind, payload string) protocol.RunEventItem {
		return protocol.RunEventItem{Seq: seq, Kind: kind, Payload: json.RawMessage(payload)}
	}
	ingest := func(items ...protocol.RunEventItem) (protocol.EventsBatchResponse, error) {
		t.Helper()
		return f.runs.IngestEvents(ctx, f.ws, f.owner, run, protocol.EventsBatchRequest{
			RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, Events: items,
		})
	}
	expectBatch := func(inserted int, ack int64, items ...protocol.RunEventItem) {
		t.Helper()
		if got, err := ingest(items...); err != nil || got.Inserted != inserted || got.AckedSeq != ack {
			t.Fatalf("ingest = %+v, %v, want inserted %d ack %d", got, err, inserted, ack)
		}
	}
	expectPage := func(after int64, limit int32, more bool, want ...int64) {
		t.Helper()
		page, err := f.runs.ListEvents(ctx, f.ws, run, after, limit)
		if err != nil || len(page.Events) != len(want) || page.HasMore != more {
			t.Fatalf("page after %d = %+v, %v, want %v (more=%v)", after, page, err, want, more)
		}
		next := after
		for i, seq := range want {
			if page.Events[i].Seq != seq {
				t.Errorf("event %d has sequence %d, want %d", i, page.Events[i].Seq, seq)
			}
			next = seq
		}
		if page.NextAfterSeq != next {
			t.Fatalf("cursor = %d, want %d", page.NextAfterSeq, next)
		}
	}

	third := event(3, "message", `{"text":"third","turn":1}`)
	expectBatch(1, 0, third)
	expectBatch(0, 0, event(3, "message", `{ "turn": 1, "text": "third" }`))
	expectPage(0, 200, false)

	first := event(1, "status", `{"state":"running"}`)
	expectBatch(1, 1, first, first)
	expectPage(0, 1, false, 1)
	expectPage(1, 200, false)
	second := event(2, "other", `{"type":"future_cli_event","details":{"text":"second"}}`)
	expectBatch(1, 3, second)
	expectBatch(0, 3, first, second, third)
	expectPage(0, 2, true, 1, 2)
	expectPage(2, 2, false, 3)

	fourth := event(4, "tool_start", `{}`)
	for _, conflict := range []protocol.RunEventItem{event(3, "error", string(third.Payload)), event(3, "message", `{"text":"changed"}`)} {
		if _, err := ingest(fourth, conflict); !errors.Is(err, service.ErrEventSequenceConflict) {
			t.Fatalf("conflicting batch = %v", err)
		}
		expectPage(3, 200, false)
	}
	for _, bad := range [][]protocol.RunEventItem{
		nil, make([]protocol.RunEventItem, 201), {event(0, "message", `{}`)},
		{event(4, "missing-kind", `{}`)}, {event(4, "message", `{`)}, {event(4, "message", `"\u0000"`)},
	} {
		var validation service.ErrValidation
		if _, err := ingest(bad...); !errors.As(err, &validation) || validation.Field != "events" {
			t.Fatalf("invalid batch returned %v", err)
		}
	}
	stored, err := f.runs.Get(ctx, f.ws, run)
	if err != nil || stored.AckedSeq != 3 {
		t.Fatalf("stored watermark = %d, %v", stored.AckedSeq, err)
	}
	if _, err := f.runs.ListEvents(ctx, uuid.New(), run, 0, 200); !errors.Is(err, service.ErrRunNotFound) {
		t.Fatalf("cross-workspace event read = %v", err)
	}
}

func TestRunUsageOrderingAndSessionFences(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := t.Context()
	issue := f.createRunIssue(t, "todo")
	run := f.seedRun(t, issue.ID)
	f.mustClaim(t, run)
	req := protocol.UsageReportRequest{
		RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation,
		Usage: []protocol.UsageSnapshot{
			{Provider: "provider", Model: "known", TotalTokens: 100, ObservationSeq: 3, CostUSD: new(0.0)},
			{Provider: "provider", Model: "unknown", TotalTokens: 10, ObservationSeq: 1},
		},
	}
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, run, req); err != nil {
		t.Fatal(err)
	}
	req.Usage = []protocol.UsageSnapshot{{Provider: "provider", Model: "known", TotalTokens: 60, ObservationSeq: 2}}
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, run, req); err != nil {
		t.Fatal(err)
	}
	rows, err := f.runs.ListUsage(ctx, f.ws, run)
	if err != nil || len(rows) != 2 || rows[0].ObservationSeq != 3 || rows[0].TotalTokens != 100 ||
		rows[0].CostUSD == nil || *rows[0].CostUSD != 0 || rows[1].CostUSD != nil {
		t.Fatalf("usage after stale report = %+v, %v", rows, err)
	}

	session := protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, SessionID: "continuation"}
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, run, session); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "line\nbreak", "control\u0085", strings.Repeat("é", 129)} {
		bad := session
		bad.SessionID = invalid
		var validation service.ErrValidation
		if err := f.runs.UpdateSession(ctx, f.ws, f.owner, run, bad); !errors.As(err, &validation) || validation.Field != "session_id" {
			t.Fatalf("invalid session returned %v", err)
		}
	}
	stale := session
	stale.Generation++
	stale.SessionID = "stale"
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, run, stale); !errors.Is(err, service.ErrStaleGeneration) {
		t.Fatalf("stale session update = %v", err)
	}
	if err := f.runs.UpdateSession(ctx, f.ws, uuid.New(), run, session); !errors.Is(err, service.ErrRuntimeForbidden) {
		t.Fatalf("wrong runtime owner session update = %v", err)
	}

	if _, err := f.runs.CancelRun(ctx, f.ws, run); err != nil {
		t.Fatal(err)
	}
	late := session
	late.SessionID = "late"
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, run, late); !errors.Is(err, service.ErrRunNotActive) {
		t.Fatalf("late session update = %v", err)
	}
	if err := f.runs.ReportUsage(ctx, f.ws, f.owner, run, req); !errors.Is(err, service.ErrRunNotActive) {
		t.Fatalf("late usage report = %v", err)
	}
	eventReq := protocol.EventsBatchRequest{RuntimeID: session.RuntimeID, Generation: session.Generation,
		Events: []protocol.RunEventItem{{Seq: 1, Kind: "message", Payload: json.RawMessage(`{}`)}}}
	if _, err := f.runs.IngestEvents(ctx, f.ws, f.owner, run, eventReq); !errors.Is(err, service.ErrRunNotActive) {
		t.Fatalf("late event report = %v", err)
	}
	row, err := f.runs.Get(ctx, f.ws, run)
	if err != nil || row.SessionID != session.SessionID {
		t.Fatalf("run session = %q, %v", row.SessionID, err)
	}
	saved, err := f.q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: f.ws, AgentID: f.agent, IssueID: issue.ID, RuntimeID: session.RuntimeID})
	if err != nil || saved.RuntimeID != session.RuntimeID || saved.SessionID != session.SessionID {
		t.Fatalf("saved continuation = %+v, %v", saved, err)
	}
	next := f.mustClaim(t, f.seedRun(t, issue.ID))
	if next.Run.SessionID != session.SessionID {
		t.Fatalf("claimed continuation = %q", next.Run.SessionID)
	}
}

func TestReplacementMainSessionRecordsSyncPosition(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	issue := f.createRunIssue(t, "todo")
	id := f.seedRun(t, issue.ID)
	f.mustClaim(t, id)
	ctx := t.Context()
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, id, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, id, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, MainTurn: new(false), SessionID: "repair-only"}); err != nil {
		t.Fatal(err)
	}
	row, err := f.runs.Get(ctx, f.ws, id)
	if err != nil || row.SessionID != "" {
		t.Fatalf("focused turn published session: %q, %v", row.SessionID, err)
	}
	for _, sid := range []string{"old", "fresh"} {
		if err := f.runs.UpdateSession(ctx, f.ws, f.owner, id, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, MainTurn: new(true), SessionID: sid}); err != nil {
			t.Fatal(err)
		}
	}
	req := f.finishRequest("completed", "")
	req.SessionID, req.PromptAccepted = "fresh", true
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, id, req); err != nil {
		t.Fatal(err)
	}
	saved, err := f.q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: f.ws, IssueID: issue.ID, AgentID: f.agent, RuntimeID: f.claim.RuntimeID})
	if err != nil || saved.SessionID != "fresh" || saved.SyncedDescriptionSha == "" || saved.SyncedStatusKey != "todo" {
		t.Fatalf("replacement fresh session lost sync position = %+v, %v", saved, err)
	}
	var closed []string
	f.runs.OnCloseSession = func(ws, rt uuid.UUID, sid string) {
		if ws != f.ws || rt != f.claim.RuntimeID {
			t.Fatal("incorrect runtime")
		}
		closed = append(closed, sid)
	}
	f.runs.CloseParkedSessions(service.Event{Type: service.EventAgentChanged, WorkspaceID: f.ws, Value: f.agent})
	if len(closed) != 1 || closed[0] != "fresh" {
		t.Fatalf("configuration change closed %v", closed)
	}
	closed = nil
	f.runs.CloseAgentSessions(f.ws, []uuid.UUID{f.agent})
	if len(closed) != 1 || closed[0] != "fresh" {
		t.Fatalf("app access change closed %v", closed)
	}
}

func TestFreshFallbackSessionPreservesCommentsAndNextTurnDeltaSync(t *testing.T) {
	t.Parallel()
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	actor := service.Actor{Type: service.ActorMember, ID: f.owner}
	issue := f.createRunIssue(t, "todo")

	// Comment written before Turn 1.
	if _, err := comments.Create(ctx, f.ws, issue.Identifier, actor, service.CreateCommentInput{Body: "Comment 1 before first run"}); err != nil {
		t.Fatal(err)
	}
	run1 := f.seedRun(t, issue.ID)
	b1 := f.mustClaim(t, run1)
	if len(b1.Issue.Comments) != 1 || !strings.Contains(b1.Issue.Comments[0].Body, "Comment 1 before first run") {
		t.Errorf("fresh Turn 1 bundle carried no task comments: Comments=%+v", b1.Issue.Comments)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run1, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}
	fin1 := f.finishRequest("completed", "")
	fin1.SessionID, fin1.PromptAccepted = "sess-1", true
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, run1, fin1); err != nil {
		t.Fatal(err)
	}

	// Comment written between Turn 1 and Turn 2.
	if _, err := comments.Create(ctx, f.ws, issue.Identifier, actor, service.CreateCommentInput{Body: "Comment 2 between turns"}); err != nil {
		t.Fatal(err)
	}
	run2 := f.seedRun(t, issue.ID)
	b2 := f.mustClaim(t, run2)
	if b2.Run.SessionID != "sess-1" || !b2.Issue.SessionSynced || len(b2.Issue.DeltaComments) != 1 || !strings.Contains(b2.Issue.DeltaComments[0].Body, "Comment 2 between turns") {
		t.Fatalf("Turn 2 claim delta = %+v", b2.Issue)
	}
	if len(b2.Issue.Comments) != 2 || !strings.Contains(b2.Issue.Comments[0].Body, "Comment 1 before first run") || !strings.Contains(b2.Issue.Comments[1].Body, "Comment 2 between turns") {
		t.Fatalf("Turn 2 full comments for fresh fallback = %+v", b2.Issue.Comments)
	}
	if _, err := f.runs.StartRun(ctx, f.ws, f.owner, run2, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
		t.Fatal(err)
	}

	// Turn 2 falls back to a fresh session "sess-2" with full context and completes.
	if err := f.runs.UpdateSession(ctx, f.ws, f.owner, run2, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, MainTurn: new(true), SessionID: "sess-2"}); err != nil {
		t.Fatal(err)
	}
	fin2 := f.finishRequest("completed", "")
	fin2.SessionID, fin2.PromptAccepted = "sess-2", true
	if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, run2, fin2); err != nil {
		t.Fatal(err)
	}

	// Comment written between Turn 2 and Turn 3 must appear in Turn 3's delta without repeating unchanged spec!
	if _, err := comments.Create(ctx, f.ws, issue.Identifier, actor, service.CreateCommentInput{Body: "Comment 3 after fallback"}); err != nil {
		t.Fatal(err)
	}
	run3 := f.seedRun(t, issue.ID)
	b3 := f.mustClaim(t, run3)
	if b3.Run.SessionID != "sess-2" || !b3.Issue.SessionSynced || b3.Issue.DescriptionChanged {
		t.Fatalf("Turn 3 after fallback lost sync position: SessionSynced=%v DescriptionChanged=%v", b3.Issue.SessionSynced, b3.Issue.DescriptionChanged)
	}
	if len(b3.Issue.DeltaComments) != 1 || !strings.Contains(b3.Issue.DeltaComments[0].Body, "Comment 3 after fallback") {
		t.Fatalf("Turn 3 delta comments = %+v, want Comment 3 after fallback", b3.Issue.DeltaComments)
	}
}

func TestFinishRunKeepSessionDecision(t *testing.T) {
	t.Parallel()
	runCase := func(t *testing.T, mutate func(t *testing.T, f runFixture, issue service.Issue)) bool {
		t.Helper()
		f := newRunFixture(t)
		ctx := t.Context()
		assignee := service.Actor{Type: service.ActorAgent, ID: f.agent}
		status := "backlog"
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
			Title: new("Warm keep check"), StatusKey: &status, Assignee: &assignee,
		})
		if err != nil {
			t.Fatal(err)
		}
		runID := f.seedRun(t, issue.ID)
		f.mustClaim(t, runID)
		if _, err := f.runs.StartRun(ctx, f.ws, f.owner, runID, protocol.StartRunRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation}); err != nil {
			t.Fatal(err)
		}
		if err := f.runs.UpdateSession(ctx, f.ws, f.owner, runID, protocol.SessionUpdateRequest{RuntimeID: f.claim.RuntimeID, Generation: f.claim.Generation, MainTurn: new(true), SessionID: "warm-sess"}); err != nil {
			t.Fatal(err)
		}
		if mutate != nil {
			mutate(t, f, issue)
		}
		fin := f.finishRequest("completed", "")
		fin.SessionID, fin.PromptAccepted = "warm-sess", true
		resp, err := f.runs.FinishRun(ctx, f.ws, f.owner, runID, fin)
		if err != nil {
			t.Fatal(err)
		}
		return resp.KeepSession
	}

	if !runCase(t, nil) {
		t.Errorf("open task still assigned to unchanged agent/runtime: KeepSession=false, want true")
	}
	if runCase(t, func(t *testing.T, f runFixture, issue service.Issue) {
		ctx := service.WithMemberActor(t.Context(), f.owner)
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
			t.Fatal(err)
		}
	}) {
		t.Errorf("task moved to done during turn: KeepSession=true, want false")
	}
	if runCase(t, func(t *testing.T, f runFixture, issue service.Issue) {
		ctx := service.WithMemberActor(t.Context(), f.owner)
		if _, err := f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "cancelled"}); err != nil {
			t.Fatal(err)
		}
	}) {
		t.Errorf("task moved to cancelled during turn: KeepSession=true, want false")
	}
	if runCase(t, func(t *testing.T, f runFixture, issue service.Issue) {
		ctx := service.WithMemberActor(t.Context(), f.owner)
		other := service.Actor{Type: service.ActorMember, ID: f.owner}
		if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{Assignee: &other}); err != nil {
			t.Fatal(err)
		}
	}) {
		t.Errorf("task handed over to another assignee during turn: KeepSession=true, want false")
	}
	if runCase(t, func(t *testing.T, f runFixture, issue service.Issue) {
		if _, err := f.agents.Update(t.Context(), f.ws, f.agent, service.AgentInput{Model: new("claude-opus-4-6")}); err != nil {
			t.Fatal(err)
		}
	}) {
		t.Errorf("agent configuration changed since claim: KeepSession=true, want false")
	}
	if runCase(t, func(t *testing.T, f runFixture, issue service.Issue) {
		var unbound pgtype.UUID
		if _, err := f.agents.Update(t.Context(), f.ws, f.agent, service.AgentInput{RuntimeID: &unbound}); err != nil {
			t.Fatal(err)
		}
	}) {
		t.Errorf("agent runtime changed since claim: KeepSession=true, want false")
	}
}
