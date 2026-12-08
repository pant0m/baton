package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

const maxBundleSubtasks = 20

type BundleSubtaskInput struct {
	Title            string `json:"title"`
	Description      string `json:"description"`
	DependsOnIndices []int  `json:"depends_on_indices"`
}

type PublishIssueBundleInput struct {
	SourceMessageID    uuid.UUID            `json:"source_message_id"`
	Title              string               `json:"title"`
	Description        string               `json:"description"`
	AcceptanceCriteria string               `json:"acceptance_criteria"`
	ProjectID          *uuid.UUID           `json:"project_id"`
	Priority           string               `json:"priority"`
	AssigneeType       string               `json:"assignee_type"`
	AssigneeID         *uuid.UUID           `json:"assignee_id"`
	Subtasks           []BundleSubtaskInput `json:"subtasks"`
	IssueTypeKey       *string              `json:"issue_type_key,omitempty"`
	CustomFields       map[string]*string   `json:"custom_fields,omitempty"`
}

type PublishIssueBundleResult struct {
	Parent              Issue   `json:"parent"`
	Subtasks            []Issue `json:"subtasks"`
	DependenciesCreated int     `json:"dependencies_created"`
}

func validateSubtaskDAG(subtasks []BundleSubtaskInput) ([][]int, error) {
	n := len(subtasks)
	if n > maxBundleSubtasks {
		return nil, ErrValidation{Field: "subtasks", Message: "at most 20 subtasks are allowed"}
	}
	edges := make([][]int, n)
	for i := range subtasks {
		seen := make(map[int]struct{}, len(subtasks[i].DependsOnIndices))
		for _, depIdx := range subtasks[i].DependsOnIndices {
			if depIdx < 0 || depIdx >= n {
				return nil, ErrValidation{Field: "subtasks", Message: "depends_on_indices contains an out-of-range subtask index"}
			}
			if depIdx == i {
				return nil, ErrValidation{Field: "subtasks", Message: "a subtask cannot depend on itself"}
			}
			if _, dup := seen[depIdx]; !dup {
				seen[depIdx] = struct{}{}
				edges[i] = append(edges[i], depIdx)
			}
		}
		slices.Sort(edges[i])
	}
	// Verify acyclicity with 3-color DFS (0=unvisited, 1=visiting, 2=visited).
	color := make([]uint8, n)
	var visit func(int) bool
	visit = func(u int) bool {
		color[u] = 1
		for _, v := range edges[u] {
			if color[v] == 1 {
				return false
			}
			if color[v] == 0 && !visit(v) {
				return false
			}
		}
		color[u] = 2
		return true
	}
	for i := 0; i < n; i++ {
		if color[i] == 0 && !visit(i) {
			return nil, ErrValidation{Field: "subtasks", Message: "subtask dependencies must form a strict DAG without cycles"}
		}
	}
	return edges, nil
}

