package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrIssueNotFound         = errors.New("issue not found")
	ErrIssueDeleteForbidden  = errors.New("only the creator or a workspace admin can delete an issue")
	ErrStatusNotInWorkflow   = errors.New("status is not in the applicable workflow")
	errIssuePlacementChanged = errors.New("issue placement changed while locking the issue")
)

type IssueNotFoundError struct {
	Ref    string
	Prefix string
}

func (e IssueNotFoundError) Error() string {
	ref := sanitizeErrorValue(e.Ref)
	if e.Prefix != "" {
		return fmt.Sprintf("issue %q not found; pass an issue identifier such as %s-1 or an issue UUID", ref, e.Prefix)
	}
	return fmt.Sprintf("issue %q not found; pass a workspace issue identifier or an issue UUID", ref)
}

func (e IssueNotFoundError) Unwrap() error {
	return ErrIssueNotFound
}

func issueNotFoundError(prefix, ref string) error {
	return IssueNotFoundError{Ref: ref, Prefix: prefix}
}

type StatusNotInWorkflowError struct {
	Requested string
	Allowed   []string
}

func (e StatusNotInWorkflowError) Error() string {
	if len(e.Allowed) == 0 {
		return fmt.Sprintf("status_key %q is not in the applicable workflow", e.Requested)
	}
	return fmt.Sprintf("status_key %q is not in the applicable workflow; workflow status keys: %s", e.Requested, strings.Join(e.Allowed, ", "))
}

func (e StatusNotInWorkflowError) Unwrap() error {
	return ErrStatusNotInWorkflow
}

func statusNotInWorkflowError(requested string, steps []Step) error {
	keys := make([]string, 0, len(steps))
	for _, s := range steps {
		keys = append(keys, s.StatusKey)
	}
	return StatusNotInWorkflowError{Requested: requested, Allowed: keys}
}

type ErrStaleRevision struct {
	Title               string
	Description         string
	Revision            int32
	TitleRevision       int32
	DescriptionRevision int32
}

func staleIssue(row db.Issue) ErrStaleRevision {
	return ErrStaleRevision{
		Title: row.Title, Description: NeutralDocMentions(row.Description), Revision: row.Revision,
		TitleRevision: row.TitleRevision, DescriptionRevision: row.DescriptionRevision,
	}
}

func (ErrStaleRevision) Error() string { return "issue revision is stale" }

type Issue struct {
	db.Issue
	Identifier          string
	SubIssueCount       int64
	SubIssueDoneCount   int64
	WaitingCount        int64
	HasCancelledBlocker bool
	HasPendingWakeup    bool
	Attachments         []db.Attachment
	// Labels is never nil once an issue has been read for a response.
	Labels                []LabelSummary
	DuplicateOfID         *uuid.UUID
	DuplicateOfIdentifier *string
	Unread                bool
	Subscribed            bool
	SubscriberIDs         []uuid.UUID
	AgentSubscriberIDs    []uuid.UUID
	SubscribedByAgent     bool
	ActiveRunStatus       string
	ActiveAgentName       string
	PRCount               int64
	PRState               string
	Reactions             []IssueReactionSummary
	Duplicates            []IssueDuplicateSummary
	allDuplicates         []IssueDuplicateSummary
	// DoneCheckStatuses is set on issue detail reads.
	DoneCheckStatuses []IssueDoneCheckStatus
	CompletionReview  *CompletionReviewOutcome
}

type IssueInput struct {
	messageDraft                            *db.MessageIssueDraft
	ChatSource                              *ChatIssueSource
	ChatAttachmentIDs                       []uuid.UUID
	AcceptanceCriteria                      *string
	ReviewDelivery                          ReviewDelivery
	Title, Description, StatusKey, Priority *string
	Assignee                                *Actor
	SetAssignee                             bool
	DeferStart                              bool
	IssueTypeKey                            *string
	CustomFields                            map[string]string
	// A nil pointer leaves the field alone. An invalid value clears it.
	ProjectID, ParentID, OwnerID *pgtype.UUID
	StartDate, DueDate           *pgtype.Date
	// Revision counts title and description changes together. TitleRevision
	// and DescriptionRevision each check only their own field.
	Revision            *int32
	TitleRevision       *int32
	DescriptionRevision *int32
	Position            *float64
	// DescriptionAttachmentIDs replaces the set and requires a revision when non-nil.
	DescriptionAttachmentIDs []uuid.UUID
	// LabelIDs replaces the issue's labels when SetLabels is true. An empty set clears them.
	DependsOn   []string
	LabelIDs    []uuid.UUID
	SetLabels   bool
	AddLabelIDs []uuid.UUID
	// RemoveLabelIDs detaches these labels and leaves the others in place.
	RemoveLabelIDs []uuid.UUID
	// DoneChecks replaces the issue's done checks when non-nil. An empty list clears them.
	DoneChecks *[]protocol.VerificationCheck
}

type ChatIssueSource struct {
	ChatID, MessageID     uuid.UUID
	ReplaceDeletedIssueID *uuid.UUID
}

var ErrChatIssueDeleted = errors.New("the previously published issue was deleted")

// IssueDeletedHook runs inside the delete transaction after locking the issue and its children.
type IssueDeletedHook func(ctx context.Context, tx pgx.Tx, workspaceID, issueID uuid.UUID) error

type IssueDeleteHooks struct {
	Deliverables IssueDeletedHook
	Attachments  IssueDeletedHook
	RunService   *RunService
	Runs         []IssueDeletedHook
	Pins         IssueDeletedHook
}

type IssueService struct {
	DaemonRPC *DaemonRPCService
	eventSource
	pool        *pgxpool.Pool
	queries     *db.Queries
	now         func() time.Time
	statuses    *StatusService
	deleteHooks IssueDeleteHooks
	Runs        *RunService
	Inbox       *InboxService
	Autopilots  *AutopilotService
}

func NewIssueService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time, statuses *StatusService, hooks *IssueDeleteHooks) *IssueService {
	s := &IssueService{
		pool: pool, queries: queries, now: now, statuses: statuses,
		Runs: NewRunService(pool, queries, now),
	}
	if hooks != nil {
		s.deleteHooks = *hooks
		s.deleteHooks.Runs = slices.Clone(hooks.Runs)
		if hooks.RunService != nil {
			s.Runs = hooks.RunService
		}
	}
	s.Runs.Issues = s
	return s
}

func checkIssueVisible(ctx context.Context, q *db.Queries, ws uuid.UUID, row db.Issue) error {
	if run, isRun := RunPrincipalFrom(ctx); isRun && (run.IssueID == row.ID || runManagesChild(run, row)) {
		return nil
	}
	return ensureOptionalProjectIDVisible(ctx, q, ws, row.ProjectID, ErrIssueNotFound)
}

// visibleIssueFilter returns the subset of ids the caller may read, or nil when
// the caller reads every issue in the workspace.
func visibleIssueFilter(ctx context.Context, q *db.Queries, wsID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	filter, viewerUserID := viewerProjectFilter(ctx)
	if !filter {
		return nil, nil
	}
	alwaysVisibleIssueID, alwaysVisibleChildren := runVisibleIssueExemption(ctx)
	visible, err := q.FilterViewerVisibleIssueIDs(ctx, db.FilterViewerVisibleIssueIDsParams{
		WorkspaceID: wsID, IssueIds: ids, ViewerUserID: viewerUserID,
		AlwaysVisibleIssueID: alwaysVisibleIssueID, AlwaysVisibleChildren: alwaysVisibleChildren,
	})
	if err != nil {
		return nil, fmt.Errorf("filter visible issues: %w", err)
	}
	out := make(map[uuid.UUID]bool, len(visible))
	for _, id := range visible {
		out[id] = true
	}
	return out, nil
}

func runVisibleIssueExemption(ctx context.Context) (pgtype.UUID, bool) {
	run, ok := RunPrincipalFrom(ctx)
	if !ok || run.Scope == "chat" || run.IssueID == uuid.Nil {
		return pgtype.UUID{}, false
	}
	return pgconv.UUID(run.IssueID), run.IsSquadLeader && !run.IsGuest
}

func visibleIssue(ctx context.Context, q *db.Queries, ws, id uuid.UUID) (db.Issue, error) {
	row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: ws, ID: id})
	if err != nil {
		return db.Issue{}, issueLookupError("load issue", err)
	}
	if err := checkIssueVisible(ctx, q, ws, row); err != nil {
		return db.Issue{}, err
	}
	return row, nil
}

// LoadIssue resolves a UUID or an identifier using the supplied workspace's current prefix.
func LoadIssue(ctx context.Context, q *db.Queries, workspace db.Workspace, ref string) (db.Issue, error) {
	id, err := uuid.Parse(ref)
	if err == nil {
		row, err := visibleIssue(ctx, q, workspace.ID, id)
		if errors.Is(err, ErrIssueNotFound) {
			return db.Issue{}, issueNotFoundError(workspace.IssuePrefix, ref)
		}
		return row, err
	}
	number, ok := parseIssueIdentifier(workspace.IssuePrefix, ref)
	if !ok {
		return db.Issue{}, issueNotFoundError(workspace.IssuePrefix, ref)
	}
	row, err := q.GetIssueByNumber(ctx, db.GetIssueByNumberParams{WorkspaceID: workspace.ID, Number: number})
	if err != nil {
		err = issueLookupError("load issue", err)
		if errors.Is(err, ErrIssueNotFound) {
			return db.Issue{}, issueNotFoundError(workspace.IssuePrefix, ref)
		}
		return db.Issue{}, err
	}
	if err := checkIssueVisible(ctx, q, workspace.ID, row); err != nil {
		if errors.Is(err, ErrIssueNotFound) {
			return db.Issue{}, issueNotFoundError(workspace.IssuePrefix, ref)
		}
		return db.Issue{}, err
	}
	return row, nil
}

