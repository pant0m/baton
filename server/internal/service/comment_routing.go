package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

type commentTarget struct {
	agent         uuid.UUID
	squad         pgtype.UUID
	role, trigger string
	guest         bool
	aliases       []uuid.UUID
	direct        bool
	outcomes      []commentHandoff
}

type commentHandoff struct {
	squad   uuid.UUID
	outcome string
}

func (t commentTarget) canSteer(run db.Run, hasAttachments bool) bool {
	return run.Status == "running" && run.Steerable && !hasAttachments && run.SquadID == t.squad && run.IsGuest == t.guest
}

type routedRunInput struct {
	run db.Run
	row db.RunInput
}

type commentRoutingEffects struct {
	cancelled, queued []db.Run
	inputs            []routedRunInput
	assignedIssue     *Issue
	wakeups           []uuid.UUID
	wakeupComments    []Comment
}

type commentRoutingContext struct {
	issue    db.Issue
	comment  Comment
	actor    Actor
	source   db.Run
	squads   map[uuid.UUID]db.Squad
	agents   map[uuid.UUID]db.Agent
	members  []db.SquadMember
	thread   []db.RunInput
	reply    db.Comment
	archived map[Actor]string
}

type commentRoutingPlan struct {
	targets     []commentTarget
	skipped     []Actor
	suppression string
}

