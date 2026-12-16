package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const issueCommentsLimit = 1000

var (
	ErrCommentNotFound  = errors.New("comment not found")
	ErrCommentForbidden = errors.New("only the comment author or a workspace admin can edit or delete this comment")
	ErrCommentDeleted   = errors.New("comment has been deleted")
)

type ErrStaleCommentRevision struct {
	Body     string
	Revision int32
}

func (ErrStaleCommentRevision) Error() string { return "comment revision is stale" }

type Comment struct {
	db.Comment
	Mentions    []Mention
	Attachments []db.Attachment
	Reactions   []CommentReactionSummary
	Steering    []CommentSteerReceipt
}

type CommentSteerReceipt struct {
	AgentID     uuid.UUID  `json:"agent_id"`
	AgentName   string     `json:"agent_name"`
	DeliveredAt *time.Time `json:"delivered_at"`
}

type CreateCommentInput struct {
	Body          string
	ReplyToID     *uuid.UUID
	TopLevel      bool
	IsNote        bool
	AttachmentIDs []uuid.UUID
	ClientOpID    string
	BusyActions   map[uuid.UUID]BusyRunAction
	SteerAgent    *string
}

type EditCommentInput struct {
	Body     string
	Revision *int32
}

type CommentHooks struct {
	BindAttachments func(context.Context, pgx.Tx, Comment, []uuid.UUID) error
	OnDeleted       func(context.Context, pgx.Tx, Comment) error
}

type CommentService struct {
	eventSource
	pool       *pgxpool.Pool
	queries    *db.Queries
	now        func() time.Time
	hooks      CommentHooks
	Runs       *RunService
	Inbox      *InboxService
	Autopilots *AutopilotService
}

func NewCommentService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, hooks CommentHooks) *CommentService {
	return &CommentService{pool: pool, queries: queries, now: now, hooks: hooks}
}

func LoadComment(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (Comment, error) {
	row, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return Comment{}, commentLookupError("load comment", err)
	}
	return commentWithMentions(row)
}

func projectCommentsForViewer(ctx context.Context, q *db.Queries, wsID uuid.UUID, comments []Comment) error {
	if len(comments) == 0 {
		return nil
	}
	guest := viewerIsGuest(ctx)
	var runIDs []uuid.UUID
	seenRunID := make(map[uuid.UUID]struct{})
	for i := range comments {
		c := &comments[i]
		if !c.SourceRunID.Valid {
			continue
		}
		if guest || c.DeletedAt.Valid || c.AuthorType != ActorAgent {
			c.SourceRunID = pgconv.UUID(uuid.Nil)
			c.SourceRunID.Valid = false
			continue
		}
		runID := c.SourceRunID.Bytes
		if _, dup := seenRunID[runID]; !dup {
			seenRunID[runID] = struct{}{}
			runIDs = append(runIDs, runID)
		}
	}
	if len(runIDs) == 0 {
		return nil
	}
	runRows, err := q.ListCommentSourceRunIssues(ctx, db.ListCommentSourceRunIssuesParams{
		WorkspaceID: wsID,
		RunIds:      runIDs,
	})
	if err != nil {
		return fmt.Errorf("load comment source runs: %w", err)
	}
	runIssueByID := make(map[uuid.UUID]uuid.UUID, len(runRows))
	for _, row := range runRows {
		if row.IssueID.Valid {
			runIssueByID[row.ID] = row.IssueID.Bytes
		}
	}
	var crossIssueIDs []uuid.UUID
	seenCrossIssue := make(map[uuid.UUID]struct{})
	for i := range comments {
		c := &comments[i]
		if !c.SourceRunID.Valid {
			continue
		}
		sourceIssueID := runIssueByID[c.SourceRunID.Bytes]
		if sourceIssueID == uuid.Nil {
			c.SourceRunID.Valid = false
			continue
		}
		if sourceIssueID == c.IssueID {
			continue
		}
		if _, dup := seenCrossIssue[sourceIssueID]; !dup {
			seenCrossIssue[sourceIssueID] = struct{}{}
			crossIssueIDs = append(crossIssueIDs, sourceIssueID)
		}
	}
	if len(crossIssueIDs) == 0 {
		return nil
	}
	visibleSet, err := visibleIssueFilter(ctx, q, wsID, crossIssueIDs)
	if err != nil {
		return err
	}
	if visibleSet == nil {
		return nil
	}
	for i := range comments {
		c := &comments[i]
		if !c.SourceRunID.Valid {
			continue
		}
		sourceIssueID := runIssueByID[c.SourceRunID.Bytes]
		if sourceIssueID != c.IssueID && !visibleSet[sourceIssueID] {
			c.SourceRunID.Valid = false
		}
	}
	return nil
}

