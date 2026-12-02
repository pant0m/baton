package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrDeliveryRunning = errors.New("delivery is still being published")
var ErrPullRequestReady = errors.New("could not mark pull request ready")

type reviewPRClaim struct {
	round     db.IssueReview
	token     uuid.UUID
	runtimeID uuid.UUID
	requests  []protocol.ReadyPullRequestRequest
	ids       []uuid.UUID
}

func reviewProcessing(r db.IssueReview, now time.Time) bool {
	return r.ProcessingID.Valid && r.ProcessingUntil.Time.After(now)
}

func (s *IssueService) claimReviewPR(ctx context.Context, q *db.Queries, row db.Issue, r db.IssueReview, only bool) (*reviewPRClaim, error) {
	prs, err := q.ListIssuePullRequests(ctx, db.ListIssuePullRequestsParams{WorkspaceID: row.WorkspaceID, IssueID: row.ID})
	if err != nil {
		return nil, err
	}
	auto := slices.ContainsFunc(prs, func(pr db.IssuePullRequest) bool { return pr.LinkSource == "ship" })
	if !auto && row.ProjectID.Valid {
		project, err := loadRunProject(ctx, q, row.WorkspaceID, row.ProjectID.Bytes)
		if err != nil {
			return nil, err
		}
		auto = project != nil && slices.ContainsFunc(project.Resources, func(res protocol.ProjectResourceSnapshot) bool { return res.AutoPR })
	}
	if !auto {
		return nil, nil
	}
	run, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: row.WorkspaceID, ID: r.SourceRunID.Bytes})
	if err != nil {
		return nil, err
	}
	if !terminalRun(run.Status) {
		return nil, ErrDeliveryRunning
	}
	if run.PrUrl != "" && !slices.ContainsFunc(prs, func(pr db.IssuePullRequest) bool { return pr.Url == run.PrUrl }) {
		parsed, err := ParsePullRequestURL(run.PrUrl)
		if err != nil {
			return nil, err
		}
		pr, err := q.UpsertIssuePullRequest(ctx, db.UpsertIssuePullRequestParams{WorkspaceID: row.WorkspaceID, IssueID: row.ID, Provider: parsed.Provider, Number: parsed.Number, RepoFullName: parsed.RepoFullName, Url: parsed.URL, Title: fmt.Sprintf("PR #%d", parsed.Number), HeadBranch: run.BranchName, State: "draft", LinkSource: "ship", CiStatus: "unknown", CreatedAt: s.now()})
		if err != nil {
			return nil, err
		}
		prs = append(prs, pr)
	}
	if len(prs) == 0 {
		return nil, nil
	}
	claim := &reviewPRClaim{round: r, token: uuid.New(), runtimeID: run.RuntimeID.Bytes}
	if !only {
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: row.WorkspaceID, ID: run.AgentID})
		if err != nil {
			return nil, err
		}
		env, err := resolveAgentEnvVarsTx(ctx, q, row.WorkspaceID, agent.ID, agent.EnvVars, s.Runs.masterKey)
		if err != nil {
			return nil, err
		}
		for _, pr := range prs {
			if pr.State == "closed" || pr.State == "merged" {
				continue
			}
			selected := map[string]string{}
			keys := []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_API_URL"}
			if pr.Provider == "gitlab" {
				keys = []string{"GITLAB_TOKEN", "GITLAB_API_URL"}
			}
			for _, key := range keys {
				if env[key] != "" {
					selected[key] = env[key]
				}
			}
			claim.requests = append(claim.requests, protocol.ReadyPullRequestRequest{URL: pr.Url, Provider: pr.Provider, Repo: pr.RepoFullName, Number: pr.Number, Env: selected})
			claim.ids = append(claim.ids, pr.ID)
		}
	}
	err = q.SetReviewProcessing(ctx, db.SetReviewProcessingParams{WorkspaceID: row.WorkspaceID, IssueID: row.ID, ID: r.ID, ProcessingID: pgconv.UUID(claim.token), ProcessingUntil: pgconv.Timestamptz(s.now().Add(time.Minute))})
	return claim, err
}

