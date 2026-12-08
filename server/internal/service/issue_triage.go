package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var ErrIssueSubscriberForbidden = errors.New("not allowed to manage this issue subscriber")

type IssueDuplicateSummary struct {
	ID         uuid.UUID   `json:"id"`
	Identifier string      `json:"identifier"`
	Title      string      `json:"title"`
	StatusKey  string      `json:"status_key"`
	ProjectID  pgtype.UUID `json:"-"`
	IsPrivate  bool        `json:"-"`
}

type IssueSubscribeResult struct {
	Subscribed        bool        `json:"subscribed"`
	SubscriberIDs     []uuid.UUID `json:"subscriber_ids"`
	SubscribedByAgent bool        `json:"subscribed_by_agent,omitempty"`
}

type IssueSubscriberManageResult struct {
	UserID        uuid.UUID   `json:"user_id"`
	Subscribed    bool        `json:"subscribed"`
	SubscriberIDs []uuid.UUID `json:"subscriber_ids"`
}

// FilterPublicIssueDuplicates returns only reverse duplicates that are not in
// private projects, used when neutralizing realtime snapshots for webhooks.
func FilterPublicIssueDuplicates(items []IssueDuplicateSummary) []IssueDuplicateSummary {
	out := make([]IssueDuplicateSummary, 0, len(items))
	for _, item := range items {
		if !item.IsPrivate {
			out = append(out, item)
		}
	}
	return out
}

func attachIssueReverseDuplicates(ctx context.Context, q *db.Queries, wsID uuid.UUID, prefix string, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	issueIDs := make([]uuid.UUID, 0, len(issues))
	for i := range issues {
		issueIDs = append(issueIDs, issues[i].ID)
	}
	rows, err := q.ListIssueDuplicatesPointingToIssues(ctx, db.ListIssueDuplicatesPointingToIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    issueIDs,
	})
	if err != nil {
		return fmt.Errorf("list reverse duplicate issues: %w", err)
	}
	allByIssue := make(map[uuid.UUID][]IssueDuplicateSummary, len(issues))
	for _, r := range rows {
		if !r.DuplicateOfID.Valid {
			continue
		}
		allByIssue[r.DuplicateOfID.Bytes] = append(allByIssue[r.DuplicateOfID.Bytes], IssueDuplicateSummary{
			ID:         r.ID,
			Identifier: FormatIssueIdentifier(prefix, r.Number),
			Title:      r.Title,
			StatusKey:  r.StatusKey,
			ProjectID:  r.ProjectID,
			IsPrivate:  r.IsPrivate,
		})
	}
	filter, viewerUserID := viewerProjectFilter(ctx)
	var projectCache map[uuid.UUID]bool
	if filter {
		projectCache = make(map[uuid.UUID]bool)
	}
	for i := range issues {
		all := allByIssue[issues[i].ID]
		if all == nil {
			all = []IssueDuplicateSummary{}
		}
		issues[i].allDuplicates = all
		if !filter {
			issues[i].Duplicates = all
			continue
		}
		visible := make([]IssueDuplicateSummary, 0, len(all))
		for _, dup := range all {
			if !dup.IsPrivate || !dup.ProjectID.Valid {
				visible = append(visible, dup)
				continue
			}
			ok, cached := projectCache[dup.ProjectID.Bytes]
			if !cached {
				proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: dup.ProjectID.Bytes})
				if errors.Is(err, pgx.ErrNoRows) {
					ok = true
				} else if err != nil {
					return fmt.Errorf("check reverse duplicate project visibility: %w", err)
				} else {
					ok, err = isProjectVisibleToUser(ctx, q, proj, viewerUserID)
					if err != nil {
						return err
					}
				}
				projectCache[dup.ProjectID.Bytes] = ok
			}
			if ok {
				visible = append(visible, dup)
			}
		}
		issues[i].Duplicates = visible
	}
	return nil
}

func (s *IssueService) filterIssueDuplicatesForUser(ctx context.Context, wsID, userID uuid.UUID, items []IssueDuplicateSummary) []IssueDuplicateSummary {
	if len(items) == 0 {
		return []IssueDuplicateSummary{}
	}
	if userID == uuid.Nil {
		return FilterPublicIssueDuplicates(items)
	}
	hasPrivate := false
	for _, item := range items {
		if item.IsPrivate && item.ProjectID.Valid {
			hasPrivate = true
			break
		}
	}
	if !hasPrivate {
		out := make([]IssueDuplicateSummary, len(items))
		copy(out, items)
		return out
	}
	member, err := s.queries.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: userID})
	if err != nil {
		return FilterPublicIssueDuplicates(items)
	}
	if member.Role == RoleOwner {
		out := make([]IssueDuplicateSummary, len(items))
		copy(out, items)
		return out
	}
	projectCache := make(map[uuid.UUID]bool)
	out := make([]IssueDuplicateSummary, 0, len(items))
	for _, item := range items {
		if !item.IsPrivate || !item.ProjectID.Valid {
			out = append(out, item)
			continue
		}
		ok, cached := projectCache[item.ProjectID.Bytes]
		if !cached {
			proj, err := s.queries.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: item.ProjectID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				ok = true
			} else if err == nil {
				ok, _ = isProjectVisibleToUser(ctx, s.queries, proj, userID)
			}
			projectCache[item.ProjectID.Bytes] = ok
		}
		if ok {
			out = append(out, item)
		}
	}
	return out
}