// ResolveCommentSourceRunIssue reports the task issue ID of a comment's source
// run when the comment is an undeleted agent comment backed by an issue-scoped
// task run.
func (s *CommentService) ResolveCommentSourceRunIssue(ctx context.Context, wsID uuid.UUID, c Comment) (uuid.UUID, bool) {
	if s == nil || s.queries == nil || c.DeletedAt.Valid || c.AuthorType != ActorAgent || !c.SourceRunID.Valid {
		return uuid.Nil, false
	}
	run, err := s.queries.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: c.SourceRunID.Bytes})
	if err != nil || run.ChatID.Valid || !run.IssueID.Valid {
		return uuid.Nil, false
	}
	return run.IssueID.Bytes, true
}

func (s *CommentService) List(ctx context.Context, wsID uuid.UUID, ref string) ([]Comment, bool, error) {
	var out []Comment
	var truncated bool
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
		rows, err := q.ListIssueComments(ctx, db.ListIssueCommentsParams{
			WorkspaceID: wsID, IssueID: issue.ID, PageSize: issueCommentsLimit + 1,
		})
		if err != nil {
			return fmt.Errorf("list issue comments: %w", err)
		}
		truncated = len(rows) > issueCommentsLimit
		if truncated {
			rows = rows[:issueCommentsLimit]
		}
		slices.Reverse(rows)
		ids := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			if !row.DeletedAt.Valid {
				ids = append(ids, row.ID)
			}
		}
		attachments, err := listCommentAttachments(ctx, q, wsID, ids)
		if err != nil {
			return err
		}
		reactionsByComment, err := listCommentReactionSummaries(ctx, q, wsID, ids)
		if err != nil {
			return err
		}
		steering, err := q.ListCommentSteering(ctx, db.ListCommentSteeringParams{
			WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID), CommentIds: ids,
		})
		if err != nil {
			return fmt.Errorf("list comment steering receipts: %w", err)
		}
		steeringByComment := make(map[uuid.UUID][]CommentSteerReceipt)
		for _, row := range steering {
			id := row.SourceCommentID.Bytes
			steeringByComment[id] = append(steeringByComment[id], CommentSteerReceipt{
				AgentID: row.AgentID, AgentName: row.AgentName, DeliveredAt: pgconv.PtrTimestamptz(row.DeliveredAt),
			})
		}
		byComment := make(map[uuid.UUID][]db.Attachment)
		for _, attachment := range attachments {
			id := attachment.CommentID.Bytes
			byComment[id] = append(byComment[id], attachment)
		}
		out = make([]Comment, 0, len(rows))
		for _, row := range rows {
			comment, err := commentWithMentions(row)
			if err != nil {
				return err
			}
			comment.Attachments = byComment[comment.ID]
			comment.Reactions = reactionsByComment[comment.ID]
			comment.Steering = steeringByComment[comment.ID]
			if comment.Reactions == nil {
				comment.Reactions = []CommentReactionSummary{}
			}
			out = append(out, comment)
		}
		return projectCommentsForViewer(ctx, q, wsID, out)
	})
	return out, truncated, err
}

type CreateCommentResult struct {
	Comment       Comment
	Replayed      bool
	TriggeredRuns []db.Run
	RunInputs     []db.RunInput
	Delivery      string
}

func (s *CommentService) Create(ctx context.Context, ws uuid.UUID, ref string, actor Actor, in CreateCommentInput) (Comment, error) {
	out, err := s.CreateWithRouting(ctx, ws, ref, actor, in)
	return out.Comment, err
}

