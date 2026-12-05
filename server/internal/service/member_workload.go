package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type MemberOverview struct {
	Member db.GetMemberProfileRow       `json:"member"`
	Issues []db.ListMemberWorkIssuesRow `json:"issues"`
	Agents []db.ListWorkloadAgentsRow   `json:"agents"`
}

func (s *WorkspaceService) MemberOverview(ctx context.Context, wsID, userID uuid.UUID) (MemberOverview, error) {
	viewer, ok := ViewerFromContext(ctx)
	if !ok || viewer.Role == RoleGuest {
		return MemberOverview{}, ErrMemberForbidden
	}
	var out MemberOverview
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		member, err := q.GetMemberProfile(ctx, db.GetMemberProfileParams{WorkspaceID: wsID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMemberNotFound
		}
		if err != nil {
			return fmt.Errorf("get member profile: %w", err)
		}
		out.Member = member
		out.Issues, err = q.ListMemberWorkIssues(ctx, db.ListMemberWorkIssuesParams{WorkspaceID: wsID, UserID: userID, ViewerID: viewer.UserID})
		if err != nil {
			return fmt.Errorf("get member issues: %w", err)
		}
		out.Agents, err = q.ListWorkloadAgents(ctx, db.ListWorkloadAgentsParams{WorkspaceID: wsID, ViewerID: viewer.UserID,
			CreatorID: pgconv.UUID(userID), OnlineSince: s.now().Add(-runtimeOnlineWindow)})
		if err != nil {
			return fmt.Errorf("get member agents: %w", err)
		}
		return nil
	})
	return out, err
}

type SquadMemberWorkload struct {
	Online         bool                         `json:"online"`
	ActiveRunCount int64                        `json:"active_run_count"`
	IssueCount     int64                        `json:"issue_count"`
	Issues         []db.ListMemberWorkIssuesRow `json:"issues"`
}

func loadSquadWorkload(ctx context.Context, q *db.Queries, squad *SquadResponse, now time.Time) error {
	viewer, ok := ViewerFromContext(ctx)
	_, run := RunPrincipalFrom(ctx)
	if !ok || run || viewer.Role == RoleGuest {
		return nil
	}
	var agents []uuid.UUID
	work := make(map[Actor]*SquadMemberWorkload, len(squad.Members))
	for i := range squad.Members {
		m := &squad.Members[i]
		m.Workload = &SquadMemberWorkload{Issues: []db.ListMemberWorkIssuesRow{}}
		work[Actor{Type: m.MemberType, ID: m.MemberID}] = m.Workload
		if m.MemberType == ActorAgent {
			agents = append(agents, m.MemberID)
		}
	}
	statuses, err := q.ListWorkloadAgents(ctx, db.ListWorkloadAgentsParams{WorkspaceID: squad.WorkspaceID, ViewerID: viewer.UserID,
		AgentIds: agents, OnlineSince: now.Add(-runtimeOnlineWindow)})
	if err != nil {
		return fmt.Errorf("read squad agent workload: %w", err)
	}
	for _, status := range statuses {
		w := work[Actor{Type: ActorAgent, ID: status.ID}]
		w.Online, w.ActiveRunCount = status.Online, status.ActiveRunCount
	}
	issues, err := q.ListSquadMemberWorkIssues(ctx, db.ListSquadMemberWorkIssuesParams{WorkspaceID: squad.WorkspaceID, SquadID: squad.ID, ViewerID: viewer.UserID})
	if err != nil {
		return fmt.Errorf("read squad member issues: %w", err)
	}
	for _, issue := range issues {
		w := work[Actor{Type: issue.MemberType, ID: issue.MemberID}]
		w.IssueCount = issue.IssueCount
		w.Issues = append(w.Issues, db.ListMemberWorkIssuesRow{ID: issue.ID, Identifier: issue.Identifier, Title: issue.Title})
	}
	return nil
}