type IssueReadResult struct {
	IssueID    uuid.UUID `json:"issue_id"`
	LastReadAt time.Time `json:"last_read_at"`
}

func attachIssueTriageMeta(ctx context.Context, q *db.Queries, wsID uuid.UUID, prefix string, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	issueIDs := make([]uuid.UUID, 0, len(issues))
	dupSet := make(map[uuid.UUID]struct{})
	var dupIDs []uuid.UUID
	for i := range issues {
		issueIDs = append(issueIDs, issues[i].ID)
		issues[i].DuplicateOfID = pgconv.PtrUUID(issues[i].Issue.DuplicateOfID)
		if issues[i].SubscriberIDs == nil {
			issues[i].SubscriberIDs = []uuid.UUID{}
		}
		if issues[i].DuplicateOfID != nil {
			id := *issues[i].DuplicateOfID
			if _, seen := dupSet[id]; !seen {
				dupSet[id] = struct{}{}
				dupIDs = append(dupIDs, id)
			}
		}
	}

	if len(dupIDs) > 0 {
		numRows, err := q.ListIssueNumbersByIDs(ctx, db.ListIssueNumbersByIDsParams{
			WorkspaceID: wsID,
			Ids:         dupIDs,
		})
		if err != nil {
			return fmt.Errorf("read duplicate canonical numbers: %w", err)
		}
		identByID := make(map[uuid.UUID]string, len(numRows))
		for _, r := range numRows {
			identByID[r.ID] = FormatIssueIdentifier(prefix, r.Number)
		}
		for i := range issues {
			if issues[i].DuplicateOfID != nil {
				if ident, ok := identByID[*issues[i].DuplicateOfID]; ok {
					s := ident
					issues[i].DuplicateOfIdentifier = &s
				}
			}
		}
	}

	wakeupIDs, err := q.IssuesWithPendingWakeups(ctx, db.IssuesWithPendingWakeupsParams{WorkspaceID: wsID, IssueIds: issueIDs})
	if err != nil {
		return fmt.Errorf("list issues with pending wakeups: %w", err)
	}
	pendingWakeups := make(map[uuid.UUID]bool, len(wakeupIDs))
	for _, id := range wakeupIDs {
		pendingWakeups[id] = true
	}
	for i := range issues {
		issues[i].HasPendingWakeup = pendingWakeups[issues[i].ID]
	}

	subRows, err := q.ListIssueSubscribersForIssues(ctx, db.ListIssueSubscribersForIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    issueIDs,
	})
	if err != nil {
		return fmt.Errorf("list issue subscribers: %w", err)
	}
	subsByIssue := make(map[uuid.UUID][]uuid.UUID, len(issues))
	agentSubsByIssue := make(map[uuid.UUID][]uuid.UUID)
	for _, r := range subRows {
		subsByIssue[r.IssueID] = append(subsByIssue[r.IssueID], r.UserID)
		if r.SubscribedByAgentID.Valid {
			agentSubsByIssue[r.IssueID] = append(agentSubsByIssue[r.IssueID], r.UserID)
		}
	}
	for i := range issues {
		issues[i].AgentSubscriberIDs = agentSubsByIssue[issues[i].ID]
		if subs := subsByIssue[issues[i].ID]; len(subs) > 0 {
			issues[i].SubscriberIDs = subs
		} else {
			issues[i].SubscriberIDs = []uuid.UUID{}
		}
	}

	actor, err := ActorFromContext(ctx)
	if err != nil || actor.Type != ActorMember || actor.ID == uuid.Nil {
		for i := range issues {
			issues[i].Subscribed = false
			issues[i].SubscribedByAgent = false
			issues[i].Unread = false
		}
		return nil
	}

	readRows, err := q.ListIssueReadsForUser(ctx, db.ListIssueReadsForUserParams{
		WorkspaceID: wsID,
		UserID:      actor.ID,
		IssueIds:    issueIDs,
	})
	if err != nil {
		return fmt.Errorf("list issue reads: %w", err)
	}
	readByIssue := make(map[uuid.UUID]time.Time, len(readRows))
	for _, r := range readRows {
		readByIssue[r.IssueID] = r.LastReadAt
	}

	for i := range issues {
		issues[i].Subscribed = slices.Contains(issues[i].SubscriberIDs, actor.ID)
		issues[i].SubscribedByAgent = slices.Contains(issues[i].AgentSubscriberIDs, actor.ID)
		untouchedOwn := issues[i].CreatorType == ActorMember &&
			issues[i].CreatorID == actor.ID &&
			issues[i].UpdatedAt.Equal(issues[i].CreatedAt)
		lastRead, hasRead := readByIssue[issues[i].ID]
		issues[i].Unread = (!hasRead || lastRead.Before(issues[i].UpdatedAt)) && !untouchedOwn
	}
	return nil
}

