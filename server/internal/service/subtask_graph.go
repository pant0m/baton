package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

type SubtaskGraphAssignee struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
}

type SubtaskGraphParent struct {
	ID         uuid.UUID             `json:"id"`
	Identifier string                `json:"identifier"`
	Title      string                `json:"title"`
	StatusKey  string                `json:"status_key"`
	Assignee   *SubtaskGraphAssignee `json:"assignee"`
}

type SubtaskGraphSquad struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Mode string    `json:"mode"`
}

type SubtaskGraphRun struct {
	ID                 uuid.UUID  `json:"id"`
	Status             string     `json:"status"`
	AgentID            uuid.UUID  `json:"agent_id"`
	RuntimeID          *uuid.UUID `json:"runtime_id"`
	RouteIndex         int32      `json:"route_index"`
	EffectiveModel     string     `json:"effective_model"`
	StartedAt          *time.Time `json:"started_at"`
	FinishedAt         *time.Time `json:"finished_at"`
	VerificationPassed int        `json:"verification_passed"`
	VerificationTotal  int        `json:"verification_total"`
	DiffAdditions      int        `json:"diff_additions,omitempty"`
	DiffDeletions      int        `json:"diff_deletions,omitempty"`
	DiffFiles          int        `json:"diff_files,omitempty"`
}

type SubtaskGraphNode struct {
	ID                  uuid.UUID             `json:"id"`
	Identifier          string                `json:"identifier"`
	Title               string                `json:"title"`
	StatusKey           string                `json:"status_key"`
	StatusCategory      string                `json:"status_category"`
	Assignee            *SubtaskGraphAssignee `json:"assignee"`
	DependencyStartHeld bool                  `json:"dependency_start_held"`
	LatestRun           *SubtaskGraphRun      `json:"latest_run"`
}

type SubtaskGraphEdge struct {
	FromID uuid.UUID `json:"from_id"`
	ToID   uuid.UUID `json:"to_id"`
	State  string    `json:"state"`
}

type SubtaskGraph struct {
	Parent SubtaskGraphParent `json:"parent"`
	Squad  *SubtaskGraphSquad `json:"squad"`
	Nodes  []SubtaskGraphNode `json:"nodes"`
	Edges  []SubtaskGraphEdge `json:"edges"`
}

type SquadActiveGraph struct {
	Squad  SubtaskGraphSquad `json:"squad"`
	Graphs []SubtaskGraph    `json:"graphs"`
}

func countRunVerification(raw []byte) (passed, total int) {
	if len(raw) == 0 {
		return 0, 0
	}
	var results []protocol.VerificationCheckResult
	if err := json.Unmarshal(raw, &results); err != nil {
		return 0, 0
	}
	for _, r := range results {
		if r.Baseline {
			continue
		}
		total++
		if r.Passed {
			passed++
		}
	}
	return passed, total
}

func graphAssignee(row db.Issue) *SubtaskGraphAssignee {
	if !row.AssigneeType.Valid || !row.AssigneeID.Valid {
		return nil
	}
	return &SubtaskGraphAssignee{
		Type: row.AssigneeType.String,
		ID:   row.AssigneeID.Bytes,
	}
}

func (s *IssueService) SubtaskGraph(ctx context.Context, wsID uuid.UUID, ref string) (SubtaskGraph, error) {
	var out SubtaskGraph
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		parent, err := LoadIssue(ctx, q, workspace, ref)
		if err != nil {
			return err
		}
		statusCats, err := loadStatusCategories(ctx, q, wsID)
		if err != nil {
			return err
		}
		var squadInfo *SubtaskGraphSquad
		if parent.AssigneeType.String == ActorSquad && parent.AssigneeID.Valid {
			sq, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: parent.AssigneeID.Bytes})
			if err == nil {
				squadInfo = &SubtaskGraphSquad{ID: sq.ID, Name: sq.Name, Mode: sq.Mode}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read parent issue squad: %w", err)
			}
		}
		out, err = buildSubtaskGraphTx(ctx, q, workspace, parent, squadInfo, statusCats)
		return err
	})
	return out, err
}

