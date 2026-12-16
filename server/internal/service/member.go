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
	signedOut := false
	err := s.changeMember(ctx, wsID, actorID, userID, "", func(q *db.Queries, _ db.Member) error {
		if err := deleteDepartingAgentShares(ctx, q, userID, []uuid.UUID{wsID}); err != nil {
			return err
		}
		now := s.now()
		var err error
		departures, err = departWorkspacesTx(ctx, q, userID, []uuid.UUID{wsID}, now, false)
		if err != nil {
			return err
		}
		if err := deleteDepartingAppAccounts(ctx, q, userID, []uuid.UUID{wsID}); err != nil {
			return err
		}
		// Sessions and tokens belong to the account; another workspace keeps them,
		// since its membership check already shuts this one.
		remaining, err := q.ListActiveMembershipWorkspaces(ctx, userID)
		if err != nil {
			return fmt.Errorf("list remaining memberships: %w", err)
		}
		if len(remaining) > 0 {
			return nil
		}
		signedOut = true
		return revokeAccountAccessTx(ctx, q, userID, []uuid.UUID{wsID}, now)
	})
	if err != nil {
		return err
	}
	if signedOut && s.OnAccountSignedOut != nil {
		s.OnAccountSignedOut(userID)
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	for _, departure := range departures {
		s.publishDeparture(ctx, actor, departure)
	}
	return nil
}

func deleteDepartingAppAccounts(ctx context.Context, q *db.Queries, user uuid.UUID, ws []uuid.UUID) error {
	if err := q.DeleteDepartingOAuthStates(ctx, db.DeleteDepartingOAuthStatesParams{WorkspaceIds: ws, UserID: user}); err != nil {
		return fmt.Errorf("delete departing OAuth authorizations: %w", err)
	}
	if err := q.DeleteDepartingAppConnections(ctx, db.DeleteDepartingAppConnectionsParams{WorkspaceIds: ws, UserID: user}); err != nil {
		return fmt.Errorf("delete departing app credentials: %w", err)
	}
	return nil
}

// memberDeparture holds notifications until the entire departure commits.
type memberDeparture struct {
	workspaceID uuid.UUID
	issues      []uuid.UUID
	events      []Event
	cancelled   []archivedRun
}

func (d *memberDeparture) changed(kind string, value any, audience *uuid.UUID) {
	d.events = append(d.events, Event{Type: kind, Value: value, UserID: audience})
}

// The callers hold the departing membership rows before locking any workspace.
func deleteDepartingAgentShares(ctx context.Context, q *db.Queries, userID uuid.UUID, wsIDs []uuid.UUID) error {
	if err := q.DeleteAgentSharedMembersByUser(ctx, db.DeleteAgentSharedMembersByUserParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return fmt.Errorf("delete departing member's agent shares: %w", err)
	}
	return nil
}