// PersonalizeIssueForUser computes viewer-specific Subscribed and Unread flags for a single
// recipient user so per-user WebSocket snapshots match GET /api/issues/{issue} byte-for-byte.
func (s *IssueService) ConnectedReaders(ctx context.Context, ws, issue uuid.UUID, users []uuid.UUID) ([]uuid.UUID, error) {
	return s.queries.ConnectedIssueReaders(ctx, db.ConnectedIssueReadersParams{WorkspaceID: ws, IssueID: issue, UserIds: users})
}

func (s *IssueService) PersonalizeIssueForUser(ctx context.Context, wsID, userID uuid.UUID, row Issue) Issue {
	out := row
	out.Reactions = PersonalizeIssueReactions(out.Reactions, userID)
	dupsSource := out.allDuplicates
	if dupsSource == nil {
		dupsSource = out.Duplicates
	}
	out.Duplicates = s.filterIssueDuplicatesForUser(ctx, wsID, userID, dupsSource)
	if userID == uuid.Nil {
		out.Subscribed = false
		out.SubscribedByAgent = false
		out.Unread = false
		return out
	}
	out.Subscribed = slices.Contains(out.SubscriberIDs, userID)
	out.SubscribedByAgent = slices.Contains(out.AgentSubscriberIDs, userID)
	untouchedOwn := out.CreatorType == ActorMember &&
		out.CreatorID == userID &&
		out.UpdatedAt.Equal(out.CreatedAt)
	if untouchedOwn {
		out.Unread = false
		return out
	}
	readRows, err := s.queries.ListIssueReadsForUser(ctx, db.ListIssueReadsForUserParams{
		WorkspaceID: wsID,
		UserID:      userID,
		IssueIds:    []uuid.UUID{out.ID},
	})
	if err != nil {
		out.Unread = false
		return out
	}
	if len(readRows) == 0 {
		out.Unread = true
		return out
	}
	out.Unread = readRows[0].LastReadAt.Before(out.UpdatedAt)
	return out
}