func (s *IssueService) PublishIssueBundle(ctx context.Context, wsID, userID, chatID uuid.UUID, in PublishIssueBundleInput) (PublishIssueBundleResult, error) {
	if _, fromRun := RunPrincipalFrom(ctx); fromRun {
		return PublishIssueBundleResult{}, ErrRunForbidden
	}
	if in.SourceMessageID == uuid.Nil {
		return PublishIssueBundleResult{}, ErrValidation{Field: "source_message_id", Message: "source_message_id is required"}
	}
	title, err := validateName(strings.ReplaceAll(in.Title, "\x00", ""), "title", 200)
	if err != nil {
		return PublishIssueBundleResult{}, err
	}
	desc := strings.ReplaceAll(in.Description, "\x00", "")
	if len([]rune(desc)) > 100_000 {
		return PublishIssueBundleResult{}, ErrValidation{Field: "description", Message: "description must be at most 100000 characters"}
	}
	ac := strings.ReplaceAll(in.AcceptanceCriteria, "\x00", "")
	if len([]rune(ac)) > 8000 {
		return PublishIssueBundleResult{}, ErrValidation{Field: "acceptance_criteria", Message: "acceptance criteria must be at most 8000 characters"}
	}
	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = PriorityNone
	}
	if !ValidPriority(priority) {
		return PublishIssueBundleResult{}, InvalidEnumError("priority", priority, AllowedIssuePriorities...)
	}
	var assignee *Actor
	assigneeType := strings.TrimSpace(in.AssigneeType)
	if assigneeType != "" || in.AssigneeID != nil {
		if assigneeType == "" || in.AssigneeID == nil || *in.AssigneeID == uuid.Nil {
			return PublishIssueBundleResult{}, ErrValidation{Field: "assignee_id", Message: "assignee_type and assignee_id must be provided together"}
		}
		if !ValidAssigneeActorType(assigneeType) {
			return PublishIssueBundleResult{}, ErrValidation{Field: "assignee_type", Message: "assignee type must be member, agent or squad"}
		}
		assignee = &Actor{Type: assigneeType, ID: *in.AssigneeID}
	}
	if in.ProjectID != nil && *in.ProjectID == uuid.Nil {
		return PublishIssueBundleResult{}, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
	}

	normalizedSubtasks := make([]BundleSubtaskInput, len(in.Subtasks))
	for i, st := range in.Subtasks {
		stTitle, err := validateName(strings.ReplaceAll(st.Title, "\x00", ""), "subtasks", 200)
		if err != nil {
			return PublishIssueBundleResult{}, err
		}
		stDesc := strings.ReplaceAll(st.Description, "\x00", "")
		if len([]rune(stDesc)) > 100_000 {
			return PublishIssueBundleResult{}, ErrValidation{Field: "subtasks", Message: "subtask description must be at most 100000 characters"}
		}
		normalizedSubtasks[i] = BundleSubtaskInput{
			Title:            stTitle,
			Description:      NeutralDocMentions(stDesc),
			DependsOnIndices: st.DependsOnIndices,
		}
	}
	depEdges, err := validateSubtaskDAG(normalizedSubtasks)
	if err != nil {
		return PublishIssueBundleResult{}, err
	}

	actor := Actor{Type: ActorMember, ID: userID}
	var result PublishIssueBundleResult
	var queued []db.Run
	var receipt db.ChatMessage
	var receiptAudience *uuid.UUID
	ctx, inboxHints := WithInboxHints(ctx)

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Rank 1: workspaces (shared)
		if err := lockIssueWorkspaceShare(ctx, q, wsID); err != nil {
			return err
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		if _, err := chatMember(ctx, q, wsID, userID); err != nil {
			return err
		}
		owned, err := q.GetOwnedChatIssueReceipt(ctx, db.GetOwnedChatIssueReceiptParams{
			WorkspaceID: wsID,
			OwnerUserID: userID,
			ChatID:      chatID,
			MessageID:   in.SourceMessageID,
		})
		if err != nil {
			return chatLookupError(err)
		}
		if owned.PublishedIssueID.Valid && !owned.IssueDeleted {
			return ErrValidation{Field: "source_message_id", Message: "this chat message has already published an issue"}
		}

		// Rank 2: issue_statuses
		if err := s.lockIssueStatus(ctx, tx, wsID, "todo"); err != nil {
			return err
		}
		projectID := pgconv.UUIDPtr(in.ProjectID)
		if projectID.Valid {
			project, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID.Bytes})
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}
				}
				return fmt.Errorf("read project for issue bundle: %w", err)
			}
			if err := projectAcceptsIssuesFrom(ctx, q, project, ErrValidation{Field: "project_id", Message: "project must belong to this workspace"}); err != nil {
				return err
			}
		}
		parentRow := db.Issue{
			WorkspaceID:        wsID,
			Title:              title,
			Description:        NeutralDocMentions(desc),
			AcceptanceCriteria: ac,
			StatusKey:          "todo",
			Priority:           priority,
			CreatorType:        actor.Type,
			CreatorID:          actor.ID,
			ProjectID:          projectID,
		}
		parentFields, subtaskFields, err := s.bundleCustomFields(ctx, q, wsID, in, len(normalizedSubtasks) > 0)
		if err != nil {
			return err
		}
		if err := s.applyIssueTypeFields(ctx, q, &parentRow, IssueInput{IssueTypeKey: in.IssueTypeKey, CustomFields: parentFields}, true); err != nil {
			return err
		}
		step, hasScopedWorkflow, err := bundleIssueStep(ctx, q, parentRow)
		if err != nil {
			return err
		}

		subtaskType := db.Issue{WorkspaceID: wsID, ProjectID: projectID, StatusKey: "todo"}
		var subtaskStep Step
		var subtaskHasScopedWorkflow bool
		if len(normalizedSubtasks) > 0 {
			if err := s.applyIssueTypeFields(ctx, q, &subtaskType, IssueInput{CustomFields: subtaskFields}, true); err != nil {
				return err
			}
			subtaskStep, subtaskHasScopedWorkflow, err = bundleIssueStep(ctx, q, subtaskType)
			if err != nil {
				return err
			}
		}

		// Lock the existing chat before actors, then re-check the message receipt under
		// the chat lock so concurrent bundle publishes for the same message serialize.
		chat, err := q.LockChat(ctx, db.LockChatParams{WorkspaceID: wsID, OwnerUserID: userID, ID: chatID})
		if err != nil {
			return chatLookupError(err)
		}
		receiptAudience = chatAudience(chat)
		owned, err = q.GetOwnedChatIssueReceipt(ctx, db.GetOwnedChatIssueReceiptParams{
			WorkspaceID: wsID,
			OwnerUserID: userID,
			ChatID:      chatID,
			MessageID:   in.SourceMessageID,
		})
		if err != nil {
			return chatLookupError(err)
		}
		if owned.PublishedIssueID.Valid && !owned.IssueDeleted {
			return ErrValidation{Field: "source_message_id", Message: "this chat message has already published an issue"}
		}

		if assignee != nil {
			setIssueAssignee(&parentRow, assignee)
		}

		var candidateSquads, candidateAgents []uuid.UUID
		addCandidate := func(a *Actor) {
			if a == nil {
				return
			}
			switch a.Type {
			case ActorSquad:
				if !slices.Contains(candidateSquads, a.ID) {
					candidateSquads = append(candidateSquads, a.ID)
				}
			case ActorAgent:
				if !slices.Contains(candidateAgents, a.ID) {
					candidateAgents = append(candidateAgents, a.ID)
				}
			}
		}
		var parentCandidate *Actor
		parentFromStep := false
		if ShouldHandoff(HandoffInput{Creating: true, StatusChanged: true, HasProject: hasScopedWorkflow, SetsAssignee: assignee != nil}, step.Handler, true) {
			parentCandidate = &Actor{Type: step.Handler.Type, ID: *step.Handler.ID}
			parentFromStep = true
		} else if assignee != nil {
			parentCandidate = assignee
		}
		addCandidate(parentCandidate)

		var subtaskStepCandidate *Actor
		if len(normalizedSubtasks) > 0 && ShouldHandoff(HandoffInput{Creating: true, StatusChanged: true, HasProject: subtaskHasScopedWorkflow}, subtaskStep.Handler, true) {
			subtaskStepCandidate = &Actor{Type: subtaskStep.Handler.Type, ID: *subtaskStep.Handler.ID}
			addCandidate(subtaskStepCandidate)
		}

		// Validate member assignee if explicitly assigned to a member.
		if assignee != nil && assignee.Type == ActorMember {
			ok, err := isIssueMember(ctx, q, wsID, assignee.ID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrValidation{Field: "assignee_id", Message: "assignee must be a workspace member"}
			}
		}
		if parentFromStep && parentCandidate.Type == ActorMember {
			ok, err := isIssueMember(ctx, q, wsID, parentCandidate.ID)
			if err != nil {
				return err
			}
			if !ok {
				parentCandidate = nil
			}
		}

		if subtaskStepCandidate != nil && subtaskStepCandidate.Type == ActorMember {
			ok, err := isIssueMember(ctx, q, wsID, subtaskStepCandidate.ID)
			if err != nil {
				return err
			}
			if !ok {
				subtaskStepCandidate = nil
			}
		}

		// Rank 10: squads
		squadByID := make(map[uuid.UUID]db.Squad)
		membersBySquad := make(map[uuid.UUID][]db.SquadMember)
		if len(candidateSquads) > 0 {
			lockedSquads, err := q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: wsID, Ids: sortUUIDs(candidateSquads)})
			if err != nil {
				return fmt.Errorf("lock squads for issue bundle: %w", err)
			}
			lockedIDs := make([]uuid.UUID, 0, len(lockedSquads))
			for _, sq := range lockedSquads {
				squadByID[sq.ID] = sq
				lockedIDs = append(lockedIDs, sq.ID)
				if !slices.Contains(candidateAgents, sq.LeaderAgentID) {
					candidateAgents = append(candidateAgents, sq.LeaderAgentID)
				}
			}
			if len(lockedIDs) > 0 {
				members, err := q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: wsID, SquadIds: lockedIDs})
				if err != nil {
					return err
				}
				for _, m := range members {
					membersBySquad[m.SquadID] = append(membersBySquad[m.SquadID], m)
					if m.MemberType == ActorAgent && !slices.Contains(candidateAgents, m.MemberID) {
						candidateAgents = append(candidateAgents, m.MemberID)
					}
				}
			}
		}

		// Rank 11: agents
		agents, err := lockCollaborationAgents(ctx, q, wsID, candidateAgents, false)
		if err != nil {
			return err
		}

		// Validate explicit agent/squad assignee existence.
		if assignee != nil {
			switch assignee.Type {
			case ActorAgent:
				if err := requireAgentAccess(ctx, q, agents[assignee.ID], agentRequester(ctx, actor), ErrValidation{Field: "assignee_id", Message: "assignee agent must be active in this workspace"}); err != nil {
					return err
				}
			case ActorSquad:
				sq, ok := squadByID[assignee.ID]
				if !ok || agents[sq.LeaderAgentID].ID == uuid.Nil {
					return ErrValidation{Field: "assignee_id", Message: "assignee squad must be active in this workspace"}
				}
			}
		}

		now := s.now()
		// Create parent issue.
		parentNum, err := q.NextIssueNumber(ctx, wsID)
		if err != nil {
			return issueLookupError("allocate parent issue number", err)
		}
		parentPos, err := IssuePositionAtTop(ctx, q, wsID, "todo")
		if err != nil {
			return err
		}
		var parentHandoff *Actor
		if parentFromStep && isBundleCandidateActive(parentCandidate, squadByID, agents) {
			setIssueAssignee(&parentRow, parentCandidate)
			parentHandoff = parentCandidate
		}
		parentCreated, err := q.CreateIssue(ctx, db.CreateIssueParams{
			WorkspaceID:        wsID,
			Number:             parentNum,
			Title:              parentRow.Title,
			Description:        parentRow.Description,
			AcceptanceCriteria: parentRow.AcceptanceCriteria,
			IssueTypeKey:       parentRow.IssueTypeKey, CustomFields: parentRow.CustomFields,
			StatusKey:    parentRow.StatusKey,
			Priority:     parentRow.Priority,
			AssigneeType: parentRow.AssigneeType,
			AssigneeID:   parentRow.AssigneeID,
			CreatorType:  actor.Type,
			CreatorID:    actor.ID,
			ProjectID:    parentRow.ProjectID,
			Position:     parentPos,
			CreatedAt:    now,
		})
		if err != nil {
			return fmt.Errorf("create bundle parent issue: %w", err)
		}
		if err := RecordIssueActivities(ctx, q, actor, nil, parentCreated, IssueActivityContext{Handoff: parentHandoff}); err != nil {
			return err
		}
		if err := autoSubscribeIssueCreate(ctx, q, parentCreated, now); err != nil {
			return err
		}

		// Create subtasks under parent.
		subtaskRows := make([]db.Issue, 0, len(normalizedSubtasks))
		var subtaskHandoff *Actor
		if subtaskStepCandidate != nil && isBundleCandidateActive(subtaskStepCandidate, squadByID, agents) {
			subtaskHandoff = subtaskStepCandidate
		}
		for _, st := range normalizedSubtasks {
			subNum, err := q.NextIssueNumber(ctx, wsID)
			if err != nil {
				return issueLookupError("allocate subtask issue number", err)
			}
			subPos, err := IssuePositionAtTop(ctx, q, wsID, "todo")
			if err != nil {
				return err
			}
			subRow := db.Issue{
				WorkspaceID: wsID,
				Title:       st.Title,
				Description: st.Description,
				StatusKey:   "todo",
				Priority:    priority,
				CreatorType: actor.Type,
				CreatorID:   actor.ID,
				ProjectID:   projectID,
				ParentID:    pgconv.UUID(parentCreated.ID),
			}
			if subtaskHandoff != nil {
				setIssueAssignee(&subRow, subtaskHandoff)
			}
			subCreated, err := q.CreateIssue(ctx, db.CreateIssueParams{
				WorkspaceID:  wsID,
				Number:       subNum,
				Title:        subRow.Title,
				Description:  subRow.Description,
				IssueTypeKey: subtaskType.IssueTypeKey, CustomFields: subtaskType.CustomFields,
				StatusKey:    subRow.StatusKey,
				Priority:     subRow.Priority,
				AssigneeType: subRow.AssigneeType,
				AssigneeID:   subRow.AssigneeID,
				CreatorType:  actor.Type,
				CreatorID:    actor.ID,
				ProjectID:    subRow.ProjectID,
				ParentID:     subRow.ParentID,
				Position:     subPos,
				CreatedAt:    now,
			})
			if err != nil {
				return fmt.Errorf("create bundle subtask issue: %w", err)
			}
			if err := RecordIssueActivities(ctx, q, actor, nil, subCreated, IssueActivityContext{Handoff: subtaskHandoff}); err != nil {
				return err
			}
			if err := autoSubscribeIssueCreate(ctx, q, subCreated, now); err != nil {
				return err
			}
			subtaskRows = append(subtaskRows, subCreated)
		}

		// Create subtask dependencies.
		depsCreated := 0
		for i, blockers := range depEdges {
			for _, depIdx := range blockers {
				if err := s.insertIssueDependency(ctx, q, actor, wsID, subtaskRows[i].ID, subtaskRows[depIdx].ID); err != nil {
					return err
				}
				depsCreated++
			}
		}

		// Persist runs for parent (and subtasks if workflow step auto-assigns an agent/squad).
		parentRuns, err := enqueueBundleIssueRuns(ctx, q, actor, &parentCreated, step, parentFromStep, squadByID, membersBySquad, agents)
		if err != nil {
			return err
		}
		queued = append(queued, parentRuns...)

		for i := range subtaskRows {
			subRuns, err := enqueueBundleIssueRuns(ctx, q, actor, &subtaskRows[i], subtaskStep, true, squadByID, membersBySquad, agents)
			if err != nil {
				return err
			}
			queued = append(queued, subRuns...)
		}

		// Record chat issue receipt on source_message_id.
		receipt, err = q.SetChatIssueReceipt(ctx, db.SetChatIssueReceiptParams{
			WorkspaceID:     wsID,
			ChatID:          chatID,
			ID:              in.SourceMessageID,
			IssueID:         pgconv.UUID(parentCreated.ID),
			PreviousIssueID: owned.PublishedIssueID,
			UpdatedAt:       now,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrChatNotFound
		}
		if err != nil {
			return fmt.Errorf("write chat issue bundle receipt: %w", err)
		}

		// Build response models.
		allIssues := make([]Issue, 0, 1+len(subtaskRows))
		allIssues = append(allIssues, issueDetails(workspace.IssuePrefix, parentCreated, int64(len(subtaskRows)), 0))
		for _, sub := range subtaskRows {
			allIssues = append(allIssues, issueDetails(workspace.IssuePrefix, sub, 0, 0))
		}
		if err := attachIssueLabels(ctx, q, wsID, allIssues); err != nil {
			return err
		}
		if err := attachIssueDependencyCounts(ctx, q, wsID, allIssues); err != nil {
			return err
		}
		if err := attachIssueTriageMeta(WithMemberActor(ctx, userID), q, wsID, workspace.IssuePrefix, allIssues); err != nil {
			return err
		}
		for i := range allIssues {
			allIssues[i].Attachments = []db.Attachment{}
		}
		result = PublishIssueBundleResult{
			Parent:              allIssues[0],
			Subtasks:            allIssues[1:],
			DependenciesCreated: depsCreated,
		}
		return nil
	})
	if err != nil {
		return PublishIssueBundleResult{}, err
	}

	// Publish public issue events with ZERO chat provenance.
	s.publish(wsID, actor, EventIssueCreated, result.Parent)
	s.publish(wsID, actor, EventActivityCreated, result.Parent.ID)
	s.publishInboxHints(actor, inboxHints)
	for _, sub := range result.Subtasks {
		s.publish(wsID, actor, EventIssueCreated, sub)
		s.publish(wsID, actor, EventActivityCreated, sub.ID)
	}
	for _, r := range queued {
		s.Runs.publishQueued(actor, r)
	}
	// Private chat receipt event is scoped strictly to the chat audience (owner only for private chats).
	s.publishScoped(wsID, actor, receiptAudience, EventChatMessageChanged, receipt)

	return result, nil
}