func parseIssueIdentifier(expectedPrefix, ref string) (int32, bool) {
	prefix, suffix, ok := strings.Cut(ref, "-")
	number, err := strconv.ParseInt(suffix, 10, 32)
	if !ok || !strings.EqualFold(prefix, expectedPrefix) || err != nil || number < 1 || strconv.FormatInt(number, 10) != suffix {
		return 0, false
	}
	return int32(number), true
}

func (s *IssueService) Get(ctx context.Context, wsID uuid.UUID, ref string) (Issue, error) {
	var issue Issue
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
		return err
	})
	return issue, err
}

func (s *IssueService) Create(ctx context.Context, wsID uuid.UUID, actor Actor, in IssueInput) (Issue, error) {
	principal, fromRun := RunPrincipalFrom(ctx)
	if err := CheckIssueCreationPrincipal(ctx); err != nil {
		return Issue{}, err
	}
	if principal.IssueCreation {
		if principal.WorkspaceID != wsID {
			return Issue{}, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if principal.Scope != "chat" || principal.TriggerUserID == uuid.Nil || actor.Type != ActorAgent || actor.ID != principal.AgentID {
			return Issue{}, RunForbidden("delegated issue-creation run token does not match the requesting agent or member")
		}
		allowed := []string{"title", "description", "description_attachment_ids", "priority", "status_key", "project_id", "issue_type_key", "custom_fields", "done_checks"}
		switch {
		case in.SetAssignee:
			return Issue{}, runFieldForbidden("assignee", allowed...)
		case in.OwnerID != nil:
			return Issue{}, runFieldForbidden("owner_id", allowed...)
		case in.ParentID != nil:
			return Issue{}, runFieldForbidden("parent_id", allowed...)
		case in.DependsOn != nil:
			return Issue{}, runFieldForbidden("depends_on", allowed...)
		case in.ChatAttachmentIDs != nil:
			return Issue{}, runFieldForbidden("attachment_ids", allowed...)
		case in.SetLabels:
			return Issue{}, runFieldForbidden("label_ids", allowed...)
		}
		project := pgconv.NonNilUUID(principal.IssueCreationProjectID)
		if in.ProjectID != nil && *in.ProjectID != project {
			return Issue{}, ErrValidation{Field: "project_id", Message: "project must match the member's issue creation request"}
		}
		in.ProjectID = &project
	}
	if in.ChatSource != nil && (fromRun || actor.Type != ActorMember) {
		return Issue{}, RunForbidden("run tokens cannot publish chat issue receipts; sign in as a workspace member")
	}
	if in.ChatAttachmentIDs != nil {
		if in.ChatSource != nil {
			return Issue{}, AttachmentIDsError("attachment_ids")
		}
		if run, ok := RunPrincipalFrom(ctx); ok && (run.Scope != "chat" || !run.IsChiefOfStaff) {
			return Issue{}, RunForbidden("run token cannot set field \"attachment_ids\"; only a Chief of Staff chat run may copy chat attachments")
		}
	}
	if run, ok := RunPrincipalFrom(ctx); ok && !run.IsChiefOfStaff && !principal.IssueCreation {
		allowed := []string{"title", "description", "description_attachment_ids", "priority", "status_key", "parent_id", "issue_type_key", "custom_fields", "done_checks"}
		if run.IsSquadLeader && !run.IsGuest {
			allowed = append(allowed, "assignee", "project_id", "depends_on")
		}
		isOwnChild := in.ParentID != nil && in.ParentID.Valid && in.ParentID.Bytes == run.IssueID
		if in.ParentID != nil && !isOwnChild {
			bound := runBoundIssueIdentifier(ctx, s.queries, db.Workspace{}, run)
			return Issue{}, RunForbidden(fmt.Sprintf("run token is bound to issue %s and may only set field \"parent_id\" to %s (or omit parent_id for a top-level follow-up issue)", bound, bound))
		}
		canManageChild := isOwnChild && run.IsSquadLeader && !run.IsGuest
		if in.SetAssignee {
			if !canManageChild {
				return Issue{}, runFieldForbidden("assignee", allowed...)
			}
			if in.Assignee == nil {
				return Issue{}, RunForbidden("squad leader run must specify a non-null assignee when setting field \"assignee\" on a sub-issue")
			}
			if in.Assignee.Type == ActorSquad && in.Assignee.ID == run.SquadID {
				return Issue{}, RunForbidden("squad leader run cannot assign a sub-issue back to its own squad; assign a squad member agent instead")
			}
		}
		if in.ProjectID != nil && !canManageChild {
			return Issue{}, runFieldForbidden("project_id", allowed...)
		}
		if in.DependsOn != nil && !canManageChild {
			return Issue{}, runFieldForbidden("depends_on", allowed...)
		}
	}
	if len(in.DependsOn) > maxIssueDependencies {
		return Issue{}, ErrValidation{Field: "depends_on", Message: "an issue can wait on at most 50 issues"}
	}
	if err := checkGuestText(ctx, actor, in.Description, in.AcceptanceCriteria); err != nil {
		return Issue{}, err
	}
	var doneChecks []byte
	if in.DoneChecks != nil {
		if err := checkDoneChecksWriter(ctx, uuid.Nil); err != nil {
			return Issue{}, err
		}
		checks, err := normalizeIssueDoneChecks(*in.DoneChecks, nil, s.now())
		if err != nil {
			return Issue{}, err
		}
		if doneChecks, err = encodeIssueDoneChecks(checks); err != nil {
			return Issue{}, err
		}
	}
	if in.Title == nil {
		return Issue{}, ErrValidation{Field: "title", Message: "title is required"}
	}
	if in.Position != nil {
		return Issue{}, ErrValidation{Field: "position", Message: "new issues start at the top of their column; omit \"position\" when creating an issue"}
	}
	if in.Revision != nil {
		return Issue{}, ErrValidation{Field: "revision", Message: "new issues start at revision 1; omit \"revision\" when creating an issue"}
	}
	if err := validateIssueInput(&in); err != nil {
		return Issue{}, err
	}
	row := db.Issue{WorkspaceID: wsID, StatusKey: "todo", Priority: PriorityNone, CreatorType: actor.Type, CreatorID: actor.ID}
	if fromRun && actor.Type == ActorAgent && actor.ID == principal.AgentID && principal.ActiveOriginUserRole() != "" {
		row.OnBehalfOfUserID = pgconv.NonNilUUID(principal.ActiveOriginUserID())
	}
	applyIssueInput(&row, in)
	if err := validateIssueDates(row.StartDate, row.DueDate); err != nil {
		return Issue{}, err
	}
	var issue Issue
	var queued []db.Run
	var receipt db.ChatMessage
	var receiptAudience *uuid.UUID
	var replayed bool
	var blockerIDs []uuid.UUID
	ctx, inboxHints := WithInboxHints(ctx)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if in.messageDraft != nil {
			if err := lockActiveMember(ctx, q, wsID, actor.ID); err != nil {
				return err
			}
		}
		needExclusiveWorkspace := false
		if run, fromRun := RunPrincipalFrom(ctx); fromRun && !run.IsChiefOfStaff && in.ParentID != nil && in.ParentID.Valid && in.SetAssignee {
			// Serialize the per-parent 20 sub-issue cap for agent runs without locking the parent row.
			needExclusiveWorkspace = true
		}
		if needExclusiveWorkspace {
			if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
				return err
			}
		} else {
			if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
				return err
			}
		}
		if in.messageDraft != nil {
			d, err := lockPendingDraft(ctx, q, wsID, actor.ID, in.messageDraft.ID, s.now)
			if err != nil {
				return err
			}
			*in.messageDraft = d
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		// A scheduler can already have claimed the trigger when its creator leaves.
		if creator, ok := ctx.Value(autopilotExecutionKey{}).(uuid.UUID); ok {
			present, err := isIssueMember(ctx, q, wsID, creator)
			if err != nil {
				return err
			}
			if !present {
				return ErrNotMember
			}
		}
		if principal.IssueCreation && row.ProjectID.Valid {
			if err := validateDelegatedProject(ctx, q, wsID, row.ProjectID.Bytes); err != nil {
				return err
			}
		}
		if source := in.ChatSource; source != nil {
			if _, err := chatMember(ctx, q, wsID, actor.ID); err != nil {
				return err
			}
			owned, err := q.GetOwnedChatIssueReceipt(ctx, db.GetOwnedChatIssueReceiptParams{WorkspaceID: wsID, OwnerUserID: actor.ID, ChatID: source.ChatID, MessageID: source.MessageID})
			if err != nil {
				return chatLookupError(err)
			}
			if owned.PublishedIssueID.Valid && !owned.IssueDeleted {
				row, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: owned.PublishedIssueID.Bytes})
				if err != nil {
					return issueLookupError("load published issue", err)
				}
				replayed = true
				issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
				return err
			}
			// A delayed retry must never recreate a task its workspace has deleted.
			if owned.PublishedIssueID != pgconv.UUIDPtr(source.ReplaceDeletedIssueID) {
				return ErrChatIssueDeleted
			}
		}
		if err := s.lockIssueStatus(ctx, tx, wsID, row.StatusKey); err != nil {
			return err
		}
		if in.ParentID != nil && in.ParentID.Valid {
			parent, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: in.ParentID.Bytes})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
			}
			if err != nil {
				return fmt.Errorf("load issue parent: %w", err)
			}
			if err := checkIssueVisible(ctx, q, wsID, parent); err != nil {
				if errors.Is(err, ErrIssueNotFound) {
					return ErrValidation{Field: "parent_id", Message: "parent must be an issue in this workspace"}
				}
				return err
			}
			if run, fromRun := RunPrincipalFrom(ctx); fromRun && !run.IsChiefOfStaff {
				parentIdent := FormatIssueIdentifier(workspace.IssuePrefix, parent.Number)
				if in.ProjectID != nil && *in.ProjectID != parent.ProjectID {
					return RunForbidden(fmt.Sprintf("run token cannot set field \"project_id\" to a project different from parent issue %s; omit project_id to inherit %s's project", parentIdent, parentIdent))
				}
				if in.SetAssignee {
					if parent.ParentID.Valid {
						return RunForbidden(fmt.Sprintf("run token cannot assign nested sub-issues under %s; create assigned sub-issues directly under the top-level issue", parentIdent))
					}
					counts, err := q.CountIssueChildren(ctx, db.CountIssueChildrenParams{WorkspaceID: wsID, ParentID: *in.ParentID})
					if err != nil {
						return fmt.Errorf("count parent sub-issues: %w", err)
					}
					if counts.Total >= 20 {
						return ErrValidation{Field: "parent_id", Message: "a parent issue can have at most 20 sub-issues created by an agent"}
					}
				}
			}
			row.ParentID = *in.ParentID
			if in.ProjectID == nil {
				row.ProjectID = parent.ProjectID
			}
		}
		if err := ensureProjectAcceptsIssues(ctx, q, wsID, row.ProjectID); err != nil {
			return err
		}
		if run, ok := RunPrincipalFrom(ctx); ok && in.OwnerID == nil && run.ActiveOriginUserID() != uuid.Nil && run.ActiveOriginUserRole() != "" {
			owner := pgconv.UUID(run.ActiveOriginUserID())
			in.OwnerID = &owner
		}
		if err := applyIssueOwner(ctx, q, &row, in.OwnerID); err != nil {
			return err
		}
		if err := s.applyIssueTypeFields(ctx, q, &row, in, true); err != nil {
			return err
		}
		steps, err := ApplicableIssueSteps(ctx, q, wsID, row.ProjectID, row.IssueTypeKey)
		if err != nil {
			return err
		}
		step, ok := findIssueStep(steps, row.StatusKey)
		if !ok {
			return statusNotInWorkflowError(row.StatusKey, steps)
		}
		if step.RequiresReview {
			return ErrReviewRequired
		}
		if err := checkReviewPosition(steps, step, uuid.Nil, nil); err != nil {
			return err
		}
		if err := checkAgentIssueCreateCompletion(ctx, q, workspace, row, steps, step); err != nil {
			return err
		}
		if source := in.ChatSource; source != nil {
			// Keep the source available until publication commits, then re-read the receipt
			// under the chat row lock so concurrent publishes for the same message serialize.
			chat, err := q.LockChat(ctx, db.LockChatParams{WorkspaceID: wsID, OwnerUserID: actor.ID, ID: source.ChatID})
			if err != nil {
				return chatLookupError(err)
			}
			receiptAudience = chatAudience(chat)
			owned, err := q.GetOwnedChatIssueReceipt(ctx, db.GetOwnedChatIssueReceiptParams{WorkspaceID: wsID, OwnerUserID: actor.ID, ChatID: source.ChatID, MessageID: source.MessageID})
			if err != nil {
				return chatLookupError(err)
			}
			if owned.PublishedIssueID.Valid && !owned.IssueDeleted {
				published, err := q.GetIssue(ctx, db.GetIssueParams{WorkspaceID: wsID, ID: owned.PublishedIssueID.Bytes})
				if err != nil {
					return issueLookupError("load published issue", err)
				}
				replayed = true
				issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, published)
				return err
			}
			if owned.PublishedIssueID != pgconv.UUIDPtr(source.ReplaceDeletedIssueID) {
				return ErrChatIssueDeleted
			}
		}
		if in.SetLabels {
			if err := lockIssueLabels(ctx, q, wsID, in.LabelIDs); err != nil {
				return err
			}
		}
		attachmentIDs, err := lockNewIssueAttachments(ctx, q, wsID, actor, in)
		if err != nil {
			return err
		}
		trigger, err := resolveIssueRunTrigger(ctx, q, actor, nil, &row, step, issueTriggerOptions{setsAssignee: in.SetAssignee}, s.now)
		if err != nil {
			return err
		}
		position, err := IssuePositionAtTop(ctx, q, wsID, row.StatusKey)
		if err != nil {
			return err
		}
		number, err := q.NextIssueNumber(ctx, wsID)
		if err != nil {
			return issueLookupError("allocate issue number", err)
		}

		created, err := q.CreateIssue(ctx, db.CreateIssueParams{
			WorkspaceID: wsID, Number: number, Title: row.Title, Description: row.Description,
			AcceptanceCriteria: row.AcceptanceCriteria,
			IssueTypeKey:       row.IssueTypeKey, CustomFields: row.CustomFields, OwnerID: row.OwnerID, OnBehalfOfUserID: row.OnBehalfOfUserID,
			StatusKey: row.StatusKey, Priority: row.Priority, AssigneeType: row.AssigneeType, AssigneeID: row.AssigneeID,
			CreatorType: row.CreatorType, CreatorID: row.CreatorID, ProjectID: row.ProjectID, ParentID: row.ParentID,
			StartDate: row.StartDate, DueDate: row.DueDate, Position: position, CreatedAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("create issue: %w", err)
		}
		if doneChecks != nil {
			created, err = q.SetIssueDoneChecks(ctx, db.SetIssueDoneChecksParams{DoneChecks: doneChecks, UpdatedAt: created.UpdatedAt, WorkspaceID: wsID, ID: created.ID})
			if err != nil {
				return fmt.Errorf("set new issue done checks: %w", err)
			}
		}
		var attachments []db.Attachment
		if len(attachmentIDs) > 0 {
			attachments, err = q.CopyChatAttachmentsToIssue(ctx, db.CopyChatAttachmentsToIssueParams{
				WorkspaceID: wsID, IssueID: pgconv.UUID(created.ID), Ids: attachmentIDs,
				UploaderType: actor.Type, UploaderID: actor.ID, BoundAt: pgconv.Timestamptz(created.CreatedAt),
			})
			if err != nil {
				return fmt.Errorf("copy chat attachments to issue: %w", err)
			}
		}
		if len(in.DescriptionAttachmentIDs) > 0 {
			// lockNewIssueAttachments holds these rows.
			if err := q.BindAttachments(ctx, db.BindAttachmentsParams{
				WorkspaceID: wsID, IssueID: pgconv.UUID(created.ID), Ids: in.DescriptionAttachmentIDs,
				BoundAt: pgconv.Timestamptz(created.CreatedAt),
			}); err != nil {
				return fmt.Errorf("bind new issue description attachments: %w", err)
			}
			if attachments, err = listIssueAttachments(ctx, q, created, true); err != nil {
				return err
			}
		}
		if in.SetLabels {
			if _, err := replaceIssueLabels(ctx, q, wsID, created.ID, in.LabelIDs, created.CreatedAt); err != nil {
				return err
			}
		}
		if err := autoSubscribeIssueCreate(ctx, q, created, created.CreatedAt); err != nil {
			return err
		}
		if err := RecordIssueActivities(ctx, q, actor, nil, created, IssueActivityContext{}); err != nil {
			return err
		}
		for _, ref := range in.DependsOn {
			blocker, err := loadIssueBlocker(ctx, q, workspace, ref, "depends_on")
			if err != nil {
				return err
			}
			if blocker.ID == created.ID {
				return dependencyCycleError(workspace.IssuePrefix, created, blocker)
			}
			if err := s.insertIssueDependency(ctx, q, actor, wsID, created.ID, blocker.ID); err != nil {
				return err
			}
			blockerIDs = append(blockerIDs, blocker.ID)
		}
		queued, err = trigger.persist(ctx, q, &created)
		if err != nil {
			return err
		}
		if err := fenceRunTokenWrite(ctx, q, wsID, s.now); err != nil {
			return err
		}
		issue = issueDetails(workspace.IssuePrefix, created, 0, 0)
		issue.DoneCheckStatuses = IssueDoneCheckDefinitions(created)
		issue.Attachments = attachments
		issues := []Issue{issue}
		if err := attachIssueLabels(ctx, q, wsID, issues); err != nil {
			return err
		}
		if err := attachIssueDependencyCounts(ctx, q, wsID, issues); err != nil {
			return err
		}
		metaCtx := ctx
		if _, actorErr := ActorFromContext(metaCtx); actorErr != nil && actor.Type == ActorMember && actor.ID != uuid.Nil {
			metaCtx = WithMemberActor(metaCtx, actor.ID)
		}
		if err := attachIssueTriageMeta(metaCtx, q, wsID, workspace.IssuePrefix, issues); err != nil {
			return err
		}
		issue = issues[0]
		if in.messageDraft != nil {
			if _, err := settleMessageDraft(ctx, q, wsID, actor.ID, in.messageDraft.ID, "created", pgconv.UUID(created.ID), s.now()); err != nil {
				return fmt.Errorf("confirm message issue draft: %w", err)
			}
		}
		if source := in.ChatSource; source != nil {
			receipt, err = q.SetChatIssueReceipt(ctx, db.SetChatIssueReceiptParams{WorkspaceID: wsID, ChatID: source.ChatID,
				ID: source.MessageID, IssueID: pgconv.UUID(created.ID), PreviousIssueID: pgconv.UUIDPtr(source.ReplaceDeletedIssueID), UpdatedAt: s.now()})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrChatNotFound
			}
			if err != nil {
				return fmt.Errorf("write chat issue receipt: %w", err)
			}
		}
		return nil
	})
	if err == nil && !replayed {
		s.Runs.reconcileParent(ctx, wsID, issue.ParentID.Bytes, actor)
		s.publish(wsID, actor, EventIssueCreated, issue)
		s.publishDependencyIssues(ctx, s.pool, s.queries, wsID, actor, blockerIDs)
		s.publish(wsID, actor, EventActivityCreated, issue.ID)
		s.publishInboxHints(actor, inboxHints)
		for _, r := range queued {
			s.Runs.publishQueued(actor, r)
		}
		if in.ChatSource != nil {
			s.publishScoped(wsID, actor, receiptAudience, EventChatMessageChanged, receipt)
		}
		if s.Inbox != nil && issue.AssigneeType.String == ActorMember && issue.AssigneeID.Valid &&
			!(actor.Type == ActorMember && actor.ID == issue.AssigneeID.Bytes) {
			issueID := issue.ID
			actorID := actor.ID
			s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
				WorkspaceID:     wsID,
				UserID:          issue.AssigneeID.Bytes,
				IssueID:         &issueID,
				Kind:            "issue_assigned",
				IssueIdentifier: issue.Identifier,
				Title:           issue.Title,
				Body:            issue.Description,
				ActorType:       actor.Type,
				ActorID:         &actorID,
				Details:         map[string]any{"status_key": issue.StatusKey},
			})
		}
		if s.Inbox != nil && issue.OnBehalfOfUserID.Valid &&
			(issue.AssigneeType.String != ActorMember || issue.AssigneeID != issue.OnBehalfOfUserID) {
			s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
				WorkspaceID: wsID, UserID: issue.OnBehalfOfUserID.Bytes, IssueID: &issue.ID,
				Kind: "issue_created_on_behalf", Title: issue.Title, Body: issue.Description, ActorType: actor.Type, ActorID: &actor.ID,
			})
		}
	}
	return issue, err
}