// PersonalizeIssueForUsers computes viewer-specific Subscribed, Unread, Reactions, and
// duplicate visibility for all connected recipients in one batched read query instead of
// N per-recipient database round-trips.
func (s *IssueService) PersonalizeIssueForUsers(ctx context.Context, wsID uuid.UUID, userIDs []uuid.UUID, row Issue) map[uuid.UUID]Issue {
	out := make(map[uuid.UUID]Issue, len(userIDs))
	if len(userIDs) == 0 {
		return out
	}

	dupsSource := row.allDuplicates
	if dupsSource == nil {
		dupsSource = row.Duplicates
	}
	hasPrivateDup := false
	for _, item := range dupsSource {
		if item.IsPrivate && item.ProjectID.Valid {
			hasPrivateDup = true
			break
		}
	}

	dupReaders := make(map[uuid.UUID]map[uuid.UUID]bool)
	if hasPrivateDup {
		for _, item := range dupsSource {
			if !item.IsPrivate || !item.ProjectID.Valid {
				continue
			}
			if _, ok := dupReaders[item.ID]; ok {
				continue
			}
			readers, err := s.queries.ConnectedIssueReaders(ctx, db.ConnectedIssueReadersParams{
				WorkspaceID: wsID,
				IssueID:     item.ID,
				UserIds:     userIDs,
			})
			allowed := make(map[uuid.UUID]bool, len(readers))
			if err == nil {
				for _, uid := range readers {
					allowed[uid] = true
				}
			}
			dupReaders[item.ID] = allowed
		}
	}

	readByUser := make(map[uuid.UUID]time.Time, len(userIDs))
	readsFailed := false
	if readRows, err := s.queries.ListIssueReadsForUsers(ctx, db.ListIssueReadsForUsersParams{
		WorkspaceID: wsID,
		IssueID:     row.ID,
		UserIds:     userIDs,
	}); err == nil {
		for _, r := range readRows {
			readByUser[r.UserID] = r.LastReadAt
		}
	} else {
		readsFailed = true
	}

	for _, userID := range userIDs {
		item := row
		item.Reactions = PersonalizeIssueReactions(item.Reactions, userID)
		if len(dupsSource) == 0 {
			item.Duplicates = []IssueDuplicateSummary{}
		} else if !hasPrivateDup {
			dups := make([]IssueDuplicateSummary, len(dupsSource))
			copy(dups, dupsSource)
			item.Duplicates = dups
		} else if userID == uuid.Nil {
			item.Duplicates = FilterPublicIssueDuplicates(dupsSource)
		} else {
			dups := make([]IssueDuplicateSummary, 0, len(dupsSource))
			for _, d := range dupsSource {
				if !d.IsPrivate || !d.ProjectID.Valid || dupReaders[d.ID][userID] {
					dups = append(dups, d)
				}
			}
			item.Duplicates = dups
		}
		if userID == uuid.Nil {
			item.Subscribed = false
			item.SubscribedByAgent = false
			item.Unread = false
			out[userID] = item
			continue
		}
		item.Subscribed = slices.Contains(item.SubscriberIDs, userID)
		item.SubscribedByAgent = slices.Contains(item.AgentSubscriberIDs, userID)
		untouchedOwn := item.CreatorType == ActorMember &&
			item.CreatorID == userID &&
			item.UpdatedAt.Equal(item.CreatedAt)
		if untouchedOwn || readsFailed {
			item.Unread = false
		} else if lastRead, hasRead := readByUser[userID]; hasRead {
			item.Unread = lastRead.Before(item.UpdatedAt)
		} else {
			item.Unread = true
		}
		out[userID] = item
	}
	return out
}

func autoSubscribeIssueCreate(ctx context.Context, q *db.Queries, row db.Issue, now time.Time) error {
	var userIDs []uuid.UUID
	add := func(id uuid.UUID) {
		if id != uuid.Nil && !slices.Contains(userIDs, id) {
			userIDs = append(userIDs, id)
		}
	}
	if row.CreatorType == ActorMember {
		add(row.CreatorID)
	}
	if row.OnBehalfOfUserID.Valid {
		add(row.OnBehalfOfUserID.Bytes)
	}
	if row.OwnerID.Valid {
		add(row.OwnerID.Bytes)
	}
	if row.AssigneeType.String == ActorMember && row.AssigneeID.Valid {
		add(row.AssigneeID.Bytes)
	}
	if len(userIDs) == 0 {
		return nil
	}
	var agentID pgtype.UUID
	if row.CreatorType == ActorAgent {
		agentID = pgconv.UUID(row.CreatorID)
	}
	if err := q.UpsertIssueSubscribers(ctx, db.UpsertIssueSubscribersParams{
		WorkspaceID:         row.WorkspaceID,
		IssueID:             row.ID,
		UserIds:             userIDs,
		CreatedAt:           now,
		SubscribedByAgentID: agentID,
	}); err != nil {
		return fmt.Errorf("auto-subscribe issue actors: %w", err)
	}
	return nil
}

func autoSubscribeIssueUpdate(ctx context.Context, q *db.Queries, before, after db.Issue, now time.Time) error {
	var userIDs []uuid.UUID
	add := func(id uuid.UUID) {
		if id != uuid.Nil && !slices.Contains(userIDs, id) {
			userIDs = append(userIDs, id)
		}
	}
	if after.OwnerID.Valid && after.OwnerID != before.OwnerID {
		add(after.OwnerID.Bytes)
	}
	if after.AssigneeType.String == ActorMember && after.AssigneeID.Valid &&
		(after.AssigneeType != before.AssigneeType || after.AssigneeID != before.AssigneeID) {
		add(after.AssigneeID.Bytes)
	}
	if len(userIDs) == 0 {
		return nil
	}
	var agentID pgtype.UUID
	if principal, ok := RunPrincipalFrom(ctx); ok {
		agentID = pgconv.UUID(principal.AgentID)
	}
	if err := q.UpsertIssueSubscribers(ctx, db.UpsertIssueSubscribersParams{
		WorkspaceID:         after.WorkspaceID,
		IssueID:             after.ID,
		UserIds:             userIDs,
		CreatedAt:           now,
		SubscribedByAgentID: agentID,
	}); err != nil {
		return fmt.Errorf("auto-subscribe updated issue actors: %w", err)
	}
	return nil
}