func (s *IssueService) bundleCustomFields(ctx context.Context, q *db.Queries, wsID uuid.UUID, in PublishIssueBundleInput, hasSubtasks bool) (parent, subtask map[string]string, err error) {
	if len(in.CustomFields) == 0 {
		return nil, nil, nil
	}
	parent = make(map[string]string, len(in.CustomFields))
	for key, value := range in.CustomFields {
		parent[key] = ""
		if value != nil {
			parent[key] = *value
		}
	}
	if !hasSubtasks {
		return parent, nil, nil
	}
	if in.IssueTypeKey == nil || *in.IssueTypeKey == DefaultIssueTypeKey {
		return parent, parent, nil
	}
	if err := seedIssueTypes(ctx, q, wsID, s.now()); err != nil {
		return nil, nil, err
	}
	getFields := func(key string) ([]IssueTypeField, error) {
		row, err := q.GetIssueTypeByKey(ctx, db.GetIssueTypeByKeyParams{WorkspaceID: wsID, Key: key})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, invalidWorkspaceIssueTypeError(ctx, q, wsID, "issue_type_key", key)
		}
		if err != nil {
			return nil, fmt.Errorf("read bundle issue type: %w", err)
		}
		var fields []IssueTypeField
		err = json.Unmarshal(row.Fields, &fields)
		return fields, err
	}
	parentFields, err := getFields(*in.IssueTypeKey)
	if err != nil {
		return nil, nil, err
	}
	taskFields, err := getFields(DefaultIssueTypeKey)
	if err != nil {
		return nil, nil, err
	}
	subtask = make(map[string]string)
	for _, field := range taskFields {
		if value, ok := parent[field.Key]; ok {
			subtask[field.Key] = value
			if !slices.ContainsFunc(parentFields, func(f IssueTypeField) bool { return f.Key == field.Key }) {
				delete(parent, field.Key)
			}
		}
	}
	return parent, subtask, nil
}