func sortUUIDs(ids []uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func (s *CommentService) routeComment(ctx context.Context, q *db.Queries, issue db.Issue, parent db.Comment, source db.Run, actor Actor, in CreateCommentInput, steerAgentID *uuid.UUID, out *CreateCommentResult, now time.Time) (commentRoutingEffects, error) {
	var effects commentRoutingEffects
	out.TriggeredRuns, out.RunInputs = []db.Run{}, []db.RunInput{}
	r := commentRoutingContext{issue: issue, comment: out.Comment, actor: actor, source: source}
	ws := issue.WorkspaceID
	principal, fromRun := RunPrincipalFrom(ctx)

	if err := r.loadRecipients(ctx, q, parent, true); err != nil {
		return effects, err
	}
	if err := r.maybeAutoAssignIssue(ctx, q, now, &effects); err != nil {
		return effects, err
	}
	plan, err := r.resolve(ctx, q, in.BusyActions, now, false)
	if err != nil {
		return effects, err
	}
	targets := plan.targets
	actions := in.BusyActions
	if steerAgentID != nil {
		if !slices.ContainsFunc(targets, func(target commentTarget) bool { return target.agent == *steerAgentID }) {
			return effects, ErrValidation{Field: "steer_agent_id", Message: "the comment must address this agent"}
		}
		actions = map[uuid.UUID]BusyRunAction{*steerAgentID: {Action: "queue"}}
	}
	candidates, err := r.unfinishedRuns(ctx, q, targets)
	if err != nil {
		return effects, err
	}
	runIDs := make([]uuid.UUID, 0, len(candidates)+1)
	for _, run := range candidates {
		runIDs = append(runIDs, run.ID)
	}
	if fromRun {
		runIDs = append(runIDs, principal.RunID)
	}
	locked, err := q.LockRunsByID(ctx, db.LockRunsByIDParams{WorkspaceID: ws, Ids: runIDs})
	if err != nil {
		return effects, err
	}
	if fromRun {
		var source db.Run
		for _, run := range locked {
			if run.ID == principal.RunID {
				source = run
				break
			}
		}
		if err := fenceLockedRunWrite(ctx, q, source, s.now); err != nil {
			return effects, err
		}
	}
	active := map[uuid.UUID]db.Run{}
	queued := map[uuid.UUID][]db.Run{}
	for _, run := range locked {
		if run.IssueID.Bytes != issue.ID {
			continue
		}
		if activeRun(run.Status) {
			active[run.AgentID] = run
		}
		if run.Status == "queued" {
			queued[run.AgentID] = append(queued[run.AgentID], run)
		}
	}
	busy := make([]BusyRecipient, 0, len(active))
	for _, target := range targets {
		if run := active[target.agent]; run.ID != uuid.Nil {
			rec, err := busyRecipient(ctx, q, r.agents[target.agent], run)
			if err != nil {
				return effects, err
			}
			rec.Steerable = target.canSteer(run, len(in.AttachmentIDs) > 0)
			if rec.Steerable && steerAgentID != nil && target.agent == *steerAgentID {
				actions[target.agent] = BusyRunAction{Action: "steer"}
			}
			busy = append(busy, rec)
		}
	}
	var requiresAction, stale, unsteerable bool
	for _, target := range targets {
		run := active[target.agent]
		action := actions[target.agent]
		switch action.Action {
		case "steer", "restart":
			if action.TargetRunID != nil && (run.ID == uuid.Nil || run.ID != *action.TargetRunID) {
				stale = true
			}
			if action.Action == "steer" && !target.canSteer(run, len(in.AttachmentIDs) > 0) {
				unsteerable = true
			}
		case "":
			if run.ID != uuid.Nil && actor.Type == ActorMember {
				requiresAction = true
			}
		}
	}
	switch {
	case stale:
		return effects, &BusyRunError{ErrBusyRunStateChanged, busy}
	case requiresAction:
		return effects, &BusyRunError{ErrBusyRunsRequireAction, busy}
	case unsteerable:
		return effects, &BusyRunError{ErrRunNotSteerable, busy}
	}
	// Acquire every pending input lock needed for restarts in one ascending pass.
	var oldInputIDs []uuid.UUID
	for _, target := range targets {
		run := active[target.agent]
		if actions[target.agent].Action != "restart" || run.ID == uuid.Nil {
			continue
		}
		pending, err := q.ListPendingRunSteers(ctx, db.ListPendingRunSteersParams{WorkspaceID: ws, RunID: run.ID})
		if err != nil {
			return effects, err
		}
		for _, input := range pending {
			oldInputIDs = append(oldInputIDs, input.ID)
		}
	}
	if len(oldInputIDs) > 0 {
		if _, err := q.LockRunInputs(ctx, db.LockRunInputsParams{WorkspaceID: ws, Ids: oldInputIDs}); err != nil {
			return effects, err
		}
	}
	for _, target := range targets {
		action := actions[target.agent].Action
		if action == "ignore" {
			continue
		}
		run := active[target.agent]
		kind := "initial_comment"
		if action == "steer" {
			kind = "steer_comment"
		} else {
			var err error
			run, kind, err = r.queueComment(ctx, q, target, action, run, queued[target.agent], now, &effects)
			if err != nil {
				return effects, err
			}
		}
		inputTime := now
		existing, err := q.ListRunInputs(ctx, db.ListRunInputsParams{WorkspaceID: ws, RunID: run.ID})
		if err != nil {
			return effects, err
		}
		if len(existing) > 0 && !inputTime.Truncate(time.Microsecond).After(existing[len(existing)-1].CreatedAt) {
			inputTime = existing[len(existing)-1].CreatedAt.Add(time.Microsecond)
		}
		input, err := q.InsertRunInput(ctx, db.InsertRunInputParams{
			WorkspaceID: ws, RunID: run.ID, Kind: kind, SourceCommentID: pgconv.UUID(r.comment.ID), SourceRunID: r.sourceID(),
			RootID: pgconv.UUID(commentRootID(r.comment.Comment)), SquadID: target.squad, SquadRole: target.role, IsGuest: target.guest,
			AuthorType: actor.Type, AuthorID: actor.ID, Body: r.comment.Body, Status: "pending", CreatedAt: inputTime,
		})
		if err != nil {
			return effects, err
		}
		for _, handoff := range target.outcomes {
			if err := r.recordHandoff(ctx, q, handoff.squad, target.agent, run.ID, handoff.outcome, now); err != nil {
				return effects, err
			}
		}
		out.TriggeredRuns = append(out.TriggeredRuns, run)
		out.RunInputs = append(out.RunInputs, input)
		effects.inputs = append(effects.inputs, routedRunInput{run, input})
	}
	if !r.comment.IsNote && actor.Type == ActorAgent {
		for _, id := range sortUUIDs(slices.Collect(maps.Keys(r.squads))) {
			squad := r.squads[id]
			if squad.LeaderAgentID == actor.ID && (issue.AssigneeType.String == ActorSquad && issue.AssigneeID.Bytes == id || r.source.SquadID.Bytes == id || r.threadHasSquad(id)) {
				if err := r.recordHandoff(ctx, q, id, actor.ID, uuid.Nil, "leader_intervention", now); err != nil {
					return effects, err
				}
			}
		}
	}
	err = mergeCommentWakeups(ctx, q, out, &effects, now)
	return effects, err
}

func (r commentRoutingContext) unfinishedRuns(ctx context.Context, q *db.Queries, targets []commentTarget) ([]db.Run, error) {
	ids := make([]uuid.UUID, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.agent)
	}
	return q.ListUnfinishedIssueRunsByAgentIDs(ctx, db.ListUnfinishedIssueRunsByAgentIDsParams{
		WorkspaceID: r.issue.WorkspaceID, IssueID: pgconv.UUID(r.issue.ID), AgentIds: ids,
	})
}