// blockedInboxRecipients returns the members who receive an issue_blocked inbox
// item when an agent moves row into blocked.
func blockedInboxRecipients(ctx context.Context, q *db.Queries, wsID uuid.UUID, issue db.Issue) map[uuid.UUID]bool {
	recipients := make(map[uuid.UUID]bool)
	addMember := func(id uuid.UUID) bool {
		member, err := isIssueMember(ctx, q, wsID, id)
		if err != nil || !member {
			return false
		}
		recipients[id] = true
		return true
	}
	if issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid {
		addMember(issue.AssigneeID.Bytes)
	}
	// The person who started the work: the creator of this issue or of the nearest ancestor a person created.
	for row, depth := issue, 0; depth < 32; depth++ {
		if row.CreatorType == ActorMember && row.CreatorID != uuid.Nil && addMember(row.CreatorID) {
			break
		}
		if !row.ParentID.Valid {
			break
		}
		parent, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: row.ParentID.Bytes})
		if err != nil {
			break
		}
		row = parent
	}
	if len(recipients) == 0 && issue.OwnerID.Valid {
		addMember(issue.OwnerID.Bytes)
	}
	return recipients
}

// An agent that moves an issue to blocked cannot go on without a person, so the people responsible
// for the issue hear about it. Every other status change stays on the issue.
func (s *IssueService) notifyBlockedInbox(ctx context.Context, wsID uuid.UUID, issue Issue, beforeStatus string, actor Actor, excluded ...uuid.UUID) {
	if s.Inbox == nil || actor.Type != ActorAgent || issue.StatusKey != blockedStatusKey || beforeStatus == blockedStatusKey {
		return
	}
	recipients := blockedInboxRecipients(ctx, s.queries, wsID, issue.Issue)
	for _, id := range excluded {
		delete(recipients, id)
	}
	if len(recipients) == 0 {
		return
	}
	body, _ := s.queries.GetLatestIssueAgentCommentBody(ctx, db.GetLatestIssueAgentCommentBodyParams{
		WorkspaceID: wsID, IssueID: issue.ID, AuthorID: actor.ID,
	})
	issueID := issue.ID
	actorID := actor.ID
	for userID := range recipients {
		s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
			WorkspaceID:     wsID,
			UserID:          userID,
			IssueID:         &issueID,
			Kind:            "issue_blocked",
			IssueIdentifier: issue.Identifier,
			Title:           issue.Title,
			Body:            body,
			ActorType:       actor.Type,
			ActorID:         &actorID,
			Details:         map[string]any{"from": beforeStatus, "status_key": issue.StatusKey},
		})
	}
}

// Workflows keep the built-in blocked status; there is no separate category for it.
const blockedStatusKey = "blocked"

func (s *IssueService) SetSubscribed(ctx context.Context, wsID uuid.UUID, ref string, userID uuid.UUID, subscribed bool) (IssueSubscribeResult, error) {
	if userID == uuid.Nil {
		return IssueSubscribeResult{}, errMissingActor
	}
	var out IssueSubscribeResult
	var issueID uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockActiveMember(ctx, q, wsID, userID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		issueID = issue.ID
		if subscribed {
			if err := q.UpsertIssueSubscribers(ctx, db.UpsertIssueSubscribersParams{
				WorkspaceID: wsID,
				IssueID:     issue.ID,
				UserIds:     []uuid.UUID{userID},
				CreatedAt:   s.now(),
			}); err != nil {
				return fmt.Errorf("subscribe to issue: %w", err)
			}
		} else {
			if _, err := q.DeleteIssueSubscriber(ctx, db.DeleteIssueSubscriberParams{
				WorkspaceID: wsID,
				IssueID:     issue.ID,
				UserID:      userID,
			}); err != nil {
				return fmt.Errorf("unsubscribe from issue: %w", err)
			}
		}
		rows, err := q.ListIssueSubscribersForIssues(ctx, db.ListIssueSubscribersForIssuesParams{
			WorkspaceID: wsID,
			IssueIds:    []uuid.UUID{issue.ID},
		})
		if err != nil {
			return fmt.Errorf("list issue subscribers: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.UserID)
			if r.UserID == userID && r.SubscribedByAgentID.Valid {
				out.SubscribedByAgent = true
			}
		}
		out.Subscribed = subscribed
		out.SubscriberIDs = ids
		return nil
	})
	if err == nil {
		s.publish(wsID, Actor{Type: ActorMember, ID: userID}, EventIssueSubscriberChanged, IssueSubscriberChanged{
			IssueID: issueID,
			UserID:  userID,
		})
	}
	return out, err
}

