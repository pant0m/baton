package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const (
	maxContextAckBranchBytes = 256
	maxContextAckSkillCount  = 1000
)

var errClaimReceiptLost = errors.New("claim ended before its context receipt was recorded")

func claimedIssueSpecSHA(issue protocol.IssueSnapshot) string {
	return issueSpecSHA256(issue.Description, issue.AcceptanceCriteria, issue.ReviewFeedback)
}

// buildRunContextReceipt summarizes a claim bundle without copying any credential,
// environment value, argument string, MCP endpoint, or project resource location.
func buildRunContextReceipt(bundle *protocol.RunExecutionBundle, recordedAt time.Time) protocol.RunContextReceipt {
	out := protocol.RunContextReceipt{
		RecordedAt: recordedAt, ChildDeliveries: bundle.ChildDeliveries, SynthesisSequence: bundle.SynthesisSequence,
		PreviousFailure: bundle.PreviousFailure,
		Execution: protocol.RunContextExecution{
			RunMode:          bundle.Run.RunMode,
			Model:            bundle.Agent.Model,
			ThinkingLevel:    bundle.Agent.ThinkingLevel,
			HasInstructions:  strings.TrimSpace(bundle.Agent.Instructions) != "",
			SessionRequested: bundle.Run.SessionID != "",
			CustomArgsCount:  len(bundle.Agent.CustomArgs),
			EnvVarKeys:       sortedKeys(bundle.Agent.EnvVars),
		},
		Skills:     make([]protocol.RunContextSkill, 0, max(len(bundle.Skills), len(bundle.SkillRefs))),
		MCPServers: make([]protocol.RunContextMCPServer, 0, len(bundle.WorkspaceMCPServers)+len(bundle.AgentPrivateMCPServers)),
	}
	if bundle.Issue.ID != uuid.Nil {
		out.Issue = &protocol.RunContextIssue{
			Identifier: bundle.Issue.Identifier, Title: bundle.Issue.Title,
			StatusKey: bundle.Issue.StatusKey, Priority: bundle.Issue.Priority, SpecSHA: claimedIssueSpecSHA(bundle.Issue),
		}
		if bundle.Issue.ReviewRoundID != uuid.Nil {
			out.Issue.ReviewRoundIDs = bundle.Issue.ReviewRoundIDs
			out.Issue.ReviewRoundID = bundle.Issue.ReviewRoundID.String()
		}
	}
	if bundle.Project != nil {
		project := &protocol.RunContextProject{ID: bundle.Project.ID, Name: bundle.Project.Name,
			Resources: make([]protocol.RunContextProjectResource, 0, len(bundle.Project.Resources))}
		for _, res := range bundle.Project.Resources {
			project.Resources = append(project.Resources, protocol.RunContextProjectResource{
				ID: res.ID, Kind: res.Kind, Label: res.Label, Mode: res.Mode,
			})
		}
		out.Project = project
	}
	if step := bundle.WorkflowStep; step != nil {
		out.WorkflowStep = &protocol.RunContextWorkflowStep{
			StatusKey: step.StatusKey, HasInstructions: strings.TrimSpace(step.Instructions) != "",
			NextStatusKey: step.NextStatusKey, BackStatusKey: step.BackStatusKey,
		}
	}
	if squad := bundle.Squad; squad != nil {
		out.Squad = &protocol.RunContextSquad{
			ID: squad.ID, Name: squad.Name, Mode: squad.Mode, Role: squad.Role, IsGuest: squad.IsGuest,
			HasInstructions: strings.TrimSpace(squad.Instructions) != "", MemberCount: len(squad.Members),
		}
	}
	if len(bundle.SkillRefs) > 0 {
		for _, ref := range bundle.SkillRefs {
			out.Skills = append(out.Skills, protocol.RunContextSkill{ID: ref.ID, Name: ref.Name, FileCount: ref.FileCount})
		}
	} else {
		for _, skill := range bundle.Skills {
			out.Skills = append(out.Skills, protocol.RunContextSkill{ID: skill.ID, Name: skill.Name, FileCount: len(skill.Files)})
		}
	}
	out.MCPServers = append(out.MCPServers, receiptMCPServers(bundle)...)
	for _, input := range bundle.Inputs {
		if input.ID == uuid.Nil {
			out.InputsTruncated = true
			continue
		}
		out.BundledInputsCount++
	}
	return out
}

func receiptMCPServers(bundle *protocol.RunExecutionBundle) []protocol.RunContextMCPServer {
	var out []protocol.RunContextMCPServer
	for _, layer := range []struct {
		scope   string
		servers []protocol.MCPServerConfig
	}{{"workspace", bundle.WorkspaceMCPServers}, {"agent_private", bundle.AgentPrivateMCPServers}} {
		for _, server := range layer.servers {
			out = append(out, protocol.RunContextMCPServer{
				Name: server.Name, Scope: layer.scope, Transport: server.Transport,
				EnvKeys: sortedKeys(server.Env), HeaderKeys: sortedKeys(server.Headers),
			})
		}
	}
	return out
}

