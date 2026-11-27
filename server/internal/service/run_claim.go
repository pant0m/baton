package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

var (
	errSkipRunCandidate    = errors.New("run candidate no longer eligible")
	errRuntimeFull         = errors.New("runtime at capacity")
	errClaimEnded          = errors.New("claim ended before bundle assembly")
	errClaimBindingChanged = errors.New("agent binding changed before bundle assembly")
)

func (s *RunService) Claim(ctx context.Context, wsID, ownerUserID uuid.UUID, req protocol.ClaimRequest) (*protocol.RunExecutionBundle, error) {
	runtime, err := s.queries.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: req.RuntimeID})
	if err := verifyRunRuntime(runtime, err, ownerUserID, req.Generation); err != nil {
		return nil, err
	}
	candidates, err := s.queries.ListClaimCandidates(ctx, db.ListClaimCandidatesParams{WorkspaceID: wsID, RuntimeID: issueUUID(req.RuntimeID)})
	if err != nil {
		return nil, fmt.Errorf("list run claim candidates: %w", err)
	}
	actor := Actor{Type: "member", ID: ownerUserID}
	for _, candidate := range candidates {
		var claim db.Run
		var raw string
		var expires time.Time
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			var err error
			claim, err = claimRunCandidate(ctx, q, wsID, ownerUserID, req, candidate, s.now)
			if err != nil {
				return err
			}
			raw, expires, err = mintRunTokenTx(ctx, q, wsID, claim.ID, claim.AgentID, claim.IssueID.Bytes, claim.ClaimedAt.Time, s.TokenTTL)
			return err
		})
		switch {
		case errors.Is(err, errSkipRunCandidate):
			continue
		case errors.Is(err, errRuntimeFull):
			return nil, nil
		case err != nil:
			return nil, err
		}

		s.publishRun(actor, claim)
		bundle, err := s.loadExecutionBundle(ctx, claim, ownerUserID)
		if errors.Is(err, errClaimEnded) {
			return nil, nil
		}
		if err == nil {
			bundle.RunToken, bundle.RunTokenExpiresAt = raw, expires
			err = s.checkClaimBundleSize(bundle)
		}
		if err != nil {
			// An undelivered claim needs compensation even if the request disconnected.
			recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			requeueErr := s.requeueUndeliveredRun(recovery, actor, claim)
			if errors.Is(err, errClaimBindingChanged) && requeueErr == nil {
				return nil, nil
			}
			return nil, errors.Join(err, requeueErr)
		}
		return bundle, nil
	}
	return nil, nil
}

func (s *RunService) checkClaimBundleSize(bundle *protocol.RunExecutionBundle) error {
	limit := protocol.MaxClaimBundleBytes
	if s.MaxClaimBundleBytes > 0 {
		limit = min(limit, s.MaxClaimBundleBytes)
	}
	encoded, err := json.Marshal(bundle)
	if err != nil {
		return fmt.Errorf("encode claim bundle: %w", err)
	}
	if len(encoded) > limit {
		return fmt.Errorf("claim bundle exceeds %d-byte limit (%d bytes)", limit, len(encoded))
	}
	return nil
}