func (s *CommentService) CreateWithRouting(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, in CreateCommentInput) (CreateCommentResult, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return CreateCommentResult{}, err
	}
	if actor.Type == "" || actor.ID == uuid.Nil {
		return CreateCommentResult{}, errMissingActor
	}
	if in.SteerAgent != nil && (strings.TrimSpace(*in.SteerAgent) == "" || len(in.BusyActions) > 0) {
		return CreateCommentResult{}, ErrValidation{Field: "steer_agent_id", Message: "expected an agent name or UUID without busy actions"}
	}
	validatedBody, err := validateIssueCommentBody(in.Body)
	if err != nil {
		return CreateCommentResult{}, err
	}
	op, err := clientOperationID(in.ClientOpID)
	if err != nil {
		return CreateCommentResult{}, err
	}
	inputMentions, encodedMentions, err := parseCommentMentions(validatedBody)
	if err != nil {
		return CreateCommentResult{}, err
	}
	isNote := in.IsNote || IsNote(validatedBody)
	if actorIsGuest(ctx, actor) {
		if in.SteerAgent != nil || len(in.BusyActions) > 0 {
			return CreateCommentResult{}, ErrGuestAgentForbidden
		}
		if err := checkGuestText(ctx, actor, &validatedBody); err != nil {
			return CreateCommentResult{}, err
		}
		// A guest's comment is for people: it never reaches an agent, answers
		// an agent's question, or meets a wakeup that waits for a member.
		isNote = true
	}
	if in.TopLevel && in.ReplyToID != nil {
		return CreateCommentResult{}, ErrValidation{Field: "top_level", Message: "cannot be combined with reply_to_id"}
	}
	hasSquadMention := actor.Type == ActorMember && !isNote && slices.ContainsFunc(inputMentions, func(m Mention) bool {
		return m.Type == ActorSquad
	})
	var out CreateCommentResult
	var effects commentRoutingEffects
	var notifyIssue db.Issue
	var notifyPrefix string
	var notifyParentAuthor *Actor
	var resolvedPeerAsk *db.PeerAsk
	var startedIssue *Issue
	var steerAgentID *uuid.UUID
	create := func(tx pgx.Tx, lockWorkspace bool) error {
		out = CreateCommentResult{}
		effects = commentRoutingEffects{}
		notifyIssue = db.Issue{}
		notifyPrefix = ""
		notifyParentAuthor = nil
		resolvedPeerAsk = nil
		startedIssue = nil
		q := s.queries.WithTx(tx)
		ws, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, ws, ref)
		if err != nil {
			return err
		}
		// Entering a squad assignment acquires the workspace lock first to serialize with Squad.Archive.
		if !lockWorkspace && hasSquadMention && !issue.AssigneeID.Valid && issue.StatusKey != "backlog" {
			lockWorkspace = true
		}
		if lockWorkspace {
			if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
				return err
			}
			ws, err = issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			issue, err = LoadIssue(ctx, q, ws, ref)
			if err != nil {
				return err
			}
		}

		issue, err = q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: issue.ID})
		if err != nil {
			return issueLookupError("lock issue to add comment", err)
		}
		principal, fromRun := RunPrincipalFrom(ctx)
		if fromRun {
			if wsID != principal.WorkspaceID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if actor.Type != ActorAgent || actor.ID != principal.AgentID {
				return RunForbidden(fmt.Sprintf("run token is bound to agent %s and cannot comment as another actor", principal.AgentID))
			}
			if !(principal.IsChiefOfStaff && principal.Scope == "chat") && issue.ID != principal.IssueID && !runManagesChild(principal, issue) {
				return runOtherIssueForbidden(ctx, q, ws, principal, issue, "comment on")
			}
		}
		if !lockWorkspace && hasSquadMention && !issue.AssigneeID.Valid && issue.StatusKey != "backlog" {
			return errIssuePlacementChanged
		}
		body, mentions, payload := validatedBody, inputMentions, encodedMentions
		if in.SteerAgent != nil {
			recipient, err := resolveSteeringAgent(ctx, q, wsID, actor, *in.SteerAgent)
			if err != nil {
				return err
			}
			steerAgentID = &recipient.ID
			if addressed := addSteeringMention(body, mentions, recipient); addressed != body {
				body, err = validateIssueCommentBody(addressed)
				if err != nil {
					return err
				}
				mentions, payload, err = parseCommentMentions(body)
				if err != nil {
					return err
				}
			}
		}
		now := s.now()
		params := db.CreateCommentParams{WorkspaceID: wsID, IssueID: issue.ID, AuthorType: actor.Type, AuthorID: actor.ID,
			Body: body, IsNote: isNote, Mentions: payload, ClientOpID: op, CreatedAt: now}
		var source db.Run
		var origin db.ListIssueRunOriginsRow
		if fromRun {
			params.SourceRunID = pgconv.UUID(principal.RunID)
			source, err = q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: principal.RunID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrRunTokenRevoked
			}
			if err != nil {
				return fmt.Errorf("read source run for comment: %w", err)
			}
			params.AuthorSquadID, params.AuthorIsGuest = source.SquadID, source.IsGuest
			if in.ReplyToID == nil && !in.TopLevel && source.IssueID == pgconv.UUID(issue.ID) {
				origins, err := q.ListIssueRunOrigins(ctx, db.ListIssueRunOriginsParams{WorkspaceID: wsID, RunIds: []uuid.UUID{source.ID}})
				if err != nil {
					return fmt.Errorf("read comment that triggered run: %w", err)
				}
				if len(origins) != 0 {
					origin = origins[0]
					if !origin.DeletedAt.Valid {
						params.ReplyToID = pgconv.UUID(origin.CommentID)
					}
				}
			}
		}
		if in.ReplyToID != nil {
			params.ReplyToID = pgconv.UUID(*in.ReplyToID)
		}
		if op.Valid {
			prior, err := q.GetCommentByClientOpID(ctx, db.GetCommentByClientOpIDParams{WorkspaceID: wsID, IssueID: issue.ID, AuthorType: actor.Type, AuthorID: actor.ID, ClientOpID: op})
			if err == nil {
				if origin.DeletedAt.Valid && prior.ReplyToID == pgconv.UUID(origin.CommentID) {
					params.ReplyToID = prior.ReplyToID
				}
				out, err = replayComment(ctx, q, prior, params, in.AttachmentIDs)
				if err != nil {
					return err
				}
				return fenceRunWrite(ctx, q, wsID, s.now)
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		for _, action := range in.BusyActions {
			switch action.Action {
			case "steer", "queue", "restart", "ignore":
			default:
				return ErrValidation{Field: "busy_actions", Message: "expected steer, queue, restart or ignore"}
			}
		}
		var parent db.Comment
		if params.ReplyToID.Valid {
			rootID, reply, err := lockCommentReplyRoot(ctx, q, wsID, issue.ID, params.ReplyToID.Bytes)
			if err != nil {
				return err
			}
			parent = reply
			if reply.AuthorType == ActorMember && reply.AuthorID != uuid.Nil {
				notifyParentAuthor = &Actor{Type: reply.AuthorType, ID: reply.AuthorID}
			}
			params.RootID = pgconv.UUID(rootID)
		}
		notifyIssue = issue
		notifyPrefix = ws.IssuePrefix
		row, err := q.CreateComment(ctx, params)
		if err != nil {
			return fmt.Errorf("create comment: %w", err)
		}
		out.Comment = Comment{Comment: row, Mentions: mentions, Reactions: []CommentReactionSummary{}}
		if len(in.AttachmentIDs) != 0 {
			if s.hooks.BindAttachments == nil {
				return ErrValidation{Field: "attachment_ids", Message: "attachments are unavailable because file storage is not configured on this server; omit attachment_ids"}
			}
			if err := s.hooks.BindAttachments(ctx, tx, out.Comment, in.AttachmentIDs); err != nil {
				return fmt.Errorf("bind comment attachments: %w", err)
			}
			out.Comment.Attachments, err = listCommentAttachments(ctx, q, wsID, []uuid.UUID{row.ID})
			if err != nil {
				return err
			}
		}
		effects, err = s.routeComment(ctx, q, issue, parent, source, actor, in, steerAgentID, &out, now)
		if err == nil && issue.StartDeferred && actor.Type == ActorMember && len(out.RunInputs) != 0 {
			if err := setIssueStartDeferred(ctx, q, &issue, false); err != nil {
				return err
			}
			detail, err := readIssueDetailWithAttachments(ctx, q, ws.IssuePrefix, issue)
			if err != nil {
				return err
			}
			startedIssue = &detail
		}
		if err == nil && fromRun && !row.IsNote {
			err = q.MarkRunDelivery(ctx, db.MarkRunDeliveryParams{WorkspaceID: wsID, IssueID: pgconv.UUID(issue.ID), ID: principal.RunID, ReceivedAt: pgconv.Timestamptz(now)})
		}
		if err == nil && !row.IsNote && row.RootID.Valid {
			var askCandidate db.PeerAsk
			askFound := false
			if cand, aErr := q.GetPeerAskByComment(ctx, db.GetPeerAskByCommentParams{
				WorkspaceID:  wsID,
				AskCommentID: row.RootID.Bytes,
			}); aErr == nil {
				askCandidate, askFound = cand, true
			} else if !errors.Is(aErr, pgx.ErrNoRows) {
				return fmt.Errorf("check peer ask on thread root: %w", aErr)
			}
			if !askFound && row.ReplyToID.Valid && row.ReplyToID != row.RootID {
				if cand, aErr := q.GetPeerAskByComment(ctx, db.GetPeerAskByCommentParams{
					WorkspaceID:  wsID,
					AskCommentID: row.ReplyToID.Bytes,
				}); aErr == nil {
					askCandidate, askFound = cand, true
				} else if !errors.Is(aErr, pgx.ErrNoRows) {
					return fmt.Errorf("check peer ask on reply target: %w", aErr)
				}
			}
			if askFound && askCandidate.Status == "pending" &&
				(actor.Type == ActorMember || (actor.Type == ActorAgent && actor.ID == askCandidate.TargetAgentID)) {
				// Rank 15: peer_asks
				lockedAsk, lErr := q.LockPeerAsk(ctx, db.LockPeerAskParams{
					WorkspaceID: wsID,
					ID:          askCandidate.ID,
				})
				if lErr != nil && !errors.Is(lErr, pgx.ErrNoRows) {
					return fmt.Errorf("lock peer ask on comment reply: %w", lErr)
				}
				if lErr == nil && lockedAsk.Status == "pending" {
					resolution := "human_reply"
					if actor.Type == ActorAgent {
						resolution = "agent_reply"
					}
					resolved, rErr := q.ResolvePeerAsk(ctx, db.ResolvePeerAskParams{
						WorkspaceID:    wsID,
						ID:             lockedAsk.ID,
						Status:         "answered",
						Resolution:     resolution,
						ReplyCommentID: pgconv.UUID(row.ID),
						AutoReplyBody:  "",
						ResumeState:    "pending",
						ResolvedAt:     pgconv.Timestamptz(now),
						UpdatedAt:      now,
					})
					if rErr != nil && !errors.Is(rErr, pgx.ErrNoRows) {
						return fmt.Errorf("resolve peer ask on comment reply: %w", rErr)
					}
					if rErr == nil {
						resolvedPeerAsk = &resolved
					}
				}
			}
		}
		return err
	}
	ctx, inboxHints := WithInboxHints(ctx)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		inboxHints.reset()
		return create(tx, false)
	})
	if errors.Is(err, errIssuePlacementChanged) {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			inboxHints.reset()
			return create(tx, true)
		})
	}
	if err != nil {
		return CreateCommentResult{}, err
	}
	if steerAgentID != nil {
		index := slices.IndexFunc(out.TriggeredRuns, func(run db.Run) bool { return run.AgentID == *steerAgentID })
		if index < 0 {
			return CreateCommentResult{}, ErrClientOpConflict
		}
		out.Delivery = "queued"
		if out.RunInputs[index].Kind == "steer_comment" {
			out.Delivery = "steered"
		}
	}
	if !out.Replayed {
		s.publish(wsID, actor, EventCommentCreated, out.Comment)
		for _, note := range effects.wakeupComments {
			s.publish(wsID, Actor{Type: note.AuthorType, ID: note.AuthorID}, EventCommentCreated, note)
		}
		for _, id := range effects.wakeups {
			s.publish(wsID, actor, EventWakeupChanged, WakeupChanged{ID: id, IssueID: &out.Comment.IssueID})
		}
		if effects.assignedIssue != nil {
			s.publish(wsID, actor, EventIssueUpdated, *effects.assignedIssue)
			s.publish(wsID, actor, EventActivityCreated, effects.assignedIssue.ID)
		}
		s.publishInboxHints(actor, inboxHints)
		if startedIssue != nil {
			s.publish(wsID, actor, EventIssueUpdated, *startedIssue)
		}
		for _, run := range effects.cancelled {
			s.Runs.publishCancelled(actor, run)
		}
		for _, run := range effects.queued {
			s.Runs.publishQueued(actor, run)
		}
		for _, input := range effects.inputs {
			s.Runs.publishRunInput(actor, input.run, input.row, nil)
			if input.row.Kind == "steer_comment" && input.row.Status == "pending" {
				s.Runs.notifySteer(input.run, input.row)
			}
		}
		if s.Inbox != nil && notifyIssue.ID != uuid.Nil {
			s.notifyCommentInbox(ctx, wsID, notifyPrefix, notifyIssue, actor, out.Comment, notifyParentAuthor)
		}
		if s.Autopilots != nil && notifyIssue.ID != uuid.Nil {
			s.Autopilots.OnCommentCreated(ctx, wsID, actor, notifyPrefix, notifyIssue, out.Comment)
		}
		if resolvedPeerAsk != nil {
			s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{
				ID:      resolvedPeerAsk.ID,
				IssueID: resolvedPeerAsk.IssueID,
			})
			if s.Runs != nil {
				_ = s.Runs.WakePeerAskers(ctx, wsID, resolvedPeerAsk.IssueID)
			}
		}
	}
	projected := []Comment{out.Comment}
	if err := projectCommentsForViewer(ctx, s.queries, wsID, projected); err != nil {
		return CreateCommentResult{}, err
	}
	out.Comment = projected[0]
	return out, nil
}

