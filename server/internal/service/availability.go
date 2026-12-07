package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

func (s *AgentService) Workload(ctx context.Context, wsID, caller uuid.UUID) ([]db.ListAgentWorkloadRow, error) {
	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	alwaysVisibleIssueID, alwaysVisibleChildren := runVisibleIssueExemption(ctx)
	rows, err := s.queries.ListAgentWorkload(ctx, db.ListAgentWorkloadParams{
		WorkspaceID: wsID, ChatOwner: pgconv.NonNilUUID(caller),
		OnlineSince:  s.now().Add(-runtimeOnlineWindow),
		FilterViewer: filterViewer, ViewerUserID: viewerUserID,
		AlwaysVisibleIssueID: alwaysVisibleIssueID, AlwaysVisibleChildren: alwaysVisibleChildren,
	})
	if err != nil {
		return nil, fmt.Errorf("list agent workload: %w", err)
	}
	for i := range rows {
		row := &rows[i]
		if row.LastRunFailureMessage != "" {
			row.LastRunFailureMessage = PublicRunFailureMessage(row.LastRunStatus, row.LastRunFailureKind, row.LastRunFailureMessage)
		}
	}
	return rows, nil
}

type RunWait struct {
	Reason          string `json:"wait_reason,omitempty"`
	IssueIdentifier string `json:"wait_issue_identifier,omitempty"`
}

// WaitReasons accepts only run IDs already authorized by the caller's read.
func (s *RunService) WaitReasons(ctx context.Context, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]RunWait, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.queries.ListRunWaitReasons(ctx, db.ListRunWaitReasonsParams{
		WorkspaceID: wsID, Ids: ids, OnlineSince: s.now().Add(-runtimeOnlineWindow),
	})
	if err != nil {
		return nil, fmt.Errorf("list run wait reasons: %w", err)
	}
	out := make(map[uuid.UUID]RunWait, len(rows))
	var prefix *string
	for _, row := range rows {
		wait := RunWait{Reason: row.Reason}
		if row.Reason == "working_directory" && row.BlockerIssueNumber > 0 {
			if prefix == nil {
				ws, err := issueWorkspace(ctx, s.queries, wsID)
				if err != nil {
					return nil, err
				}
				prefix = &ws.IssuePrefix
			}
			wait.IssueIdentifier = FormatIssueIdentifier(*prefix, row.BlockerIssueNumber)
		}
		out[row.ID] = wait
	}
	return out, nil
}

func (s *RunService) ReportDirectoryWait(ctx context.Context, wsID, owner, runID uuid.UUID, req protocol.DirectoryWaitRequest) error {
	var changed bool
	var row db.Run
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		run, err := lockDaemonRun(ctx, q, wsID, owner, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		if run.Status != "claimed" {
			return ErrRunNotStartable
		}
		// A valid zero UUID records a wait when the holder has no attributable run.
		blocker := pgconv.UUIDIf(req.BlockerRunID, req.Waiting)
		if !req.Waiting || req.BlockerRunID == runID {
			blocker.Bytes = uuid.Nil
		}
		if run.DirectoryWaitBlockerID == blocker {
			return nil
		}
		audience, err = runAudience(ctx, q, run)
		if err != nil {
			return err
		}
		row, err = q.SetRunDirectoryWait(ctx, db.SetRunDirectoryWaitParams{
			WorkspaceID: wsID, ID: runID, BlockerID: blocker, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("set run directory wait: %w", err)
		}
		changed = true
		return nil
	})
	if err == nil && changed {
		s.publishRun(Actor{Type: ActorMember, ID: owner}, row, audience)
	}
	return err
}

const agentSmokePrompt = "请仅回复 BATON-PROBE-OK，用于验证本机执行环境、模型与登录凭据是否正常。"

type AgentSmokeTest struct {
	ChatID uuid.UUID `json:"chat_id"`
	RunID  uuid.UUID `json:"run_id"`
}

func (s *ChatService) SmokeTestAgent(ctx context.Context, wsID, userID, agentID uuid.UUID) (AgentSmokeTest, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return AgentSmokeTest{}, ErrRunForbidden
	}
	var chat db.Chat
	var sent SendChatMessageResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID})
		if err != nil {
			return agentWriteError("read smoke test agent", err)
		}
		if agent.ArchivedAt.Valid {
			return ErrAgentAlreadyArchived
		}
		chat, sent, err = s.startChat(ctx, q, wsID, userID, CreateChatInput{
			AgentID: agentID, Title: fmt.Sprintf("执行自检 · %s", agent.Name), Visibility: ChatVisibilityPrivate,
		}, agentSmokePrompt)
		return err
	})
	if err != nil {
		return AgentSmokeTest{}, err
	}
	s.publishSentMessage(chat, userID, sent)
	return AgentSmokeTest{ChatID: chat.ID, RunID: sent.Run.ID}, nil
}