func (s *IssueService) Update(ctx context.Context, wsID uuid.UUID, ref string, in IssueInput) (Issue, error) {
	return s.update(ctx, wsID, ref, in, false)
}

type IssueDescriptionEditInput struct {
	OldText             string `json:"old_text"`
	NewText             string `json:"new_text"`
	Revision            *int32 `json:"revision"`
	DescriptionRevision *int32 `json:"description_revision"`
}

// EditDescription performs a surgical exact-match replacement on an issue's
// description, rejecting missing or ambiguous old_text matches and honoring
// optimistic revision checks.
func (s *IssueService) EditDescription(ctx context.Context, wsID uuid.UUID, ref string, in IssueDescriptionEditInput) (Issue, error) {
	if in.OldText == "" || strings.ContainsRune(in.OldText, 0) {
		return Issue{}, ErrValidation{Field: "old_text", Message: "old_text must be a non-empty string without null characters"}
	}
	if strings.ContainsRune(in.NewText, 0) {
		return Issue{}, ErrValidation{Field: "new_text", Message: "new_text must contain no null characters"}
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return Issue{}, err
	}
	principal, run := RunPrincipalFrom(ctx)
	if run && principal.IssueCreation {
		return Issue{}, RunForbidden("delegated issue-creation run token may only create the requested issue, not edit existing issue descriptions")
	}
	var issue Issue
	var before, updated db.Issue
	var fieldsChanged bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		loaded, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		row, err := lockIssueForUpdate(ctx, q, loaded, nil)
		if err != nil {
			return err
		}
		if run {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if !principal.IsChiefOfStaff && (principal.Scope != "issue" || principal.IssueID != row.ID) {
				return runOtherIssueForbidden(ctx, q, workspace, principal, row, "edit description of")
			}
			if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
		}
		currentDesc := NeutralDocMentions(row.Description)
		if in.Revision != nil && *in.Revision != row.Revision || in.DescriptionRevision != nil && *in.DescriptionRevision != row.DescriptionRevision {
			return staleIssue(row)
		}
		count := strings.Count(currentDesc, in.OldText)
		if count == 0 {
			return ErrValidation{Field: "old_text", Message: "old_text not found in issue description"}
		}
		if count > 1 {
			return ErrValidation{Field: "old_text", Message: "old_text matches multiple places in issue description; provide more surrounding context"}
		}
		nextDesc := strings.Replace(currentDesc, in.OldText, in.NewText, 1)
		if err := checkGuestTextEdit(ctx, actor, currentDesc, &nextDesc); err != nil {
			return err
		}
		validated := IssueInput{Description: &nextDesc}
		if err := validateIssueInput(&validated); err != nil {
			return err
		}
		before = row
		if *validated.Description == row.Description {
			issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
			return err
		}
		fieldsChanged = true
		updatedAt := s.now()
		updated, err = q.UpdateIssue(ctx, db.UpdateIssueParams{
			WorkspaceID: wsID, ID: row.ID, Title: row.Title, Description: *validated.Description,
			AcceptanceCriteria: row.AcceptanceCriteria,
			IssueTypeKey:       row.IssueTypeKey, CustomFields: row.CustomFields, OwnerID: row.OwnerID,
			StatusKey: row.StatusKey, Priority: row.Priority, AssigneeType: row.AssigneeType, AssigneeID: row.AssigneeID,
			ProjectID: row.ProjectID, ParentID: row.ParentID, StartDate: row.StartDate, DueDate: row.DueDate,
			Position: row.Position, SelfCompleted: row.SelfCompleted, UpdatedAt: updatedAt, AttachmentsChanged: false,
		})
		if err != nil {
			return fmt.Errorf("update issue description: %w", err)
		}
		if err := RecordIssueActivities(ctx, q, actor, &before, updated, IssueActivityContext{}); err != nil {
			return err
		}
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		return err
	})
	if err == nil && fieldsChanged {
		s.publish(wsID, actor, EventIssueUpdated, issue)
		if len(ChangedIssueActivities(&before, updated, IssueActivityContext{})) > 0 {
			s.publish(wsID, actor, EventActivityCreated, issue.ID)
		}
	}
	return issue, err
}

