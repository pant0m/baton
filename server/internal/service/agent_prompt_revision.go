package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

var ErrAgentPromptRevisionNotFound = errors.New("agent prompt revision not found")

type AgentPromptRevisionSummary struct {
	ID                       uuid.UUID `json:"id"`
	Revision                 int32     `json:"revision"`
	SourceKind               string    `json:"source_kind"`
	Description              string    `json:"description"`
	ConversationStarterCount int32     `json:"conversation_starter_count"`
	ContentSHA256            string    `json:"content_sha256"`
	CreatedByType            string    `json:"created_by_type"`
	CreatedByID              uuid.UUID `json:"created_by_id"`
	CreatedAt                time.Time `json:"created_at"`
}

type AgentPromptRevision struct {
	AgentPromptRevisionSummary
	Instructions         string                `json:"instructions"`
	ConversationStarters []ConversationStarter `json:"conversation_starters"`
}

type AgentPromptRevisionList struct {
	// CurrentSHA256 fingerprints the agent's prompt as it is now, so clients
	// can tell which revisions match it.
	CurrentSHA256 string                       `json:"current_sha256"`
	Revisions     []AgentPromptRevisionSummary `json:"revisions"`
}

// agentPrompt is the versioned part of an agent: what it says about itself
// and the role it is asked to play. Runtime, model and limits are not part of it.
type agentPrompt struct {
	description, instructions string
	starters                  []ConversationStarter
	// at is when this state was written; it dates a baseline revision.
	at time.Time
}

func agentPromptOf(row db.Agent) agentPrompt {
	return agentPrompt{
		description: row.Description, instructions: row.Instructions,
		starters: decodeConversationStarters(row.ConversationStarters), at: row.UpdatedAt,
	}
}

func (p agentPrompt) sha256() string {
	h := sha256.New()
	field := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	field("agent-prompt-v1")
	field(p.description)
	field(p.instructions)
	for _, starter := range p.starters {
		field(starter.Label)
		field(starter.Prompt)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// recordAgentPromptRevision appends after to the prompt history of row's agent
// unless the latest revision already holds it. The caller holds the agent row
// lock or inserted the agent in the same transaction, which serializes
// revision numbers. An agent without history first gets before as its
// baseline, so the first recorded change can be undone.
func recordAgentPromptRevision(ctx context.Context, q *db.Queries, row db.Agent, before *agentPrompt, after agentPrompt, write revisionWrite) error {
	hash := after.sha256()
	next := int32(1)
	latest, err := q.GetLatestAgentPromptRevision(ctx, db.GetLatestAgentPromptRevisionParams{WorkspaceID: row.WorkspaceID, AgentID: row.ID})
	switch {
	case err == nil:
		if latest.ContentSha256 == hash {
			return nil
		}
		next = latest.Revision + 1
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read latest agent prompt revision: %w", err)
	case before != nil:
		baseline := before.sha256()
		if baseline == hash {
			return nil
		}
		creator := revisionWrite{source: RevisionSourceBaseline, author: Actor{Type: ActorMember, ID: row.CreatedBy}, at: before.at}
		if err := insertAgentPromptRevision(ctx, q, row, next, *before, baseline, creator); err != nil {
			return err
		}
		next++
	}
	return insertAgentPromptRevision(ctx, q, row, next, after, hash, write)
}

func insertAgentPromptRevision(ctx context.Context, q *db.Queries, row db.Agent, revision int32, prompt agentPrompt, hash string, write revisionWrite) error {
	starters := prompt.starters
	if starters == nil {
		starters = []ConversationStarter{}
	}
	encoded, err := json.Marshal(starters)
	if err != nil {
		return fmt.Errorf("encode agent prompt revision starters: %w", err)
	}
	err = q.InsertAgentPromptRevision(ctx, db.InsertAgentPromptRevisionParams{
		WorkspaceID: row.WorkspaceID, AgentID: row.ID, Revision: revision, SourceKind: write.source,
		Description: prompt.description, Instructions: prompt.instructions, ConversationStarters: encoded,
		ContentSha256: hash, CreatedByType: write.author.Type, CreatedByID: write.author.ID, CreatedAt: write.at,
	})
	if err != nil {
		return fmt.Errorf("insert agent prompt revision: %w", err)
	}
	return nil
}

// visibleAgent reads an agent for the requester, hiding other members' private agents.
func visibleAgent(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Agent, error) {
	row, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Agent{}, agentWriteError("get agent", err)
	}
	actor, _ := ActorFromContext(ctx)
	if err := requireAgentAccess(ctx, q, row, agentRequester(ctx, actor), ErrAgentNotFound); err != nil {
		return db.Agent{}, err
	}
	return row, nil
}

func (s *AgentService) ListPromptRevisions(ctx context.Context, wsID, id uuid.UUID) (AgentPromptRevisionList, error) {
	var list AgentPromptRevisionList
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := visibleAgent(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		rows, err := q.ListAgentPromptRevisions(ctx, db.ListAgentPromptRevisionsParams{WorkspaceID: wsID, AgentID: id})
		if err != nil {
			return fmt.Errorf("list agent prompt revisions: %w", err)
		}
		list = AgentPromptRevisionList{CurrentSHA256: agentPromptOf(row).sha256(), Revisions: make([]AgentPromptRevisionSummary, 0, len(rows))}
		for _, item := range rows {
			list.Revisions = append(list.Revisions, AgentPromptRevisionSummary{
				ID: item.ID, Revision: item.Revision, SourceKind: item.SourceKind, Description: item.Description,
				ConversationStarterCount: item.ConversationStarterCount, ContentSHA256: item.ContentSha256,
				CreatedByType: item.CreatedByType, CreatedByID: item.CreatedByID, CreatedAt: item.CreatedAt,
			})
		}
		return nil
	})
	return list, err
}

