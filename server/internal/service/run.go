package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const runLease = 3 * time.Minute

var (
	ErrRunNotFound        = errors.New("run not found")
	ErrRunNotStartable    = errors.New("run is not startable")
	ErrRunNotActive       = errors.New("run is not active")
	ErrRunAlreadyFinished = errors.New("run already finished")
)

type RunService struct {
	OnCloseSession func(uuid.UUID, uuid.UUID, string)
	eventSource
	pool      *pgxpool.Pool
	queries   *db.Queries
	now       func() time.Time
	masterKey []byte

	TokenTTL             time.Duration
	MaxClaimBundleBytes  int
	Inbox                *InboxService
	Issues               *IssueService
	MCP                  *MCPService
	OnShipPR             func(ctx context.Context, wsID, issueID uuid.UUID, prURL, branchName string)
	OnRunQueued          func(workspaceID, runtimeID uuid.UUID)
	OnRunCancelled       func(workspaceID, runtimeID, runID uuid.UUID)
	OnRunSteer           func(workspaceID, runtimeID uuid.UUID, generation int64, runID, inputID uuid.UUID, text string)
	OnCommittedChatReply func(context.Context, db.ChatMessage)
}

func NewRunService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *RunService {
	return &RunService{pool: pool, queries: queries, now: now, MaxClaimBundleBytes: protocol.MaxClaimBundleBytes}
}

func (s *RunService) SetMasterKey(secret []byte) {
	if len(secret) == 0 {
		s.masterKey = nil
		return
	}
	s.masterKey = append([]byte(nil), secret...)
}

type RunChanged struct {
	ID        uuid.UUID  `json:"id"`
	Scope     string     `json:"scope"`
	IssueID   *uuid.UUID `json:"issue_id"`
	ChatID    *uuid.UUID `json:"chat_id"`
	SquadID   *uuid.UUID `json:"squad_id"`
	AgentID   uuid.UUID  `json:"agent_id"`
	RuntimeID *uuid.UUID `json:"runtime_id"`
	Status    string     `json:"status"`
	Steerable bool       `json:"steerable"`
	RunMode   string     `json:"run_mode"`
	Silent    bool       `json:"silent,omitempty"`
	// TranscriptPurged tells clients to drop the run's cached events.
	TranscriptPurged bool `json:"transcript_purged,omitempty"`
}

func runScope(row db.Run) string {
	if row.ChatID.Valid {
		return "chat"
	}
	return "issue"
}

func runAudience(ctx context.Context, q *db.Queries, row db.Run) (*uuid.UUID, error) {
	if !row.ChatID.Valid {
		return nil, nil
	}
	chat, err := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: row.WorkspaceID, ID: row.ChatID.Bytes})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read run audience: %w", err)
	}
	return chatAudience(chat), nil
}

func (s eventSource) canPublishRun(row db.Run, audience *uuid.UUID) bool {
	if row.ChatID.Valid && audience == nil {
		if s.logger != nil {
			s.logger.Warn("suppress chat run event without owner", "run_id", row.ID)
		}
		return false
	}
	return true
}

func (s *RunService) publishRun(actor Actor, row db.Run, audiences ...*uuid.UUID) {
	if s == nil {
		return
	}
	var audience *uuid.UUID
	if len(audiences) != 0 {
		audience = audiences[0]
	}
	if !s.canPublishRun(row, audience) {
		return
	}
	s.publishScoped(row.WorkspaceID, actor, audience, EventRunChanged, RunChanged{
		ID: row.ID, Scope: runScope(row), IssueID: pgconv.PtrUUID(row.IssueID), ChatID: pgconv.PtrUUID(row.ChatID),
		SquadID: pgconv.PtrUUID(row.SquadID), AgentID: row.AgentID, RuntimeID: pgconv.PtrUUID(row.RuntimeID),
		Status: row.Status, Steerable: row.Steerable, RunMode: row.RunMode, Silent: row.SilentCheckinAt.Valid,
		TranscriptPurged: row.TranscriptPurgedAt.Valid,
	})
}

func (s *RunService) publishCancelled(actor Actor, row db.Run, audiences ...*uuid.UUID) {
	if s == nil {
		return
	}
	s.publishRun(actor, row, audiences...)
	if s.OnRunCancelled != nil && row.RuntimeID.Valid && row.ClaimedAt.Valid {
		s.OnRunCancelled(row.WorkspaceID, row.RuntimeID.Bytes, row.ID)
	}
}