func bundleIssueStep(ctx context.Context, q *db.Queries, row db.Issue) (Step, bool, error) {
	steps, err := ApplicableIssueSteps(ctx, q, row.WorkspaceID, row.ProjectID, row.IssueTypeKey)
	if err != nil {
		return Step{}, false, err
	}
	step, ok := findIssueStep(steps, row.StatusKey)
	if !ok {
		return Step{}, false, statusNotInWorkflowError(row.StatusKey, steps)
	}
	if step.RequiresReview {
		return Step{}, false, ErrReviewRequired
	}
	if err := checkReviewPosition(steps, step, uuid.Nil, nil); err != nil {
		return Step{}, false, err
	}
	scoped, err := issueHasScopedWorkflow(ctx, q, row)
	return step, scoped, err
}

func isBundleCandidateActive(candidate *Actor, squads map[uuid.UUID]db.Squad, agents map[uuid.UUID]db.Agent) bool {
	if candidate == nil {
		return false
	}
	switch candidate.Type {
	case ActorMember:
		return true
	case ActorAgent:
		return agents[candidate.ID].ID != uuid.Nil
	case ActorSquad:
		sq, ok := squads[candidate.ID]
		return ok && agents[sq.LeaderAgentID].ID != uuid.Nil
	default:
		return false
	}
}