func (s *AgentService) PromptRevision(ctx context.Context, wsID, id uuid.UUID, revision int32) (AgentPromptRevision, error) {
	var out AgentPromptRevision
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := visibleAgent(ctx, q, wsID, id); err != nil {
			return err
		}
		row, err := q.GetAgentPromptRevision(ctx, db.GetAgentPromptRevisionParams{WorkspaceID: wsID, AgentID: id, Revision: revision})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAgentPromptRevisionNotFound
		}
		if err != nil {
			return fmt.Errorf("get agent prompt revision: %w", err)
		}
		starters := decodeConversationStarters(row.ConversationStarters)
		out = AgentPromptRevision{
			AgentPromptRevisionSummary: AgentPromptRevisionSummary{
				ID: row.ID, Revision: row.Revision, SourceKind: row.SourceKind, Description: row.Description,
				ConversationStarterCount: int32(len(starters)), ContentSHA256: row.ContentSha256,
				CreatedByType: row.CreatedByType, CreatedByID: row.CreatedByID, CreatedAt: row.CreatedAt,
			},
			Instructions: row.Instructions, ConversationStarters: starters,
		}
		return nil
	})
	return out, err
}

// RollbackPrompt restores a revision's description, instructions and
// conversation starters and records the result as a new revision.
func (s *AgentService) RollbackPrompt(ctx context.Context, wsID, id uuid.UUID, revision int32) (AgentResponse, error) {
	return s.write(ctx, wsID, func(_ pgx.Tx, q *db.Queries) (db.Agent, error) {
		row, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return db.Agent{}, agentWriteError("lock agent for prompt rollback", err)
		}
		actor, _ := ActorFromContext(ctx)
		if err := requireAgentAccess(ctx, q, row, agentRequester(ctx, actor), ErrAgentNotFound); err != nil {
			return db.Agent{}, err
		}
		target, err := q.GetAgentPromptRevision(ctx, db.GetAgentPromptRevisionParams{WorkspaceID: wsID, AgentID: id, Revision: revision})
		if errors.Is(err, pgx.ErrNoRows) {
			return db.Agent{}, ErrAgentPromptRevisionNotFound
		}
		if err != nil {
			return db.Agent{}, fmt.Errorf("get agent prompt revision: %w", err)
		}
		starters := decodeConversationStarters(target.ConversationStarters)
		in := AgentInput{Description: &target.Description, Instructions: &target.Instructions, ConversationStarters: &starters}
		if err := validateAgentInput(&in); err != nil {
			return db.Agent{}, err
		}
		before := agentPromptOf(row)
		after := agentPrompt{description: *in.Description, instructions: *in.Instructions, starters: *in.ConversationStarters}
		if after.sha256() == before.sha256() {
			return row, nil
		}
		encoded, err := json.Marshal(after.starters)
		if err != nil {
			return db.Agent{}, fmt.Errorf("encode conversation starters: %w", err)
		}
		now := s.now()
		row, err = q.UpdateAgentPrompt(ctx, db.UpdateAgentPromptParams{
			WorkspaceID: wsID, ID: id, Description: after.description, Instructions: after.instructions,
			ConversationStarters: encoded, UpdatedAt: now,
		})
		if err != nil {
			return db.Agent{}, agentWriteError("restore agent prompt", err)
		}
		err = recordAgentPromptRevision(ctx, q, row, &before, agentPromptOf(row),
			revisionWrite{source: RevisionSourceRollback, author: revisionAuthor(ctx, row.CreatedBy), at: now})
		return row, err
	})
}