func sortedKeys(values map[string]string) []string {
	keys := slices.Collect(maps.Keys(values))
	if keys == nil {
		return []string{}
	}
	slices.Sort(keys)
	return keys
}

// recordRunContextReceipt persists the receipt while the claim is still the delivered attempt.
func (s *RunService) recordRunContextReceipt(ctx context.Context, claim db.Run, bundle *protocol.RunExecutionBundle) error {
	encoded, err := json.Marshal(buildRunContextReceipt(bundle, claim.ClaimedAt.Time.UTC()))
	if err != nil {
		return fmt.Errorf("encode run context receipt: %w", err)
	}
	rows, err := s.queries.SetRunContextReceipt(ctx, db.SetRunContextReceiptParams{
		ContextReceipt: encoded, WorkspaceID: claim.WorkspaceID, ID: claim.ID, Generation: claim.Generation,
	})
	if err != nil {
		return fmt.Errorf("record run context receipt: %w", err)
	}
	if rows == 0 {
		return errClaimReceiptLost
	}
	return nil
}

func validateRunContextAck(ack *protocol.RunContextAck) error {
	if ack == nil {
		return nil
	}
	switch ack.WorkspaceStrategy {
	case "scratch", "repo_worktree", "local_in_place", "local_worktree", "docker_worktree", "chat":
	default:
		return ErrValidation{Field: "context_ack.workspace_strategy",
			Message: "workspace strategy must be scratch, repo_worktree, local_in_place, local_worktree, docker_worktree or chat"}
	}
	if ack.StagedSkillCount < 0 || ack.StagedSkillCount > maxContextAckSkillCount {
		return ErrValidation{Field: "context_ack.staged_skill_count",
			Message: fmt.Sprintf("staged skill count must be between 0 and %d", maxContextAckSkillCount)}
	}
	if len(ack.WorktreeBranch) > maxContextAckBranchBytes || !utf8.ValidString(ack.WorktreeBranch) ||
		strings.ContainsFunc(ack.WorktreeBranch, unicode.IsControl) {
		return ErrValidation{Field: "context_ack.worktree_branch",
			Message: fmt.Sprintf("worktree branch must be valid text of at most %d bytes without control characters", maxContextAckBranchBytes)}
	}
	return nil
}

// ackRunContextReceipt attaches the daemon's first start acknowledgement to an issue run's receipt.
func ackRunContextReceipt(ctx context.Context, q *db.Queries, row db.Run, ack *protocol.RunContextAck, now time.Time) (db.Run, bool, error) {
	if ack == nil || !row.IssueID.Valid || len(row.ContextReceipt) == 0 {
		return row, false, nil
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(row.ContextReceipt, &receipt); err != nil {
		// A legacy or damaged receipt is advisory; starting the run must not depend on it.
		return row, false, nil
	}
	if receipt.DaemonAck != nil {
		return row, false, nil
	}
	receipt.DaemonAck = &protocol.RunContextDaemonAck{
		ReceivedAt:        now.UTC(),
		WorkspaceStrategy: ack.WorkspaceStrategy,
		WorktreeBranch:    ack.WorktreeBranch,
		StagedSkillCount:  ack.StagedSkillCount,
		SessionResumed:    ack.SessionResumed,
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return row, false, fmt.Errorf("encode run context receipt: %w", err)
	}
	saved, err := q.UpdateRunContextReceipt(ctx, db.UpdateRunContextReceiptParams{
		ContextReceipt: encoded, UpdatedAt: now, WorkspaceID: row.WorkspaceID, ID: row.ID,
	})
	if err != nil {
		return row, false, fmt.Errorf("acknowledge run context receipt: %w", err)
	}
	return saved, true, nil
}

func attachVerificationToReceipt(ctx context.Context, q *db.Queries, row db.Run, results []protocol.VerificationCheckResult, now time.Time) (db.Run, error) {
	if len(results) == 0 || !row.IssueID.Valid || len(row.ContextReceipt) == 0 {
		return row, nil
	}
	var receipt protocol.RunContextReceipt
	if err := json.Unmarshal(row.ContextReceipt, &receipt); err != nil {
		return row, nil
	}
	receipt.Verification = results
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return row, fmt.Errorf("encode run context receipt verification: %w", err)
	}
	saved, err := q.UpdateRunContextReceipt(ctx, db.UpdateRunContextReceiptParams{
		ContextReceipt: encoded, UpdatedAt: now, WorkspaceID: row.WorkspaceID, ID: row.ID,
	})
	if err != nil {
		return row, fmt.Errorf("attach verification to run context receipt: %w", err)
	}
	return saved, nil
}