// The inbox is for comments a person has to answer: the ones that @-mention them and direct replies
// to their own comment. Other activity on an issue stays on the issue.
func (s *CommentService) notifyCommentInbox(ctx context.Context, wsID uuid.UUID, prefix string, issue db.Issue, actor Actor, comment Comment, parentAuthor *Actor) {
	// The value says whether the comment @-mentions the recipient rather than only replying to them.
	recipients := make(map[uuid.UUID]bool)
	for _, m := range comment.Mentions {
		if m.Type == ActorMember && m.ID != uuid.Nil {
			if ok, err := isIssueMember(ctx, s.queries, wsID, m.ID); err == nil && ok {
				recipients[m.ID] = true
			}
		}
	}
	if parentAuthor != nil && parentAuthor.Type == ActorMember && parentAuthor.ID != uuid.Nil {
		if _, mentioned := recipients[parentAuthor.ID]; !mentioned {
			recipients[parentAuthor.ID] = false
		}
	}
	if actor.Type == ActorMember {
		delete(recipients, actor.ID)
	}
	if len(recipients) == 0 {
		return
	}
	identifier := FormatIssueIdentifier(prefix, issue.Number)
	issueID := issue.ID
	actorID := actor.ID
	users := make([]uuid.UUID, 0, len(recipients))
	for userID := range recipients {
		users = append(users, userID)
	}
	readers, err := s.queries.ConnectedIssueReaders(ctx, db.ConnectedIssueReadersParams{WorkspaceID: wsID, IssueID: issue.ID, UserIds: users})
	if err != nil {
		return
	}
	for _, userID := range readers {
		s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
			WorkspaceID:     wsID,
			UserID:          userID,
			IssueID:         &issueID,
			Kind:            "comment_mention",
			IssueIdentifier: identifier,
			Title:           issue.Title,
			Body:            comment.Body,
			ActorType:       actor.Type,
			ActorID:         &actorID,
			Details:         map[string]any{"comment_id": comment.ID, "mentioned": recipients[userID]},
		})
	}
}

