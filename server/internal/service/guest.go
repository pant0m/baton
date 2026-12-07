package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var (
	// ErrGuestAgentForbidden refuses a guest's attempt to hand work to an agent or squad.
	ErrGuestAgentForbidden = errors.New("guests cannot assign work to agents or squads or start agent runs")
	// ErrGuestMentionForbidden refuses guest text that would address agents, squads, or everyone.
	ErrGuestMentionForbidden = errors.New("guests cannot mention agents, squads, or everyone")
)

// viewerIsGuest reports whether the request reads as a workspace guest.
func viewerIsGuest(ctx context.Context) bool {
	if run, ok := RunPrincipalFrom(ctx); ok {
		return run.ActiveOriginUserRole() == RoleGuest
	}
	viewer, ok := ViewerFromContext(ctx)
	return ok && viewer.Role == RoleGuest
}

// actorIsGuest reports whether actor is the member making the request and
// that member is a guest.
func actorIsGuest(ctx context.Context, actor Actor) bool {
	if actor.Type != ActorMember {
		return false
	}
	viewer, ok := ViewerFromContext(ctx)
	return ok && viewer.UserID == actor.ID && viewer.Role == RoleGuest
}

// memberRole returns the workspace role of userID, preferring the role the
// request already loaded. It returns "" for a user outside the workspace.
func memberRole(ctx context.Context, q *db.Queries, wsID, userID uuid.UUID) (string, error) {
	if viewer, ok := ViewerFromContext(ctx); ok && viewer.UserID == userID {
		if _, run := RunPrincipalFrom(ctx); !run {
			return viewer.Role, nil
		}
	}
	member, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read member role: %w", err)
	}
	return member.Role, nil
}

// guestForbiddenMentions lists the mentions in body that address an agent, a
// squad, or the whole workspace, which a guest may not write.
func guestForbiddenMentions(body string) map[Mention]bool {
	found := map[Mention]bool{}
	for _, mention := range ParseMentions(body) {
		switch mention.Type {
		case ActorAgent, ActorSquad, "all":
			found[mention] = true
		}
	}
	return found
}

// checkGuestText refuses guest text with agent, squad, or workspace mentions.
func checkGuestText(ctx context.Context, actor Actor, bodies ...*string) error {
	for _, body := range bodies {
		if body != nil {
			if err := checkGuestTextEdit(ctx, actor, "", body); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkGuestTextEdit refuses a guest edit that adds agent, squad, or workspace
// mentions. Mentions already in before stay, so a guest can still edit text a
// member wrote.
func checkGuestTextEdit(ctx context.Context, actor Actor, before string, after *string) error {
	if after == nil || !actorIsGuest(ctx, actor) {
		return nil
	}
	kept := guestForbiddenMentions(before)
	for mention := range guestForbiddenMentions(*after) {
		if !kept[mention] {
			return ErrGuestMentionForbidden
		}
	}
	return nil
}

// checkGuestHandoff refuses work a guest's change would hand to an agent or a
// squad: an assignment, a workflow handoff or a type default.
func checkGuestHandoff(ctx context.Context, actor Actor, candidate *Actor) error {
	if candidate != nil && (candidate.Type == ActorAgent || candidate.Type == ActorSquad) && actorIsGuest(ctx, actor) {
		return ErrGuestAgentForbidden
	}
	return nil
}

// ErrMemberNotGuest answers project grant requests for a member who is not a guest.
var ErrMemberNotGuest = errors.New("only a guest's projects can be listed or replaced")

var errGuestProjectMissing = errors.New("guest project not found")

// guestProjectIDs validates the projects an invite or grant gives a guest:
// one to maxGuestProjects distinct IDs, and none for other roles.
func guestProjectIDs(role string, ids []uuid.UUID) ([]uuid.UUID, error) {
	if role != RoleGuest {
		if len(ids) > 0 {
			return nil, ErrValidation{Field: "project_ids", Message: "only guest invites list projects"}
		}
		return []uuid.UUID{}, nil
	}
	return distinctGuestProjects(ids, true)
}

func distinctGuestProjects(ids []uuid.UUID, required bool) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(ids))
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, ErrValidation{Field: "project_ids", Message: "project_ids must be project UUIDs"}
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if required && len(out) == 0 {
		return nil, ErrValidation{Field: "project_ids", Message: "a guest needs at least one project"}
	}
	if len(out) > maxGuestProjects {
		return nil, ErrValidation{Field: "project_ids", Message: fmt.Sprintf("a guest can have at most %d projects", maxGuestProjects)}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out, nil
}

// lockGuestProjects takes workspaces (FOR SHARE) and then the listed projects
// (FOR SHARE, id asc), so a project cannot be deleted while it is granted.
// It returns the IDs that exist and errGuestProjectMissing when some do not.
func lockGuestProjects(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotMember
		}
		return nil, fmt.Errorf("lock guest workspace: %w", err)
	}
	locked, err := q.LockProjectsForShare(ctx, db.LockProjectsForShareParams{WorkspaceID: wsID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("lock guest projects: %w", err)
	}
	if len(locked) != len(ids) {
		return locked, errGuestProjectMissing
	}
	return locked, nil
}

// GuestProjects lists the projects a guest may open.
func (s *WorkspaceService) GuestProjects(ctx context.Context, wsID, userID uuid.UUID) ([]uuid.UUID, error) {
	member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrMemberNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read guest member: %w", err)
	}
	if member.Role != RoleGuest {
		return nil, ErrMemberNotGuest
	}
	ids, err := s.queries.ListMemberProjectIDs(ctx, db.ListMemberProjectIDsParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("list guest projects: %w", err)
	}
	return ids, nil
}