func (s *RunService) publishCancelledInProject(actor Actor, row db.Run, projectID *uuid.UUID) {
	if s == nil {
		return
	}
	if !s.canPublishRun(row, nil) {
		return
	}
	s.publishProjectEvent(row.WorkspaceID, actor, projectID, EventRunChanged, RunChanged{
		ID: row.ID, Scope: runScope(row), IssueID: pgconv.PtrUUID(row.IssueID), ChatID: pgconv.PtrUUID(row.ChatID),
		SquadID: pgconv.PtrUUID(row.SquadID), AgentID: row.AgentID, RuntimeID: pgconv.PtrUUID(row.RuntimeID),
		Status: row.Status, Steerable: row.Steerable, RunMode: row.RunMode, Silent: row.SilentCheckinAt.Valid,
		TranscriptPurged: row.TranscriptPurgedAt.Valid,
	})
	if s.OnRunCancelled != nil && row.RuntimeID.Valid && row.ClaimedAt.Valid {
		s.OnRunCancelled(row.WorkspaceID, row.RuntimeID.Bytes, row.ID)
	}
}

func activeRun(status string) bool {
	return status == "claimed" || status == "running"
}

func terminalRun(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

func verifyRunRuntime(row db.Runtime, err error, owner uuid.UUID, generation int64) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRuntimeForbidden
	case err != nil:
		return fmt.Errorf("read run runtime: %w", err)
	case row.OwnerUserID != owner:
		return ErrRuntimeForbidden
	case row.Generation != generation:
		return ErrStaleGeneration
	default:
		return nil
	}
}

func runLookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRunNotFound
	}
	return fmt.Errorf("read run: %w", err)
}

func checkRunIdentity(row db.Run, runtimeID uuid.UUID, generation int64) error {
	if row.RuntimeID != pgconv.UUID(runtimeID) {
		return ErrRuntimeForbidden
	}
	if row.Generation != generation {
		return ErrStaleGeneration
	}
	return nil
}

// Daemon mutations hold the runtime generation fence through the run write.
func lockDaemonRun(ctx context.Context, q *db.Queries, wsID, owner, runID, runtimeID uuid.UUID, generation int64) (db.Run, error) {
	runtime, err := q.LockRuntimeForRun(ctx, db.LockRuntimeForRunParams{WorkspaceID: wsID, ID: runtimeID})
	if err := verifyRunRuntime(runtime, err, owner, generation); err != nil {
		return db.Run{}, err
	}
	row, err := q.LockRun(ctx, db.LockRunParams{WorkspaceID: wsID, ID: runID})
	if err != nil {
		return db.Run{}, runLookupError(err)
	}
	return row, checkRunIdentity(row, runtimeID, generation)
}

func (s *RunService) StartRun(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.StartRunRequest) (protocol.StartRunResponse, error) {
	if err := validateRunContextAck(req.ContextAck); err != nil {
		return protocol.StartRunResponse{}, err
	}
	var row db.Run
	var started, changed bool
	var audience *uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		var err error
		row, err = lockDaemonRun(ctx, q, wsID, ownerUserID, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		switch row.Status {
		case "claimed":
			row, err = q.StartRun(ctx, db.StartRunParams{WorkspaceID: wsID, ID: runID, StartedAt: pgconv.Timestamptz(s.now())})
			if err != nil {
				return fmt.Errorf("start run: %w", err)
			}
			started = true
			changed = true
		case "running":
		default:
			return ErrRunNotStartable
		}
		var acked bool
		row, acked, err = ackRunContextReceipt(ctx, q, row, req.ContextAck, s.now())
		if err != nil {
			return err
		}
		changed = changed || acked
		if req.Steerable && !row.Steerable {
			row, err = q.UpgradeRunSteerable(ctx, db.UpgradeRunSteerableParams{WorkspaceID: wsID, ID: runID, UpdatedAt: s.now()})
			if err != nil {
				return fmt.Errorf("enable run steering: %w", err)
			}
			changed = true
		}
		if changed {
			audience, err = runAudience(ctx, q, row)
		}
		return err
	})
	if err != nil {
		return protocol.StartRunResponse{}, err
	}
	if changed {
		s.publishRun(Actor{Type: ActorMember, ID: ownerUserID}, row, audience)
	}
	if started && row.IssueID.Valid && !row.IsGuest && row.WorkflowStep == "" {
		s.maybeAdvanceIssueOnRunStart(ctx, wsID, row, Actor{Type: ActorAgent, ID: row.AgentID})
	}
	return protocol.StartRunResponse{RunID: row.ID, Status: row.Status, StartedAt: row.StartedAt.Time, Steerable: row.Steerable}, nil
}