// The caller holds all departing membership rows. Each ranked table is locked
// in ID order across all workspaces before acquiring the next rank.
func departWorkspacesTx(ctx context.Context, q *db.Queries, userID uuid.UUID, wsIDs []uuid.UUID, now time.Time, deleteSharedViews bool) ([]memberDeparture, error) {
	departures := make([]memberDeparture, len(wsIDs))
	byWorkspace := make(map[uuid.UUID]*memberDeparture, len(wsIDs))
	for i, wsID := range wsIDs {
		departures[i].workspaceID = wsID
		byWorkspace[wsID] = &departures[i]
		if _, err := q.DeleteMember(ctx, db.DeleteMemberParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete departing membership: %w", err)
		}
	}
	for _, wsID := range wsIDs {
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return nil, err
		}
	}
	if err := q.DeleteMemberIMBindings(ctx, db.DeleteMemberIMBindingsParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return nil, fmt.Errorf("remove member messaging bindings: %w", err)
	}
	if err := q.DeleteMemberMessageDrafts(ctx, db.DeleteMemberMessageDraftsParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return nil, fmt.Errorf("remove member message drafts: %w", err)
	}
	if err := q.DeleteMemberMessageDraftInbox(ctx, db.DeleteMemberMessageDraftInboxParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return nil, fmt.Errorf("remove member draft inbox items: %w", err)
	}
	if err := q.DeletePinsForDepartingUser(ctx, db.DeletePinsForDepartingUserParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return nil, fmt.Errorf("delete departing member's pins: %w", err)
	}
	views, err := q.DeleteIssueViewsForDepartingUser(ctx, db.DeleteIssueViewsForDepartingUserParams{
		WorkspaceIds: wsIDs, OwnerID: userID, IncludeShared: deleteSharedViews,
	})
	if err != nil {
		return nil, fmt.Errorf("delete departing member's saved views: %w", err)
	}
	for _, view := range views {
		if view.Shared {
			byWorkspace[view.WorkspaceID].changed(EventIssueViewChanged, view.ID, nil)
		}
	}
	if err := q.DeletePrivateQuickActionsForDepartingUser(ctx, db.DeletePrivateQuickActionsForDepartingUserParams{WorkspaceIds: wsIDs, CreatedBy: userID}); err != nil {
		return nil, fmt.Errorf("delete departing member's private actions: %w", err)
	}
	if err := q.DeleteDepartureIssueSubscriptions(ctx, db.DeleteDepartureIssueSubscriptionsParams{WorkspaceIds: wsIDs, UserID: userID}); err != nil {
		return nil, fmt.Errorf("delete departing member's issue subscriptions: %w", err)
	}
	for _, wsID := range wsIDs {
		if err := q.DeleteProjectSubscribersByUser(ctx, db.DeleteProjectSubscribersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete departing member's project subscriptions: %w", err)
		}
		if err := q.DeleteChatPinnedAgentsByUser(ctx, db.DeleteChatPinnedAgentsByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete departing member's chat pins: %w", err)
		}
		if err := q.DeleteProjectMembersByUser(ctx, db.DeleteProjectMembersByUserParams{WorkspaceID: wsID, UserID: userID}); err != nil {
			return nil, fmt.Errorf("delete departing member's project grants: %w", err)
		}
	}
	workflows, err := q.TransferDepartingWorkflowHandlers(ctx, db.TransferDepartingWorkflowHandlersParams{WorkspaceIds: wsIDs, Departed: pgconv.UUID(userID), UpdatedAt: now})
	if err != nil {
		return nil, fmt.Errorf("transfer workflow handlers: %w", err)
	}
	for _, row := range workflows {
		byWorkspace[row.WorkspaceID].changed(EventWorkflowChanged, row.ID, nil)
	}
	paused, err := q.PauseAutopilotsForDepartingUser(ctx, db.PauseAutopilotsForDepartingUserParams{WorkspaceIds: wsIDs, CreatedBy: userID, UpdatedAt: now})
	if err != nil {
		return nil, fmt.Errorf("pause departing member's autopilots: %w", err)
	}
	for _, row := range paused {
		byWorkspace[row.WorkspaceID].changed(EventAutopilotChanged, row.ID, nil)
	}
	purgedDocs, err := q.MarkDepartingPrivateDocsPurgePending(ctx, db.MarkDepartingPrivateDocsPurgePendingParams{
		WorkspaceIds: wsIDs,
		UserID:       userID,
		Now:          pgconv.Timestamptz(now),
	})
	if err != nil {
		return nil, fmt.Errorf("mark departing member's private docs for purge: %w", err)
	}
	for _, row := range purgedDocs {
		byWorkspace[row.WorkspaceID].changed(EventDocDeleted, row.ID, &userID)
	}
	issues, err := q.SettleDepartingIssueOwnersAndReviewers(ctx, db.SettleDepartingIssueOwnersAndReviewersParams{WorkspaceIds: wsIDs, Departed: pgconv.UUID(userID), UpdatedAt: now})
	if err != nil {
		return nil, fmt.Errorf("settle issue owners and reviewers: %w", err)
	}
	for _, row := range issues {
		d := byWorkspace[row.WorkspaceID]
		d.issues = append(d.issues, row.ID)
	}
	for _, wsID := range wsIDs {
		types, err := q.ClearIssueTypeAssignee(ctx, db.ClearIssueTypeAssigneeParams{
			WorkspaceID: wsID, ActorType: pgconv.Text(ActorMember), ActorID: pgconv.UUID(userID), UpdatedAt: now,
		})
		if err != nil {
			return nil, fmt.Errorf("clear issue type assignee: %w", err)
		}
		for _, id := range types {
			byWorkspace[wsID].changed(EventIssueTypeChanged, id, nil)
		}
	}
	if err := settleDepartureExecution(ctx, q, userID, wsIDs, byWorkspace, now); err != nil {
		return nil, err
	}
	return departures, nil
}