func (s *IssueService) update(ctx context.Context, wsID uuid.UUID, ref string, in IssueInput, batch bool) (Issue, error) {
	if in.DeferStart && in.StatusKey == nil {
		return Issue{}, ErrValidation{Field: "defer_start", Message: "defer_start requires a status change; set \"status_key\" (--status) in the same request"}
	}
	if in.ChatAttachmentIDs != nil {
		return Issue{}, ErrValidation{Field: "attachment_ids", Message: "chat attachments can only be copied when creating an issue"}
	}
	if in.DependsOn != nil {
		return Issue{}, ErrValidation{Field: "depends_on", Message: "depends_on cannot be updated here; use the issue dependencies endpoint via \"baton issue dependency add <issue> <blocker>\" or MCP tool \"baton_add_issue_dependency\""}
	}
	actor, err := ActorFromContext(ctx)
	if err != nil {
		return Issue{}, err
	}
	if err := validateIssueInput(&in); err != nil {
		return Issue{}, err
	}
	if in.DescriptionAttachmentIDs != nil && in.Revision == nil && in.DescriptionRevision == nil {
		return Issue{}, ErrValidation{Field: "revision", Message: "revision (or description_revision) is required for description attachments; read \"revision\" from \"baton issue get <issue> --output json\" first"}
	}
	// Chief of Staff runs (outside delegated issue-creation sessions) may update workspace issues; other runs are limited below.
	principal, run := RunPrincipalFrom(ctx)
	if run && in.DeferStart {
		return Issue{}, RunForbidden("run token cannot set field \"defer_start\"; only workspace members may defer starting an issue")
	}
	chiefWrite := run && principal.IsChiefOfStaff && !principal.IssueCreation
	runWrite := run && !chiefWrite && !(batch && principal.IsChiefOfStaff)
	runTextEdit := runWrite && (in.Title != nil || in.Description != nil || in.DescriptionAttachmentIDs != nil) &&
		reflect.DeepEqual(in, IssueInput{Title: in.Title, Description: in.Description, Revision: in.Revision, TitleRevision: in.TitleRevision,
			DescriptionRevision: in.DescriptionRevision, DescriptionAttachmentIDs: in.DescriptionAttachmentIDs})
	changesPlacement := func(row db.Issue) bool {
		return (in.StatusKey != nil && *in.StatusKey != row.StatusKey) ||
			(in.ProjectID != nil && *in.ProjectID != row.ProjectID) ||
			(in.IssueTypeKey != nil && *in.IssueTypeKey != row.IssueTypeKey)
	}
	changesSquadAssignee := func(row db.Issue) bool {
		if !in.SetAssignee {
			return false
		}
		toSquad := in.Assignee != nil && in.Assignee.Type == ActorSquad
		fromSquad := row.AssigneeType.String == ActorSquad
		return toSquad != fromSquad || toSquad && in.Assignee.ID != row.AssigneeID.Bytes
	}
	var issue Issue
	var queued []db.Run
	var cancelled []archivedRun
	var fieldsChanged, statusChanged, activities, attachmentsChanged, labelsChanged bool
	var oldParent pgtype.UUID
	var beforeStatus string
	var handoffActor *Actor
	var assignedMemberID, reviewReviewerID *uuid.UUID
	var submittedReview *db.IssueReview
	ctx, inboxHints := WithInboxHints(ctx)
	update := func(tx pgx.Tx, lockWorkspace, exclusiveWorkspace bool) error {
		inboxHints.reset()
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		before, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		lockWorkspace = lockWorkspace || changesPlacement(before) || changesSquadAssignee(before) || in.CustomFields != nil || in.IssueTypeKey != nil || in.OwnerID != nil
		// Reparenting keeps an exclusive workspace lock to prevent concurrent parent DAG cycles.
		exclusiveWorkspace = exclusiveWorkspace || in.ParentID != nil
		var target string
		var deferredTarget string
		var step Step
		var movesProject bool
		var typed *db.Issue
		var completionPlan *agentCompletionPlan
		var completionOutcome *CompletionReviewOutcome
		if lockWorkspace {
			if exclusiveWorkspace {
				if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
					return err
				}
			} else {
				if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
					return err
				}
			}
			workspace, err = issueWorkspace(ctx, q, wsID)
			if err != nil {
				return err
			}
			before, err = LoadIssue(ctx, q, workspace, ref)
			if err != nil {
				return err
			}
			if in.IssueTypeKey != nil || in.CustomFields != nil {
				typed = new(before)
				if err := s.applyIssueTypeFields(ctx, q, typed, in, false); err != nil {
					return err
				}
			}
			completionPlan, err = planAgentIssueCompletion(ctx, q, workspace, before, in)
			if err != nil {
				return err
			}
			statusIn := in
			if completionPlan != nil {
				if completionPlan.deferToRun {
					deferredTarget, _, _, err = s.issueUpdateStatus(ctx, tx, q, before, IssueInput{StatusKey: in.StatusKey, ProjectID: in.ProjectID, IssueTypeKey: in.IssueTypeKey})
					if err != nil {
						return err
					}
					statusIn.StatusKey = nil
				} else {
					statusIn.StatusKey = &completionPlan.redirectStatusKey
				}
			}
			target, step, movesProject, err = s.issueUpdateStatus(ctx, tx, q, before, statusIn)
			if err != nil {
				return err
			}
		}
		row, err := lockIssueForUpdate(ctx, q, before, in.ParentID)
		if err != nil {
			return err
		}
		if in.DoneChecks != nil {
			if err := checkDoneChecksWriter(ctx, row.ID); err != nil {
				return err
			}
		}
		if chiefWrite {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
		} else if runTextEdit {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if !principal.IsChiefOfStaff && (principal.Scope != "issue" || principal.IssueID != row.ID) {
				return runOtherIssueForbidden(ctx, q, workspace, principal, row, "update")
			}
		} else if runWrite && (!runManagesChild(principal, row) || !reflect.DeepEqual(in, IssueInput{SetAssignee: true, Assignee: in.Assignee})) {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if reflect.DeepEqual(in, IssueInput{SetAssignee: true, Assignee: in.Assignee}) {
				if !principal.IsSquadLeader || principal.IsGuest {
					return RunForbidden("run token cannot set field \"assignee\" unless acting as squad leader on the parent issue or as Chief of Staff; allowed fields: title, description, description_attachment_ids, revision, title_revision, description_revision")
				}
				bound := runBoundIssueIdentifier(ctx, q, workspace, principal)
				targetIdent := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
				return RunForbidden(fmt.Sprintf("run token is bound to issue %s and may only reassign direct sub-issues of %s, not %s", bound, bound, targetIdent))
			}
			return runIssueUpdateFieldForbidden(principal, in)
		}
		// A concurrent move can turn an echoed field into a change. Retry in lock order.
		if !lockWorkspace && (changesPlacement(row) || changesSquadAssignee(row)) {
			return errIssuePlacementChanged
		}
		// Under a shared workspace lock, a concurrent writer can update this issue
		// between LoadIssue and lockIssueForUpdate; retry with the exclusive lock.
		if lockWorkspace && !exclusiveWorkspace && (row.StatusKey != before.StatusKey || row.ProjectID != before.ProjectID || row.IssueTypeKey != before.IssueTypeKey) {
			return errIssuePlacementChanged
		}
		if err := checkGuestTextEdit(ctx, actor, row.Description, in.Description); err != nil {
			return err
		}
		if err := checkGuestTextEdit(ctx, actor, row.AcceptanceCriteria, in.AcceptanceCriteria); err != nil {
			return err
		}
		titleChanged := in.Title != nil && *in.Title != row.Title
		descriptionChanged := in.DescriptionAttachmentIDs != nil || (in.Description != nil && *in.Description != row.Description)
		if in.Revision != nil && *in.Revision != row.Revision && (titleChanged || descriptionChanged) ||
			in.TitleRevision != nil && *in.TitleRevision != row.TitleRevision && titleChanged ||
			in.DescriptionRevision != nil && *in.DescriptionRevision != row.DescriptionRevision && descriptionChanged {
			return staleIssue(row)
		}
		changed := lockWorkspace && target != row.StatusKey
		statusChanged = changed
		if in.Position != nil && !changed {
			return ErrValidation{Field: "position", Message: "position requires a status_key change; send it with status_key, or reorder through POST /api/issues/{issue}/move with before_id or after_id"}
		}
		before = row
		oldParent = row.ParentID
		beforeStatus = row.StatusKey
		applyIssueInput(&row, in)
		if typed != nil {
			row.IssueTypeKey, row.CustomFields = typed.IssueTypeKey, typed.CustomFields
		}
		if err := applyIssueOwner(ctx, q, &row, in.OwnerID); err != nil {
			return err
		}
		if err := validateIssueDates(row.StartDate, row.DueDate); err != nil {
			return err
		}
		if changed || (completionPlan != nil && !completionPlan.deferToRun) {
			row.StatusKey = target
			if changed && in.Position == nil {
				row.Position, err = IssuePositionAtTop(ctx, q, wsID, target)
				if err != nil {
					return err
				}
			}
		} else if completionPlan != nil && completionPlan.deferToRun {
			row.StatusKey = before.StatusKey
		}
		if in.ParentID != nil {
			row.ParentID = *in.ParentID
		}
		updatedAt := s.now()
		assignedMemberID, reviewReviewerID = nil, nil
		submittedReview = nil
		var reviewPlan *agentCompletionPlan
		if completionPlan != nil && !completionPlan.deferToRun {
			reviewPlan = completionPlan
		}
		if changed || movesProject || before.IssueTypeKey != row.IssueTypeKey || reviewPlan != nil {
			revOut, err := s.transitionReview(ctx, q, actor, before, row, in.ReviewDelivery, nil, reviewPlan)
			if err != nil {
				return err
			}
			submittedReview = revOut.submitted
			row.SelfCompleted = !row.ParentID.Valid && NextIssueSelfCompleted(before.SelfCompleted, run, changed, actor.Type, step.Category, revOut.hasApprovedReview)
			if revOut.fallback != nil {
				setIssueAssignee(&row, revOut.fallback)
				in.SetAssignee = true
				reviewReviewerID = &revOut.fallback.ID
			}
			if step.RequiresReview {
				setIssueAssignee(&row, &Actor{Type: ActorMember, ID: *step.Handler.ID})
				in.SetAssignee = true
				rid := *step.Handler.ID
				reviewReviewerID = &rid
			}
			if reviewPlan != nil {
				identifier := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
				completionOutcome = &CompletionReviewOutcome{
					Rule:               reviewPlan.rule,
					RequestedStatusKey: reviewPlan.requestedStatusKey,
					StatusKey:          target,
					Reviewer: CompletionReviewer{
						Type: ActorMember,
						ID:   reviewPlan.reviewerID,
						Name: reviewPlan.reviewerName,
					},
					DeliverySubmitted: revOut.deliverySubmitted,
					NextStep:          formatCompletionNextStep(identifier, reviewPlan.rule, reviewPlan.reviewerName, reviewPlan.reviewerID, revOut.deliverySubmitted),
				}
			}
		}
		if completionPlan != nil && completionPlan.deferToRun {
			if _, err := validatedReviewText(in.ReviewDelivery.Summary, "review_summary", false); err != nil {
				return err
			}
			_, cErr := reviewDeliveryComment(ctx, q, row, in.ReviewDelivery.CommentID)
			if cErr != nil {
				if errors.Is(cErr, pgx.ErrNoRows) {
					if in.ReviewDelivery.CommentID != nil {
						return invalidReviewDelivery()
					}
				} else {
					return fmt.Errorf("read run delivery comment: %w", cErr)
				}
			}
			identifier := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
			completionOutcome = &CompletionReviewOutcome{
				Rule:               completionPlan.rule,
				RequestedStatusKey: deferredTarget,
				StatusKey:          row.StatusKey,
				Pending:            true,
				Reviewer: CompletionReviewer{
					Type: ActorMember,
					ID:   completionPlan.reviewerID,
					Name: completionPlan.reviewerName,
				},
				DeliverySubmitted: cErr == nil || strings.TrimSpace(in.ReviewDelivery.Summary) != "",
				NextStep:          formatPendingCompletionNextStep(identifier, deferredTarget, completionPlan.reviewerName, completionPlan.reviewerID),
			}
		}
		if reviewReviewerID == nil && in.SetAssignee && (before.AssigneeID != row.AssigneeID || before.AssigneeType != row.AssigneeType) {
			rounds, err := q.ListIssueReviews(ctx, db.ListIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID})
			if err != nil {
				return err
			}
			if len(rounds) > 0 && rounds[0].State == "pending" {
				return ErrReviewRequired
			}
		}
		labelsChanged = false
		var addedLabelIDs []uuid.UUID
		if in.SetLabels || len(in.AddLabelIDs) > 0 {
			ids := in.AddLabelIDs
			if in.SetLabels {
				ids = in.LabelIDs
			}
			if err := lockIssueLabels(ctx, q, wsID, ids); err != nil {
				return err
			}
			prev, err := q.ListIssueLabelIDs(ctx, db.ListIssueLabelIDsParams{WorkspaceID: wsID, IssueID: row.ID})
			if err != nil {
				return fmt.Errorf("list issue labels before update: %w", err)
			}
			for _, id := range ids {
				if !slices.Contains(prev, id) {
					addedLabelIDs = append(addedLabelIDs, id)
				}
			}
			if in.SetLabels {
				labelsChanged, err = replaceIssueLabels(ctx, q, wsID, row.ID, ids, updatedAt)
				if err != nil {
					return err
				}
			} else if len(addedLabelIDs) > 0 {
				if err := q.InsertIssueLabels(ctx, db.InsertIssueLabelsParams{
					WorkspaceID: wsID, IssueID: row.ID, LabelIds: addedLabelIDs, CreatedAt: updatedAt,
				}); err != nil {
					return fmt.Errorf("insert batch issue labels: %w", err)
				}
				labelsChanged = true
			}
		}
		if len(in.RemoveLabelIDs) > 0 {
			removed, err := q.DeleteIssueLabelsByIDs(ctx, db.DeleteIssueLabelsByIDsParams{WorkspaceID: wsID, IssueID: row.ID, LabelIds: in.RemoveLabelIDs})
			if err != nil {
				return fmt.Errorf("remove issue labels: %w", err)
			}
			labelsChanged = labelsChanged || len(removed) > 0
		}
		if in.DescriptionAttachmentIDs != nil {
			attachmentsChanged, err = bindAttachments(ctx, q, wsID, row.ID, pgtype.UUID{}, actor, in.DescriptionAttachmentIDs, updatedAt)
			if err != nil {
				return err
			}
		}
		if runTextEdit {
			// The source run ranks after the attachments bound above.
			if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
				return err
			}
		}
		var trigger issueRunTrigger
		if !runTextEdit {
			var pendingKey *string
			if completionPlan != nil && completionPlan.deferToRun {
				pendingKey = &deferredTarget
			}
			trigger, err = resolveIssueRunTrigger(ctx, q, actor, &before, &row, step, issueTriggerOptions{
				setsAssignee:               in.SetAssignee,
				checkOwner:                 runWrite || chiefWrite,
				pendingCompletionStatusKey: pendingKey,
				clearPendingCompletion:     in.StatusKey != nil && pendingKey == nil,
			}, s.now)
			if err != nil {
				return err
			}
		}
		var doneChecks []byte
		doneChecksChanged := false
		if in.DoneChecks != nil {
			previous := decodeIssueDoneChecks(before.DoneChecks)
			checks, err := normalizeIssueDoneChecks(*in.DoneChecks, previous, updatedAt)
			if err != nil {
				return err
			}
			doneChecksChanged = !reflect.DeepEqual(checks, previous)
			if doneChecks, err = encodeIssueDoneChecks(checks); err != nil {
				return err
			}
		}
		fieldsChanged = !reflect.DeepEqual(row, before) || attachmentsChanged || labelsChanged || doneChecksChanged || reviewPlan != nil
		if !fieldsChanged {
			issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, row)
			issue.CompletionReview = completionOutcome
			return err
		}
		updated, err := q.UpdateIssue(ctx, db.UpdateIssueParams{
			WorkspaceID: wsID, ID: row.ID, Title: row.Title, Description: row.Description,
			AcceptanceCriteria: row.AcceptanceCriteria,
			IssueTypeKey:       row.IssueTypeKey, CustomFields: row.CustomFields, OwnerID: row.OwnerID,
			StatusKey: row.StatusKey, Priority: row.Priority, AssigneeType: row.AssigneeType, AssigneeID: row.AssigneeID,
			ProjectID: row.ProjectID, ParentID: row.ParentID, StartDate: row.StartDate, DueDate: row.DueDate,
			Position: row.Position, SelfCompleted: row.SelfCompleted, UpdatedAt: updatedAt, AttachmentsChanged: attachmentsChanged,
		})
		if err != nil {
			return fmt.Errorf("update issue: %w", err)
		}
		if doneChecksChanged {
			updated, err = q.SetIssueDoneChecks(ctx, db.SetIssueDoneChecksParams{DoneChecks: doneChecks, UpdatedAt: updatedAt, WorkspaceID: wsID, ID: row.ID})
			if err != nil {
				return fmt.Errorf("update issue done checks: %w", err)
			}
		}
		if err := autoSubscribeIssueUpdate(ctx, q, before, updated, updatedAt); err != nil {
			return err
		}
		queued, err = trigger.persistIssueUpdate(ctx, q, before, &updated, step.Category, in.DeferStart)
		if err != nil {
			return err
		}
		cancelled = trigger.cancelled
		handoffActor = trigger.handoff
		change := IssueActivityContext{Handoff: trigger.handoff, AttachmentsChanged: attachmentsChanged, AddedLabelIDs: addedLabelIDs}
		if reviewReviewerID != nil {
			change.SkipProjectInbox = []uuid.UUID{*reviewReviewerID}
		}
		if changed && movesProject && in.StatusKey == nil {
			change.StatusReason = IssueActivityReasonProjectMove
		}
		activities = len(ChangedIssueActivities(&before, updated, change)) > 0
		if err := RecordIssueActivities(ctx, q, actor, &before, updated, change); err != nil {
			return err
		}
		if updated.AssigneeType.String == ActorMember && updated.AssigneeID.Valid &&
			(before.AssigneeType != updated.AssigneeType || before.AssigneeID != updated.AssigneeID) {
			mid := uuid.UUID(updated.AssigneeID.Bytes)
			assignedMemberID = &mid
		}
		issue, err = readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
		issue.CompletionReview = completionOutcome
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return update(tx, in.ParentID != nil || runWrite && !runTextEdit && principal.WorkflowStep != "", in.ParentID != nil)
	})
	if errors.Is(err, errIssuePlacementChanged) {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			return update(tx, true, true)
		})
	}
	if err == nil && fieldsChanged {
		s.publish(wsID, actor, EventIssueUpdated, issue)
		s.publishSupersededIssueRuns(actor, cancelled)
		for _, r := range queued {
			s.Runs.publishQueued(actor, r)
		}
		if activities {
			s.publish(wsID, actor, EventActivityCreated, issue.ID)
		}
		s.publishInboxHints(actor, inboxHints)
		if attachmentsChanged {
			s.publish(wsID, actor, EventIssueAttachmentsChanged, issue.ID)
		}
		if in.StatusKey != nil || in.ProjectID != nil || in.IssueTypeKey != nil {
			s.Runs.checkChangedIssueDependencies(ctx, wsID, actor, []uuid.UUID{issue.ID})
		} else if in.SetAssignee && issue.DependencyStartHeld {
			s.Runs.checkHeldIssues(ctx, wsID, actor, []uuid.UUID{issue.ID})
		}
		if statusChanged || in.SetAssignee || in.ParentID != nil {
			if oldParent.Valid && oldParent != issue.ParentID {
				s.Runs.reconcileParent(ctx, wsID, oldParent.Bytes, actor)
			}
			s.Runs.checkJoinedParentWakeup(ctx, wsID, actor, issue)
		}
		var alreadyNotified []uuid.UUID
		if s.Inbox != nil {
			issueID := issue.ID
			actorID := actor.ID
			if reviewReviewerID != nil && !(actor.Type == ActorMember && actor.ID == *reviewReviewerID) {
				alreadyNotified = append(alreadyNotified, *reviewReviewerID)
				s.notifyReviewRequestedInbox(ctx, wsID, *reviewReviewerID, issue, actor, in.ReviewDelivery.Summary, submittedReview)
			} else if assignedMemberID != nil && !(actor.Type == ActorMember && actor.ID == *assignedMemberID) {
				alreadyNotified = append(alreadyNotified, *assignedMemberID)
				s.Inbox.NotifyBestEffort(ctx, CreateInboxItemInput{
					WorkspaceID:     wsID,
					UserID:          *assignedMemberID,
					IssueID:         &issueID,
					Kind:            "issue_assigned",
					IssueIdentifier: issue.Identifier,
					Title:           issue.Title,
					Body:            issue.Description,
					ActorType:       actor.Type,
					ActorID:         &actorID,
					Details:         map[string]any{"status_key": issue.StatusKey},
				})
			}
		}
		if statusChanged {
			s.notifyBlockedInbox(ctx, wsID, issue, beforeStatus, actor, alreadyNotified...)
			if s.Autopilots != nil {
				s.Autopilots.OnIssueStatusChanged(ctx, wsID, actor, beforeStatus, issue, handoffActor, queued)
			}
		}
	}
	return issue, err
}