func (r *commentRoutingContext) loadRecipients(ctx context.Context, q *db.Queries, parent db.Comment, lock bool) error {
	ws := r.issue.WorkspaceID
	var squads, agents []uuid.UUID
	for _, m := range r.comment.Mentions {
		switch m.Type {
		case ActorAgent:
			agents = append(agents, m.ID)
		case ActorSquad:
			squads = append(squads, m.ID)
		}
	}
	if r.source.SquadID.Valid {
		squads = append(squads, r.source.SquadID.Bytes)
	}
	if r.issue.AssigneeID.Valid {
		switch r.issue.AssigneeType.String {
		case ActorSquad:
			squads = append(squads, r.issue.AssigneeID.Bytes)
		case ActorAgent:
			agents = append(agents, r.issue.AssigneeID.Bytes)
		}
	}
	if parent.ID != uuid.Nil {
		r.reply = parent
		if parent.AuthorType != ActorAgent || parent.AuthorID == r.actor.ID {
			rows, err := q.ListThreadAgentAuthors(ctx, db.ListThreadAgentAuthorsParams{WorkspaceID: ws, IssueID: r.issue.ID, ThreadRootID: r.comment.RootID.Bytes, ExcludedAuthorID: r.actor.ID})
			if err != nil {
				return err
			}
			r.reply = db.Comment{}
			if len(rows) > 0 {
				r.reply = rows[0]
			}
		}
		if r.reply.AuthorType == ActorAgent {
			agents = append(agents, r.reply.AuthorID)
			if r.reply.AuthorSquadID.Valid {
				squads = append(squads, r.reply.AuthorSquadID.Bytes)
			}
		}
		for _, id := range slices.Compact([]uuid.UUID{parent.ID, r.reply.ID, r.comment.RootID.Bytes}) {
			if id == uuid.Nil {
				continue
			}
			inputs, err := q.ListRunInputsByComment(ctx, db.ListRunInputsByCommentParams{WorkspaceID: ws, SourceCommentID: pgconv.UUID(id)})
			if err != nil {
				return err
			}
			for _, input := range inputs {
				if input.SquadID.Valid {
					r.thread = append(r.thread, input)
					squads = append(squads, input.SquadID.Bytes)
				}
			}
		}
	}
	var rows []db.Squad
	var err error
	if lock {
		rows, err = q.LockActiveSquadsForUse(ctx, db.LockActiveSquadsForUseParams{WorkspaceID: ws, Ids: squads})
	} else {
		r.archived = make(map[Actor]string)
		rows, err = q.ListSquadsByIDs(ctx, db.ListSquadsByIDsParams{WorkspaceID: ws, Ids: squads})
	}
	if err != nil {
		return fmt.Errorf("load squads for comment routing: %w", err)
	}
	r.squads = map[uuid.UUID]db.Squad{}
	var squadIDs []uuid.UUID
	for _, squad := range rows {
		if squad.ArchivedAt.Valid {
			r.archived[Actor{Type: ActorSquad, ID: squad.ID}] = squad.Name
			continue
		}
		r.squads[squad.ID] = squad
		squadIDs = append(squadIDs, squad.ID)
		agents = append(agents, squad.LeaderAgentID)
	}
	r.members, err = q.ListSquadMembers(ctx, db.ListSquadMembersParams{WorkspaceID: ws, SquadIds: squadIDs})
	if err != nil {
		return err
	}
	for _, member := range r.members {
		if member.MemberType == ActorAgent {
			agents = append(agents, member.MemberID)
		}
	}
	requester := agentRequester(ctx, r.actor)
	if lock {
		r.agents, err = lockCollaborationAgents(ctx, q, ws, agents, true)
		if err != nil {
			return err
		}
		for id, agent := range r.agents {
			visible, err := canAccessAgent(ctx, q, agent, requester)
			if err != nil {
				return err
			}
			if !visible {
				delete(r.agents, id)
			}
		}
		return nil
	}
	agentRows, err := q.ListAgentsByIDs(ctx, db.ListAgentsByIDsParams{WorkspaceID: ws, Ids: agents})
	if err != nil {
		return fmt.Errorf("read agents for comment routing: %w", err)
	}
	r.agents = make(map[uuid.UUID]db.Agent, len(agentRows))
	for _, agent := range agentRows {
		visible, err := canAccessAgent(ctx, q, agent, requester)
		if err != nil {
			return err
		}
		if !visible {
			continue
		}
		if agent.ArchivedAt.Valid {
			r.archived[Actor{Type: ActorAgent, ID: agent.ID}] = agent.Name
		} else {
			r.agents[agent.ID] = agent
		}
	}
	return nil
}

