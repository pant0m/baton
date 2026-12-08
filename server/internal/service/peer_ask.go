package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const (
	maxPeerAskBodyBytes      = 64 * 1024
	defaultPeerAskTTLSeconds = 3600
	minPeerAskTTLSeconds     = 60
	maxPeerAskTTLSeconds     = 86400
	maxRunPeerAsks           = 3
	maxRecentIssuePeerAsks   = 12
	peerAskRollingWindow     = 24 * time.Hour
	maxPeerAskDepth          = 2
)

var (
	ErrPeerAskNotFound         = errors.New("peer ask not found")
	ErrPeerAskNotPending       = errors.New("peer ask is no longer pending")
	ErrPeerAskCycle            = errors.New("cannot ask an agent that is already waiting on your answer")
	ErrPeerAskDuplicatePending = errors.New("a pending peer ask to this agent already exists on this issue")
)

func peerAskNotPendingError(id uuid.UUID, status string) error {
	return wrapSentinelReason(ErrPeerAskNotPending, fmt.Sprintf("peer ask %s has status %q and is no longer pending; re-read the issue comments and peer asks before acting", id, status))
}

type PeerAsk struct {
	ID             uuid.UUID  `json:"id"`
	WorkspaceID    uuid.UUID  `json:"workspace_id"`
	IssueID        uuid.UUID  `json:"issue_id"`
	AskerAgentID   uuid.UUID  `json:"asker_agent_id"`
	AskerRunID     uuid.UUID  `json:"asker_run_id"`
	TargetAgentID  uuid.UUID  `json:"target_agent_id"`
	AskCommentID   uuid.UUID  `json:"ask_comment_id"`
	ParentAskID    *uuid.UUID `json:"parent_ask_id"`
	Depth          int        `json:"depth"`
	Status         string     `json:"status"`
	Resolution     string     `json:"resolution"`
	TargetRunID    *uuid.UUID `json:"target_run_id"`
	ReplyCommentID *uuid.UUID `json:"reply_comment_id"`
	ResumeState    string     `json:"resume_state"`
	ResumeRunID    *uuid.UUID `json:"resume_run_id"`
	QuestionBody   string     `json:"question_body"`
	ReplyBody      string     `json:"reply_body"`
	ExpiresAt      time.Time  `json:"expires_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type CreatePeerAskInput struct {
	TargetAgentID uuid.UUID `json:"target_agent_id"`
	Body          string    `json:"body"`
	ClientOpID    string    `json:"client_op_id"`
	TTLSeconds    *int      `json:"ttl_seconds"`
}

type CreatePeerAskResult struct {
	PeerAsk  PeerAsk
	Replayed bool
}

type ReplyPeerAskInput struct {
	Body string `json:"body"`
}

type PeerAskService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	runs    *RunService
	now     func() time.Time
}

func NewPeerAskService(pool *pgxpool.Pool, queries *db.Queries, runs *RunService, now func() time.Time) *PeerAskService {
	if now == nil {
		now = time.Now
	}
	return &PeerAskService{
		pool:    pool,
		queries: queries,
		runs:    runs,
		now:     now,
	}
}

func issueSpecSHA256(desc, criteria, feedback string) string {
	sum := sha256.Sum256([]byte(desc + "\x00" + criteria + "\x00" + feedback))
	return hex.EncodeToString(sum[:])
}

func validatePeerAskBody(raw string) (string, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, "\x00", ""))
	if cleaned == "" || !utf8.ValidString(cleaned) || len(cleaned) > maxPeerAskBodyBytes {
		return "", ErrValidation{Field: "body", Message: "body must be 1 to 65536 bytes of valid UTF-8 text"}
	}
	return NeutralDocMentions(cleaned), nil
}

func resolvePeerAskTTL(ttl *int) (int, error) {
	if ttl == nil || *ttl == 0 {
		return defaultPeerAskTTLSeconds, nil
	}
	if *ttl < 0 {
		return 0, ErrValidation{Field: "ttl_seconds", Message: "ttl_seconds must be positive"}
	}
	return min(max(*ttl, minPeerAskTTLSeconds), maxPeerAskTTLSeconds), nil
}

func hydratePeerAsks(ctx context.Context, q *db.Queries, wsID uuid.UUID, rows []db.PeerAsk) ([]PeerAsk, error) {
	if len(rows) == 0 {
		return []PeerAsk{}, nil
	}
	cache := make(map[uuid.UUID]string, len(rows)*2)
	readBody := func(id uuid.UUID) (string, error) {
		if id == uuid.Nil {
			return "", nil
		}
		if body, ok := cache[id]; ok {
			return body, nil
		}
		c, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			cache[id] = ""
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("read peer ask comment: %w", err)
		}
		if c.DeletedAt.Valid {
			cache[id] = ""
			return "", nil
		}
		cache[id] = c.Body
		return c.Body, nil
	}
	out := make([]PeerAsk, 0, len(rows))
	for _, row := range rows {
		qBody, err := readBody(row.AskCommentID)
		if err != nil {
			return nil, err
		}
		var rBody string
		if row.ReplyCommentID.Valid {
			rBody, err = readBody(row.ReplyCommentID.Bytes)
			if err != nil {
				return nil, err
			}
		}
		if rBody == "" && row.AutoReplyBody != "" {
			rBody = row.AutoReplyBody
		}
		out = append(out, PeerAsk{
			ID:             row.ID,
			WorkspaceID:    row.WorkspaceID,
			IssueID:        row.IssueID,
			AskerAgentID:   row.AskerAgentID,
			AskerRunID:     row.AskerRunID,
			TargetAgentID:  row.TargetAgentID,
			AskCommentID:   row.AskCommentID,
			ParentAskID:    pgconv.PtrUUID(row.ParentAskID),
			Depth:          int(row.Depth),
			Status:         row.Status,
			Resolution:     row.Resolution,
			TargetRunID:    pgconv.PtrUUID(row.TargetRunID),
			ReplyCommentID: pgconv.PtrUUID(row.ReplyCommentID),
			ResumeState:    row.ResumeState,
			ResumeRunID:    pgconv.PtrUUID(row.ResumeRunID),
			QuestionBody:   NeutralDocMentions(qBody),
			ReplyBody:      NeutralDocMentions(rBody),
			ExpiresAt:      row.ExpiresAt,
			ResolvedAt:     pgconv.PtrTimestamptz(row.ResolvedAt),
			CreatedAt:      row.CreatedAt,
			UpdatedAt:      row.UpdatedAt,
		})
	}
	return out, nil
}

func hydratePeerAsk(ctx context.Context, q *db.Queries, row db.PeerAsk) (PeerAsk, error) {
	items, err := hydratePeerAsks(ctx, q, row.WorkspaceID, []db.PeerAsk{row})
	if err != nil {
		return PeerAsk{}, err
	}
	return items[0], nil
}

func (s *PeerAskService) List(ctx context.Context, wsID uuid.UUID, ref string) ([]PeerAsk, error) {
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun && principal.WorkspaceID != wsID {
		return nil, runWorkspaceForbidden(principal.WorkspaceID)
	}
	var out []PeerAsk
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		rows, err := q.ListIssuePeerAsks(ctx, db.ListIssuePeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("list issue peer asks: %w", err)
		}
		out, err = hydratePeerAsks(ctx, q, wsID, rows)
		return err
	})
	return out, err
}

type peerAskTriggerContext struct {
	PeerAskCommentID uuid.UUID `json:"peer_ask_comment_id"`
}

type peerReplyTriggerContext struct {
	PeerAskID uuid.UUID `json:"peer_ask_id"`
}

func (s *PeerAskService) Ask(ctx context.Context, wsID uuid.UUID, ref string, in CreatePeerAskInput) (CreatePeerAskResult, error) {
	principal, ok := RunPrincipalFrom(ctx)
	if !ok {
		return CreatePeerAskResult{}, RunForbidden("peer asks require an active issue run token")
	}
	if principal.WorkspaceID != wsID {
		return CreatePeerAskResult{}, runWorkspaceForbidden(principal.WorkspaceID)
	}
	if principal.Scope != "issue" || principal.AgentID == uuid.Nil {
		return CreatePeerAskResult{}, RunForbidden("peer asks require an issue-scoped run token; chat runs cannot create issue peer asks")
	}
	if in.TargetAgentID == uuid.Nil {
		return CreatePeerAskResult{}, ErrValidation{Field: "target_agent_id", Message: "target_agent_id is required"}
	}
	if in.TargetAgentID == principal.AgentID {
		return CreatePeerAskResult{}, ErrValidation{Field: "target_agent_id", Message: "cannot ask yourself"}
	}
	body, err := validatePeerAskBody(in.Body)
	if err != nil {
		return CreatePeerAskResult{}, err
	}
	op, err := clientOperationID(in.ClientOpID)
	if err != nil {
		return CreatePeerAskResult{}, err
	}
	ttlSeconds, err := resolvePeerAskTTL(in.TTLSeconds)
	if err != nil {
		return CreatePeerAskResult{}, err
	}

	actor := Actor{Type: ActorAgent, ID: principal.AgentID}
	var out CreatePeerAskResult
	var askComment Comment
	var targetRun db.Run
	var createdInput db.RunInput
	var enqueuedNewRun bool

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if initial.ID != principal.IssueID {
			return runOtherIssueForbidden(ctx, q, ws, principal, initial, "create a peer ask on")
		}

		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("lock issue for peer ask", err)
		}

		if op.Valid {
			prior, opErr := q.GetPeerAskByOpID(ctx, db.GetPeerAskByOpIDParams{
				WorkspaceID: wsID,
				AskerRunID:  principal.RunID,
				ClientOpID:  op,
			})
			if opErr == nil {
				priorHydrated, hErr := hydratePeerAsk(ctx, q, prior)
				if hErr != nil {
					return hErr
				}
				if prior.IssueID != issue.ID || prior.TargetAgentID != in.TargetAgentID || (priorHydrated.QuestionBody != "" && priorHydrated.QuestionBody != body) {
					return ErrClientOpConflict
				}
				if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
					return err
				}
				out = CreatePeerAskResult{PeerAsk: priorHydrated, Replayed: true}
				return nil
			}
			if !errors.Is(opErr, pgx.ErrNoRows) {
				return fmt.Errorf("lookup peer ask client_op_id: %w", opErr)
			}
		}

		// Unlocked pre-reads before comment creation (rank 5 held).
		targetPreview, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: in.TargetAgentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrValidation{Field: "target_agent_id", Message: "target agent must belong to this workspace"}
		}
		if err != nil {
			return fmt.Errorf("read target agent for peer ask: %w", err)
		}
		if err := requireAgentAccess(ctx, q, targetPreview, principal.ActiveOriginUserID(), ErrValidation{Field: "target_agent_id", Message: "target agent must belong to this workspace"}); err != nil {
			return err
		}
		if targetPreview.ArchivedAt.Valid {
			return ErrAgentAlreadyArchived
		}
		if !targetPreview.RuntimeID.Valid {
			return ErrValidation{Field: "target_agent_id", Message: fmt.Sprintf("target agent %q (%s) is not bound to a runtime; run \"baton agent list\" and pick a bound agent from the workspace roster", targetPreview.Name, targetPreview.ID)}
		}

		sourcePreview, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: principal.RunID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunTokenRevoked
		}
		if err != nil {
			return fmt.Errorf("read asker run for peer ask: %w", err)
		}

		now := s.now()
		mentions := ParseMentions(body)
		targetMention := Mention{Type: ActorAgent, ID: in.TargetAgentID}
		if !slices.Contains(mentions, targetMention) {
			mentions = append(mentions, targetMention)
		}
		mentionsPayload, err := json.Marshal(mentions)
		if err != nil {
			return fmt.Errorf("encode peer ask mentions: %w", err)
		}

		// CreateComment updates issues (rank 5, already held) and inserts comments.
		commentRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID:   wsID,
			IssueID:       issue.ID,
			AuthorType:    ActorAgent,
			AuthorID:      principal.AgentID,
			Body:          body,
			IsNote:        false,
			Mentions:      mentionsPayload,
			AuthorSquadID: sourcePreview.SquadID,
			AuthorIsGuest: sourcePreview.IsGuest,
			CreatedAt:     now,
			SourceRunID:   pgconv.UUID(principal.RunID),
		})
		if err != nil {
			return fmt.Errorf("create peer ask comment: %w", err)
		}
		askComment = Comment{Comment: commentRow, Mentions: mentions, Reactions: []CommentReactionSummary{}}

		// Rank 10: squads (if issue is squad-assigned)
		var targetSquadID pgtype.UUID
		var targetSquadRole string
		var targetIsGuest bool
		if issue.AssigneeType.String == ActorSquad && issue.AssigneeID.Valid {
			squads, sqErr := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{
				WorkspaceID: wsID,
				Ids:         []uuid.UUID{issue.AssigneeID.Bytes},
			})
			if sqErr != nil {
				return sqErr
			}
			if len(squads) > 0 {
				sq := squads[0]
				members, mErr := q.ListSquadMembers(ctx, db.ListSquadMembersParams{
					WorkspaceID: wsID,
					SquadIds:    []uuid.UUID{sq.ID},
				})
				if mErr != nil {
					return mErr
				}
				if squadHasAgent(sq, members, in.TargetAgentID) {
					targetSquadID = pgconv.UUID(sq.ID)
					targetSquadRole = SquadRoleMember
					if sq.LeaderAgentID == in.TargetAgentID {
						targetSquadRole = SquadRoleLeader
					}
				}
			}
		}

		// Rank 11: agents (sorted UUID order)
		var askerAgent, targetAgent db.Agent
		for _, agentID := range sortUUIDs([]uuid.UUID{principal.AgentID, in.TargetAgentID}) {
			if agentID == principal.AgentID {
				a, aErr := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: wsID, ID: agentID})
				if errors.Is(aErr, pgx.ErrNoRows) || (aErr == nil && a.ArchivedAt.Valid) {
					return ErrRunTokenRevoked
				}
				if aErr != nil {
					return fmt.Errorf("lock asker agent: %w", aErr)
				}
				askerAgent = a
			} else {
				a, aErr := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: agentID})
				if errors.Is(aErr, pgx.ErrNoRows) {
					return ErrValidation{Field: "target_agent_id", Message: "target agent must belong to this workspace"}
				}
				if aErr != nil {
					return fmt.Errorf("lock target agent: %w", aErr)
				}
				if err := requireAgentAccess(ctx, q, a, principal.ActiveOriginUserID(), ErrValidation{Field: "target_agent_id", Message: "target agent must belong to this workspace"}); err != nil {
					return err
				}
				if a.ArchivedAt.Valid {
					return ErrAgentAlreadyArchived
				}
				if !a.RuntimeID.Valid {
					return ErrValidation{Field: "target_agent_id", Message: fmt.Sprintf("target agent %q (%s) is not bound to a runtime; run \"baton agent list\" and pick a bound agent from the workspace roster", a.Name, a.ID)}
				}
				targetAgent = a
			}
		}
		_ = askerAgent

		// Rank 13: runs
		candidates, err := q.ListUnfinishedIssueRunsByAgentIDs(ctx, db.ListUnfinishedIssueRunsByAgentIDsParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
			AgentIds:    []uuid.UUID{in.TargetAgentID},
		})
		if err != nil {
			return fmt.Errorf("list target unfinished runs: %w", err)
		}
		runIDs := make([]uuid.UUID, 0, len(candidates)+1)
		runIDs = append(runIDs, principal.RunID)
		for _, r := range candidates {
			runIDs = append(runIDs, r.ID)
		}
		sortUUIDs(runIDs)
		runIDs = slices.Compact(runIDs)
		lockedRuns, err := q.LockRunsByID(ctx, db.LockRunsByIDParams{
			WorkspaceID: wsID,
			Ids:         runIDs,
		})
		if err != nil {
			return fmt.Errorf("lock runs for peer ask: %w", err)
		}

		var askerRun db.Run
		var queuedTargetRun db.Run
		for _, r := range lockedRuns {
			if r.ID == principal.RunID {
				askerRun = r
			}
			if r.AgentID == in.TargetAgentID && r.IssueID.Valid && r.IssueID.Bytes == issue.ID && r.Status == "queued" {
				if queuedTargetRun.ID == uuid.Nil || r.CreatedAt.Before(queuedTargetRun.CreatedAt) {
					queuedTargetRun = r
				}
			}
		}
		if err := fenceLockedRunWrite(ctx, q, askerRun, s.now); err != nil {
			return err
		}
		if err := q.MarkRunDelivery(ctx, db.MarkRunDeliveryParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
			ID:          principal.RunID,
			ReceivedAt:  pgconv.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("mark peer ask run delivery: %w", err)
		}

		if queuedTargetRun.ID != uuid.Nil {
			targetRun = queuedTargetRun
		} else {
			triggerCtx, mErr := json.Marshal(peerAskTriggerContext{PeerAskCommentID: commentRow.ID})
			if mErr != nil {
				return mErr
			}
			askerOrigin := runRowOriginUserID(askerRun)
			if !askerOrigin.Valid {
				askerOrigin = pgconv.NonNilUUID(principal.ChainOriginUserID())
			}
			targetRun, err = enqueueRun(withExplicitRunOrigin(ctx, askerOrigin), q, db.EnqueueRunParams{
				WorkspaceID:     wsID,
				IssueID:         pgconv.UUID(issue.ID),
				SquadID:         targetSquadID,
				IsGuest:         targetIsGuest,
				AgentID:         targetAgent.ID,
				RuntimeID:       targetAgent.RuntimeID,
				TriggerKind:     "peer_ask",
				TriggeredByType: ActorAgent,
				TriggeredByID:   principal.AgentID,
				ParentRunID:     pgconv.UUID(principal.RunID),
				OriginUserID:    askerOrigin,
				TriggerContext:  triggerCtx,
				RunMode:         "rpc",
				Attempt:         1,
				CreatedAt:       now,
			})
			if err != nil {
				return err
			}
			enqueuedNewRun = true
		}

		// Rank 14: run_inputs (INSERT)
		inputTime := now
		existingInputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: wsID, RunID: targetRun.ID})
		if err != nil {
			return err
		}
		if len(existingInputs) > 0 && !inputTime.Truncate(time.Microsecond).After(existingInputs[len(existingInputs)-1].CreatedAt) {
			inputTime = existingInputs[len(existingInputs)-1].CreatedAt.Add(time.Microsecond)
		}
		createdInput, err = q.InsertRunInput(ctx, db.InsertRunInputParams{
			WorkspaceID:     wsID,
			RunID:           targetRun.ID,
			Kind:            "peer_ask",
			SourceCommentID: pgconv.UUID(commentRow.ID),
			SourceRunID:     pgconv.UUID(askerRun.ID),
			RootID:          pgconv.UUID(commentRow.ID),
			SquadID:         targetSquadID,
			SquadRole:       targetSquadRole,
			IsGuest:         targetIsGuest,
			AuthorType:      ActorAgent,
			AuthorID:        principal.AgentID,
			Body:            commentRow.Body,
			Status:          "pending",
			CreatedAt:       inputTime,
		})
		if err != nil {
			return fmt.Errorf("insert peer ask run input: %w", err)
		}

		// Rank 15: peer_asks
		pendingRows, err := q.LockIssuePendingPeerAsks(ctx, db.LockIssuePendingPeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return fmt.Errorf("lock pending peer asks: %w", err)
		}
		for _, p := range pendingRows {
			if p.AskerAgentID == principal.AgentID && p.TargetAgentID == in.TargetAgentID {
				return ErrPeerAskDuplicatePending
			}
		}

		var parentAskID pgtype.UUID
		var depth int16
		parentAsk, parentErr := q.GetPendingPeerAskForTargetRun(ctx, db.GetPendingPeerAskForTargetRunParams{
			WorkspaceID: wsID,
			TargetRunID: pgconv.UUID(principal.RunID),
		})
		if parentErr == nil {
			cur := parentAsk
			for range 4 {
				if cur.AskerAgentID == in.TargetAgentID {
					return ErrPeerAskCycle
				}
				if !cur.ParentAskID.Valid {
					break
				}
				nextAnc, ancErr := q.GetPeerAsk(ctx, db.GetPeerAskParams{
					WorkspaceID: wsID,
					ID:          cur.ParentAskID.Bytes,
				})
				if ancErr != nil {
					if errors.Is(ancErr, pgx.ErrNoRows) {
						break
					}
					return fmt.Errorf("read ancestor peer ask: %w", ancErr)
				}
				cur = nextAnc
			}
			depth = parentAsk.Depth + 1
			if depth > maxPeerAskDepth {
				return ErrValidation{Field: "depth", Message: "peer ask depth cannot exceed 2"}
			}
			parentAskID = pgconv.UUID(parentAsk.ID)
		} else if !errors.Is(parentErr, pgx.ErrNoRows) {
			return fmt.Errorf("lookup parent peer ask: %w", parentErr)
		}

		if peerAskCreatesCycle(pendingRows, principal.AgentID, in.TargetAgentID) {
			return ErrPeerAskCycle
		}

		runAskCount, err := q.CountRunPeerAsks(ctx, db.CountRunPeerAsksParams{
			WorkspaceID: wsID,
			AskerRunID:  principal.RunID,
		})
		if err != nil {
			return fmt.Errorf("count run peer asks: %w", err)
		}
		if runAskCount >= maxRunPeerAsks {
			return ErrValidation{Field: "target_agent_id", Message: "at most 3 peer asks are allowed per run"}
		}

		recentIssueCount, err := q.CountRecentIssuePeerAsks(ctx, db.CountRecentIssuePeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			Since:       now.Add(-peerAskRollingWindow),
		})
		if err != nil {
			return fmt.Errorf("count recent issue peer asks: %w", err)
		}
		if recentIssueCount >= maxRecentIssuePeerAsks {
			return ErrValidation{Field: "target_agent_id", Message: "at most 12 peer asks are allowed per issue within 24 hours"}
		}

		createdRow, err := q.CreatePeerAsk(ctx, db.CreatePeerAskParams{
			WorkspaceID:   wsID,
			IssueID:       issue.ID,
			AskerAgentID:  principal.AgentID,
			AskerRunID:    principal.RunID,
			TargetAgentID: in.TargetAgentID,
			AskCommentID:  commentRow.ID,
			ParentAskID:   parentAskID,
			Depth:         depth,
			ClientOpID:    op,
			TargetRunID:   pgconv.UUID(targetRun.ID),
			ExpiresAt:     now.Add(time.Duration(ttlSeconds) * time.Second),
			CreatedAt:     now,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				switch pgErr.ConstraintName {
				case "peer_asks_one_pending_pair":
					return ErrPeerAskDuplicatePending
				case "peer_asks_op_unique":
					return ErrClientOpConflict
				}
			}
			return fmt.Errorf("create peer ask: %w", err)
		}
		hydrated, err := hydratePeerAsk(ctx, q, createdRow)
		if err != nil {
			return err
		}
		out = CreatePeerAskResult{PeerAsk: hydrated}
		return nil
	})
	if err != nil {
		return CreatePeerAskResult{}, err
	}
	if !out.Replayed {
		s.publish(wsID, actor, EventCommentCreated, askComment)
		if s.runs != nil {
			if enqueuedNewRun {
				s.runs.publishQueued(actor, targetRun)
			}
			s.runs.publishRunInput(actor, targetRun, createdInput, nil)
		}
		s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{
			ID:      out.PeerAsk.ID,
			IssueID: out.PeerAsk.IssueID,
		})
	}
	return out, nil
}

// peerAskCreatesCycle reports whether adding edge asker -> target creates a
// directed cycle in pendingRows (i.e. target is already waiting on asker).
func peerAskCreatesCycle(pendingRows []db.PeerAsk, asker, target uuid.UUID) bool {
	visited := map[uuid.UUID]bool{target: true}
	queue := []uuid.UUID{target}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == asker {
			return true
		}
		for _, p := range pendingRows {
			if p.Status == "pending" && p.AskerAgentID == cur && !visited[p.TargetAgentID] {
				visited[p.TargetAgentID] = true
				queue = append(queue, p.TargetAgentID)
			}
		}
	}
	return false
}

func (s *PeerAskService) Reply(ctx context.Context, wsID uuid.UUID, ref string, askID uuid.UUID, actor Actor, in ReplyPeerAskInput) (PeerAsk, error) {
	body, err := validatePeerAskBody(in.Body)
	if err != nil {
		return PeerAsk{}, err
	}
	principal, fromRun := RunPrincipalFrom(ctx)
	if fromRun {
		if principal.WorkspaceID != wsID {
			return PeerAsk{}, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if principal.Scope != "issue" || actor.Type != ActorAgent || actor.ID != principal.AgentID {
			return PeerAsk{}, RunForbidden("peer ask replies from a run require an issue-scoped run token for that agent")
		}
	} else if actor.Type != ActorMember || actor.ID == uuid.Nil {
		return PeerAsk{}, RunForbidden("peer ask replies require an issue run token or a signed-in workspace member")
	}

	var out PeerAsk
	var replyComment Comment
	var issueID uuid.UUID

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		if fromRun && initial.ID != principal.IssueID {
			return runOtherIssueForbidden(ctx, q, ws, principal, initial, "reply to a peer ask on")
		}

		// Unlocked pre-read so we know AskCommentID before rank 7.
		askPre, err := q.GetPeerAsk(ctx, db.GetPeerAskParams{WorkspaceID: wsID, ID: askID})
		if errors.Is(err, pgx.ErrNoRows) || askPre.IssueID != initial.ID {
			return ErrPeerAskNotFound
		}
		if err != nil {
			return fmt.Errorf("read peer ask: %w", err)
		}
		if fromRun && principal.AgentID != askPre.TargetAgentID {
			return RunForbidden(fmt.Sprintf("peer ask %s is addressed to agent %s, not this run's agent (%s)", askID, askPre.TargetAgentID, principal.AgentID))
		}

		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("lock issue for peer ask reply", err)
		}
		issueID = issue.ID

		if askPre.Status != "pending" {
			// Lock at rank 15 to serialize cleanly before returning ErrPeerAskNotPending.
			if _, lockErr := q.LockPeerAsk(ctx, db.LockPeerAskParams{WorkspaceID: wsID, ID: askID}); lockErr != nil && !errors.Is(lockErr, pgx.ErrNoRows) {
				return lockErr
			}
			return peerAskNotPendingError(askID, askPre.Status)
		}

		// Rank 7: comments
		askCommentRow, err := q.LockCommentForWrite(ctx, db.LockCommentForWriteParams{
			WorkspaceID: wsID,
			ID:          askPre.AskCommentID,
		})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && askCommentRow.DeletedAt.Valid) {
			return wrapSentinelReason(ErrPeerAskNotPending, fmt.Sprintf("peer ask %s is no longer pending because its question comment was deleted; re-read the issue comments before acting", askID))
		}
		if err != nil {
			return fmt.Errorf("lock ask comment for reply: %w", err)
		}

		var sourceSquadID pgtype.UUID
		var sourceIsGuest bool
		var sourceRunID pgtype.UUID
		if fromRun {
			sourcePreview, rErr := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: principal.RunID})
			if errors.Is(rErr, pgx.ErrNoRows) {
				return ErrRunTokenRevoked
			}
			if rErr != nil {
				return rErr
			}
			sourceSquadID = sourcePreview.SquadID
			sourceIsGuest = sourcePreview.IsGuest
			sourceRunID = pgconv.UUID(principal.RunID)
		}

		now := s.now()
		mentions, mentionsPayload, err := parseCommentMentions(body)
		if err != nil {
			return err
		}
		rootID := commentRootID(askCommentRow)
		replyRow, err := q.CreateComment(ctx, db.CreateCommentParams{
			WorkspaceID:   wsID,
			IssueID:       issue.ID,
			RootID:        pgconv.UUID(rootID),
			ReplyToID:     pgconv.UUID(askCommentRow.ID),
			AuthorType:    actor.Type,
			AuthorID:      actor.ID,
			Body:          body,
			IsNote:        false,
			Mentions:      mentionsPayload,
			AuthorSquadID: sourceSquadID,
			AuthorIsGuest: sourceIsGuest,
			CreatedAt:     now,
			SourceRunID:   sourceRunID,
		})
		if err != nil {
			return fmt.Errorf("create peer ask reply comment: %w", err)
		}
		replyComment = Comment{Comment: replyRow, Mentions: mentions, Reactions: []CommentReactionSummary{}}

		// Rank 13: runs (if fromRun)
		if fromRun {
			lockedRuns, rErr := q.LockRunsByID(ctx, db.LockRunsByIDParams{
				WorkspaceID: wsID,
				Ids:         []uuid.UUID{principal.RunID},
			})
			if rErr != nil {
				return fmt.Errorf("lock target run for peer reply: %w", rErr)
			}
			var sourceRun db.Run
			if len(lockedRuns) > 0 {
				sourceRun = lockedRuns[0]
			}
			if err := fenceLockedRunWrite(ctx, q, sourceRun, s.now); err != nil {
				return err
			}
			if err := q.MarkRunDelivery(ctx, db.MarkRunDeliveryParams{
				WorkspaceID: wsID,
				IssueID:     pgconv.UUID(issue.ID),
				ID:          principal.RunID,
				ReceivedAt:  pgconv.Timestamptz(now),
			}); err != nil {
				return fmt.Errorf("mark peer reply run delivery: %w", err)
			}
		}

		// Rank 15: peer_asks
		lockedAsk, err := q.LockPeerAsk(ctx, db.LockPeerAskParams{WorkspaceID: wsID, ID: askID})
		if errors.Is(err, pgx.ErrNoRows) || lockedAsk.IssueID != issue.ID {
			return ErrPeerAskNotFound
		}
		if err != nil {
			return fmt.Errorf("lock peer ask for reply: %w", err)
		}
		if fromRun && principal.AgentID != lockedAsk.TargetAgentID {
			return RunForbidden(fmt.Sprintf("peer ask %s is addressed to agent %s, not this run's agent (%s)", askID, lockedAsk.TargetAgentID, principal.AgentID))
		}
		if lockedAsk.Status != "pending" {
			return peerAskNotPendingError(lockedAsk.ID, lockedAsk.Status)
		}
		resolution := "human_reply"
		if actor.Type == ActorAgent {
			resolution = "agent_reply"
		}
		resolved, err := q.ResolvePeerAsk(ctx, db.ResolvePeerAskParams{
			WorkspaceID:    wsID,
			ID:             lockedAsk.ID,
			Status:         "answered",
			Resolution:     resolution,
			ReplyCommentID: pgconv.UUID(replyRow.ID),
			AutoReplyBody:  "",
			ResumeState:    "pending",
			ResolvedAt:     pgconv.Timestamptz(now),
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("resolve peer ask with reply: %w", err)
		}
		out, err = hydratePeerAsk(ctx, q, resolved)
		return err
	})
	if err != nil {
		return PeerAsk{}, err
	}
	s.publish(wsID, actor, EventCommentCreated, replyComment)
	s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{
		ID:      out.ID,
		IssueID: issueID,
	})
	if err := s.WakePeerAskers(ctx, wsID, issueID); err == nil {
		if refreshed, rErr := s.queries.GetPeerAsk(ctx, db.GetPeerAskParams{WorkspaceID: wsID, ID: out.ID}); rErr == nil {
			if hydrated, hErr := hydratePeerAsk(ctx, s.queries, refreshed); hErr == nil {
				out = hydrated
			}
		}
	}
	return out, nil
}

func (s *PeerAskService) Cancel(ctx context.Context, wsID uuid.UUID, ref string, askID uuid.UUID, actor Actor) (PeerAsk, error) {
	if _, fromRun := RunPrincipalFrom(ctx); fromRun {
		return PeerAsk{}, RunForbidden("run tokens cannot cancel peer asks; only a signed-in workspace member may cancel a peer ask")
	}
	if actor.Type != ActorMember || actor.ID == uuid.Nil {
		return PeerAsk{}, RunForbidden("cancelling a peer ask requires a signed-in workspace member")
	}

	var out PeerAsk
	var issueID uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}

		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("lock issue to cancel peer ask", err)
		}
		issueID = issue.ID

		// Rank 15: peer_asks
		lockedAsk, err := q.LockPeerAsk(ctx, db.LockPeerAskParams{WorkspaceID: wsID, ID: askID})
		if errors.Is(err, pgx.ErrNoRows) || lockedAsk.IssueID != issue.ID {
			return ErrPeerAskNotFound
		}
		if err != nil {
			return fmt.Errorf("lock peer ask to cancel: %w", err)
		}
		if lockedAsk.Status != "pending" {
			return peerAskNotPendingError(lockedAsk.ID, lockedAsk.Status)
		}

		now := s.now()
		resolved, err := q.ResolvePeerAsk(ctx, db.ResolvePeerAskParams{
			WorkspaceID:    wsID,
			ID:             lockedAsk.ID,
			Status:         "cancelled",
			Resolution:     "cancelled_by_member",
			ReplyCommentID: pgtype.UUID{},
			AutoReplyBody:  "",
			ResumeState:    "pending",
			ResolvedAt:     pgconv.Timestamptz(now),
			UpdatedAt:      now,
		})
		if err != nil {
			return fmt.Errorf("cancel peer ask: %w", err)
		}
		out, err = hydratePeerAsk(ctx, q, resolved)
		return err
	})
	if err != nil {
		return PeerAsk{}, err
	}
	s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{
		ID:      out.ID,
		IssueID: issueID,
	})
	if err := s.WakePeerAskers(ctx, wsID, issueID); err == nil {
		if refreshed, rErr := s.queries.GetPeerAsk(ctx, db.GetPeerAskParams{WorkspaceID: wsID, ID: out.ID}); rErr == nil {
			if hydrated, hErr := hydratePeerAsk(ctx, s.queries, refreshed); hErr == nil {
				out = hydrated
			}
		}
	}
	return out, nil
}

func (s *PeerAskService) WakePeerAskers(ctx context.Context, wsID, issueID uuid.UUID) error {
	if s.runs == nil {
		return nil
	}
	return s.runs.WakePeerAskers(ctx, wsID, issueID)
}

// resolveRunPeerAsksTx updates or resolves pending peer_asks targeting targetRunID at lock rank 15.
func resolveRunPeerAsksTx(
	ctx context.Context,
	q *db.Queries,
	wsID, targetRunID uuid.UUID,
	outcome, finalText string,
	nextTargetRunID uuid.UUID,
	now time.Time,
) ([]db.PeerAsk, bool, error) {
	pendingAsks, err := q.LockPendingPeerAsksForTargetRun(ctx, db.LockPendingPeerAsksForTargetRunParams{
		WorkspaceID: wsID,
		TargetRunID: pgconv.UUID(targetRunID),
	})
	if err != nil {
		return nil, false, fmt.Errorf("lock pending peer asks for target run: %w", err)
	}
	if len(pendingAsks) == 0 {
		return nil, false, nil
	}
	changed := make([]db.PeerAsk, 0, len(pendingAsks))
	shouldWake := false
	trimmedFinal := strings.TrimSpace(finalText)
	var issueAsksCache map[uuid.UUID][]db.PeerAsk
	readIssueAsks := func(issueID uuid.UUID) ([]db.PeerAsk, error) {
		if issueAsksCache == nil {
			issueAsksCache = make(map[uuid.UUID][]db.PeerAsk)
		}
		if cached, ok := issueAsksCache[issueID]; ok {
			return cached, nil
		}
		rows, lErr := q.ListIssuePeerAsks(ctx, db.ListIssuePeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issueID,
		})
		if lErr != nil {
			return nil, lErr
		}
		issueAsksCache[issueID] = rows
		return rows, nil
	}
	for _, ask := range pendingAsks {
		retargetID := nextTargetRunID
		if retargetID == uuid.Nil && outcome == "completed" {
			siblings, lErr := readIssueAsks(ask.IssueID)
			if lErr != nil {
				return nil, false, fmt.Errorf("read child peer asks on finish: %w", lErr)
			}
			waitingOnChild := false
			for _, child := range siblings {
				if child.AskerRunID != targetRunID || child.ParentAskID != pgconv.UUID(ask.ID) {
					continue
				}
				if child.Status == "pending" || child.ResumeState == "pending" {
					waitingOnChild = true
					break
				}
				if child.ResumeState == "enqueued" && child.ResumeRunID.Valid {
					retargetID = child.ResumeRunID.Bytes
					break
				}
			}
			if waitingOnChild {
				continue
			}
		}
		if retargetID != uuid.Nil {
			updated, uErr := q.SetPeerAskTargetRun(ctx, db.SetPeerAskTargetRunParams{
				WorkspaceID: wsID,
				ID:          ask.ID,
				TargetRunID: pgconv.UUID(retargetID),
				UpdatedAt:   now,
			})
			if uErr != nil {
				return nil, false, fmt.Errorf("retarget peer ask run: %w", uErr)
			}
			changed = append(changed, updated)
			continue
		}
		params := db.ResolvePeerAskParams{
			WorkspaceID:    wsID,
			ID:             ask.ID,
			ReplyCommentID: pgtype.UUID{},
			ResumeState:    "pending",
			ResolvedAt:     pgconv.Timestamptz(now),
			UpdatedAt:      now,
		}
		switch {
		case outcome == "completed" && trimmedFinal != "":
			params.Status = "answered"
			params.Resolution = "auto_final_text"
			params.AutoReplyBody = clipSystemCommentBody(trimmedFinal)
		case outcome == "completed":
			params.Status = "failed"
			params.Resolution = "no_answer"
		default:
			params.Status = "failed"
			params.Resolution = "target_run_failed"
		}
		resolved, rErr := q.ResolvePeerAsk(ctx, params)
		if rErr != nil {
			if errors.Is(rErr, pgx.ErrNoRows) {
				continue
			}
			return nil, false, fmt.Errorf("resolve peer ask on run finish: %w", rErr)
		}
		changed = append(changed, resolved)
		shouldWake = true
	}
	return changed, shouldWake, nil
}

// WakePeerAskers expires overdue pending peer_asks and wakes askers for all
// resolved peer_asks with resume_state = 'pending' on issueID in canonical lock order:
// workspaces(1) -> issues(5) -> comments(7) -> squads(10) -> agents(11) -> runs(13) -> run_inputs(14) -> peer_asks(15).
func (s *RunService) WakePeerAskers(ctx context.Context, wsID, issueID uuid.UUID) error {
	if s == nil {
		return nil
	}
	now := s.now()
	preAsks, err := s.queries.ListIssuePeerAsks(ctx, db.ListIssuePeerAsksParams{
		WorkspaceID: wsID,
		IssueID:     issueID,
	})
	if err != nil {
		return fmt.Errorf("pre-read issue peer asks: %w", err)
	}
	hasCandidate := false
	for _, a := range preAsks {
		if a.ResumeState == "pending" || (a.Status == "pending" && !a.ExpiresAt.After(now)) {
			hasCandidate = true
			break
		}
	}
	if !hasCandidate {
		return nil
	}

	type wokeInput struct {
		run   db.Run
		input db.RunInput
		actor Actor
	}
	type wokeRun struct {
		run   db.Run
		actor Actor
	}

	var createdComments []struct {
		comment Comment
		actor   Actor
	}
	var enqueuedRuns []wokeRun
	var createdInputs []wokeInput
	var changedAsks []db.PeerAsk

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Rank 1: workspaces (shared)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}

		// Rank 5: issues
		issue, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{
			WorkspaceID: wsID,
			ID:          issueID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock issue for peer ask wake: %w", err)
		}

		category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
			WorkspaceID: wsID,
			Key:         issue.StatusKey,
		})
		if err != nil {
			return fmt.Errorf("read issue status category for peer ask wake: %w", err)
		}

		now = s.now()
		if issue.StatusKey == "backlog" || category == "done" || category == "closed" {
			// Jump directly to Rank 15: peer_asks
			wakeable, lErr := q.LockWakeableIssuePeerAsks(ctx, db.LockWakeableIssuePeerAsksParams{
				WorkspaceID: wsID,
				IssueID:     issue.ID,
				Now:         now,
			})
			if lErr != nil {
				return fmt.Errorf("lock wakeable peer asks on closed issue: %w", lErr)
			}
			for _, ask := range wakeable {
				if ask.Status == "pending" && !ask.ExpiresAt.After(now) {
					resolved, rErr := q.ResolvePeerAsk(ctx, db.ResolvePeerAskParams{
						WorkspaceID:    wsID,
						ID:             ask.ID,
						Status:         "expired",
						Resolution:     "expired",
						ReplyCommentID: pgtype.UUID{},
						AutoReplyBody:  "",
						ResumeState:    "pending",
						ResolvedAt:     pgconv.Timestamptz(now),
						UpdatedAt:      now,
					})
					if rErr != nil && !errors.Is(rErr, pgx.ErrNoRows) {
						return rErr
					}
					if rErr == nil {
						ask = resolved
					}
				}
				if ask.ResumeState == "pending" {
					skipped, mErr := q.MarkPeerAskWakeComplete(ctx, db.MarkPeerAskWakeCompleteParams{
						WorkspaceID:    wsID,
						ID:             ask.ID,
						ReplyCommentID: pgtype.UUID{},
						ResumeState:    "skipped",
						ResumeRunID:    pgtype.UUID{},
						UpdatedAt:      now,
					})
					if mErr != nil {
						return mErr
					}
					changedAsks = append(changedAsks, skipped)
				}
			}
			return nil
		}

		// Unlocked snapshot under issue lock so we know comments & agents to lock.
		currentAsks, err := q.ListIssuePeerAsks(ctx, db.ListIssuePeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
		})
		if err != nil {
			return err
		}

		var autoReplyAsks []db.PeerAsk
		var commentLockIDs []uuid.UUID
		var askerIDs []uuid.UUID
		for _, a := range currentAsks {
			if a.ResumeState != "pending" && !(a.Status == "pending" && !a.ExpiresAt.After(now)) {
				continue
			}
			askerIDs = append(askerIDs, a.AskerAgentID)
			if a.ResumeState == "pending" && !a.ReplyCommentID.Valid && strings.TrimSpace(a.AutoReplyBody) != "" {
				autoReplyAsks = append(autoReplyAsks, a)
				commentLockIDs = append(commentLockIDs, a.AskCommentID)
				if c, cErr := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: a.AskCommentID}); cErr == nil && c.RootID.Valid {
					commentLockIDs = append(commentLockIDs, c.RootID.Bytes)
				}
			}
		}
		if len(askerIDs) == 0 {
			return nil
		}

		// Rank 7: comments (materialize auto_reply_body comments before locking higher ranks)
		autoReplyByAsk := make(map[uuid.UUID]db.Comment, len(autoReplyAsks))
		if len(commentLockIDs) > 0 {
			sortUUIDs(commentLockIDs)
			commentLockIDs = slices.Compact(commentLockIDs)
			lockedComments := make(map[uuid.UUID]db.Comment, len(commentLockIDs))
			for _, cid := range commentLockIDs {
				c, cErr := q.LockCommentForWrite(ctx, db.LockCommentForWriteParams{WorkspaceID: wsID, ID: cid})
				if errors.Is(cErr, pgx.ErrNoRows) {
					continue
				}
				if cErr != nil {
					return fmt.Errorf("lock ask comment for auto reply: %w", cErr)
				}
				lockedComments[cid] = c
			}
			slices.SortFunc(autoReplyAsks, func(a, b db.PeerAsk) int { return slices.Compare(a.ID[:], b.ID[:]) })
			for _, ask := range autoReplyAsks {
				askComment, ok := lockedComments[ask.AskCommentID]
				if !ok || askComment.DeletedAt.Valid {
					continue
				}
				mentions, mentionsPayload, mErr := parseCommentMentions(ask.AutoReplyBody)
				if mErr != nil {
					return mErr
				}
				var squadID pgtype.UUID
				var isGuest bool
				if ask.TargetRunID.Valid {
					if tr, trErr := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: ask.TargetRunID.Bytes}); trErr == nil {
						squadID = tr.SquadID
						isGuest = tr.IsGuest
					}
				}
				replyRow, cErr := q.CreateComment(ctx, db.CreateCommentParams{
					WorkspaceID:   wsID,
					IssueID:       issue.ID,
					RootID:        pgconv.UUID(commentRootID(askComment)),
					ReplyToID:     pgconv.UUID(askComment.ID),
					AuthorType:    ActorAgent,
					AuthorID:      ask.TargetAgentID,
					Body:          ask.AutoReplyBody,
					IsNote:        false,
					Mentions:      mentionsPayload,
					AuthorSquadID: squadID,
					AuthorIsGuest: isGuest,
					CreatedAt:     now,
					SourceRunID:   ask.TargetRunID,
				})
				if cErr != nil {
					return fmt.Errorf("create auto reply comment: %w", cErr)
				}
				autoReplyByAsk[ask.ID] = replyRow
				createdComments = append(createdComments, struct {
					comment Comment
					actor   Actor
				}{
					comment: Comment{Comment: replyRow, Mentions: mentions, Reactions: []CommentReactionSummary{}},
					actor:   Actor{Type: ActorAgent, ID: ask.TargetAgentID},
				})
			}
		}

		// Rank 10: squads (if issue has squad assignee)
		var issueSquad db.Squad
		var issueSquadMembers []db.SquadMember
		if issue.AssigneeType.String == ActorSquad && issue.AssigneeID.Valid {
			squads, sqErr := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{
				WorkspaceID: wsID,
				Ids:         []uuid.UUID{issue.AssigneeID.Bytes},
			})
			if sqErr != nil {
				return sqErr
			}
			if len(squads) > 0 {
				issueSquad = squads[0]
				issueSquadMembers, err = q.ListSquadMembers(ctx, db.ListSquadMembersParams{
					WorkspaceID: wsID,
					SquadIds:    []uuid.UUID{issueSquad.ID},
				})
				if err != nil {
					return err
				}
			}
		}

		// Rank 11: agents
		sortUUIDs(askerIDs)
		askerIDs = slices.Compact(askerIDs)
		lockedAgents := make(map[uuid.UUID]db.Agent, len(askerIDs))
		for _, aid := range askerIDs {
			a, aErr := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: aid})
			if errors.Is(aErr, pgx.ErrNoRows) {
				continue
			}
			if aErr != nil {
				return fmt.Errorf("lock asker agent for wake: %w", aErr)
			}
			lockedAgents[aid] = a
		}

		// Rank 13: runs
		unfinishedRuns, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{
			WorkspaceID: wsID,
			IssueID:     pgconv.UUID(issue.ID),
		})
		if err != nil {
			return fmt.Errorf("lock unfinished issue runs for peer wake: %w", err)
		}
		queuedByAgent := make(map[uuid.UUID]db.Run)
		for _, r := range unfinishedRuns {
			if r.Status == "queued" {
				if prev, exists := queuedByAgent[r.AgentID]; !exists || r.CreatedAt.Before(prev.CreatedAt) {
					queuedByAgent[r.AgentID] = r
				}
			}
		}

		// Rank 15: peer_asks (lock candidate & parent rows in ascending ID order first)
		var lockAskIDs []uuid.UUID
		for _, a := range currentAsks {
			if a.ResumeState == "pending" || a.Status == "pending" {
				lockAskIDs = append(lockAskIDs, a.ID)
				if a.ParentAskID.Valid {
					lockAskIDs = append(lockAskIDs, a.ParentAskID.Bytes)
				}
			}
		}
		sortUUIDs(lockAskIDs)
		lockAskIDs = slices.Compact(lockAskIDs)
		lockedByID := make(map[uuid.UUID]db.PeerAsk, len(lockAskIDs))
		for _, aid := range lockAskIDs {
			pa, lErr := q.LockPeerAsk(ctx, db.LockPeerAskParams{WorkspaceID: wsID, ID: aid})
			if errors.Is(lErr, pgx.ErrNoRows) {
				continue
			}
			if lErr != nil {
				return fmt.Errorf("lock peer ask for wake: %w", lErr)
			}
			lockedByID[aid] = pa
		}

		wakeable, err := q.LockWakeableIssuePeerAsks(ctx, db.LockWakeableIssuePeerAsksParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			Now:         now,
		})
		if err != nil {
			return fmt.Errorf("lock wakeable peer asks: %w", err)
		}

		for i, ask := range wakeable {
			if ask.Status == "pending" && !ask.ExpiresAt.After(now) {
				resolved, rErr := q.ResolvePeerAsk(ctx, db.ResolvePeerAskParams{
					WorkspaceID:    wsID,
					ID:             ask.ID,
					Status:         "expired",
					Resolution:     "expired",
					ReplyCommentID: pgtype.UUID{},
					AutoReplyBody:  "",
					ResumeState:    "pending",
					ResolvedAt:     pgconv.Timestamptz(now),
					UpdatedAt:      now,
				})
				if rErr != nil && !errors.Is(rErr, pgx.ErrNoRows) {
					return fmt.Errorf("expire peer ask: %w", rErr)
				}
				if rErr == nil {
					wakeable[i] = resolved
				}
			}
		}

		for _, ask := range wakeable {
			if ask.ResumeState != "pending" {
				continue
			}
			replyCommentID := ask.ReplyCommentID
			if !replyCommentID.Valid {
				if autoC, ok := autoReplyByAsk[ask.ID]; ok {
					replyCommentID = pgconv.UUID(autoC.ID)
				}
			}

			asker, hasAsker := lockedAgents[ask.AskerAgentID]
			askerRun, askerRunErr := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: ask.AskerRunID})
			if askerRunErr != nil && !errors.Is(askerRunErr, pgx.ErrNoRows) {
				return fmt.Errorf("read peer ask initiator: %w", askerRunErr)
			}
			askerOrigin := runRowOriginUserID(askerRun)
			var origin Actor
			if hasAsker && asker.Visibility == AgentVisibilityMembers {
				originID := askerOrigin.Bytes
				hasAsker = originID != uuid.Nil
				if hasAsker {
					hasAsker, err = canAccessAgent(ctx, q, asker, originID)
					if err != nil {
						return err
					}
					origin = Actor{Type: ActorMember, ID: originID}
				}
			}
			if !hasAsker || asker.ArchivedAt.Valid || !asker.RuntimeID.Valid {
				skipped, mErr := q.MarkPeerAskWakeComplete(ctx, db.MarkPeerAskWakeCompleteParams{
					WorkspaceID:    wsID,
					ID:             ask.ID,
					ReplyCommentID: replyCommentID,
					ResumeState:    "skipped",
					ResumeRunID:    pgtype.UUID{},
					UpdatedAt:      now,
				})
				if mErr != nil {
					return mErr
				}
				changedAsks = append(changedAsks, skipped)
				continue
			}

			sourceCommentID := ask.AskCommentID
			inputAuthorType := ActorAgent
			inputAuthorID := ask.TargetAgentID
			inputBody := fmt.Sprintf("[Peer ask %s: %s]", ask.Status, ask.Resolution)
			if replyCommentID.Valid {
				sourceCommentID = replyCommentID.Bytes
				if rc, rcErr := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: sourceCommentID}); rcErr == nil {
					inputAuthorType = rc.AuthorType
					inputAuthorID = rc.AuthorID
					if !rc.DeletedAt.Valid && rc.Body != "" {
						inputBody = rc.Body
					}
				}
			} else if strings.TrimSpace(ask.AutoReplyBody) != "" {
				inputBody = strings.TrimSpace(ask.AutoReplyBody)
			}

			var squadID pgtype.UUID
			var squadRole string
			var isGuest bool
			if issueSquad.ID != uuid.Nil && squadHasAgent(issueSquad, issueSquadMembers, asker.ID) {
				squadID = pgconv.UUID(issueSquad.ID)
				squadRole = SquadRoleMember
				if issueSquad.LeaderAgentID == asker.ID {
					squadRole = SquadRoleLeader
				}
			} else if askerRunErr == nil && askerRun.SquadID.Valid {
				if sq, sqErr := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: askerRun.SquadID.Bytes}); sqErr == nil && !sq.ArchivedAt.Valid {
					squadID = askerRun.SquadID
					isGuest = askerRun.IsGuest
					squadRole = SquadRoleMember
					if sq.LeaderAgentID == asker.ID {
						squadRole = SquadRoleLeader
					}
				}
			}

			actor := Actor{Type: inputAuthorType, ID: inputAuthorID}
			if origin.ID == uuid.Nil {
				origin = actor
			}
			resumeRun, hasQueued := queuedByAgent[asker.ID]
			if !hasQueued {
				triggerCtx, mErr := json.Marshal(peerReplyTriggerContext{PeerAskID: ask.ID})
				if mErr != nil {
					return mErr
				}
				resumeCtx := withExplicitRunOrigin(withAppActor(ctx, actor), askerOrigin)
				resumeRun, err = enqueueRun(resumeCtx, q, db.EnqueueRunParams{
					WorkspaceID:     wsID,
					IssueID:         pgconv.UUID(issue.ID),
					SquadID:         squadID,
					IsGuest:         isGuest,
					AgentID:         asker.ID,
					RuntimeID:       asker.RuntimeID,
					TriggerKind:     "peer_reply",
					TriggeredByType: origin.Type,
					TriggeredByID:   origin.ID,
					ParentRunID:     pgconv.UUID(ask.AskerRunID),
					OriginUserID:    askerOrigin,
					TriggerContext:  triggerCtx,
					RunMode:         "rpc",
					Attempt:         1,
					CreatedAt:       now,
				})
				if err != nil {
					return err
				}
				queuedByAgent[asker.ID] = resumeRun
				enqueuedRuns = append(enqueuedRuns, wokeRun{run: resumeRun, actor: actor})
			}

			existingInputs, err := q.ListRunInputs(ctx, db.ListRunInputsParams{
				WorkspaceID: wsID,
				RunID:       resumeRun.ID,
			})
			if err != nil {
				return err
			}
			alreadyHasComment := slices.ContainsFunc(existingInputs, func(inp db.RunInput) bool {
				return inp.SourceCommentID.Valid && inp.SourceCommentID.Bytes == sourceCommentID
			})
			if !alreadyHasComment {
				inputTime := now
				if len(existingInputs) > 0 && !inputTime.Truncate(time.Microsecond).After(existingInputs[len(existingInputs)-1].CreatedAt) {
					inputTime = existingInputs[len(existingInputs)-1].CreatedAt.Add(time.Microsecond)
				}
				inp, iErr := q.InsertRunInput(ctx, db.InsertRunInputParams{
					WorkspaceID:     wsID,
					RunID:           resumeRun.ID,
					Kind:            "peer_reply",
					SourceCommentID: pgconv.UUID(sourceCommentID),
					SourceRunID:     ask.TargetRunID,
					RootID:          pgconv.UUID(ask.AskCommentID),
					SquadID:         squadID,
					SquadRole:       squadRole,
					IsGuest:         isGuest,
					AuthorType:      inputAuthorType,
					AuthorID:        inputAuthorID,
					Body:            inputBody,
					Status:          "pending",
					CreatedAt:       inputTime,
				})
				if iErr != nil {
					return fmt.Errorf("insert peer reply run input: %w", iErr)
				}
				createdInputs = append(createdInputs, wokeInput{run: resumeRun, input: inp, actor: actor})
			}

			completed, mErr := q.MarkPeerAskWakeComplete(ctx, db.MarkPeerAskWakeCompleteParams{
				WorkspaceID:    wsID,
				ID:             ask.ID,
				ReplyCommentID: replyCommentID,
				ResumeState:    "enqueued",
				ResumeRunID:    pgconv.UUID(resumeRun.ID),
				UpdatedAt:      now,
			})
			if mErr != nil {
				return fmt.Errorf("mark peer ask wake complete: %w", mErr)
			}
			changedAsks = append(changedAsks, completed)

			if ask.ParentAskID.Valid {
				if parentAsk, ok := lockedByID[ask.ParentAskID.Bytes]; ok && parentAsk.Status == "pending" && parentAsk.TargetRunID == pgconv.UUID(ask.AskerRunID) {
					retargeted, uErr := q.SetPeerAskTargetRun(ctx, db.SetPeerAskTargetRunParams{
						WorkspaceID: wsID,
						ID:          parentAsk.ID,
						TargetRunID: pgconv.UUID(resumeRun.ID),
						UpdatedAt:   now,
					})
					if uErr != nil {
						return fmt.Errorf("retarget parent peer ask to resume run: %w", uErr)
					}
					lockedByID[parentAsk.ID] = retargeted
					changedAsks = append(changedAsks, retargeted)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, c := range createdComments {
		s.publish(wsID, c.actor, EventCommentCreated, c.comment)
	}
	for _, r := range enqueuedRuns {
		s.publishQueued(r.actor, r.run)
	}
	for _, inp := range createdInputs {
		s.publishRunInput(inp.actor, inp.run, inp.input, nil)
	}
	for _, a := range changedAsks {
		s.publish(wsID, Actor{Type: ActorAgent, ID: a.AskerAgentID}, EventPeerAskChanged, PeerAskChanged{
			ID:      a.ID,
			IssueID: a.IssueID,
		})
	}
	return nil
}
