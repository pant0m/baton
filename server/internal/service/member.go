package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrMemberNotFound  = errors.New("workspace member not found")
	ErrMemberForbidden = errors.New("workspace member change is forbidden")
	ErrLastOwner       = errors.New("workspace must retain at least one owner")
)

func (s *WorkspaceService) UpdateMemberRole(ctx context.Context, wsID, actorID, userID uuid.UUID, role string) (db.ListWorkspaceMembersRow, error) {
	if role != RoleOwner && role != RoleAdmin && role != RoleMember && role != RoleGuest {
		return db.ListWorkspaceMembersRow{}, ErrValidation{Field: "role", Message: "role must be owner, admin, member, or guest"}
	}
	var result db.ListWorkspaceMembersRow
	promoted := false
	err := s.changeMember(ctx, wsID, actorID, userID, role, func(q *db.Queries, member db.Member) error {
		// Guests join through a guest invite; a member keeps the work they already own.
		if role == RoleGuest && member.Role != RoleGuest {
			return ErrValidation{Field: "role", Message: "a member cannot become a guest; invite a guest instead"}
		}
		user, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		promoted = member.Role == RoleGuest && role != RoleGuest
		if member.Role != role {
			member, err = q.UpdateMemberRole(ctx, db.UpdateMemberRoleParams{WorkspaceID: wsID, UserID: userID, Role: role})
			if err != nil {
				return err
			}
		}
		result = db.ListWorkspaceMembersRow{UserID: userID, Name: user.Name, Email: user.Email, Avatar: user.Avatar, Role: role, CreatedAt: member.CreatedAt}
		if role == RoleGuest {
			result.ProjectCount, err = q.CountMemberProjects(ctx, db.CountMemberProjectsParams{WorkspaceID: wsID, UserID: userID})
		}
		return err
	})
	if err == nil && promoted && s.OnMemberAccessChanged != nil {
		s.OnMemberAccessChanged(wsID, userID)
	}
	return result, err
}

func (s *WorkspaceService) RemoveMember(ctx context.Context, wsID, actorID, userID uuid.UUID) error {
	var departures []memberDeparture
	err := s.changeMember(ctx, wsID, actorID, userID, "", func(q *db.Queries, _ db.Member) error {
		var err error
		departures, err = departWorkspacesTx(ctx, q, userID, []uuid.UUID{wsID}, s.now())
		return err
	})
	if err != nil {
		return err
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	for _, departure := range departures {
		s.publishDeparture(ctx, actor, departure)
	}
	return nil
}

// memberDeparture is what one member leaving one workspace changed, for the
// events that follow the commit.
type memberDeparture struct {
	workspaceID uuid.UUID
	issues      []uuid.UUID
	types       []uuid.UUID
	runtimes    []uuid.UUID
	cancelled   []archivedRun
}

// departWorkspacesTx removes userID from each workspace in wsIDs (ascending)
// and settles what the member leaves behind. The caller holds the member's
// members rows. Each step runs for every workspace before the next step
// starts, so leaving several workspaces still locks tables in rank order.
func departWorkspacesTx(ctx context.Context, q *db.Queries, userID uuid.UUID, wsIDs []uuid.UUID, now time.Time) ([]memberDeparture, error) {
	departures := make([]memberDeparture, len(wsIDs))
	for i, wsID := range wsIDs {
		departures[i].workspaceID = wsID
		if _, err := q.DeleteMember(ctx, db.DeleteMemberParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, err
		}
		if err := q.DeleteProjectSubscribersByUser(ctx, db.DeleteProjectSubscribersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete removed member's project subscriptions: %w", err)
		}
		if err := q.DeleteChatPinnedAgentsByUser(ctx, db.DeleteChatPinnedAgentsByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete removed member's pinned chat agents: %w", err)
		}
		if err := q.DeleteProjectMembersByUser(ctx, db.DeleteProjectMembersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete removed member's project access: %w", err)
		}
		if err := q.DeleteAgentSharedMembersByUser(ctx, db.DeleteAgentSharedMembersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete removed member's agent shares: %w", err)
		}
		runtimes, err := q.DeleteRuntimeSharedMembersByUser(ctx, db.DeleteRuntimeSharedMembersByUserParams{WorkspaceID: wsID, UserID: userID})
		if err != nil {
			return nil, fmt.Errorf("delete removed member's runtime shares: %w", err)
		}
		departures[i].runtimes = runtimes
	}
	// The workspace serializes owner and type-default writes with member cleanup.
	for _, wsID := range wsIDs {
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return nil, err
		}
	}
	for i := range departures {
		d := &departures[i]
		issues, err := q.ClearIssueOwners(ctx, db.ClearIssueOwnersParams{
			WorkspaceID: d.workspaceID, OwnerID: pgconv.UUID(userID), UpdatedAt: now,
		})
		if err != nil {
			return nil, fmt.Errorf("clear removed member's issue owners: %w", err)
		}
		reassigned, err := q.ReplaceDepartedReviewers(ctx, db.ReplaceDepartedReviewersParams{WorkspaceID: d.workspaceID, Departed: userID, UpdatedAt: now})
		if err != nil {
			return nil, fmt.Errorf("reassign departed reviewer: %w", err)
		}
		d.issues = append(issues, reassigned...)
	}
	for i := range departures {
		d := &departures[i]
		types, err := q.ClearIssueTypeAssignee(ctx, db.ClearIssueTypeAssigneeParams{
			WorkspaceID: d.workspaceID, ActorType: pgconv.Text(ActorMember), ActorID: pgconv.UUID(userID), UpdatedAt: now,
		})
		if err != nil {
			return nil, err
		}
		d.types = types
	}
	runIDs := make([][]uuid.UUID, len(departures))
	for i := range departures {
		d := &departures[i]
		rows, err := q.LockUnfinishedMemberRuns(ctx, db.LockUnfinishedMemberRunsParams{WorkspaceID: d.workspaceID, TriggeredByID: userID})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			audience, err := runAudience(ctx, q, row)
			if err != nil {
				return nil, err
			}
			saved, err := terminateRunTx(ctx, q, row, "cancelled", "cancelled", "trigger_member_removed", row.SessionID, "", "", "", now)
			if err != nil {
				return nil, err
			}
			d.cancelled = append(d.cancelled, archivedRun{run: saved, audience: audience})
			runIDs[i] = append(runIDs[i], row.ID)
		}
	}
	for i, ids := range runIDs {
		if len(ids) == 0 {
			continue
		}
		if _, err := q.TerminalizePendingRunInputs(ctx, db.TerminalizePendingRunInputsParams{
			WorkspaceID: departures[i].workspaceID, RunIds: ids, Status: "failed", FailureReason: "trigger_member_removed", UpdatedAt: now,
		}); err != nil {
			return nil, err
		}
	}
	return departures, nil
}