func replayComment(ctx context.Context, q *db.Queries, prior db.Comment, request db.CreateCommentParams, attachments []uuid.UUID) (CreateCommentResult, error) {
	if NeutralDocMentions(prior.Body) != request.Body || prior.IsNote != request.IsNote || prior.ReplyToID != request.ReplyToID || prior.SourceRunID.Valid && prior.SourceRunID != request.SourceRunID {
		return CreateCommentResult{}, ErrClientOpConflict
	}
	comment, err := commentWithMentions(prior)
	if err != nil {
		return CreateCommentResult{}, err
	}
	comment.Attachments, err = listCommentAttachments(ctx, q, prior.WorkspaceID, []uuid.UUID{prior.ID})
	if err != nil {
		return CreateCommentResult{}, err
	}
	reactionsByComment, err := listCommentReactionSummaries(ctx, q, prior.WorkspaceID, []uuid.UUID{prior.ID})
	if err != nil {
		return CreateCommentResult{}, err
	}
	comment.Reactions = reactionsByComment[prior.ID]
	if comment.Reactions == nil {
		comment.Reactions = []CommentReactionSummary{}
	}
	actual := make(map[uuid.UUID]bool, len(comment.Attachments))
	for _, a := range comment.Attachments {
		actual[a.ID] = true
	}
	if len(actual) != len(attachments) {
		return CreateCommentResult{}, ErrClientOpConflict
	}
	for _, id := range attachments {
		if !actual[id] {
			return CreateCommentResult{}, ErrClientOpConflict
		}
		delete(actual, id)
	}
	inputs, err := q.ListRunInputsByComment(ctx, db.ListRunInputsByCommentParams{WorkspaceID: prior.WorkspaceID, SourceCommentID: pgconv.UUID(prior.ID)})
	if err != nil {
		return CreateCommentResult{}, err
	}
	out := CreateCommentResult{Comment: comment, Replayed: true, RunInputs: []db.RunInput{}, TriggeredRuns: []db.Run{}}
	fallbackIDs := map[uuid.UUID]bool{}
	sourceRunIDs := make(map[uuid.UUID]bool, len(inputs))
	for _, input := range inputs {
		sourceRunIDs[input.RunID] = true
		if input.FallbackRunID.Valid {
			fallbackIDs[input.FallbackRunID.Bytes] = true
		}
	}
	for _, input := range inputs {
		if fallbackIDs[input.RunID] {
			continue
		}

		run, err := q.GetRun(ctx, db.GetRunParams{WorkspaceID: prior.WorkspaceID, ID: input.RunID})
		if err != nil {
			return CreateCommentResult{}, runLookupError(err)
		}
		if run.RetryOfRunID.Valid && sourceRunIDs[run.RetryOfRunID.Bytes] {
			continue
		}
		out.TriggeredRuns = append(out.TriggeredRuns, run)
		out.RunInputs = append(out.RunInputs, input)
	}
	return out, nil
}