// SetGuestProjects replaces the projects a guest may open. It locks
// members → workspaces (FOR SHARE) → projects (FOR SHARE, id asc).
func (s *WorkspaceService) SetGuestProjects(ctx context.Context, wsID, actorID, userID uuid.UUID, projectIDs []uuid.UUID) ([]uuid.UUID, error) {
	ids, err := distinctGuestProjects(projectIDs, false)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
		if err != nil {
			return err
		}
		if !CanAdministerWorkspace(findWorkspaceMember(members, actorID).Role) {
			return ErrMemberForbidden
		}
		target := findWorkspaceMember(members, userID)
		switch target.Role {
		case "":
			return ErrMemberNotFound
		case RoleGuest:
		default:
			return ErrMemberNotGuest
		}
		if _, err := lockGuestProjects(ctx, q, wsID, ids); err != nil {
			if errors.Is(err, errGuestProjectMissing) {
				return ErrValidation{Field: "project_ids", Message: "every project must exist in this workspace"}
			}
			return err
		}
		if err := q.RemoveMemberProjectsExcept(ctx, db.RemoveMemberProjectsExceptParams{WorkspaceID: wsID, UserID: userID, KeepIds: ids}); err != nil {
			return fmt.Errorf("remove guest projects: %w", err)
		}
		return q.AddMemberProjects(ctx, db.AddMemberProjectsParams{
			WorkspaceID: wsID, UserID: userID, AddedBy: actorID, CreatedAt: s.now(), ProjectIds: ids,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("set guest projects: %w", err)
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	s.publish(wsID, actor, EventMemberChanged, userID)
	s.publish(wsID, Actor{}, EventDocAccessChanged, nil)
	return ids, nil
}

// guestIssueFilter returns, for a guest viewer, the subset of ids the guest
// may read; other viewers get nil and see related issues as before.
func guestIssueFilter(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	viewer, ok := ViewerFromContext(ctx)
	if !ok || !viewerIsGuest(ctx) {
		return nil, nil
	}
	visible, err := q.FilterMemberVisibleIssueIDs(ctx, db.FilterMemberVisibleIssueIDsParams{WorkspaceID: wsID, UserID: viewer.UserID, IssueIds: ids})
	if err != nil {
		return nil, fmt.Errorf("filter guest issues: %w", err)
	}
	out := make(map[uuid.UUID]bool, len(visible))
	for _, id := range visible {
		out[id] = true
	}
	return out, nil
}