// maybeAutoAssignIssue assigns an unassigned non-backlog issue to the first
// explicitly mentioned active squad (preferred) or agent when a human member
// posts a non-note comment. The issue row is already locked FOR UPDATE by
// CreateWithRouting at rank 5, so updating it here takes no new row locks.
func (r *commentRoutingContext) maybeAutoAssignIssue(ctx context.Context, q *db.Queries, now time.Time, effects *commentRoutingEffects) error {
	assignee := r.autoAssignee()
	if assignee == nil {
		return nil
	}
	before := r.issue
	updated, err := q.MoveIssue(ctx, db.MoveIssueParams{
		WorkspaceID:   r.issue.WorkspaceID,
		ID:            r.issue.ID,
		StatusKey:     r.issue.StatusKey,
		Position:      r.issue.Position,
		AssigneeType:  pgconv.Text(assignee.Type),
		AssigneeID:    pgconv.UUID(assignee.ID),
		SelfCompleted: r.issue.SelfCompleted,
		UpdatedAt:     now,
	})
	if err != nil {
		return fmt.Errorf("auto-assign issue from comment: %w", err)
	}
	if err := RecordIssueActivities(ctx, q, r.actor, &before, updated, IssueActivityContext{}); err != nil {
		return err
	}
	workspace, err := issueWorkspace(ctx, q, r.issue.WorkspaceID)
	if err != nil {
		return err
	}
	detail, err := readIssueDetailWithAttachments(ctx, q, workspace.IssuePrefix, updated)
	if err != nil {
		return err
	}
	r.issue = updated
	effects.assignedIssue = &detail
	return nil
}

func (r commentRoutingContext) autoAssignee() *Actor {
	if r.actor.Type != ActorMember || r.comment.IsNote || r.issue.AssigneeID.Valid || r.issue.AssigneeType.Valid || r.issue.StatusKey == "backlog" {
		return nil
	}
	var assignee *Actor
	for _, m := range r.comment.Mentions {
		if m.Type == ActorSquad {
			if squad, ok := r.squads[m.ID]; ok && r.agents[squad.LeaderAgentID].ID != uuid.Nil {
				assignee = &Actor{Type: ActorSquad, ID: squad.ID}
				break
			}
		}
	}
	if assignee == nil {
		for _, m := range r.comment.Mentions {
			if m.Type == ActorAgent && r.agents[m.ID].ID != uuid.Nil {
				assignee = &Actor{Type: ActorAgent, ID: m.ID}
				break
			}
		}
	}
	return assignee
}