func (s *CommentService) Edit(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string, in EditCommentInput) (Comment, error) {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return Comment{}, errMissingActor
	}
	if in.Revision == nil {
		return Comment{}, ErrValidation{Field: "revision", Message: "revision is required when editing a comment; read the comment's current \"revision\" from \"baton comment list <issue> --output json\" first"}
	}
	body, err := validateCommentBody(in.Body)
	if err != nil {
		return Comment{}, err
	}
	isNote := IsNote(body)
	mentions, payload, err := parseCommentMentions(body)
	if err != nil {
		return Comment{}, err
	}
	var out Comment
	var changed bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := lockComment(ctx, q, wsID, id)
		if err != nil {
			return err
		}
		if _, err := visibleIssue(ctx, q, wsID, row.IssueID); err != nil {
			if errors.Is(err, ErrIssueNotFound) {
				return ErrCommentNotFound
			}
			return err
		}
		if !canModifyComment(row, actor, role) {
			return ErrCommentForbidden
		}
		if row.DeletedAt.Valid {
			return ErrCommentDeleted
		}
		if row.Revision != *in.Revision {
			return ErrStaleCommentRevision{Body: NeutralDocMentions(row.Body), Revision: row.Revision}
		}
		if err := checkGuestTextEdit(ctx, actor, row.Body, &body); err != nil {
			return err
		}
		// A comment stored before the limit may still be edited as long as the edit does not grow it.
		if length := utf8.RuneCountInString(body); length > CommentBodyMaxChars && length > utf8.RuneCountInString(row.Body) {
			return errCommentBodyTooLong
		}
		current, err := commentWithMentions(row)
		if err != nil {
			return err
		}
		current.Attachments, err = listCommentAttachments(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		reactionsByComment, err := listCommentReactionSummaries(ctx, q, wsID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		current.Reactions = reactionsByComment[id]
		if current.Reactions == nil {
			current.Reactions = []CommentReactionSummary{}
		}
		if row.Body == body {
			out = current
			return nil
		}

		row, err = q.EditComment(ctx, db.EditCommentParams{
			WorkspaceID: wsID, ID: id, Body: body, IsNote: isNote || row.IsNote && !IsNote(row.Body), Mentions: payload, UpdatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("edit comment: %w", err)
		}
		out = Comment{Comment: row, Mentions: mentions, Attachments: current.Attachments, Reactions: current.Reactions}
		changed = true
		return nil
	})
	if err == nil && changed {
		s.publish(wsID, actor, EventCommentUpdated, out)
	}
	if err == nil {
		projected := []Comment{out}
		if projErr := projectCommentsForViewer(ctx, s.queries, wsID, projected); projErr != nil {
			return Comment{}, projErr
		}
		out = projected[0]
	}
	return out, err
}

