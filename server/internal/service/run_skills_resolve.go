package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const maxResolveRunSkillRefs = 256

var (
	ErrRunSkillNotFound     = errors.New("skill bundle not found for run")
	ErrRunSkillHashMismatch = errors.New("skill bundle content hash mismatch")
)

func validateResolveRunSkillsRequest(req protocol.ResolveRunSkillsRequest) error {
	if req.RuntimeID == uuid.Nil {
		return ErrValidation{Field: "runtime_id", Message: "runtime_id is required"}
	}
	if req.Generation < 1 {
		return ErrValidation{Field: "generation", Message: "generation must be positive"}
	}
	if len(req.Refs) == 0 {
		return ErrValidation{Field: "refs", Message: "at least one skill reference is required"}
	}
	if len(req.Refs) > maxResolveRunSkillRefs {
		return ErrValidation{Field: "refs", Message: fmt.Sprintf("at most %d skill references may be resolved at once", maxResolveRunSkillRefs)}
	}
	for _, ref := range req.Refs {
		if ref.ID == uuid.Nil {
			return ErrValidation{Field: "refs", Message: "each skill reference requires an id"}
		}
		if strings.TrimSpace(ref.ContentHash) == "" {
			return ErrValidation{Field: "refs", Message: "each skill reference requires a content_hash"}
		}
		if ref.Source != "" && ref.Source != protocol.SkillSourceWorkspace && ref.Source != protocol.SkillSourceBuiltin {
			return ErrValidation{Field: "refs", Message: "skill reference source must be workspace or builtin"}
		}
	}
	return nil
}

// ResolveRunSkills returns full skill bundles belonging to an active run claimed
// by the authenticated runtime in wsID. It verifies runtime ownership, workspace
// scope, generation, active run state, run skill eligibility, and content hash.
func (s *RunService) ResolveRunSkills(
	ctx context.Context,
	wsID, ownerUserID, runID uuid.UUID,
	req protocol.ResolveRunSkillsRequest,
) (protocol.ResolveRunSkillsResponse, error) {
	if err := validateResolveRunSkillsRequest(req); err != nil {
		return protocol.ResolveRunSkillsResponse{}, err
	}
	var out protocol.ResolveRunSkillsResponse
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		runtime, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: req.RuntimeID})
		if err := verifyRunRuntime(runtime, err, ownerUserID, req.Generation); err != nil {
			return err
		}
		run, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if err := checkRunIdentity(run, req.RuntimeID, req.Generation); err != nil {
			return err
		}
		if !activeRun(run.Status) {
			return ErrRunNotActive
		}
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: run.AgentID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRunNotActive
			}
			return fmt.Errorf("read run agent for skill resolve: %w", err)
		}
		if agent.ArchivedAt.Valid {
			return ErrRunNotActive
		}
		isChief := agent.IsChiefOfStaff
		var requestedSkill *protocol.SkillBundle
		if run.ChatID.Valid {
			chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: run.ChatID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) || chat.ArchivedAt.Valid {
				return ErrRunNotActive
			}
			if err != nil {
				return fmt.Errorf("read run chat for skill resolve: %w", err)
			}
			if chat.IssueCreation || chat.DocID.Valid {
				isChief = false
			}
			var trigger chatTriggerContext
			if len(run.TriggerContext) > 0 && json.Unmarshal(run.TriggerContext, &trigger) == nil && trigger.SkillSlug != "" {
				requestedSkill, err = loadChatRequestedSkill(ctx, q, wsID, trigger.SkillSlug)
				if err != nil {
					return err
				}
			}
		}

		workspaceSkills, err := loadRunSkills(ctx, q, wsID, agent.ID)
		if err != nil {
			return err
		}
		assembled := assembleRunSkills(isChief, workspaceSkills)
		allowed := make(map[uuid.UUID]protocol.SkillBundle, len(assembled)+1)
		for _, skill := range assembled {
			allowed[skill.ID] = skill
		}
		if requestedSkill != nil {
			stamped := stampSkillBundle(*requestedSkill)
			if _, exists := allowed[stamped.ID]; !exists {
				allowed[stamped.ID] = stamped
			}
		}

		resolved := make([]protocol.SkillBundle, 0, len(req.Refs))
		for _, ref := range req.Refs {
			bundle, ok := allowed[ref.ID]
			if !ok {
				return ErrRunSkillNotFound
			}
			if ref.Source != "" && ref.Source != bundle.Source {
				return ErrRunSkillNotFound
			}
			if bundle.ContentHash != ref.ContentHash {
				return ErrRunSkillHashMismatch
			}
			resolved = append(resolved, cloneSkillBundle(bundle))
		}
		out = protocol.ResolveRunSkillsResponse{Skills: resolved}
		return nil
	})
	if err != nil {
		return protocol.ResolveRunSkillsResponse{}, err
	}
	if err := s.checkResolveSkillsSize(out); err != nil {
		return protocol.ResolveRunSkillsResponse{}, err
	}
	return out, nil
}

func (s *RunService) checkResolveSkillsSize(resp protocol.ResolveRunSkillsResponse) error {
	limit := protocol.MaxClaimBundleBytes
	if s.MaxClaimBundleBytes > 0 {
		limit = min(limit, s.MaxClaimBundleBytes)
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("encode resolved skills: %w", err)
	}
	if len(encoded) > limit {
		return fmt.Errorf("resolved skill bundles exceed %d-byte limit (%d bytes)", limit, len(encoded))
	}
	return nil
}