func (s *IssueService) Delete(ctx context.Context, wsID uuid.UUID, ref string, actor Actor, role string) error {
	var deletedID uuid.UUID
	var deletedProjectID pgtype.UUID
	var parentID pgtype.UUID
	var duplicateOfID pgtype.UUID
	var dependents, dependencyNeighbors []uuid.UUID
	var cancelled []db.Run
	var children []db.ClearIssueParentsRow
	var childIDs []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := lockIssueWorkspace(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		row, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		principal, fromRun := RunPrincipalFrom(ctx)
		if fromRun {
			if principal.WorkspaceID != wsID {
				return runWorkspaceForbidden(principal.WorkspaceID)
			}
			if principal.IssueCreation {
				return RunForbidden("delegated issue-creation run token cannot delete issues")
			}
			if principal.Scope == "issue" && principal.IssueID == row.ID {
				ident := FormatIssueIdentifier(workspace.IssuePrefix, row.Number)
				return RunForbidden(fmt.Sprintf("run token cannot delete its own active issue %s; move %s to cancelled instead", ident, ident))
			}
			if row.CreatorType != ActorAgent || row.CreatorID != principal.AgentID {
				return ErrIssueDeleteForbidden
			}
		} else if (row.CreatorType != actor.Type || row.CreatorID != actor.ID) && !CanAdministerWorkspace(role) {
			return ErrIssueDeleteForbidden
		}
		if _, err := q.LockIssueAndChildren(ctx, db.LockIssueAndChildrenParams{WorkspaceID: wsID, ID: row.ID}); err != nil {
			return fmt.Errorf("lock issue and children for delete: %w", err)
		}
		cancelled, children, childIDs, dependents, dependencyNeighbors, err = s.executeIssueDeleteTx(ctx, tx, q, wsID, row, actor, false)
		if err != nil {
			return err
		}
		deletedID = row.ID
		deletedProjectID = row.ProjectID
		parentID = row.ParentID
		duplicateOfID = row.DuplicateOfID
		return nil
	})
	if err != nil {
		return err
	}
	s.Runs.reconcileParent(ctx, wsID, parentID.Bytes, actor)
	s.publishIssueDeletedEffects(ctx, wsID, actor, deletedID, pgconv.PtrUUID(deletedProjectID), dependents, dependencyNeighbors, cancelled, children, childIDs)
	if duplicateOfID.Valid {
		for _, canonical := range s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, []uuid.UUID{duplicateOfID.Bytes}) {
			s.publishNoWebhook(wsID, actor, EventIssueUpdated, canonical)
		}
	}
	return nil
}