func (s *SquadService) ActiveGraph(ctx context.Context, wsID, squadID uuid.UUID) (SquadActiveGraph, error) {
	var out SquadActiveGraph
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		sq, err := q.GetSquad(ctx, db.GetSquadParams{WorkspaceID: wsID, ID: squadID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSquadNotFound
		}
		if err != nil {
			return fmt.Errorf("read squad for active graph: %w", err)
		}
		squadSummary := SubtaskGraphSquad{ID: sq.ID, Name: sq.Name, Mode: sq.Mode}
		out = SquadActiveGraph{
			Squad:  squadSummary,
			Graphs: []SubtaskGraph{},
		}
		workspace, err := issueWorkspace(ctx, q, wsID)
		if err != nil {
			return err
		}
		statuses, err := q.ListIssueStatuses(ctx, wsID)
		if err != nil {
			return fmt.Errorf("list statuses for squad active graph: %w", err)
		}
		statusCats := make(map[string]string, len(statuses))
		activeKeys := make([]string, 0, len(statuses))
		for _, st := range statuses {
			statusCats[st.Key] = st.Category
			if st.Category != "done" && st.Category != "closed" {
				activeKeys = append(activeKeys, st.Key)
			}
		}
		if len(activeKeys) == 0 {
			return nil
		}
		const maxSquadGraphs = 10
		filterViewer, viewerUserID := viewerProjectFilter(ctx)
		alwaysVisibleIssueID, _ := runVisibleIssueExemption(ctx)
		parents, err := q.ListActiveSquadParentIssues(ctx, db.ListActiveSquadParentIssuesParams{
			WorkspaceID:          wsID,
			StatusKeys:           activeKeys,
			SquadID:              pgconv.UUID(squadID),
			PageSize:             maxSquadGraphs,
			FilterViewer:         filterViewer,
			ViewerUserID:         viewerUserID,
			AlwaysVisibleIssueID: alwaysVisibleIssueID,
		})
		if err != nil {
			return fmt.Errorf("list active squad parent issues: %w", err)
		}
		for _, parent := range parents {
			graph, err := buildSubtaskGraphTx(ctx, q, workspace, parent, &squadSummary, statusCats)
			if err != nil {
				return err
			}
			out.Graphs = append(out.Graphs, graph)
		}
		return nil
	})
	return out, err
}

func loadStatusCategories(ctx context.Context, q *db.Queries, wsID uuid.UUID) (map[string]string, error) {
	statuses, err := q.ListIssueStatuses(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list statuses for graph: %w", err)
	}
	cats := make(map[string]string, len(statuses))
	for _, st := range statuses {
		cats[st.Key] = st.Category
	}
	return cats, nil
}

