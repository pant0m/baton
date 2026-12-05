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

// Who may use a runtime: bind agents to it and reach its machine through interactive RPCs. Owners and admins
// of the workspace and the runtime's owner always may.
const (
	RuntimeSharingPrivate   = "private"
	RuntimeSharingMembers   = "members"
	RuntimeSharingWorkspace = "workspace"
)

var (
	ErrRuntimeNotShared       = errors.New("this runtime is not shared with you")
	ErrRuntimeManageForbidden = errors.New("only the runtime owner or a workspace admin may change this machine")
)

type UpdateRuntimeSharingInput struct {
	SharingMode   string      `json:"sharing_mode"`
	SharedUserIDs []uuid.UUID `json:"shared_user_ids"`
}

// runtimeMachineName is the name a member gave the machine, or the name its daemon reports.
func runtimeMachineName(row db.Runtime) string {
	if row.CustomMachineName != "" {
		return row.CustomMachineName
	}
	return row.MachineName
}

func canManageRuntime(row db.Runtime, viewer Viewer) bool {
	return CanAdministerWorkspace(viewer.Role) || viewer.UserID != uuid.Nil && row.OwnerUserID == viewer.UserID
}

// runtimeUsableWith applies the sharing rule once it is known whether viewer is on the runtime's member list.
func runtimeUsableWith(row db.Runtime, viewer Viewer, listed bool) bool {
	switch {
	case canManageRuntime(row, viewer), row.SharingMode == RuntimeSharingWorkspace:
		return true
	case row.SharingMode == RuntimeSharingMembers:
		return listed
	default:
		return false
	}
}

type runtimeShareReader interface {
	IsRuntimeSharedWith(context.Context, db.IsRuntimeSharedWithParams) (bool, error)
}

func runtimeUsable(ctx context.Context, q runtimeShareReader, row db.Runtime, viewer Viewer) (bool, error) {
	if row.SharingMode != RuntimeSharingMembers || viewer.UserID == uuid.Nil || canManageRuntime(row, viewer) {
		return runtimeUsableWith(row, viewer, false), nil
	}
	listed, err := q.IsRuntimeSharedWith(ctx, db.IsRuntimeSharedWithParams{
		WorkspaceID: row.WorkspaceID, RuntimeID: row.ID, UserID: viewer.UserID,
	})
	if err != nil {
		return false, fmt.Errorf("check runtime sharing: %w", err)
	}
	return runtimeUsableWith(row, viewer, listed), nil
}

// ListForViewer returns the runtimes viewer may use. Member lists are only filled in where viewer manages the runtime.
func (s *RuntimeService) ListForViewer(ctx context.Context, wsID uuid.UUID, viewer Viewer) ([]Runtime, error) {
	rows, err := s.queries.ListRuntimes(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list runtimes: %w", err)
	}
	shares, err := s.queries.ListRuntimeSharedMembers(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list runtime shares: %w", err)
	}
	shared := make(map[uuid.UUID][]uuid.UUID)
	for _, share := range shares {
		shared[share.RuntimeID] = append(shared[share.RuntimeID], share.UserID)
	}
	now := s.now()
	runtimes := make([]Runtime, 0, len(rows))
	for _, row := range rows {
		users := shared[row.ID]
		if !runtimeUsableWith(row, viewer, slices.Contains(users, viewer.UserID)) {
			continue
		}
		runtime := runtimeResponse(row, now)
		if canManageRuntime(row, viewer) && users != nil {
			runtime.SharedUserIDs = users
		}
		runtimes = append(runtimes, runtime)
	}
	return runtimes, nil
}

// RenameMachine names the machine of runtimeID for every member. Its runtimes keep reporting the daemon's own
// name, which no longer changes what members see.
func (s *RuntimeService) RenameMachine(ctx context.Context, wsID, runtimeID uuid.UUID, viewer Viewer, machineName string) ([]Runtime, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return nil, ErrRunForbidden
	}
	name, err := validateName(machineName, "machine_name", maxDisplayNameRunes)
	if err != nil {
		return nil, err
	}
	var out []Runtime
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		machine, err := lockRuntimeMachine(ctx, q, wsID, runtimeID, viewer)
		if err != nil {
			return err
		}
		rows, err := q.UpdateRuntimesCustomMachineName(ctx, db.UpdateRuntimesCustomMachineNameParams{
			WorkspaceID: wsID, Ids: runtimeRowIDs(machine), CustomMachineName: name, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("rename machine runtimes: %w", err)
		}
		users, err := q.ListRuntimeSharedUserIDs(ctx, db.ListRuntimeSharedUserIDsParams{WorkspaceID: wsID, RuntimeID: machine[0].ID})
		if err != nil {
			return fmt.Errorf("list machine runtime shares: %w", err)
		}
		out = s.machineResponse(rows, users)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publishMachine(ctx, wsID, out)
	return out, nil
}