func (r commentRoutingContext) resolve(ctx context.Context, q *db.Queries, actions map[uuid.UUID]BusyRunAction, now time.Time, preview bool) (commentRoutingPlan, error) {
	var plan commentRoutingPlan
	if r.comment.IsNote {
		if preview {
			plan.suppression = commentPreviewNote
			for _, mention := range r.comment.Mentions {
				if mention.Type == ActorAgent || mention.Type == ActorSquad {
					plan.skipped = append(plan.skipped, Actor{Type: mention.Type, ID: mention.ID})
				}
			}
		}
		return plan, nil
	}
	if r.issue.StatusKey == "backlog" {
		if !preview {
			return plan, nil
		}
		plan.suppression = commentPreviewBacklog
	}
	// The work on a finished issue is over. Agents replying to each other there would keep it going
	// after the result was handed on; a person can still restart it with a comment.
	if r.actor.Type == ActorAgent {
		category, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: r.issue.WorkspaceID, Key: r.issue.StatusKey})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return plan, err
		}
		if category == "done" || category == "closed" {
			return plan, nil
		}
	}
	acting := r.squads[r.source.SquadID.Bytes]
	if acting.ID == uuid.Nil && r.actor.Type == ActorAgent && r.issue.AssigneeType.String == ActorSquad {
		squad := r.squads[r.issue.AssigneeID.Bytes]
		if squadHasAgent(squad, r.members, r.actor.ID) {
			acting = squad
		}
	}
	var targets = map[uuid.UUID]commentTarget{}
	var openChildAssignees map[uuid.UUID]bool
	var human []uuid.UUID
	explicit := false
	for _, m := range r.comment.Mentions {
		switch m.Type {
		case ActorAgent:
			explicit = true
			if r.agents[m.ID].ID == uuid.Nil {
				plan.skipped = append(plan.skipped, Actor{Type: ActorAgent, ID: m.ID})
				continue
			}
			if _, ok := targets[m.ID]; ok {
				continue
			}
			t := commentTarget{agent: m.ID, trigger: "mention"}
			ownerSquad := r.squads[r.issue.AssigneeID.Bytes]
			switch {
			case acting.ID != uuid.Nil && m.ID == acting.LeaderAgentID:
				t = r.squadTarget(acting, m.ID, r.source.IsGuest, "mention")
			case r.issue.AssigneeType.String == ActorSquad && ownerSquad.ID != uuid.Nil && m.ID == ownerSquad.LeaderAgentID:
				t = r.squadTarget(ownerSquad, m.ID, false, "mention")
			case acting.ID != uuid.Nil && r.agents[acting.LeaderAgentID].ID != uuid.Nil &&
				r.agents[r.actor.ID].ID != uuid.Nil && squadHasAgent(acting, r.members, r.actor.ID) && squadHasAgent(acting, r.members, m.ID):
				if acting.LeaderAgentID == r.actor.ID {
					if openChildAssignees == nil {
						ids, err := q.ListOpenChildAgentAssignees(ctx, db.ListOpenChildAgentAssigneesParams{
							WorkspaceID: r.issue.WorkspaceID,
							ParentID:    pgconv.UUID(r.issue.ID),
						})
						if err != nil {
							return plan, fmt.Errorf("list open sub-issue assignees: %w", err)
						}
						openChildAssignees = make(map[uuid.UUID]bool, len(ids))
						for _, id := range ids {
							openChildAssignees[id] = true
						}
					}
					// Skip parent dispatch when the member already owns an unfinished direct sub-issue.
					if openChildAssignees[m.ID] {
						continue
					}
					t = r.squadTarget(acting, m.ID, r.source.IsGuest, "squad_dispatch")
					if acting.Mode == "maker_checker" && m.ID != acting.LeaderAgentID {
						t.outcomes = append(t.outcomes, commentHandoff{acting.ID, "maker_checker_return"})
					}
				} else if acting.Mode == "direct_handoff" {
					t = r.squadTarget(acting, m.ID, r.source.IsGuest, "squad_handoff")
					t.direct = true
				}
			}
			targets[m.ID] = t
		case ActorSquad:
			explicit = true
			squad := r.squads[m.ID]
			agent := squad.LeaderAgentID
			if r.agents[agent].ID == uuid.Nil {
				plan.skipped = append(plan.skipped, Actor{Type: ActorSquad, ID: m.ID})
				continue
			}
			t := targets[agent]
			if len(t.aliases) == 0 {
				t = r.squadTarget(squad, agent, r.isGuest(squad.ID), "mention")
			}
			t.aliases = append(t.aliases, m.ID)
			targets[agent] = t
		case ActorMember:
			human = append(human, m.ID)
		}
	}
	if !explicit {
		leaderOnChild := acting.ID != uuid.Nil && r.actor.ID == acting.LeaderAgentID &&
			r.source.IssueID.Valid && r.issue.ParentID == r.source.IssueID
		t := commentTarget{}
		switch {
		case r.actor.Type == ActorAgent && acting.ID != uuid.Nil && !leaderOnChild:
			if r.actor.ID == acting.LeaderAgentID {
				break
			}
			if r.source.SquadID != pgconv.UUID(acting.ID) || !squadHasAgent(acting, r.members, r.actor.ID) {
				break
			}
			if acting.Mode == "parallel_review" && r.source.TriggerKind == "squad_parallel" {
				break
			}
			if acting.Mode == "maker_checker" {
				break
			}
			if acting.Mode == "direct_handoff" && r.humanSquadMention(acting.ID, human) {
				break
			}
			t = r.squadTarget(acting, acting.LeaderAgentID, r.source.IsGuest, "squad_handoff")
			outcome := "leader_return"
			if acting.Mode == "direct_handoff" {
				outcome = "escalated_no_next"
			}
			t.outcomes = []commentHandoff{{t.squad.Bytes, outcome}}
		case len(human) > 0:
		case leaderOnChild && !r.source.IsGuest && r.issue.AssigneeType.String == ActorAgent:
			// The reply author can be a previous assignee.
			t = commentTarget{agent: r.issue.AssigneeID.Bytes, trigger: "reply"}
		case r.comment.ReplyToID.Valid:
			t = commentTarget{agent: r.reply.AuthorID, trigger: "reply"}
			if r.reply.AuthorSquadID.Valid {
				squad := r.squads[r.reply.AuthorSquadID.Bytes]
				if squad.ID != uuid.Nil && squadHasAgent(squad, r.members, t.agent) {
					t = r.squadTarget(squad, t.agent, r.reply.AuthorIsGuest, "reply")
				}
				break
			}
			for _, input := range r.thread {
				squad := r.squads[input.SquadID.Bytes]
				if squad.ID != uuid.Nil && squadHasAgent(squad, r.members, t.agent) {
					t = r.squadTarget(squad, t.agent, input.IsGuest, "reply")
					break
				}
			}
		case r.issue.AssigneeType.String == ActorAgent:
			t = commentTarget{agent: r.issue.AssigneeID.Bytes, trigger: "reply"}
		case r.issue.AssigneeType.String == ActorSquad:
			squad := r.squads[r.issue.AssigneeID.Bytes]
			if r.agents[squad.LeaderAgentID].ID == uuid.Nil {
				plan.skipped = append(plan.skipped, Actor{Type: ActorSquad, ID: r.issue.AssigneeID.Bytes})
				break
			}
			t = r.squadTarget(squad, squad.LeaderAgentID, false, "reply")
		}
		if t.agent != uuid.Nil {
			targets[t.agent] = t
		}
	}
	if r.actor.Type == ActorAgent {
		delete(targets, r.actor.ID)
	}
	var count int64
	haveCount := false
	for _, id := range sortUUIDs(slices.Collect(maps.Keys(targets))) {
		t := targets[id]
		if !t.direct || actions[id].Action == "ignore" {
			continue
		}
		if !haveCount {
			var err error
			count, err = q.CountRecentDirectSquadHandoffs(ctx, db.CountRecentDirectSquadHandoffsParams{WorkspaceID: r.issue.WorkspaceID, IssueID: r.issue.ID, Since: now.Add(-squadHandoffWindow)})
			if err != nil {
				return plan, err
			}
			haveCount = true
		}
		legs, err := q.ListSquadHandoffPairLegs(ctx, db.ListSquadHandoffPairLegsParams{WorkspaceID: r.issue.WorkspaceID, IssueID: r.issue.ID, SquadID: t.squad.Bytes, FirstAgentID: r.actor.ID, SecondAgentID: id})
		if err != nil {
			return plan, err
		}
		outcome := directHandoffOutcome(legs, count)
		if outcome == "direct" {
			count++
			t.outcomes = append(t.outcomes, commentHandoff{t.squad.Bytes, outcome})
			targets[id] = t
			continue
		}
		delete(targets, id)
		squad := r.squads[t.squad.Bytes]
		leader, ok := targets[squad.LeaderAgentID]
		if !ok || leader.squad != t.squad && len(leader.aliases) == 0 {
			leader = r.squadTarget(squad, squad.LeaderAgentID, t.guest, "squad_escalation")
		}
		leader.outcomes = append(leader.outcomes, commentHandoff{t.squad.Bytes, outcome})
		targets[leader.agent] = leader
	}
	plan.targets = make([]commentTarget, 0, len(targets))
	for _, id := range sortUUIDs(slices.Collect(maps.Keys(targets))) {
		if r.agents[id].ID != uuid.Nil {
			plan.targets = append(plan.targets, targets[id])
		} else {
			plan.skipped = append(plan.skipped, Actor{Type: ActorAgent, ID: id})
		}
	}
	return plan, nil
}

