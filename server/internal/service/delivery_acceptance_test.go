package service_test

import (
	"baton/server/internal/service"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProjectlessAgentDeliveryAndReturn(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	reviewer := createWorkspaceUser(t, f.q, "delivery-owner@example.test")
	testutil.AddWorkspaceMember(t, f.pool, f.ws, reviewer, "member")
	owner := pgconv.UUID(reviewer)
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{OwnerID: &owner, Title: new("Delivery"), Assignee: &agent, SetAssignee: true})
	if err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	runCtx := service.WithRunPrincipal(ctx, principal, bundle.RunToken)
	_, err = f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"})
	if err == nil || !strings.Contains(err.Error(), "in_review") {
		t.Fatalf("completion error = %v", err)
	}
	comments := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = comments.Create(runCtx, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Signed delivery"}); err != nil {
		t.Fatal(err)
	}
	moved, err := f.issues.Move(runCtx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"})
	if err != nil || moved.Issue.AssigneeID.Bytes != reviewer {
		t.Fatalf("delivery assignee = %v, %v", moved.Issue.AssigneeID, err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 || rounds[0].SourceRunID.Bytes != bundle.Run.ID || rounds[0].Delivery != "Signed delivery" {
		t.Fatalf("rounds = %+v, %v", rounds, err)
	}
	if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err == nil {
		t.Fatal("pending round was bypassed")
	}
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	if err := ws.RemoveMember(ctx, f.ws, f.owner, reviewer); err != nil {
		t.Fatal(err)
	}
	queue, err := f.issues.MyReviews(ctx, f.ws, f.owner)
	if err != nil || len(queue) != 1 || queue[0].ID != rounds[0].ID {
		t.Fatalf("replacement queue = %v, %v", queue, err)
	}
	returned, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: rounds[0].ID, State: "returned", Reason: "Fix tests"})
	if err != nil || returned.Issue.AssigneeID.Bytes != f.agent {
		t.Fatalf("return = %+v, %v", returned, err)
	}
}

func TestHumanMovesWithoutDeliveryRound(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	for _, key := range []string{"done", "blocked", "cancelled", "in_review"} {
		issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Manual move")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.issues.Move(ctx, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: key}); err != nil {
			t.Fatal(key, err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || len(rounds) != 0 {
			t.Fatal(rounds, err)
		}
	}
}

func TestUnownedAutomatedIssueCompletesWithoutReview(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, agent, service.IssueInput{Title: new("Scheduled work")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.issues.Update(ctx, f.ws, issue.Identifier, service.IssueInput{SetAssignee: true, Assignee: &agent}); err != nil {
		t.Fatal(err)
	}
	bundle := f.claimCollaborationRun(t)
	if bundle.Issue.DeliveryStatus != "done" {
		t.Fatal(bundle.Issue.DeliveryStatus)
	}
	f.startSteerable(t, bundle.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, bundle.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(service.WithRunPrincipal(ctx, principal, bundle.RunToken), f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "done"}); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 0 {
		t.Fatal(rounds, err)
	}
}

type acceptanceHub struct {
	call func(protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error)
}

func (h acceptanceHub) IsConnected(protocol.RuntimeTarget) bool { return true }
func (h acceptanceHub) CallRPC(_ context.Context, _ protocol.RuntimeTarget, method string, raw json.RawMessage, _ time.Duration) (protocol.RPCResponsePayload, error) {
	var req protocol.ReadyPullRequestRequest
	if method != protocol.RPCReadyPullRequest || json.Unmarshal(raw, &req) != nil {
		return protocol.RPCResponsePayload{}, errors.New("wrong RPC")
	}
	return h.call(req)
}

func pendingDeliveryPR(t *testing.T, f runFixture) (service.Issue, db.IssueReview, *service.VCSPRService) {
	t.Helper()
	ctx := service.WithMemberActor(t.Context(), f.owner)
	agent := service.Actor{Type: "agent", ID: f.agent}
	issue, err := f.issues.Create(ctx, f.ws, f.actor, service.IssueInput{Title: new("Ship"), Assignee: &agent, SetAssignee: true})
	if err != nil {
		t.Fatal(err)
	}
	b := f.claimCollaborationRun(t)
	f.startSteerable(t, b.Run.ID)
	principal, err := f.runs.AuthenticateRunToken(ctx, b.RunToken)
	if err != nil {
		t.Fatal(err)
	}
	rc := service.WithRunPrincipal(ctx, principal, b.RunToken)
	c := service.NewCommentService(f.pool, f.q, statusClock, service.CommentHooks{})
	if _, err = c.Create(rc, f.ws, issue.Identifier, agent, service.CreateCommentInput{Body: "Ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.issues.Move(rc, f.ws, issue.Identifier, service.IssueMoveInput{StatusKey: "in_review"}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.runs.FinishRun(ctx, f.ws, f.owner, b.Run.ID, f.finishRequest("completed", "")); err != nil {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || len(rounds) != 1 {
		t.Fatal(rounds, err)
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	ws := service.NewWorkspaceService(f.pool, f.q, statusClock)
	ws.SetJWTSecret(key)
	if _, err = ws.UpdateCodeSettings(ctx, f.ws, f.actor, service.UpdateWorkspaceCodeSettingsInput{VCSWebhookSecret: new("hook-key")}); err != nil {
		t.Fatal(err)
	}
	vcs := service.NewVCSPRService(f.pool, f.q, f.issues, nil, key, statusClock)
	vcs.UpsertFromShipRun(ctx, f.ws, issue.ID, "https://github.com/acme/demo/pull/12", "baton/task")
	return issue, rounds[0], vcs
}
func mergeDeliveryPR(t *testing.T, f runFixture, issue service.Issue, vcs *service.VCSPRService, n int) {
	t.Helper()
	ws, err := f.q.GetWorkspaceByID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(fmt.Sprintf(`{"action":"closed","repository":{"full_name":"acme/demo"},"pull_request":{"number":%d,"title":"%s","html_url":"https://github.com/acme/demo/pull/%d","state":"closed","merged":true,"head":{"ref":"baton/task"}}}`, n, issue.Identifier, n))
	mac := hmac.New(sha256.New, []byte("hook-key"))
	mac.Write(payload)
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "pull_request")
	headers.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	if _, err := vcs.HandleWebhook(t.Context(), ws.Slug, headers, payload); err != nil {
		t.Fatal(err)
	}
}
func TestDeliveryApprovalRaceTimeoutAndAllPRsMerged(t *testing.T) {
	f := newRunFixture(t)
	ctx := service.WithMemberActor(t.Context(), f.owner)
	issue, r, vcs := pendingDeliveryPR(t, f)
	vcs.UpsertFromShipRun(ctx, f.ws, issue.ID, "https://github.com/acme/demo/pull/13", "baton/task2")
	decide := func(state string) error {
		_, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, service.ReviewDecision{ID: r.ID, State: state, Reason: "Reviewed"})
		return err
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	f.issues.DaemonRPC = service.NewDaemonRPCService(f.q, acceptanceHub{func(req protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error) {
		if _, ok := req.Env["TEST_SECRET"]; ok {
			t.Error("unrelated credential sent")
		}
		close(entered)
		<-release
		return protocol.RPCResponsePayload{}, protocol.ErrRPCTimeout
	}}, nil, statusClock)
	first := make(chan error, 1)
	go func() { first <- decide("approved") }()
	select {
	case <-entered:
	case err := <-first:
		t.Fatal("RPC skipped", err)
	case <-time.After(5 * time.Second):
		t.Fatal("RPC did not start")
	}
	for _, state := range []string{"approved", "returned", "cancelled"} {
		if err := decide(state); !errors.Is(err, service.ErrReviewConflict) {
			t.Fatal(state, err)
		}
	}
	close(release)
	if err := <-first; !errors.Is(err, service.ErrRPCTimeout) {
		t.Fatal(err)
	}
	rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || rounds[0].State != "pending" || rounds[0].ProcessingID.Valid {
		t.Fatal(rounds, err)
	}
	f.issues.DaemonRPC = service.NewDaemonRPCService(f.q, acceptanceHub{func(protocol.ReadyPullRequestRequest) (protocol.RPCResponsePayload, error) {
		return protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{"ready":true}`)}, nil
	}}, nil, statusClock)
	if err := decide("approved"); err != nil {
		t.Fatal(err)
	}
	rounds, err = f.issues.Reviews(ctx, f.ws, issue.Identifier)
	if err != nil || !rounds[0].WaitingForMerge || rounds[0].State != "approved" {
		t.Fatal(rounds, err)
	}
	for _, tc := range []struct {
		number int
		want   string
	}{{12, "in_review"}, {13, "done"}} {
		mergeDeliveryPR(t, f, issue, vcs, tc.number)
		row, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || row.StatusKey != tc.want {
			t.Fatal(row.StatusKey, err)
		}
	}
}

func TestDeliveryOfflineApproveOnlyAndEarlyMerge(t *testing.T) {
	for _, only := range []bool{true, false} {
		f := newRunFixture(t)
		ctx := service.WithMemberActor(t.Context(), f.owner)
		issue, r, vcs := pendingDeliveryPR(t, f)
		d := service.ReviewDecision{ID: r.ID, State: "approved"}
		if _, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, d); !errors.Is(err, service.ErrRuntimeOffline) {
			t.Fatal(err)
		}
		if only {
			d.ApproveOnly = true
			res, err := f.issues.DecideReview(ctx, f.ws, issue.Identifier, d)
			if err != nil || res.Issue.StatusKey != "in_review" {
				t.Fatal(res, err)
			}
		}
		mergeDeliveryPR(t, f, issue, vcs, 12)
		row, err := f.issues.Get(ctx, f.ws, issue.Identifier)
		if err != nil || row.StatusKey != "done" {
			t.Fatal(row.StatusKey, err)
		}
		rounds, err := f.issues.Reviews(ctx, f.ws, issue.Identifier)
		if err != nil || rounds[0].State != "approved" {
			t.Fatal(rounds, err)
		}
	}
}