func (s *WorkspaceService) publishDeparture(ctx context.Context, actor Actor, d memberDeparture) {
	for _, r := range d.cancelled {
		s.Runs.publishCancelled(actor, r.run, r.audience)
	}
	for _, id := range d.types {
		s.publish(d.workspaceID, actor, EventIssueTypeChanged, id)
	}
	for _, id := range d.runtimes {
		s.publish(d.workspaceID, actor, EventRuntimeChanged, id)
	}
	for batch := range slices.Chunk(d.issues, maxIndividualIssueEvents) {
		s.publishBulkIssues(d.workspaceID, actor, nil, s.readIssueEventSnapshots(ctx, s.pool, s.queries, d.workspaceID, batch))
	}
}

func (s *WorkspaceService) changeMember(ctx context.Context, wsID, actorID, userID uuid.UUID, role string, change func(*db.Queries, db.Member) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
		if err != nil {
			return err
		}
		actor := findWorkspaceMember(members, actorID)
		if actor.Role == "" || (!CanAdministerWorkspace(actor.Role) && (role != "" || actorID != userID)) {
			return ErrMemberForbidden
		}
		target := findWorkspaceMember(members, userID)
		if target.Role == "" {
			return ErrMemberNotFound
		}
		if actor.Role != RoleOwner && (role == RoleOwner || target.Role == RoleOwner) {
			return ErrMemberForbidden
		}
		if target.Role == RoleOwner && role != RoleOwner {
			owners := 0
			for _, member := range members {
				if member.Role == RoleOwner {
					owners++
				}
			}
			if owners == 1 {
				return ErrLastOwner
			}
		}
		return change(q, target)
	})
	if err != nil {
		return fmt.Errorf("change workspace member: %w", err)
	}
	if role == "" && s.OnMemberRemoved != nil {
		s.OnMemberRemoved(wsID, userID)
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventMemberChanged, userID)
	return nil
}

func findWorkspaceMember(members []db.Member, userID uuid.UUID) db.Member {
	for _, member := range members {
		if member.UserID == userID {
			return member
		}
	}
	return db.Member{}
}

func lockWorkspaceAdmin(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) error {
	members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
	if err != nil {
		return err
	}
	if !CanAdministerWorkspace(findWorkspaceMember(members, userID).Role) {
		return ErrMemberForbidden
	}
	return nil
}