func claimRunCandidate(ctx context.Context, q *db.Queries, wsID, owner uuid.UUID, req protocol.ClaimRequest, candidate db.ListClaimCandidatesRow, now func() time.Time) (db.Run, error) {
	runtime, err := q.LockRuntimeForClaim(ctx, db.LockRuntimeForClaimParams{WorkspaceID: wsID, ID: req.RuntimeID})
	if err := verifyRunRuntime(runtime, err, owner, req.Generation); err != nil {
		return db.Run{}, err
	}
	runtimeID := issueUUID(req.RuntimeID)
	active, err := q.CountActiveRuntimeRuns(ctx, db.CountActiveRuntimeRunsParams{WorkspaceID: wsID, RuntimeID: runtimeID})
	if err != nil {
		return db.Run{}, fmt.Errorf("count active runtime runs: %w", err)
	}
	if active >= int64(runtime.MaxConcurrency) {
		return db.Run{}, errRuntimeFull
	}

	agent, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: candidate.AgentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("lock agent for run claim: %w", err)
	}
	if agent.ArchivedAt.Valid || agent.RuntimeID != runtimeID {
		return db.Run{}, errSkipRunCandidate
	}
	active, err = q.CountActiveAgentRuns(ctx, db.CountActiveAgentRunsParams{WorkspaceID: wsID, AgentID: agent.ID})
	if err != nil {
		return db.Run{}, fmt.Errorf("count active agent runs: %w", err)
	}
	if active >= int64(agent.MaxConcurrency) {
		return db.Run{}, errSkipRunCandidate
	}

	run, err := q.LockQueuedRun(ctx, db.LockQueuedRunParams{WorkspaceID: wsID, ID: candidate.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("lock queued run: %w", err)
	}
	live, err := q.HasActiveAgentIssueRun(ctx, db.HasActiveAgentIssueRunParams{WorkspaceID: wsID, AgentID: agent.ID, IssueID: run.IssueID})
	if err != nil {
		return db.Run{}, fmt.Errorf("check active agent issue run: %w", err)
	}
	if live {
		return db.Run{}, errSkipRunCandidate
	}
	run, err = q.ClaimRun(ctx, db.ClaimRunParams{
		WorkspaceID: wsID, ID: run.ID, RuntimeID: runtimeID,
		Generation: req.Generation, ClaimedAt: runTimestamp(now()),
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "runs_active_issue_session_unique" {
		return db.Run{}, errSkipRunCandidate
	}
	if err != nil {
		return db.Run{}, fmt.Errorf("claim queued run: %w", err)
	}
	return run, nil
}

func (s *RunService) requeueUndeliveredRun(ctx context.Context, actor Actor, claim db.Run) error {
	var requeued db.Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.RuntimeID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock runtime for claim compensation: %w", err)
		}
		// Generation replacement already owns recovery of this attempt.
		if runtime.Generation != claim.Generation {
			return nil
		}
		row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.ID})
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "claimed" || row.Generation != claim.Generation || row.RuntimeID != claim.RuntimeID ||
			!row.ClaimedAt.Time.Equal(claim.ClaimedAt.Time) {
			return nil
		}
		now := s.now()
		requeued, err = q.RequeueUndeliveredRun(ctx, db.RequeueUndeliveredRunParams{WorkspaceID: claim.WorkspaceID, ID: claim.ID, UpdatedAt: now})
		if err != nil {
			return fmt.Errorf("requeue undelivered run: %w", err)
		}
		return revokeRunTokensTx(ctx, q, claim.WorkspaceID, claim.ID, now)
	})
	if err == nil {
		s.publishQueued(actor, requeued)
	}
	return err
}