func (s *IssueService) executeIssueDeleteTx(
	ctx context.Context,
	tx pgx.Tx,
	q *db.Queries,
	wsID uuid.UUID,
	row db.Issue,
	actor Actor,
	rejectActiveRun bool,
) (cancelled []db.Run, children []db.ClearIssueParentsRow, childIDs, dependents, dependencyNeighbors []uuid.UUID, err error) {
	for _, hook := range []IssueDeletedHook{s.deleteActivities, s.deleteComments, s.deleteHooks.Attachments} {
		if hook != nil {
			if err := hook(ctx, tx, wsID, row.ID); err != nil {
				return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue before cancelling runs: %w", err)
			}
		}
	}
	if s.deleteHooks.Deliverables != nil {
		if err := s.deleteHooks.Deliverables(ctx, tx, wsID, row.ID); err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue deliverables: %w", err)
		}
	} else {
		if err := q.DeleteIssueDeliverableVersionsByIssue(ctx, db.DeleteIssueDeliverableVersionsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue deliverable versions: %w", err)
		}
		if err := q.DeleteIssueDeliverablesByIssue(ctx, db.DeleteIssueDeliverablesByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue deliverables: %w", err)
		}
	}
	cancelled, err = s.Runs.onIssueDeleted(ctx, tx, wsID, row.ID, rejectActiveRun)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if _, fromRun := RunPrincipalFrom(ctx); fromRun {
		if err := fenceRunWrite(ctx, q, wsID, s.now); err != nil {
			return nil, nil, nil, nil, nil, err
		}
	}
	if err := q.DeleteRunInputsByIssue(ctx, db.DeleteRunInputsByIssueParams{WorkspaceID: wsID, IssueID: pgconv.UUID(row.ID)}); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if err := q.DeleteWakeupsByIssue(ctx, db.DeleteWakeupsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue wakeups: %w", err)
	}
	if err := q.DeleteIssuePeerAsks(ctx, db.DeleteIssuePeerAsksParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue peer asks: %w", err)
	}
	if err := q.DeleteIssueSquadHandoffs(ctx, db.DeleteIssueSquadHandoffsParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if err := q.DeleteIssueLabelsByIssue(ctx, db.DeleteIssueLabelsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue labels: %w", err)
	}
	if err := q.DeleteIssueReviews(ctx, db.DeleteIssueReviewsParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if err := q.DeleteIssueReviewLineComments(ctx, db.DeleteIssueReviewLineCommentsParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue review line comments: %w", err)
	}
	if err := q.DeleteIssuePullRequestsByIssue(ctx, db.DeleteIssuePullRequestsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue pull requests: %w", err)
	}
	if err := q.DeleteIssueEnvironmentsByIssue(ctx, db.DeleteIssueEnvironmentsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue environments: %w", err)
	}
	if err := q.DeleteInboxItemsByIssue(ctx, db.DeleteInboxItemsByIssueParams{WorkspaceID: wsID, IssueID: pgconv.UUID(row.ID)}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue inbox items: %w", err)
	}
	if err := q.DeleteIssueSubscribersByIssue(ctx, db.DeleteIssueSubscribersByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue subscribers: %w", err)
	}
	if err := q.DeleteIssueReadsByIssue(ctx, db.DeleteIssueReadsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue reads: %w", err)
	}
	if err := q.DeleteIssueReactionsByIssue(ctx, db.DeleteIssueReactionsByIssueParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue reactions: %w", err)
	}
	if err := q.ClearIssueDuplicatesPointingTo(ctx, db.ClearIssueDuplicatesPointingToParams{
		WorkspaceID:   wsID,
		DuplicateOfID: row.ID,
		UpdatedAt:     s.now(),
	}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clear duplicate pointers to deleted issue: %w", err)
	}
	for _, hook := range s.deleteHooks.Runs {
		if err := hook(ctx, tx, wsID, row.ID); err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("run issue delete hook: %w", err)
		}
	}
	if s.deleteHooks.Pins != nil {
		if err := s.deleteHooks.Pins(ctx, tx, wsID, row.ID); err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue pins: %w", err)
		}
	}
	detached := db.Issue{WorkspaceID: wsID, UpdatedAt: s.now()}
	parentID := pgconv.UUID(row.ID)
	children, err = q.ClearIssueParents(ctx, db.ClearIssueParentsParams{
		WorkspaceID: wsID, ParentID: parentID, UpdatedAt: detached.UpdatedAt,
	})
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clear child issue parents: %w", err)
	}
	childIDs = make([]uuid.UUID, 0, len(children))
	for _, child := range children {
		childIDs = append(childIDs, child.ID)
	}
	if err := recordIssueActivitySet(ctx, q, actor, childIDs, &db.Issue{ParentID: parentID}, detached, IssueActivityContext{}); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	links, err := q.DeleteIssueDependencyLinks(ctx, db.DeleteIssueDependencyLinksParams{WorkspaceID: wsID, ID: row.ID})
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clear deleted issue dependencies: %w", err)
	}
	for _, link := range links {
		if link.BlockerID == row.ID {
			dependents = append(dependents, link.IssueID)
			dependencyNeighbors = append(dependencyNeighbors, link.IssueID)
			if err := s.Runs.recordDependencyActivity(ctx, q, actor, wsID, link.IssueID, "dependency_removed", row.ID); err != nil {
				return nil, nil, nil, nil, nil, err
			}
		} else {
			dependencyNeighbors = append(dependencyNeighbors, link.BlockerID)
		}
	}
	if err := q.DeleteIssueSummons(ctx, db.DeleteIssueSummonsParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue summons: %w", err)
	}
	if err := q.DeleteIssueCollab(ctx, db.DeleteIssueCollabParams{WorkspaceID: wsID, IssueID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("clean up issue collaboration state: %w", err)
	}
	if err := q.DeleteIssue(ctx, db.DeleteIssueParams{WorkspaceID: wsID, ID: row.ID}); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("delete issue: %w", err)
	}
	return cancelled, children, childIDs, dependents, dependencyNeighbors, nil
}