func (s *IssueService) ManageSubscriber(ctx context.Context, wsID uuid.UUID, ref string, callerUserID uuid.UUID, callerRole string, targetUserID uuid.UUID, subscribed bool) (IssueSubscriberManageResult, error) {
	principal, fromRun := RunPrincipalFrom(ctx)
	if fromRun {
		if principal.WorkspaceID != wsID {
			return IssueSubscriberManageResult{}, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if !principal.IsChiefOfStaff || principal.IssueCreation {
			return IssueSubscriberManageResult{}, RunForbidden("only workspace members or the Chief of Staff agent may manage issue subscribers")
		}
	}
	if callerUserID == uuid.Nil {
		if fromRun {
			return IssueSubscriberManageResult{}, RunForbidden("this run was not started by a workspace member and cannot manage issue subscribers")
		}
		return IssueSubscriberManageResult{}, errMissingActor
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		actor = Actor{Type: ActorMember, ID: callerUserID}
	}
	var out IssueSubscriberManageResult
	var issueID uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for subscription: %w", err)
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		loaded, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		issue, err := q.LockIssueForShare(ctx, db.LockIssueForShareParams{WorkspaceID: wsID, ID: loaded.ID})
		if err != nil {
			return issueLookupError("lock issue for subscriber update", err)
		}
		if fromRun {
			if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
		}
		issueID = issue.ID
		isSelf := targetUserID == callerUserID
		isAdmin := CanAdministerWorkspace(callerRole)
		isAssignee := issue.AssigneeType.Valid && issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid && issue.AssigneeID.Bytes == callerUserID
		isOwner := issue.OwnerID.Valid && issue.OwnerID.Bytes == callerUserID
		if !isSelf && !isAdmin && !isAssignee && !isOwner {
			return ErrIssueSubscriberForbidden
		}
		targetMember, err := q.GetMember(ctx, db.GetMemberParams{WorkspaceID: wsID, UserID: targetUserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrIssueSubscriberForbidden
		}
		if err != nil {
			return fmt.Errorf("check target workspace member: %w", err)
		}
		if issue.ProjectID.Valid && targetMember.Role != RoleOwner {
			proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: issue.ProjectID.Bytes})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("load project for subscriber visibility check: %w", err)
			}
			if err == nil {
				visible, err := isProjectVisibleToUser(ctx, q, proj, targetUserID)
				if err != nil {
					return err
				}
				if !visible {
					return ErrIssueSubscriberForbidden
				}
			}
		}
		if subscribed {
			var agentID pgtype.UUID
			if fromRun {
				agentID = pgconv.UUID(principal.AgentID)
			}
			if err := q.UpsertIssueSubscribers(ctx, db.UpsertIssueSubscribersParams{
				WorkspaceID:         wsID,
				IssueID:             issue.ID,
				UserIds:             []uuid.UUID{targetUserID},
				CreatedAt:           s.now(),
				SubscribedByAgentID: agentID,
			}); err != nil {
				return fmt.Errorf("subscribe target user to issue: %w", err)
			}
		} else {
			if _, err := q.DeleteIssueSubscriber(ctx, db.DeleteIssueSubscriberParams{
				WorkspaceID: wsID,
				IssueID:     issue.ID,
				UserID:      targetUserID,
			}); err != nil {
				return fmt.Errorf("unsubscribe target user from issue: %w", err)
			}
		}
		rows, err := q.ListIssueSubscribersForIssues(ctx, db.ListIssueSubscribersForIssuesParams{
			WorkspaceID: wsID,
			IssueIds:    []uuid.UUID{issue.ID},
		})
		if err != nil {
			return fmt.Errorf("list issue subscribers: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.UserID)
		}
		out = IssueSubscriberManageResult{
			UserID:        targetUserID,
			Subscribed:    subscribed,
			SubscriberIDs: ids,
		}
		return nil
	})
	if err == nil {
		s.publish(wsID, actor, EventIssueSubscriberChanged, IssueSubscriberChanged{
			IssueID: issueID,
			UserID:  targetUserID,
		})
	}
	return out, err
}

func (s *IssueService) MarkRead(ctx context.Context, wsID uuid.UUID, ref string, userID uuid.UUID) (IssueReadResult, error) {
	if userID == uuid.Nil {
		return IssueReadResult{}, errMissingActor
	}
	var out IssueReadResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		issue, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		lastReadAt, err := q.UpsertIssueRead(ctx, db.UpsertIssueReadParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			UserID:      userID,
			Now:         s.now(),
		})
		if err != nil {
			return fmt.Errorf("mark issue read: %w", err)
		}
		out = IssueReadResult{
			IssueID:    issue.ID,
			LastReadAt: lastReadAt,
		}
		return nil
	})
	if err == nil {
		uid := userID
		s.publishScoped(wsID, Actor{Type: ActorMember, ID: userID}, &uid, EventIssueReadChanged, out.IssueID)
	}
	return out, err
}

