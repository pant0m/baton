package service

import (
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"slices"
	"strings"
	"time"
)

func (s *DocService) ListDiscussionRuns(ctx context.Context, ws, doc uuid.UUID) ([]db.ListDocDiscussionRunsRow, error) {
	var runs []db.ListDocDiscussionRunsRow
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := visibleDoc(ctx, q, ws, doc, false); err != nil {
			return err
		}
		var err error
		runs, err = q.ListDocDiscussionRuns(ctx, db.ListDocDiscussionRunsParams{WorkspaceID: ws, DocID: doc})
		if err != nil {
			return fmt.Errorf("list document discussion runs: %w", err)
		}
		return nil
	})
	return runs, err
}

func threadRoot(c db.DocComment) uuid.UUID {
	if c.ParentID.Valid {
		return c.ParentID.Bytes
	}
	return c.ID
}
func memberMentions(mentions []Mention) []uuid.UUID {
	var members []uuid.UUID
	for _, m := range mentions {
		if m.Type == ActorMember {
			members = append(members, m.ID)
		}
	}
	return members
}

func discussionAgents(ctx context.Context, q *db.Queries, doc db.Doc, c db.DocComment, parent *db.DocComment, mentions []Mention, legacy *uuid.UUID) ([]uuid.UUID, error) {
	if c.AuthorType != ActorMember {
		return nil, nil
	}
	var ids []uuid.UUID
	if legacy != nil {
		ids = append(ids, *legacy)
	}
	for _, m := range mentions {
		if m.Type == ActorAgent {
			ids = append(ids, m.ID)
		}
	}
	if len(ids) == 0 && len(memberMentions(mentions)) == 0 && parent != nil {
		if parent.AuthorType == ActorAgent {
			ids = append(ids, parent.AuthorID)
		} else {
			id, err := q.LatestDocThreadAgent(ctx, db.LatestDocThreadAgentParams{WorkspaceID: doc.WorkspaceID, RootID: threadRoot(c)})
			if err == nil {
				ids = append(ids, id)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(ids), nil
}

type discussionTurn struct {
	chat    db.Chat
	message db.ChatMessage
	agent   db.Agent
	run     db.Run
}

func discussionQuote(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n", "\u0085", "\n", "\v", "\n", "\f", "\n").Replace(NeutralDocMentions(text))
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		runes := []rune(line)
		if len(runes) > 2048 {
			lines[i] = string(runes[:2048]) + "… [line truncated at 2048 characters; read the full text with baton doc comment list]"
		}
	}
	return "> " + strings.Join(lines, "\n> ")
}

func prepareDiscussionTurns(ctx context.Context, q *db.Queries, doc db.Doc, root, comment db.DocComment, ids []uuid.UUID, now time.Time) ([]discussionTurn, []uuid.UUID, error) {
	author, err := runAuthorName(ctx, q, doc.WorkspaceID, comment.AuthorType, comment.AuthorID)
	if err != nil {
		return nil, nil, err
	}
	prompt := fmt.Sprintf("Workspace document %q (ID %s, revision %d).\nRead the current document using baton doc get %s, then read the discussion using baton doc comment list %s --thread %s. Use baton doc edit for local changes or baton doc update for a full rewrite. Your final reply will be posted in this discussion. If a document command is missing, upgrade the Baton CLI.\n\nQuoted passage (may have changed):\n%s\n\n[%q (member) | new comment]\n%s", doc.Title, doc.ID, doc.Revision, doc.ID, doc.ID, root.ID, discussionQuote(root.AnchorQuote), author, discussionQuote(comment.Body))
	requester := agentRequester(ctx, Actor{Type: comment.AuthorType, ID: comment.AuthorID})
	var turns []discussionTurn
	var unavailable []uuid.UUID
	for _, id := range ids {
		ag, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: doc.WorkspaceID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		visible, err := canAccessAgent(ctx, q, ag, requester)
		if err != nil {
			return nil, nil, err
		}
		if !visible {
			continue
		}
		if ag.ArchivedAt.Valid || !ag.RuntimeID.Valid {
			unavailable = append(unavailable, id)
			continue
		}
		runtime, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: doc.WorkspaceID, ID: ag.RuntimeID.Bytes})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !IsRuntimeOnline(now, runtime.LastHeartbeatAt) {
			unavailable = append(unavailable, id)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		chat, err := q.GetDocThreadChat(ctx, db.GetDocThreadChatParams{WorkspaceID: doc.WorkspaceID, RootID: root.ID, AgentID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			chat, err = q.CreateDocThreadChat(ctx, db.CreateDocThreadChatParams{WorkspaceID: doc.WorkspaceID, DocID: pgconv.UUID(doc.ID), RootID: root.ID, OwnerUserID: comment.AuthorID, AgentID: id, Title: buildDocWakeupTitle(doc.Title), Now: now})
		}
		if err != nil {
			return nil, nil, err
		}
		msg, err := insertChatTurn(ctx, q, &chat, comment.AuthorID, prompt, db.InsertChatMessageParams{CreatedAt: now})
		if err != nil {
			return nil, nil, err
		}
		turns = append(turns, discussionTurn{chat: chat, message: msg, agent: ag})
	}
	for i := range turns {
		ag, err := q.LockAgentForRun(ctx, db.LockAgentForRunParams{WorkspaceID: doc.WorkspaceID, ID: turns[i].agent.ID})
		if err != nil {
			return nil, nil, err
		}
		turns[i].agent = ag
	}
	for i := range turns {
		turn := &turns[i]
		visible, err := canAccessAgent(ctx, q, turn.agent, requester)
		if err != nil {
			return nil, nil, err
		}
		if !visible {
			continue
		}
		if turn.agent.ArchivedAt.Valid || !turn.agent.RuntimeID.Valid {
			unavailable = append(unavailable, turn.agent.ID)
			continue
		}
		turn.run, err = enqueueChatMessage(ctx, q, turn.chat, turn.agent, turn.message, "chat", now, "", nil, Actor{Type: turn.message.AuthorType, ID: turn.message.AuthorID})
		if err != nil {
			return nil, nil, err
		}
	}
	return turns, unavailable, nil
}

func notifyDocThread(ctx context.Context, q *db.Queries, c db.DocComment) ([]db.InboxItem, error) {
	return q.NotifyDocThread(ctx, db.NotifyDocThreadParams{WorkspaceID: c.WorkspaceID, DocID: c.DocID, CommentID: c.ID, RootID: threadRoot(c), Mentions: memberMentions(discussionMentions(c.Body))})
}

func finishDocDiscussion(ctx context.Context, q *db.Queries, chat db.Chat, run db.Run, text, outcome string, now time.Time) (db.DocComment, []db.InboxItem, error) {
	if !chat.DocThreadID.Valid {
		return db.DocComment{}, nil, nil
	}
	notice := ""
	if outcome != "completed" {
		notice = "failed"
		text = "Agent run failed (" + outcome + ")."
	} else if strings.TrimSpace(text) == "" {
		notice = "empty"
		text = "Agent run completed without a final reply."
	}
	c, err := q.CreateDocComment(ctx, db.CreateDocCommentParams{WorkspaceID: chat.WorkspaceID, DocID: chat.DocID.Bytes, ParentID: chat.DocThreadID, Body: NeutralDocMentions(text), AuthorType: ActorAgent, AuthorID: run.AgentID, ChatID: pgconv.UUID(chat.ID), RunID: pgconv.UUID(run.ID), ReplyNotice: notice, Now: now})
	if err != nil {
		return c, nil, err
	}
	items, err := notifyDocThread(ctx, q, c)
	return c, items, err
}

type cancelledDiscussionRun struct {
	run      db.Run
	audience *uuid.UUID
	inputs   []db.RunInput
}

// cancelDocThreadRunsTx locks linked doc-thread chats (rank 5) in ID order,
// unlinks them from the deleted document or thread, then locks and cancels any
// unfinished discussion runs (rank 13) and terminalizes their pending inputs (rank 14).
func cancelDocThreadRunsTx(ctx context.Context, q *db.Queries, wsID, docID uuid.UUID, rootID *uuid.UUID, now time.Time) ([]cancelledDiscussionRun, error) {
	chats, err := q.LockDocThreadChats(ctx, db.LockDocThreadChatsParams{
		WorkspaceID: wsID,
		DocID:       pgconv.UUID(docID),
		RootID:      pgconv.UUIDPtr(rootID),
	})
	if err != nil {
		return nil, fmt.Errorf("lock doc thread chats: %w", err)
	}
	if len(chats) == 0 {
		return nil, nil
	}
	if err := q.UnlinkDocThreadChats(ctx, db.UnlinkDocThreadChatsParams{
		WorkspaceID: wsID,
		DocID:       pgconv.UUID(docID),
		RootID:      pgconv.UUIDPtr(rootID),
	}); err != nil {
		return nil, fmt.Errorf("unlink doc thread chats: %w", err)
	}
	chatIDs := make([]uuid.UUID, 0, len(chats))
	audiences := make(map[uuid.UUID]*uuid.UUID, len(chats))
	for _, chat := range chats {
		chatIDs = append(chatIDs, chat.ID)
		audiences[chat.ID] = chatAudience(chat)
	}
	runs, err := q.LockActiveRunsByChats(ctx, db.LockActiveRunsByChatsParams{
		WorkspaceID: wsID,
		ChatIds:     chatIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("lock active doc discussion runs: %w", err)
	}
	if len(runs) == 0 {
		return nil, nil
	}
	cancelled := make([]cancelledDiscussionRun, 0, len(runs))
	for _, run := range runs {
		saved, err := cancelRunTx(ctx, q, run, now)
		if err != nil {
			return nil, err
		}
		cancelled = append(cancelled, cancelledDiscussionRun{
			run:      saved,
			audience: audiences[saved.ChatID.Bytes],
		})
	}
	if err := terminalizeCancelledDiscussionInputsTx(ctx, q, wsID, cancelled, now); err != nil {
		return nil, err
	}
	return cancelled, nil
}

func terminalizeCancelledDiscussionInputsTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, cancelled []cancelledDiscussionRun, now time.Time) error {
	if len(cancelled) == 0 {
		return nil
	}
	runIDs := make([]uuid.UUID, 0, len(cancelled))
	uncertainIDs := make([]uuid.UUID, 0, len(cancelled))
	indexByRun := make(map[uuid.UUID]int, len(cancelled))
	for i := range cancelled {
		id := cancelled[i].run.ID
		runIDs = append(runIDs, id)
		indexByRun[id] = i
		if cancelled[i].run.Steerable {
			uncertainIDs = append(uncertainIDs, id)
		}
	}
	inputs, err := q.TerminalizeCancelledRunInputs(ctx, db.TerminalizeCancelledRunInputsParams{
		WorkspaceID:     wsID,
		RunIds:          runIDs,
		UncertainRunIds: uncertainIDs,
		FailureReason:   "run_cancelled",
		UpdatedAt:       now,
	})
	if err != nil {
		return fmt.Errorf("terminalize cancelled discussion run inputs: %w", err)
	}
	for _, input := range inputs {
		if idx, ok := indexByRun[input.RunID]; ok {
			cancelled[idx].inputs = append(cancelled[idx].inputs, input)
		}
	}
	return nil
}

func (s *DocService) publishCancelledDiscussionRuns(actor Actor, cancelled []cancelledDiscussionRun) {
	if s.Chats == nil || s.Chats.Runs == nil {
		return
	}
	for _, item := range cancelled {
		s.Chats.Runs.publishCancelled(actor, item.run, item.audience)
		for _, input := range item.inputs {
			s.Chats.Runs.publishRunInput(actor, item.run, input, item.audience)
		}
	}
}