// Direct-handoff caps for squads in direct_handoff mode. When a peer-to-peer
// handoff would exceed one, the comment is redirected to the squad leader
// instead, so two agents cannot ping-pong an issue forever.
const (
	// squadHandoffPairRounds caps completed alternating exchanges (A→B then
	// B→A) between one pair since the leader last intervened.
	squadHandoffPairRounds = 3
	// squadHandoffPairLegs caps direct legs in either direction between one
	// pair since the leader last intervened, so same-direction spam is caught
	// too.
	squadHandoffPairLegs = 6
	// squadHandoffWindowLimit caps effected direct handoffs on one issue
	// within squadHandoffWindow, across every pair and squad.
	squadHandoffWindowLimit = 20
	// squadHandoffWindow is the rolling window of squadHandoffWindowLimit. A
	// handoff exactly this old has expired.
	squadHandoffWindow = 24 * time.Hour
)

func directHandoffOutcome(legs []db.SquadHandoff, windowCount int64) string {
	rounds := 0
	var previous uuid.UUID
	for _, leg := range legs {
		if previous != uuid.Nil && previous != leg.FromAgentID {
			rounds++
			previous = uuid.Nil
		} else {
			previous = leg.FromAgentID
		}
	}
	switch {
	case rounds >= squadHandoffPairRounds || len(legs) >= squadHandoffPairLegs:
		return "escalated_pair_limit"
	case windowCount >= squadHandoffWindowLimit:
		return "escalated_window_limit"
	default:
		return "direct"
	}
}