func buildSubtaskGraphTx(ctx context.Context, q *db.Queries, workspace db.Workspace, parent db.Issue, squadInfo *SubtaskGraphSquad, statusCats map[string]string) (SubtaskGraph, error) {
	wsID := workspace.ID
	graph := SubtaskGraph{
		Parent: SubtaskGraphParent{
			ID:         parent.ID,
			Identifier: FormatIssueIdentifier(workspace.IssuePrefix, parent.Number),
			Title:      parent.Title,
			StatusKey:  parent.StatusKey,
			Assignee:   graphAssignee(parent),
		},
		Squad: squadInfo,
		Nodes: []SubtaskGraphNode{},
		Edges: []SubtaskGraphEdge{},
	}
	children, err := q.ListIssueChildren(ctx, db.ListIssueChildrenParams{
		WorkspaceID: wsID,
		ParentID:    pgconv.UUID(parent.ID),
		PageSize:    issueChildrenLimit,
	})
	if err != nil {
		return SubtaskGraph{}, fmt.Errorf("list subtask graph children: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(children))
	for _, c := range children {
		ids = append(ids, c.Issue.ID)
	}
	visible, err := visibleIssueFilter(ctx, q, wsID, ids)
	if err != nil {
		return SubtaskGraph{}, err
	}
	if visible != nil {
		children = slices.DeleteFunc(children, func(c db.ListIssueChildrenRow) bool { return !visible[c.Issue.ID] })
	}
	if len(children) == 0 {
		return graph, nil
	}
	childIDs := make([]uuid.UUID, 0, len(children))
	for _, c := range children {
		childIDs = append(childIDs, c.Issue.ID)
	}
	latestRuns, err := q.ListLatestRunsForIssues(ctx, db.ListLatestRunsForIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    childIDs,
	})
	if err != nil {
		return SubtaskGraph{}, fmt.Errorf("list latest runs for subtask graph: %w", err)
	}
	runByIssue := make(map[uuid.UUID]*SubtaskGraphRun, len(latestRuns))
	runIDs := make([]uuid.UUID, 0, len(latestRuns))
	for _, r := range latestRuns {
		if !r.IssueID.Valid {
			continue
		}
		runIDs = append(runIDs, r.ID)
	}
	diffStatsByRun := make(map[uuid.UUID]db.ListRunDiffStatsByRunIDsRow, len(runIDs))
	if len(runIDs) > 0 {
		diffStats, dErr := q.ListRunDiffStatsByRunIDs(ctx, db.ListRunDiffStatsByRunIDsParams{
			WorkspaceID: wsID,
			RunIds:      runIDs,
		})
		if dErr != nil {
			return SubtaskGraph{}, fmt.Errorf("list run diff stats for subtask graph: %w", dErr)
		}
		for _, stat := range diffStats {
			diffStatsByRun[stat.RunID] = stat
		}
	}
	for _, r := range latestRuns {
		if !r.IssueID.Valid {
			continue
		}
		passed, total := countRunVerification(r.VerificationResults)
		entry := &SubtaskGraphRun{
			ID:                 r.ID,
			Status:             r.Status,
			AgentID:            r.AgentID,
			RuntimeID:          pgconv.PtrUUID(r.RuntimeID),
			RouteIndex:         r.RouteIndex,
			EffectiveModel:     r.EffectiveModel,
			StartedAt:          pgconv.PtrTimestamptz(r.StartedAt),
			FinishedAt:         pgconv.PtrTimestamptz(r.FinishedAt),
			VerificationPassed: passed,
			VerificationTotal:  total,
		}
		if stat, ok := diffStatsByRun[r.ID]; ok {
			entry.DiffAdditions = int(stat.TotalAdditions)
			entry.DiffDeletions = int(stat.TotalDeletions)
			entry.DiffFiles = int(stat.FileCount)
		}
		runByIssue[r.IssueID.Bytes] = entry
	}
	deps, err := q.ListDependenciesAmongIssues(ctx, db.ListDependenciesAmongIssuesParams{
		WorkspaceID: wsID,
		IssueIds:    childIDs,
	})
	if err != nil {
		return SubtaskGraph{}, fmt.Errorf("list subtask graph edges: %w", err)
	}
	graph.Nodes = make([]SubtaskGraphNode, 0, len(children))
	for _, c := range children {
		cat := statusCats[c.Issue.StatusKey]
		if cat == "" {
			if fetched, err := q.GetIssueStatusCategory(ctx, db.GetIssueStatusCategoryParams{WorkspaceID: wsID, Key: c.Issue.StatusKey}); err == nil {
				cat = fetched
				statusCats[c.Issue.StatusKey] = fetched
			}
		}
		graph.Nodes = append(graph.Nodes, SubtaskGraphNode{
			ID:                  c.Issue.ID,
			Identifier:          FormatIssueIdentifier(workspace.IssuePrefix, c.Issue.Number),
			Title:               c.Issue.Title,
			StatusKey:           c.Issue.StatusKey,
			StatusCategory:      cat,
			Assignee:            graphAssignee(c.Issue),
			DependencyStartHeld: c.Issue.DependencyStartHeld,
			LatestRun:           runByIssue[c.Issue.ID],
		})
	}
	graph.Edges = make([]SubtaskGraphEdge, 0, len(deps))
	for _, dep := range deps {
		graph.Edges = append(graph.Edges, SubtaskGraphEdge{
			FromID: dep.BlockerID,
			ToID:   dep.IssueID,
			State:  dependencyState(dep.BlockerCategory),
		})
	}
	return graph, nil
}
