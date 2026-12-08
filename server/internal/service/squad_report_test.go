package service_test

import (
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func TestSquadFinalReportReachesIssueSubscribersOnce(t *testing.T) {
	t.Parallel()
	f := newMultiAgentSquadFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	inbox := service.NewInboxService(f.pool, f.q, statusClock)
	f.runs.Inbox = inbox
	f.comments.Inbox = inbox

	addMember := func(email string) uuid.UUID {
		t.Helper()
		id := createWorkspaceUser(t, f.q, email)
		if _, err := f.pool.Exec(ctx, `INSERT INTO members (workspace_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())`, f.ws, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	watcher := addMember("squad-report-watcher@example.com")
	mentioned := addMember("squad-report-mentioned@example.com")
	bystander := addMember("squad-report-bystander@example.com")

	checker := f.createBoundAgent(t, "Report Checker")
	maker := f.createBoundAgent(t, "Report Maker")
	mode := "maker_checker"
	squad, err := f.squads.Create(ctx, f.ws, f.owner, service.SquadInput{
		Name:          new("Report Squad"),
		Mode:          &mode,
		LeaderAgentID: &checker.ID,
		Members: &[]service.SquadMemberInput{
			{MemberType: service.ActorAgent, MemberID: checker.ID, Role: "Checker"},
			{MemberType: service.ActorAgent, MemberID: maker.ID, Role: "Maker"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{
		Title:       new("Report the squad result"),
		StatusKey:   &status,
		SetAssignee: true,
		Assignee:    &service.Actor{Type: service.ActorSquad, ID: squad.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []uuid.UUID{watcher, mentioned} {
		if _, err := f.issues.SetSubscribed(ctx, f.ws, issue.Identifier, user, true); err != nil {
			t.Fatal(err)
		}
	}

	reports := func() map[uuid.UUID][]string {
		t.Helper()
		rows, err := f.pool.Query(ctx, `SELECT user_id, body FROM inbox_items WHERE workspace_id = $1 AND issue_id = $2 AND kind = 'squad_report'`, f.ws, issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[uuid.UUID][]string{}
		for rows.Next() {
			var user uuid.UUID
			var body string
			if err := rows.Scan(&user, &body); err != nil {
				t.Fatal(err)
			}
			out[user] = append(out[user], body)
		}
		return out
	}
	runAs := func(agentID uuid.UUID, body string) service.CreateCommentResult {
		t.Helper()
		queued, _, err := f.runs.List(ctx, f.ws, service.RunListInput{IssueRef: issue.Identifier, Status: "queued"})
		if err != nil || len(queued) != 1 || queued[0].AgentID != agentID {
			t.Fatalf("queued runs = %+v, %v, want one for %s", queued, err, agentID)
		}
		bundle := f.claimByRunID(t, queued[0].ID)
		principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
		if err != nil {
			t.Fatal(err)
		}
		var result service.CreateCommentResult
		if body != "" {
			result, err = f.comments.CreateWithRouting(service.WithRunPrincipal(ctx, principal, bundle.RunToken), f.ws, issue.Identifier,
				service.Actor{Type: service.ActorAgent, ID: agentID}, service.CreateCommentInput{Body: body})
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.runs.FinishRun(ctx, f.ws, f.owner, bundle.Run.ID, protocol.FinishRunRequest{
			RuntimeID: f.runtime.ID, Generation: f.runtime.Generation, Outcome: "completed",
		}); err != nil {
			t.Fatal(err)
		}
		return result
	}

	runAs(maker.ID, "First implementation is ready.")
	if got := reports(); len(got) != 0 {
		t.Fatalf("a member's handoff reached the inbox: %v", got)
	}
	// The leader sends the work back, so the squad has not finished.
	runAs(checker.ID, "Please handle the empty input in "+mentionRunTarget("agent", maker.ID))
	if got := reports(); len(got) != 0 {
		t.Fatalf("a leader handoff that started another run reached the inbox: %v", got)
	}
	runAs(maker.ID, "Handled the empty input.")
	runAs(checker.ID, "Approved: the result is ready for "+mentionRunTarget("member", mentioned)+".")

	got := reports()
	for _, user := range []uuid.UUID{f.owner, watcher} {
		if len(got[user]) != 1 || got[user][0] == "" {
			t.Fatalf("subscriber %s squad reports = %v, want the leader's final comment once", user, got[user])
		}
	}
	if len(got[mentioned]) != 0 || len(got[bystander]) != 0 || len(got) != 2 {
		t.Fatalf("squad reports = %v, want only the two subscribers who were not mentioned", got)
	}
	var mentions int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM inbox_items WHERE workspace_id = $1 AND user_id = $2 AND kind = 'comment_mention'`, f.ws, mentioned).Scan(&mentions); err != nil || mentions != 1 {
		t.Fatalf("mentioned subscriber comment mentions = %d, %v, want 1", mentions, err)
	}
}