func settleDepartureExecution(ctx context.Context, q *db.Queries, userID uuid.UUID, wsIDs []uuid.UUID, byWorkspace map[uuid.UUID]*memberDeparture, now time.Time) error {
	runtimes, err := q.FenceDepartingRuntimes(ctx, db.FenceDepartingRuntimesParams{WorkspaceIds: wsIDs, UserID: userID, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("disconnect departing member's runtimes: %w", err)
	}
	var runtimeIDs []uuid.UUID
	for _, row := range runtimes {
		runtimeIDs = append(runtimeIDs, row.ID)
		byWorkspace[row.WorkspaceID].changed(EventRuntimeChanged, row.ID, nil)
	}
	for _, wsID := range wsIDs {
		if err := q.DeleteRuntimeSharedMembers(ctx, db.DeleteRuntimeSharedMembersParams{WorkspaceID: wsID, RuntimeIds: runtimeIDs}); err != nil {
			return fmt.Errorf("clear departed machine shares: %w", err)
		}
		shared, err := q.DeleteRuntimeSharedMembersByUser(ctx, db.DeleteRuntimeSharedMembersByUserParams{WorkspaceID: wsID, UserID: userID})
		if err != nil {
			return fmt.Errorf("delete departing member's runtime shares: %w", err)
		}
		for _, id := range shared {
			byWorkspace[wsID].changed(EventRuntimeChanged, id, nil)
		}
	}
	squads, err := q.RemoveDepartingSquadMembers(ctx, db.RemoveDepartingSquadMembersParams{WorkspaceIds: wsIDs, UserID: userID, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("remove departing squad member: %w", err)
	}
	for _, row := range squads {
		byWorkspace[row.WorkspaceID].changed(EventSquadChanged, row.ID, nil)
	}
	agents, err := q.SettleDepartureAgents(ctx, db.SettleDepartureAgentsParams{WorkspaceIds: wsIDs, RuntimeIds: runtimeIDs, UserID: userID, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("archive private agents and detach departed runtimes: %w", err)
	}
	var archived, unbound []uuid.UUID
	for _, row := range agents {
		d := byWorkspace[row.WorkspaceID]
		if row.Archive {
			archived = append(archived, row.ID)
			d.changed(EventAgentChanged, row.ID, &userID)
			pins, err := q.DeleteChatPinnedAgentsByAgent(ctx, db.DeleteChatPinnedAgentsByAgentParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID})
			if err != nil {
				return fmt.Errorf("clear archived agent pins: %w", err)
			}
			for _, uid := range pins {
				d.changed(EventChatPinnedAgentsChanged, nil, &uid)
			}
		} else {
			switch row.Visibility {
			case AgentVisibilityPrivate:
				d.changed(EventAgentChanged, row.ID, &row.CreatedBy)
			case AgentVisibilityMembers:
				viewers, err := q.ListAgentViewers(ctx, db.ListAgentViewersParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID})
				if err != nil {
					return fmt.Errorf("read detached agent audience: %w", err)
				}
				for _, uid := range viewers {
					d.changed(EventAgentChanged, row.ID, &uid)
				}
			default:
				d.changed(EventAgentChanged, row.ID, nil)
			}
			if row.Unbind {
				unbound = append(unbound, row.ID)
			}
		}
	}
	rows, err := q.LockDepartureRuns(ctx, db.LockDepartureRunsParams{WorkspaceIds: wsIDs, UserID: userID,
		ArchivedAgents: archived, UnboundAgents: unbound, RuntimeIds: runtimeIDs, OnlineSince: now.Add(-runtimeOnlineWindow)})
	if err != nil {
		return fmt.Errorf("lock departing member's affected runs: %w", err)
	}
	var runIDs []uuid.UUID
	for _, row := range rows {
		reason := "runtime_owner_removed"
		if slices.Contains(archived, row.AgentID) {
			reason = "agent_archived"
		} else if row.TriggeredByType == ActorMember && row.TriggeredByID == userID {
			reason = "trigger_member_removed"
		} else if row.OriginUserID.Valid && row.OriginUserID.Bytes == userID {
			// A run of an agent shared with named members needs the member who started its chain.
			agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: row.WorkspaceID, ID: row.AgentID})
			if err != nil {
				return fmt.Errorf("read departing member's chained run agent: %w", err)
			}
			if agent.Visibility == AgentVisibilityMembers {
				reason = "trigger_member_removed"
			}
		}
		audience, err := runAudience(ctx, q, row)
		if err != nil {
			return err
		}
		saved, err := terminateRunTx(ctx, q, row, "cancelled", "cancelled", reason, row.SessionID, "", "", "", now)
		if err != nil {
			return err
		}
		d := byWorkspace[row.WorkspaceID]
		d.cancelled = append(d.cancelled, archivedRun{run: saved, audience: audience})
		runIDs = append(runIDs, row.ID)
	}
	inputs, err := q.FailDepartureRunInputs(ctx, db.FailDepartureRunInputsParams{WorkspaceIds: wsIDs, RunIds: runIDs, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("fail affected run inputs: %w", err)
	}
	byRun := make(map[uuid.UUID][]db.RunInput)
	for _, input := range inputs {
		byRun[input.RunID] = append(byRun[input.RunID], input)
	}
	for _, d := range byWorkspace {
		for i, r := range d.cancelled {
			d.cancelled[i].inputs = byRun[r.run.ID]
		}
	}
	wakeups, err := q.CancelDepartureWakeups(ctx, db.CancelDepartureWakeupsParams{WorkspaceIds: wsIDs, UserID: userID, ArchivedAgents: archived, UpdatedAt: now})
	if err != nil {
		return fmt.Errorf("cancel affected wakeups: %w", err)
	}
	for _, w := range wakeups {
		var audience *uuid.UUID
		if w.ChatID.Valid {
			chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: w.WorkspaceID, ID: w.ChatID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("read wakeup audience: %w", err)
			}
			audience = chatAudience(chat)
		}
		byWorkspace[w.WorkspaceID].changed(EventWakeupChanged, WakeupChanged{ID: w.ID, IssueID: pgconv.PtrUUID(w.IssueID), ChatID: pgconv.PtrUUID(w.ChatID)}, audience)
	}
	return nil
}