func (s *IssueService) MarkDuplicate(ctx context.Context, wsID uuid.UUID, ref string, duplicateOf *string) (Issue, error) {
	if err := DenyChatRunPrincipal(ctx); err != nil {
		return Issue{}, err
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return Issue{}, err
	}
	if principal, fromRun := RunPrincipalFrom(ctx); fromRun && !principal.IsChiefOfStaff {
		return Issue{}, RunForbidden("only workspace members or the Chief of Staff agent may mark an issue as duplicate")
	}

	var (
		issue            Issue
		beforeStatus     string
		changed          bool
		statusChanged    bool
		affectedCanonIDs []uuid.UUID
		cancelledRuns    []db.Run
		cancelledInput   []struct {
			run db.Run
			in  []db.RunInput
		}
	)

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		initial, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		now := s.now()

		canonicalRef := ""
		if duplicateOf != nil {
			canonicalRef = strings.TrimSpace(*duplicateOf)
		}
		if canonicalRef == "" {
			row, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: initial.ID})
			if err != nil {
				return issueLookupError("lock issue to clear duplicate", err)
			}
			if !row.DuplicateOfID.Valid {
				issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
				return err
			}
			prevDupID := row.DuplicateOfID.Bytes
			updated, err := q.SetIssueDuplicate(ctx, db.SetIssueDuplicateParams{
				WorkspaceID:   wsID,
				ID:            row.ID,
				DuplicateOfID: pgtype.UUID{},
				StatusKey:     row.StatusKey,
				Position:      row.Position,
				UpdatedAt:     now,
			})
			if err != nil {
				return fmt.Errorf("clear issue duplicate: %w", err)
			}
			actPayload, err := json.Marshal([]IssueActivityChange{{
				Action:  "marked_duplicate",
				Details: map[string]any{"duplicate_of_id": nil, "duplicate_of_identifier": nil, "previous_duplicate_of_id": prevDupID},
			}})
			if err != nil {
				return err
			}
			if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
				WorkspaceID: wsID,
				IssueIds:    []uuid.UUID{updated.ID},
				ActorType:   actor.Type,
				ActorID:     actor.ID,
				Changes:     actPayload,
				CreatedAt:   now,
			}); err != nil {
				return fmt.Errorf("insert duplicate clear activity: %w", err)
			}
			changed = true
			affectedCanonIDs = append(affectedCanonIDs, prevDupID)
			issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
			return err
		}

		canonicalInitial, err := LoadIssue(ctx, q, workspace, canonicalRef)
		if errors.Is(err, ErrIssueNotFound) {
			return ErrValidation{Field: "duplicate_of", Message: "duplicate_of must be an issue in this workspace"}
		}
		if err != nil {
			return err
		}
		if canonicalInitial.ID == initial.ID {
			return ErrValidation{Field: "duplicate_of", Message: "an issue cannot be a duplicate of itself"}
		}

		// Rank 2: lock "cancelled" status before Rank 5 (issues) so auto-cancel obeys canonical lock order.
		canLockCancelled := s.lockIssueStatus(ctx, tx, wsID, "cancelled") == nil

		pair := []uuid.UUID{initial.ID, canonicalInitial.ID}
		slices.SortFunc(pair, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, lockID := range pair {
			if _, err := q.LockIssueForWrite(ctx, db.LockIssueForWriteParams{WorkspaceID: wsID, ID: lockID}); err != nil {
				return issueLookupError("lock duplicate issue pair", err)
			}
		}

		row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: initial.ID})
		if err != nil {
			return issueLookupError("read locked issue for duplicate", err)
		}
		canonical, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: canonicalInitial.ID})
		if err != nil {
			return ErrValidation{Field: "duplicate_of", Message: "duplicate_of must be an issue in this workspace"}
		}

		cycle, err := q.WouldCreateIssueDuplicateCycle(ctx, db.WouldCreateIssueDuplicateCycleParams{
			WorkspaceID: wsID,
			CanonicalID: canonical.ID,
			IssueID:     row.ID,
		})
		if err != nil {
			return fmt.Errorf("check issue duplicate cycle: %w", err)
		}
		if cycle {
			return ErrValidation{Field: "duplicate_of", Message: "duplicate chain cannot form a cycle"}
		}

		before := row
		beforeStatus = row.StatusKey
		targetStatus := row.StatusKey
		targetPos := row.Position

		cat, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{
			WorkspaceID: wsID,
			Key:         row.StatusKey,
		})
		if err != nil {
			return fmt.Errorf("read issue status category for duplicate: %w", err)
		}
		if cat != "done" && cat != "closed" && canLockCancelled {
			rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID})
			if err != nil {
				return fmt.Errorf("list issue reviews for duplicate: %w", err)
			}
			hasPendingReview := len(rounds) > 0 && rounds[0].State == "pending"
			if !hasPendingReview {
				steps, stepsErr := ApplicableIssueSteps(ctx, q, wsID, row.ProjectID, row.IssueTypeKey)
				if stepsErr == nil {
					if _, hasCancelled := findIssueStep(steps, "cancelled"); hasCancelled {
						preview := row
						preview.StatusKey = "cancelled"
						if _, revErr := s.transitionReview(ctx, q, actor, before, preview, ReviewDelivery{}, nil, nil); revErr == nil {
							pos, posErr := IssuePositionAtTop(ctx, q, wsID, "cancelled")
							if posErr != nil {
								return posErr
							}
							targetStatus = "cancelled"
							targetPos = pos
							statusChanged = targetStatus != before.StatusKey
						}
					}
				}
			}
		}

		if statusChanged {
			unfinished, err := q.LockUnfinishedIssueRuns(ctx, db.LockUnfinishedIssueRunsParams{
				WorkspaceID: wsID,
				IssueID:     pgconv.UUID(row.ID),
			})
			if err != nil {
				return fmt.Errorf("lock unfinished runs on duplicate issue: %w", err)
			}
			for _, r := range unfinished {
				if r.Status == "queued" {
					saved, err := cancelRunTx(ctx, q, r, now)
					if err != nil {
						return err
					}
					inputs, err := terminalizeRunInputs(ctx, q, saved, "failed", "run_cancelled", now)
					if err != nil {
						return err
					}
					cancelledRuns = append(cancelledRuns, saved)
					if len(inputs) > 0 {
						cancelledInput = append(cancelledInput, struct {
							run db.Run
							in  []db.RunInput
						}{run: saved, in: inputs})
					}
				}
			}
		}

		updated, err := q.SetIssueDuplicate(ctx, db.SetIssueDuplicateParams{
			WorkspaceID:   wsID,
			ID:            row.ID,
			DuplicateOfID: pgconv.UUID(canonical.ID),
			StatusKey:     targetStatus,
			Position:      targetPos,
			UpdatedAt:     now,
		})
		if err != nil {
			return fmt.Errorf("set issue duplicate: %w", err)
		}

		canonicalIdent := FormatIssueIdentifier(workspace.IssuePrefix, canonical.Number)
		changes := []IssueActivityChange{{
			Action: "marked_duplicate",
			Details: map[string]any{
				"duplicate_of_id":         canonical.ID,
				"duplicate_of_identifier": canonicalIdent,
			},
		}}
		changes = append(changes, ChangedIssueActivities(&before, updated, IssueActivityContext{})...)
		actPayload, err := json.Marshal(changes)
		if err != nil {
			return fmt.Errorf("encode duplicate activity: %w", err)
		}
		if err := q.InsertIssueActivities(ctx, db.InsertIssueActivitiesParams{
			WorkspaceID: wsID,
			IssueIds:    []uuid.UUID{updated.ID},
			ActorType:   actor.Type,
			ActorID:     actor.ID,
			Changes:     actPayload,
			CreatedAt:   now,
		}); err != nil {
			return fmt.Errorf("insert duplicate activity: %w", err)
		}
		changed = true
		if before.DuplicateOfID.Valid && before.DuplicateOfID.Bytes != canonical.ID {
			affectedCanonIDs = append(affectedCanonIDs, before.DuplicateOfID.Bytes)
		}
		affectedCanonIDs = append(affectedCanonIDs, canonical.ID)
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		return err
	})
	if err != nil {
		return Issue{}, err
	}
	if changed {
		s.publish(wsID, actor, EventIssueUpdated, issue)
		s.publish(wsID, actor, EventActivityCreated, issue.ID)
		for _, canon := range s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, affectedCanonIDs) {
			s.publishNoWebhook(wsID, actor, EventIssueUpdated, canon)
		}
		for _, r := range cancelledRuns {
			s.Runs.publishCancelled(actor, r)
		}
		for _, item := range cancelledInput {
			for _, inp := range item.in {
				s.Runs.publishRunInput(actor, item.run, inp, nil)
			}
		}
		if statusChanged {
			s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, []uuid.UUID{issue.ID})
			s.Runs.checkJoinedParentWakeup(ctx, wsID, actor, issue)
			s.notifyBlockedInbox(ctx, wsID, issue, beforeStatus, actor)
		}
	}
	return issue, nil
}