func (s *CommentService) Delete(ctx context.Context, wsID, id uuid.UUID, actor Actor, role string) error {
	if actor.Type == "" || actor.ID == uuid.Nil {
		return errMissingActor
	}
	var deleted CommentDeletion
	var removedRoot bool
	var rootID uuid.UUID
	var cancelledPeerAsks []db.PeerAsk
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		initial, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return commentLookupError("find comment to delete", err)
		}
		if _, err := q.LockIssueForComment(ctx, db.LockIssueForCommentParams{WorkspaceID: wsID, ID: initial.IssueID}); err != nil {
			return commentLookupError("lock issue for comment delete", err)
		}
		if _, err := visibleIssue(ctx, q, wsID, initial.IssueID); err != nil {
			if errors.Is(err, ErrIssueNotFound) {
				return ErrCommentNotFound
			}
			return err
		}
		root, err := lockComment(ctx, q, wsID, commentRootID(initial))
		if err != nil {
			return err
		}
		row := root
		if id != root.ID {
			row, err = lockComment(ctx, q, wsID, id)
			if err != nil {
				return err
			}
		}
		if row.DeletedAt.Valid {
			return ErrCommentNotFound
		}
		if !canModifyComment(row, actor, role) {
			return ErrCommentForbidden
		}
		if s.hooks.OnDeleted != nil {
			comment, err := commentWithMentions(row)
			if err != nil {
				return err
			}
			if err := s.hooks.OnDeleted(ctx, tx, comment); err != nil {
				return fmt.Errorf("run comment delete hook: %w", err)
			}
		}
		deleted = CommentDeletion{ID: row.ID, IssueID: row.IssueID}
		if err := q.DeleteCommentReactionsByComment(ctx, db.DeleteCommentReactionsByCommentParams{WorkspaceID: wsID, CommentID: row.ID}); err != nil {
			return fmt.Errorf("delete comment reactions: %w", err)
		}
		replies := db.CommentHasRepliesParams{WorkspaceID: wsID, IssueID: root.IssueID, RootID: pgconv.UUID(root.ID)}
		if row.ID == root.ID {
			hasReplies, err := q.CommentHasReplies(ctx, replies)
			if err != nil {
				return fmt.Errorf("check replies before deleting root: %w", err)
			}
			if hasReplies {
				deleted.Placeholder = true
				now := s.now()
				err := q.MarkCommentDeleted(ctx, db.MarkCommentDeletedParams{
					WorkspaceID: wsID, ID: row.ID, DeletedAt: pgconv.Timestamptz(now),
				})
				if err != nil {
					return fmt.Errorf("mark comment deleted: %w", err)
				}
				cancelledPeerAsks, err = q.CancelPeerAskOnCommentDelete(ctx, db.CancelPeerAskOnCommentDeleteParams{
					Now:          pgconv.Timestamptz(now),
					WorkspaceID:  wsID,
					AskCommentID: row.ID,
				})
				if err != nil {
					return fmt.Errorf("cancel peer asks on comment soft delete: %w", err)
				}
				return nil
			}
		}
		if err := q.DeleteComment(ctx, db.DeleteCommentParams{WorkspaceID: wsID, ID: row.ID}); err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		if root.DeletedAt.Valid {
			hasReplies, err := q.CommentHasReplies(ctx, replies)
			if err != nil {
				return fmt.Errorf("check replies after delete: %w", err)
			}
			if !hasReplies {
				removedRoot = true
				rootID = root.ID
				if err := q.DeleteCommentReactionsByComment(ctx, db.DeleteCommentReactionsByCommentParams{WorkspaceID: wsID, CommentID: root.ID}); err != nil {
					return fmt.Errorf("delete comment placeholder reactions: %w", err)
				}
				if err := q.DeleteComment(ctx, db.DeleteCommentParams{WorkspaceID: wsID, ID: root.ID}); err != nil {
					return fmt.Errorf("delete comment placeholder: %w", err)
				}
			}
		}
		now := s.now()
		cancelledPeerAsks, err = q.CancelPeerAskOnCommentDelete(ctx, db.CancelPeerAskOnCommentDeleteParams{
			Now:          pgconv.Timestamptz(now),
			WorkspaceID:  wsID,
			AskCommentID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("cancel peer asks on comment delete: %w", err)
		}
		return nil
	})
	if err == nil {
		s.publish(wsID, actor, EventCommentDeleted, deleted)
		if removedRoot {
			s.publish(wsID, actor, EventCommentDeleted, CommentDeletion{ID: rootID, IssueID: deleted.IssueID})
		}
		for _, pa := range cancelledPeerAsks {
			s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{ID: pa.ID, IssueID: pa.IssueID})
		}
		if len(cancelledPeerAsks) > 0 && s.Runs != nil {
			_ = s.Runs.WakePeerAskers(ctx, wsID, deleted.IssueID)
		}
	}
	return err
}