func (s *IssueService) publishIssueDeletedEffects(
	ctx context.Context,
	wsID uuid.UUID,
	actor Actor,
	deletedID uuid.UUID,
	projectID *uuid.UUID,
	dependents, dependencyNeighbors []uuid.UUID,
	cancelled []db.Run,
	children []db.ClearIssueParentsRow,
	childIDs []uuid.UUID,
) {
	s.publishProjectEvent(wsID, actor, projectID, EventIssueDeleted, deletedID)
	s.publishDependencyIssues(ctx, s.pool, s.queries, wsID, actor, dependencyNeighbors)
	for _, id := range dependents {
		s.publish(wsID, actor, EventActivityCreated, id)
	}
	if len(dependents) > 0 {
		s.Runs.checkHeldIssues(ctx, wsID, actor, dependents)
	}
	for _, run := range cancelled {
		s.Runs.publishCancelledInProject(actor, run, projectID)
	}
	if s.publisher != nil && len(children) > 0 {
		updates := s.readIssueEventSnapshots(ctx, s.pool, s.queries, wsID, childIDs)
		var positions map[string]struct{}
		if updates == nil {
			positions = make(map[string]struct{})
			for _, child := range children {
				positions[child.StatusKey] = struct{}{}
			}
		}
		s.publishBulkIssues(wsID, actor, positions, updates)
	}
}