func (r commentRoutingContext) queueComment(ctx context.Context, q *db.Queries, target commentTarget, action string, active db.Run, queued []db.Run, now time.Time, effects *commentRoutingEffects) (db.Run, string, error) {
	var run db.Run
	kind, trigger := "initial_comment", target.trigger
	if active.ID != uuid.Nil {
		kind, trigger = "followup_comment", "followup"
	}
	for _, candidate := range queued {
		if candidate.WakeupID.Valid || candidate.SquadID != target.squad || candidate.IsGuest != target.guest {
			continue
		}
		if run.ID == uuid.Nil || candidate.CreatedAt.Before(run.CreatedAt) {
			run = candidate
		}
	}
	if run.ID != uuid.Nil && active.ID == uuid.Nil {
		kind = "coalesced_comment"
	}
	if action == "restart" && active.ID != uuid.Nil {
		cancelled, err := cancelRunTx(ctx, q, active, now)
		if err != nil {
			return db.Run{}, "", err
		}
		effects.cancelled = append(effects.cancelled, cancelled)
		inputs, err := terminalizeRunInputs(ctx, q, active, "superseded", "restarted", now)
		if err != nil {
			return db.Run{}, "", err
		}
		for _, input := range inputs {
			effects.inputs = append(effects.inputs, routedRunInput{cancelled, input})
		}
		kind, trigger = "restart_comment", "restart"
		if run.ID != uuid.Nil {
			run, err = q.MarkQueuedIssueRunRestart(ctx, db.MarkQueuedIssueRunRestartParams{WorkspaceID: r.issue.WorkspaceID, ID: run.ID, UpdatedAt: now})
			if err != nil {
				return db.Run{}, "", err
			}
		}
	}
	var err error
	if run.ID == uuid.Nil {
		context, err := json.Marshal(struct {
			SquadAliases []uuid.UUID `json:"squad_aliases,omitempty"`
		}{target.aliases})
		if err != nil {
			return db.Run{}, "", err
		}
		run, err = enqueueRun(ctx, q, db.EnqueueRunParams{WorkspaceID: r.issue.WorkspaceID, IssueID: pgconv.UUID(r.issue.ID), AgentID: target.agent,
			RuntimeID: r.agents[target.agent].RuntimeID, TriggerKind: trigger, TriggeredByType: r.actor.Type, TriggeredByID: r.actor.ID,
			SquadID: target.squad, IsGuest: target.guest, TriggerContext: context, RunMode: "rpc", Attempt: 1, CreatedAt: now})
		if err != nil {
			return db.Run{}, "", err
		}
	}
	effects.queued = append(effects.queued, run)
	return run, kind, err
}