func (s *WorkspaceService) publishDeparture(ctx context.Context, actor Actor, d memberDeparture) {
	for _, r := range d.cancelled {
		s.Runs.publishCancelled(actor, r.run, r.audience)
		for _, input := range r.inputs {
			s.Runs.publishRunInput(actor, r.run, input, r.audience)
		}
	}
	for _, e := range d.events {
		s.publishScoped(d.workspaceID, actor, e.UserID, e.Type, e.Value)
	}
	for batch := range slices.Chunk(d.issues, maxIndividualIssueEvents) {
		s.publishBulkIssues(d.workspaceID, actor, nil, s.readIssueEventSnapshots(ctx, s.pool, s.queries, d.workspaceID, batch))
	}
}

func (s *WorkspaceService) DepartureImpact(ctx context.Context, wsID, userID uuid.UUID, viewer Viewer) (db.MemberDepartureImpactRow, error) {
	if userID != viewer.UserID && !CanAdministerWorkspace(viewer.Role) {
		return db.MemberDepartureImpactRow{}, ErrMemberForbidden
	}
	result, err := s.queries.MemberDepartureImpact(ctx, db.MemberDepartureImpactParams{
		WorkspaceID: wsID, UserID: userID, ViewerID: viewer.UserID, OnlineSince: s.now().Add(-runtimeOnlineWindow),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrMemberNotFound
	}
	if err != nil {
		return result, fmt.Errorf("read departure impact: %w", err)
	}
	return result, nil
}

func (s *WorkspaceService) changeMember(ctx context.Context, wsID, actorID, userID uuid.UUID, role string, change func(*db.Queries, db.Member) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// A membership whose account row is missing still departs; it has nothing to revoke.
		if role == "" {
			if _, err := q.LockUserForMembershipEnd(ctx, userID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("lock departing account: %w", err)
			}
		}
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

// Take this lock before ranked tables so a member-owned write settles on one side of departure.
func lockActiveMember(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) error {
	_, err := q.LockActiveMemberForShare(ctx, db.LockActiveMemberForShareParams{WorkspaceID: wsID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotMember
	}
	if err != nil {
		return fmt.Errorf("lock workspace membership: %w", err)
	}
	return nil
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