func issueWorkspace(ctx context.Context, q *db.Queries, wsID uuid.UUID) (db.Workspace, error) {
	workspace, err := q.GetWorkspaceByID(ctx, wsID)
	if err != nil {
		return db.Workspace{}, issueLookupError("load issue workspace", err)
	}
	return workspace, nil
}

func lockIssueWorkspace(ctx context.Context, q *db.Queries, wsID uuid.UUID) error {
	if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
		return issueLookupError("lock issue workspace", err)
	}
	return nil
}

func lockIssueWorkspaceShare(ctx context.Context, q *db.Queries, wsID uuid.UUID) error {
	if _, err := q.LockActiveWorkspaceForShare(ctx, wsID); err != nil {
		return issueLookupError("lock issue workspace", err)
	}
	return nil
}

func issueLookupError(action string, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIssueNotFound
	}
	return fmt.Errorf("%s: %w", action, err)
}

func IssuePositionAtTop(ctx context.Context, q *db.Queries, wsID uuid.UUID, statusKey string) (float64, error) {
	p, err := q.IssuePositionAtTop(ctx, db.IssuePositionAtTopParams{WorkspaceID: wsID, StatusKey: statusKey})
	if err != nil {
		return 0, fmt.Errorf("find top issue position: %w", err)
	}
	return p, nil
}

func readIssueDetailWithAttachments(ctx context.Context, q *db.Queries, prefix string, row db.Issue) (Issue, error) {
	issue, err := readIssueDetails(ctx, q, prefix, row)
	if err != nil {
		return Issue{}, err
	}
	issue.Attachments, err = listIssueAttachments(ctx, q, row, true)
	if err != nil {
		return Issue{}, err
	}
	issues := []Issue{issue}
	if err := attachIssueLabels(ctx, q, row.WorkspaceID, issues); err != nil {
		return Issue{}, err
	}
	reactionsByIssue, err := listIssueReactionSummaries(ctx, q, row.WorkspaceID, []uuid.UUID{row.ID})
	if err != nil {
		return Issue{}, err
	}
	issues[0].Reactions = reactionsByIssue[row.ID]
	if issues[0].Reactions == nil {
		issues[0].Reactions = []IssueReactionSummary{}
	}
	if err := attachIssueReverseDuplicates(ctx, q, row.WorkspaceID, prefix, issues); err != nil {
		return Issue{}, err
	}
	if issues[0].DoneCheckStatuses, err = IssueDoneCheckStatuses(ctx, q, row); err != nil {
		return Issue{}, err
	}
	return issues[0], nil
}

func readIssueDetails(ctx context.Context, q *db.Queries, prefix string, row db.Issue) (Issue, error) {
	counts, err := q.CountIssueChildren(ctx, db.CountIssueChildrenParams{WorkspaceID: row.WorkspaceID, ParentID: pgconv.UUID(row.ID)})
	if err != nil {
		return Issue{}, fmt.Errorf("count issue children: %w", err)
	}
	issues := []Issue{issueDetails(prefix, row, counts.Total, counts.Done)}
	if err := attachIssueDependencyCounts(ctx, q, row.WorkspaceID, issues); err != nil {
		return Issue{}, err
	}
	if err := attachIssueTriageMeta(ctx, q, row.WorkspaceID, prefix, issues); err != nil {
		return Issue{}, err
	}
	return issues[0], nil
}

func issueDetails(prefix string, row db.Issue, total, done int64) Issue {
	return Issue{
		Issue: row, Identifier: FormatIssueIdentifier(prefix, row.Number),
		SubIssueCount: total, SubIssueDoneCount: done,
		DuplicateOfID: pgconv.PtrUUID(row.DuplicateOfID),
		SubscriberIDs: []uuid.UUID{},
	}
}

// FormatIssueIdentifier formats an issue number for display in its workspace.
func FormatIssueIdentifier(prefix string, number int32) string {
	return prefix + "-" + strconv.FormatInt(int64(number), 10)
}

func validateIssueInput(in *IssueInput) error {
	if in.AcceptanceCriteria != nil && (utf8.RuneCountInString(*in.AcceptanceCriteria) > 8000 || strings.ContainsRune(*in.AcceptanceCriteria, 0)) {
		return ErrValidation{Field: "acceptance_criteria", Message: "acceptance criteria must be at most 8000 characters without nulls"}
	}
	if in.Title != nil {
		title, err := validateName(strings.ReplaceAll(*in.Title, "\x00", ""), "title", 200)
		if err != nil {
			return err
		}
		in.Title = &title
	}
	if in.Description != nil {
		desc := strings.ReplaceAll(*in.Description, "\x00", "")
		if utf8.RuneCountInString(desc) > 100_000 {
			return ErrValidation{Field: "description", Message: "description must be at most 100000 characters"}
		}
		desc = NeutralDocMentions(desc)
		in.Description = &desc
	}
	if in.Priority != nil && !ValidPriority(*in.Priority) {
		return InvalidEnumError("priority", *in.Priority, AllowedIssuePriorities...)
	}
	if in.Position != nil && (math.IsNaN(*in.Position) || math.IsInf(*in.Position, 0)) {
		return ErrValidation{Field: "position", Message: "position must be finite"}
	}
	if in.SetLabels {
		ids, err := normalizeIssueLabelIDs(in.LabelIDs)
		if err != nil {
			return err
		}
		in.LabelIDs = ids
	}
	if in.Assignee != nil {
		in.SetAssignee = true
		if !ValidAssigneeActorType(in.Assignee.Type) {
			return ErrValidation{Field: "assignee", Message: "assignee type must be member, agent or squad"}
		}
	}
	return nil
}

func validateIssueDates(start, due pgtype.Date) error {
	if start.Valid && due.Valid && due.Time.Before(start.Time) {
		return ErrValidation{Field: "due_date", Message: "due date must be on or after start date"}
	}
	return nil
}

func applyIssueInput(row *db.Issue, in IssueInput) {
	if in.AcceptanceCriteria != nil {
		row.AcceptanceCriteria = *in.AcceptanceCriteria
	}
	if in.Title != nil {
		row.Title = *in.Title
	}
	if in.Description != nil {
		row.Description = *in.Description
	}
	if in.Priority != nil {
		row.Priority = *in.Priority
	}
	if in.StatusKey != nil {
		row.StatusKey = *in.StatusKey
	}
	if in.ProjectID != nil {
		row.ProjectID = *in.ProjectID
	}
	if in.StartDate != nil {
		row.StartDate = *in.StartDate
	}
	if in.DueDate != nil {
		row.DueDate = *in.DueDate
	}
	if in.Position != nil {
		row.Position = *in.Position
	}
	if in.SetAssignee {
		setIssueAssignee(row, in.Assignee)
	}
}

func runIssueUpdateFieldForbidden(principal RunPrincipal, in IssueInput) error {
	allowed := []string{"title", "description", "description_attachment_ids", "revision", "title_revision", "description_revision"}
	if principal.IsSquadLeader && !principal.IsGuest {
		allowed = append(allowed, "assignee")
	}
	switch {
	case in.StatusKey != nil:
		return RunForbidden(fmt.Sprintf("run token cannot set field \"status_key\" on issue update; allowed fields: %s (use \"baton issue status <issue> <status>\" to change status)", strings.Join(allowed, ", ")))
	case in.Priority != nil:
		return runFieldForbidden("priority", allowed...)
	case in.SetAssignee:
		return runFieldForbidden("assignee", allowed...)
	case in.ProjectID != nil:
		return runFieldForbidden("project_id", allowed...)
	case in.ParentID != nil:
		return runFieldForbidden("parent_id", allowed...)
	case in.SetLabels || len(in.AddLabelIDs) > 0 || len(in.RemoveLabelIDs) > 0:
		return runFieldForbidden("label_ids", allowed...)
	case in.AcceptanceCriteria != nil:
		return runFieldForbidden("acceptance_criteria", allowed...)
	case in.OwnerID != nil:
		return runFieldForbidden("owner_id", allowed...)
	case in.StartDate != nil:
		return runFieldForbidden("start_date", allowed...)
	case in.DueDate != nil:
		return runFieldForbidden("due_date", allowed...)
	case in.IssueTypeKey != nil:
		return runFieldForbidden("issue_type_key", allowed...)
	case in.CustomFields != nil:
		return runFieldForbidden("custom_fields", allowed...)
	case in.Position != nil:
		return runFieldForbidden("position", allowed...)
	case in.ReviewDelivery.Summary != "":
		return runFieldForbidden("review_summary", allowed...)
	case in.ReviewDelivery.CommentID != nil:
		return runFieldForbidden("review_comment_id", allowed...)
	default:
		return RunForbidden(fmt.Sprintf("run token must specify at least one allowed field to update; allowed fields: %s", strings.Join(allowed, ", ")))
	}
}