func (s *IssueService) finishReviewPR(ctx context.Context, actor Actor, claim *reviewPRClaim, d ReviewDecision) (IssueMoveResult, error) {
	r := claim.round
	callCtx, cancel := context.WithTimeout(ctx, daemonRPCTimeout)
	defer cancel()
	var remoteErr error
	for _, req := range claim.requests {
		if s.DaemonRPC == nil {
			remoteErr = ErrRuntimeOffline
			break
		}
		ready, err := callDaemon[protocol.ReadyPullRequestResponse](callCtx, s.DaemonRPC, r.WorkspaceID, claim.runtimeID, protocol.RPCReadyPullRequest, req, daemonRPCTimeout)
		if err != nil || !ready.Ready {
			remoteErr = ErrPullRequestReady
			if errors.Is(err, ErrRuntimeOffline) || errors.Is(err, ErrRuntimeNotFound) {
				remoteErr = ErrRuntimeOffline
			}
			if errors.Is(err, ErrRPCTimeout) || errors.Is(err, context.DeadlineExceeded) {
				remoteErr = ErrRPCTimeout
			}
			break
		}
	}
	finalize, cancelFinalize := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelFinalize()
	var result IssueMoveResult
	err := pgx.BeginFunc(finalize, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(finalize, q, r.WorkspaceID); err != nil {
			return err
		}
		row, err := q.LockIssueForWrite(finalize, db.LockIssueForWriteParams{WorkspaceID: r.WorkspaceID, ID: r.IssueID})
		if err != nil {
			return err
		}
		current, err := q.GetIssueReview(finalize, db.GetIssueReviewParams{WorkspaceID: r.WorkspaceID, IssueID: r.IssueID, ID: r.ID})
		if err != nil {
			return err
		}
		if current.ProcessingID != pgconv.UUID(claim.token) || current.State != "pending" || row.StatusKey != r.StatusKey {
			return ErrReviewConflict
		}
		if remoteErr == nil && !d.ApproveOnly {
			linked, err := q.ListIssuePullRequests(finalize, db.ListIssuePullRequestsParams{WorkspaceID: r.WorkspaceID, IssueID: r.IssueID})
			if err != nil {
				return err
			}
			if len(linked) == 0 || slices.ContainsFunc(linked, func(pr db.IssuePullRequest) bool {
				return (pr.State == "open" || pr.State == "draft") && !slices.Contains(claim.ids, pr.ID)
			}) {
				remoteErr = ErrReviewConflict
			}
		}
		if err := q.SetReviewProcessing(finalize, db.SetReviewProcessingParams{WorkspaceID: r.WorkspaceID, IssueID: r.IssueID, ID: r.ID, WaitingForMerge: remoteErr == nil}); err != nil {
			return err
		}
		if remoteErr != nil {
			return nil
		}
		for _, id := range claim.ids {
			if err := q.MarkLinkedPullRequestReady(finalize, db.MarkLinkedPullRequestReadyParams{WorkspaceID: r.WorkspaceID, IssueID: r.IssueID, ID: id, UpdatedAt: s.now()}); err != nil {
				return err
			}
		}
		for _, req := range claim.requests {
			d.readyPRs = append(d.readyPRs, req.Number)
		}
		if _, err := signReview(finalize, q, actor, row, current, Step{}, nil, d, s.now()); err != nil {
			return err
		}
		ws, err := issueWorkspace(finalize, q, r.WorkspaceID)
		if err != nil {
			return err
		}
		result.Issue, err = readIssueDetailWithAttachments(finalize, q, ws.IssuePrefix, row)
		return err
	})
	if err != nil {
		return result, err
	}
	if remoteErr != nil {
		return result, remoteErr
	}
	s.publish(r.WorkspaceID, actor, EventActivityCreated, r.IssueID)
	s.publish(r.WorkspaceID, actor, EventIssueUpdated, result.Issue)
	return result, nil
}

// Recheck the whole linked set under the workspace lock before moving the issue.
func allPRsMerged(ctx context.Context, q *db.Queries, row db.Issue) (bool, error) {
	prs, err := q.ListIssuePullRequests(ctx, db.ListIssuePullRequestsParams{WorkspaceID: row.WorkspaceID, IssueID: row.ID})
	if err != nil {
		return false, fmt.Errorf("read linked pull requests: %w", err)
	}
	return len(prs) > 0 && !slices.ContainsFunc(prs, func(pr db.IssuePullRequest) bool { return pr.State != "merged" }), nil
}