func lockCommentReplyRoot(ctx context.Context, q *db.Queries, wsID, issueID, targetID uuid.UUID) (uuid.UUID, db.Comment, error) {
	target, err := q.GetComment(ctx, db.GetCommentParams{WorkspaceID: wsID, ID: targetID})
	if err != nil {
		return uuid.Nil, db.Comment{}, commentLookupError("find reply target", err)
	}
	if target.IssueID != issueID {
		return uuid.Nil, db.Comment{}, ErrCommentNotFound
	}
	root, err := lockComment(ctx, q, wsID, commentRootID(target))
	if err != nil {
		return uuid.Nil, db.Comment{}, err
	}
	target = root
	if targetID != root.ID {
		target, err = lockComment(ctx, q, wsID, targetID)
		if err != nil {
			return uuid.Nil, db.Comment{}, commentLookupError("recheck reply target under thread lock", err)
		}
	}
	if root.IssueID != issueID || target.IssueID != issueID {
		return uuid.Nil, db.Comment{}, ErrCommentNotFound
	}
	if target.DeletedAt.Valid {
		return uuid.Nil, db.Comment{}, ErrCommentDeleted
	}
	return root.ID, target, nil
}

func lockComment(ctx context.Context, q *db.Queries, wsID, id uuid.UUID) (db.Comment, error) {
	row, err := q.LockCommentForWrite(ctx, db.LockCommentForWriteParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return db.Comment{}, commentLookupError("lock comment", err)
	}
	return row, nil
}

func commentRootID(row db.Comment) uuid.UUID {
	if row.RootID.Valid {
		return row.RootID.Bytes
	}
	return row.ID
}

func commentLookupError(action string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCommentNotFound
	}
	return fmt.Errorf("%s: %w", action, err)
}

func commentWithMentions(row db.Comment) (Comment, error) {
	var mentions []Mention
	if err := json.Unmarshal(row.Mentions, &mentions); err != nil {
		return Comment{}, fmt.Errorf("decode comment mentions: %w", err)
	}
	return Comment{Comment: row, Mentions: mentions}, nil
}

func canModifyComment(row db.Comment, actor Actor, role string) bool {
	return (row.AuthorType == actor.Type && row.AuthorID == actor.ID) || CanAdministerWorkspace(role)
}

func validateCommentBody(body string) (string, error) {
	body = strings.ReplaceAll(body, "\x00", "")
	if strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 100_000 {
		return "", ErrValidation{Field: "body", Message: "body must contain text and be at most 100000 characters"}
	}
	return NeutralDocMentions(body), nil
}

// CommentBodyMaxChars bounds every issue comment written by a person or an agent, counted in
// Unicode code points.
const CommentBodyMaxChars = 65_536

const commentTruncatedMarker = "\n\n…(truncated)"

var errCommentBodyTooLong = ErrValidation{Field: "body", Message: fmt.Sprintf("body must be at most %d characters", CommentBodyMaxChars)}

func validateIssueCommentBody(body string) (string, error) {
	body, err := validateCommentBody(body)
	if err == nil && utf8.RuneCountInString(body) > CommentBodyMaxChars {
		return "", errCommentBodyTooLong
	}
	return body, err
}

// clipSystemCommentBody shortens text Baton posts on its own, which nobody could resend.
func clipSystemCommentBody(body string) string {
	if utf8.RuneCountInString(body) <= CommentBodyMaxChars {
		return body
	}
	keep := CommentBodyMaxChars - utf8.RuneCountInString(commentTruncatedMarker)
	return string([]rune(body)[:keep]) + commentTruncatedMarker
}

func (s *IssueService) deleteComments(ctx context.Context, tx pgx.Tx, wsID, issueID uuid.UUID) error {
	q := s.queries.WithTx(tx)
	if err := q.DeleteCommentReactionsByIssue(ctx, db.DeleteCommentReactionsByIssueParams{WorkspaceID: wsID, IssueID: issueID}); err != nil {
		return fmt.Errorf("delete issue comment reactions: %w", err)
	}
	err := q.DeleteIssueComments(ctx, db.DeleteIssueCommentsParams{WorkspaceID: wsID, IssueID: issueID})
	if err != nil {
		return fmt.Errorf("delete issue comments: %w", err)
	}
	return nil
}

func listCommentAttachments(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) ([]db.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.ListCommentAttachments(ctx, db.ListCommentAttachmentsParams{WorkspaceID: wsID, CommentIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list comment attachments: %w", err)
	}
	return rows, nil
}