func (r commentRoutingContext) squadTarget(squad db.Squad, agent uuid.UUID, guest bool, trigger string) commentTarget {
	role := SquadRoleMember
	if squad.LeaderAgentID == agent {
		role = SquadRoleLeader
	}
	return commentTarget{agent: agent, squad: pgconv.UUID(squad.ID), role: role, guest: guest, trigger: trigger}
}

func (r commentRoutingContext) isGuest(squad uuid.UUID) bool {
	return r.issue.AssigneeType.String != ActorSquad || r.issue.AssigneeID.Bytes != squad
}

func (r commentRoutingContext) sourceID() pgtype.UUID {
	if r.source.ID == uuid.Nil {
		return pgtype.UUID{}
	}
	return pgconv.UUID(r.source.ID)
}

func (r commentRoutingContext) humanSquadMention(squad uuid.UUID, mentioned []uuid.UUID) bool {
	for _, m := range r.members {
		if m.SquadID == squad && m.MemberType == ActorMember && slices.Contains(mentioned, m.MemberID) {
			return true
		}
	}
	return false
}

func (r commentRoutingContext) threadHasSquad(id uuid.UUID) bool {
	return slices.ContainsFunc(r.thread, func(input db.RunInput) bool { return input.SquadID.Bytes == id })
}

func (r commentRoutingContext) recordHandoff(ctx context.Context, q *db.Queries, squad, target, run uuid.UUID, outcome string, now time.Time) error {
	p := db.InsertSquadHandoffParams{WorkspaceID: r.issue.WorkspaceID, IssueID: r.issue.ID, SquadID: squad, FromAgentID: r.actor.ID,
		ToType: ActorAgent, ToID: target, CommentID: pgconv.UUID(r.comment.ID), Outcome: outcome, CreatedAt: now}
	if run != uuid.Nil {
		p.RunID = pgconv.UUID(run)
	}
	_, err := q.InsertSquadHandoff(ctx, p)
	return err
}