func (s *RunService) HeartbeatRun(ctx context.Context, wsID, ownerUserID, runID uuid.UUID, req protocol.RunHeartbeatRequest) (protocol.RunHeartbeatResponse, error) {
	var out protocol.RunHeartbeatResponse
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockDaemonRun(ctx, q, wsID, ownerUserID, runID, req.RuntimeID, req.Generation)
		if err != nil {
			return err
		}
		out = protocol.RunHeartbeatResponse{RunID: row.ID, Status: row.Status, CancelRequested: row.Status == "cancelled"}
		if out.CancelRequested {
			return nil
		}
		if !activeRun(row.Status) {
			return ErrRunNotActive
		}
		now := s.now()
		if err := q.HeartbeatRun(ctx, db.HeartbeatRunParams{WorkspaceID: wsID, ID: runID, LastHeartbeatAt: pgconv.Timestamptz(now)}); err != nil {
			return fmt.Errorf("heartbeat run: %w", err)
		}
		ttl := s.TokenTTL
		if ttl <= 0 {
			ttl = 4 * time.Hour
		}
		minExp := now.Add(min(ttl, 24*time.Hour))
		if err := q.ExtendRunTokensExpiry(ctx, db.ExtendRunTokensExpiryParams{
			WorkspaceID:  wsID,
			RunID:        runID,
			MinExpiresAt: minExp,
		}); err != nil {
			return fmt.Errorf("extend run token expiry: %w", err)
		}
		out.LeaseUntil = now.Add(runLease)
		pending, err := q.ListPendingRunSteers(ctx, db.ListPendingRunSteersParams{WorkspaceID: wsID, RunID: runID})
		if err != nil {
			return fmt.Errorf("read pending steering inputs: %w", err)
		}
		var messageIDs []uuid.UUID
		for _, input := range pending {
			if input.SourceChatMessageID.Valid {
				messageIDs = append(messageIDs, input.SourceChatMessageID.Bytes)
			}
		}
		rows, err := chatMessageAttachments(ctx, q, wsID, row.ChatID.Bytes, messageIDs)
		if err != nil {
			return err
		}
		files := chatAttachmentsByMessage(rows)
		for _, input := range pending {
			body := protocol.AppendAttachmentInstructions(NeutralDocMentions(input.Body), attachmentSnapshots(files[input.SourceChatMessageID.Bytes]))
			out.PendingInputs = append(out.PendingInputs, protocol.PendingRunInput{ID: input.ID, Text: body})
		}
		return nil
	})
	return out, err
}

func (s *RunService) CancelRun(ctx context.Context, wsID, runID uuid.UUID) (db.Run, error) {
	var row db.Run
	var changed bool
	var inputs []db.RunInput
	var changedPeerAsks []db.PeerAsk
	var wakePeerAskers bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		scope, sErr := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: runID})
		if sErr != nil {
			return runLookupError(sErr)
		}
		if scope.IssueID.Valid {
			if vErr := checkRunIssueVisible(ctx, q, wsID, scope.IssueID.Bytes); vErr != nil {
				return vErr
			}
		}
		var err error
		row, err = q.LockIssueRun(ctx, db.LockIssueRunParams{WorkspaceID: wsID, ID: runID})
		if err != nil {
			return runLookupError(err)
		}
		if row.Status == "cancelled" {
			return nil
		}
		if terminalRun(row.Status) {
			return ErrRunAlreadyFinished
		}
		changed = true
		now := s.now()
		row, err = cancelRunTx(ctx, q, row, now)
		if err != nil {
			return err
		}
		status := "failed"
		if row.Steerable {
			status = "uncertain"
		}
		inputs, err = terminalizeRunInputs(ctx, q, row, status, "run_cancelled", now)
		if err != nil {
			return err
		}
		changedPeerAsks, wakePeerAskers, err = resolveRunPeerAsksTx(ctx, q, wsID, row.ID, "cancelled", "", uuid.Nil, now)
		return err
	})
	if err != nil {
		return db.Run{}, err
	}
	if changed {
		actor, _ := ActorFromContext(ctx)
		if row.IssueID.Valid {
			s.reconcileIssueParent(ctx, wsID, row.IssueID.Bytes, actor)
		}
		s.publishCancelled(actor, row)
		for _, input := range inputs {
			s.publishRunInput(actor, row, input, nil)
		}
		for _, pa := range changedPeerAsks {
			s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{ID: pa.ID, IssueID: pa.IssueID})
		}
		if wakePeerAskers && row.IssueID.Valid {
			_ = s.WakePeerAskers(ctx, wsID, row.IssueID.Bytes)
		}
	}
	return row, nil
}

func cancelRunTx(ctx context.Context, q *db.Queries, row db.Run, now time.Time) (db.Run, error) {
	return terminateRunTx(ctx, q, row, "cancelled", "", "", row.SessionID, "", "", "", now)
}

func terminateRunTx(ctx context.Context, q *db.Queries, row db.Run, status, kind, message, session, branchName, leftoverRef, prURL string, now time.Time) (db.Run, error) {
	saved, err := q.SetRunTerminal(ctx, db.SetRunTerminalParams{
		WorkspaceID: row.WorkspaceID, ID: row.ID, Status: status, FailureKind: kind,
		FailureMessage: message, SessionID: session, BranchName: branchName, LeftoverRef: leftoverRef,
		PrUrl: prURL, FinishedAt: pgconv.Timestamptz(now),
	})
	if err != nil {
		return db.Run{}, fmt.Errorf("set terminal run state: %w", err)
	}
	return saved, revokeRunTokensTx(ctx, q, row.WorkspaceID, row.ID, now)
}