func enqueueBundleIssueRuns(
	ctx context.Context,
	q *db.Queries,
	actor Actor,
	issue *db.Issue,
	step Step,
	fromStep bool,
	squadByID map[uuid.UUID]db.Squad,
	membersBySquad map[uuid.UUID][]db.SquadMember,
	agents map[uuid.UUID]db.Agent,
) ([]db.Run, error) {
	if !issue.AssigneeType.Valid || !issue.AssigneeID.Valid {
		return nil, nil
	}
	if issue.AssigneeType.String != ActorAgent && issue.AssigneeType.String != ActorSquad {
		return nil, nil
	}
	var trigger issueRunTrigger
	triggerKind := "assign"
	if fromStep {
		triggerKind = "workflow"
	}
	base := db.EnqueueRunParams{
		WorkspaceID:     issue.WorkspaceID,
		IssueID:         pgconv.UUID(issue.ID),
		TriggerKind:     triggerKind,
		TriggeredByType: actor.Type,
		TriggeredByID:   actor.ID,
		Attempt:         1,
		RunMode:         "rpc",
		TriggerContext:  []byte("{}"),
	}
	if fromStep {
		if err := setIssueWorkflowRunContext(ctx, q, *issue, step, &base); err != nil {
			return nil, err
		}
	}
	switch issue.AssigneeType.String {
	case ActorAgent:
		agent := agents[issue.AssigneeID.Bytes]
		if agent.ID == uuid.Nil {
			return nil, nil
		}
		p := base
		p.AgentID = agent.ID
		p.RuntimeID = agent.RuntimeID
		trigger.enqueues = append(trigger.enqueues, p)
	case ActorSquad:
		sq, ok := squadByID[issue.AssigneeID.Bytes]
		if !ok {
			return nil, nil
		}
		leader := agents[sq.LeaderAgentID]
		if leader.ID == uuid.Nil {
			return nil, nil
		}
		base.SquadID = pgconv.UUID(sq.ID)
		switch sq.Mode {
		case "parallel_review":
			reviewers := activeSquadNonLeaderAgents(sq, membersBySquad[sq.ID], agents)
			if len(reviewers) > 0 {
				for _, revID := range reviewers {
					p := base
					p.AgentID = revID
					p.RuntimeID = agents[revID].RuntimeID
					p.TriggerKind = "squad_parallel"
					idx := len(trigger.enqueues)
					trigger.enqueues = append(trigger.enqueues, p)
					trigger.handoffs = append(trigger.handoffs, pendingSquadHandoff{
						squadID:      sq.ID,
						fromAgentID:  sq.LeaderAgentID,
						toAgentID:    revID,
						outcome:      "parallel_fanout",
						linkEnqueued: true,
						enqueueIndex: idx,
					})
				}
			} else {
				p := base
				p.AgentID = leader.ID
				p.RuntimeID = leader.RuntimeID
				trigger.enqueues = append(trigger.enqueues, p)
			}
		case "maker_checker":
			nonLeaders := activeSquadNonLeaderAgents(sq, membersBySquad[sq.ID], agents)
			if len(nonLeaders) > 0 {
				makerID := nonLeaders[0]
				p := base
				p.AgentID = makerID
				p.RuntimeID = agents[makerID].RuntimeID
				p.TriggerKind = "squad_dispatch"
				trigger.enqueues = append(trigger.enqueues, p)
			} else {
				p := base
				p.AgentID = leader.ID
				p.RuntimeID = leader.RuntimeID
				trigger.enqueues = append(trigger.enqueues, p)
			}
		default:
			p := base
			p.AgentID = leader.ID
			p.RuntimeID = leader.RuntimeID
			trigger.enqueues = append(trigger.enqueues, p)
		}
	}
	return trigger.persist(ctx, q, issue)
}