// UpdateSharing sets who may use the machine of runtimeID; all of its runtimes share one mode and member list.
// Agents already bound to the machine stay bound.
func (s *RuntimeService) UpdateSharing(ctx context.Context, wsID, runtimeID uuid.UUID, viewer Viewer, in UpdateRuntimeSharingInput) ([]Runtime, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return nil, ErrRunForbidden
	}
	users, err := validateRuntimeSharing(in)
	if err != nil {
		return nil, err
	}
	var out []Runtime
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		machine, err := lockRuntimeMachine(ctx, q, wsID, runtimeID, viewer)
		if err != nil {
			return err
		}
		owner := machine[0].OwnerUserID
		users = slices.DeleteFunc(users, func(id uuid.UUID) bool { return id == owner })
		if len(users) > 0 {
			// members may not be locked after runtimes, so membership is read without a lock.
			found, err := q.ListShareableMemberUserIDs(ctx, db.ListShareableMemberUserIDsParams{WorkspaceID: wsID, UserIds: users})
			if err != nil {
				return fmt.Errorf("check shared members: %w", err)
			}
			if len(found) != len(users) {
				return ErrValidation{Field: "shared_user_ids", Message: "every shared member must belong to this workspace"}
			}
		}
		ids := runtimeRowIDs(machine)
		rows, err := q.UpdateRuntimesSharingMode(ctx, db.UpdateRuntimesSharingModeParams{
			WorkspaceID: wsID, Ids: ids, SharingMode: in.SharingMode, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("update machine runtime sharing: %w", err)
		}
		if err := q.DeleteRuntimeSharedMembers(ctx, db.DeleteRuntimeSharedMembersParams{WorkspaceID: wsID, RuntimeIds: ids}); err != nil {
			return fmt.Errorf("clear machine runtime shares: %w", err)
		}
		if len(users) > 0 {
			if err := q.InsertRuntimeSharedMembers(ctx, db.InsertRuntimeSharedMembersParams{
				WorkspaceID: wsID, CreatedAt: s.now(), RuntimeIds: ids, UserIds: users,
			}); err != nil {
				return fmt.Errorf("share machine runtimes: %w", err)
			}
		}
		out = s.machineResponse(rows, users)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publishMachine(ctx, wsID, out)
	return out, nil
}

// validateRuntimeSharing returns the requested members sorted and without duplicates.
func validateRuntimeSharing(in UpdateRuntimeSharingInput) ([]uuid.UUID, error) {
	switch in.SharingMode {
	case RuntimeSharingPrivate, RuntimeSharingMembers, RuntimeSharingWorkspace:
	default:
		return nil, ErrValidation{Field: "sharing_mode", Message: "sharing mode must be private, members, or workspace"}
	}
	if in.SharingMode != RuntimeSharingMembers && len(in.SharedUserIDs) > 0 {
		return nil, ErrValidation{Field: "shared_user_ids", Message: "shared members require the members sharing mode"}
	}
	if len(in.SharedUserIDs) > workspaceMembersLimit {
		return nil, ErrValidation{Field: "shared_user_ids", Message: fmt.Sprintf("at most %d shared members are allowed", workspaceMembersLimit)}
	}
	users := slices.Compact(sortUUIDs(slices.Clone(in.SharedUserIDs)))
	if slices.Contains(users, uuid.Nil) {
		return nil, ErrValidation{Field: "shared_user_ids", Message: "every shared member must belong to this workspace"}
	}
	return users, nil
}

// lockRuntimeMachine locks every runtime on the machine of runtimeID in id order. The share lock on the workspace
// keeps a registration from adding a runtime to the machine until the transaction ends.
func lockRuntimeMachine(ctx context.Context, q *db.Queries, wsID, runtimeID uuid.UUID, viewer Viewer) ([]db.Runtime, error) {
	if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRuntimeNotFound
	} else if err != nil {
		return nil, fmt.Errorf("lock workspace for runtime machine: %w", err)
	}
	target, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRuntimeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read runtime: %w", err)
	}
	// Every runtime on a machine has the same owner, and an owner never changes.
	if !canManageRuntime(target, viewer) {
		return nil, ErrRuntimeManageForbidden
	}
	rows, err := q.LockMachineRuntimes(ctx, db.LockMachineRuntimesParams{WorkspaceID: wsID, MachineID: target.MachineID})
	if err != nil {
		return nil, fmt.Errorf("lock machine runtimes: %w", err)
	}
	if !slices.ContainsFunc(rows, func(row db.Runtime) bool { return row.ID == runtimeID }) {
		return nil, ErrRuntimeNotFound
	}
	return rows, nil
}

func runtimeRowIDs(rows []db.Runtime) []uuid.UUID {
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

// machineResponse answers a machine change for a viewer who manages the machine, in CLI kind order.
func (s *RuntimeService) machineResponse(rows []db.Runtime, users []uuid.UUID) []Runtime {
	now := s.now()
	out := make([]Runtime, 0, len(rows))
	for _, row := range rows {
		runtime := runtimeResponse(row, now)
		runtime.SharedUserIDs = append(runtime.SharedUserIDs, users...)
		out = append(out, runtime)
	}
	slices.SortFunc(out, func(a, b Runtime) int {
		if c := strings.Compare(a.CLIKind, b.CLIKind); c != 0 {
			return c
		}
		return slices.Compare(a.ID[:], b.ID[:])
	})
	return out
}

func (s *RuntimeService) publishMachine(ctx context.Context, wsID uuid.UUID, runtimes []Runtime) {
	for _, runtime := range runtimes {
		s.publishByContext(ctx, wsID, EventRuntimeChanged, runtime.ID)
	}
}