func (s *RunService) loadExecutionBundle(ctx context.Context, claim db.Run, owner uuid.UUID) (*protocol.RunExecutionBundle, error) {
	wsID, runtimeID := claim.WorkspaceID, uuid.UUID(claim.RuntimeID.Bytes)
	out := &protocol.RunExecutionBundle{Run: protocol.RunDescriptor{
		ID: claim.ID, WorkspaceID: wsID, IssueID: claim.IssueID.Bytes, AgentID: claim.AgentID, RuntimeID: runtimeID,
		Attempt: int(claim.Attempt), TriggerKind: claim.TriggerKind, Generation: claim.Generation,
	}}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetRun(ctx, db.GetRunParams{WorkspaceID: wsID, ID: claim.ID})
		if err != nil {
			return runLookupError(err)
		}
		if row.Status != "claimed" {
			return errClaimEnded
		}
		runtime, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
		if err := verifyRunRuntime(runtime, err, owner, claim.Generation); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: claim.IssueID.Bytes})
		if err != nil {
			return issueLookupError("read execution issue", err)
		}
		out.Issue = protocol.IssueSnapshot{
			ID: issue.ID, Identifier: FormatIssueIdentifier(workspace.IssuePrefix, issue.Number),
			Title: issue.Title, Description: issue.Description, StatusKey: issue.StatusKey, Priority: issue.Priority,
			ProjectID: workflowUUIDPointer(issue.ProjectID), ParentID: workflowUUIDPointer(issue.ParentID),
		}
		if out.Issue.ProjectID != nil {
			out.Project, err = loadRunProject(ctx, q, wsID, *out.Issue.ProjectID)
			if err != nil {
				return err
			}
		}
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: claim.AgentID})
		if err != nil {
			return agentWriteError("read execution agent", err)
		}
		if agent.ArchivedAt.Valid || agent.RuntimeID != claim.RuntimeID {
			return errClaimBindingChanged
		}
		out.Agent = protocol.AgentExecutionConfig{
			ID: agent.ID, Name: agent.Name, Instructions: agent.Instructions, Model: agent.Model,
			ThinkingLevel: agent.ThinkingLevel, EnvVars: map[string]string{}, CustomArgs: []string{},
		}
		if err := json.Unmarshal(agent.EnvVars, &out.Agent.EnvVars); err != nil {
			return errors.New("decode execution agent environment")
		}
		if err := json.Unmarshal(agent.CustomArgs, &out.Agent.CustomArgs); err != nil {
			return errors.New("decode execution agent arguments")
		}
		out.Skills, err = loadRunSkills(ctx, q, wsID, agent.ID)
		if err != nil {
			return err
		}
		out.WorkspaceMCPServers, out.AgentPrivateMCPServers, err = LoadAgentMCPLayers(ctx, q, wsID, agent.ID)
		if err != nil {
			return err
		}
		session, err := q.GetAgentIssueSession(ctx, db.GetAgentIssueSessionParams{WorkspaceID: wsID, AgentID: agent.ID, IssueID: issue.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read agent issue session: %w", err)
		}
		if session.RuntimeID == runtimeID {
			out.Run.SessionID = session.SessionID
		}
		return nil
	})
	return out, err
}

func loadRunProject(ctx context.Context, q *db.Queries, wsID, projectID uuid.UUID) (*protocol.ProjectSnapshot, error) {
	project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
	if err != nil {
		return nil, projectLookupError("read execution project", err)
	}
	rows, err := q.ListRunProjectResources(ctx, db.ListRunProjectResourcesParams{WorkspaceID: wsID, ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("read execution project resources: %w", err)
	}
	out := &protocol.ProjectSnapshot{ID: project.ID, Name: project.Name, Resources: make([]protocol.ProjectResourceSnapshot, 0, len(rows))}
	for _, row := range rows {
		var ref resourceRef
		if err := json.Unmarshal(row.Ref, &ref); err != nil {
			return nil, fmt.Errorf("decode execution project resource: %w", err)
		}
		out.Resources = append(out.Resources, protocol.ProjectResourceSnapshot{
			ID: row.ID, Kind: row.Kind, Label: row.Label, Position: row.Position, URL: ref.URL, GitRef: ref.GitRef,
			MachineID: ref.MachineID, Path: ref.Path, Mode: ref.Mode,
		})
	}
	return out, nil
}

func loadRunSkills(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID) ([]protocol.SkillBundle, error) {
	skills, err := LoadEnabledAgentSkills(ctx, q, wsID, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.SkillBundle, 0, len(skills))
	for _, skill := range skills {
		bundle := protocol.SkillBundle{ID: skill.ID, Name: skill.Name, Description: skill.Description,
			Content: skill.Content, Files: make([]protocol.SkillFileBundle, 0, len(skill.Files))}
		for _, file := range skill.Files {
			bundle.Files = append(bundle.Files, protocol.SkillFileBundle{RelPath: file.RelPath, Content: file.Content})
		}
		out = append(out, bundle)
	}
	return out, nil
}
