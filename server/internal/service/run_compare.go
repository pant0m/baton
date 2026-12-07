package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const (
	maxCompareRunEvents   = 500
	compareEventChunkSize = 500
)

type RunCompareSide struct {
	RunID                 uuid.UUID  `json:"run_id"`
	Status                string     `json:"status"`
	AgentID               uuid.UUID  `json:"agent_id"`
	RuntimeID             *uuid.UUID `json:"runtime_id"`
	CLIKind               string     `json:"cli_kind"`
	Model                 string     `json:"model"`
	RouteIndex            int32      `json:"route_index"`
	RouteReason           string     `json:"route_reason"`
	RoutedFromRunID       *uuid.UUID `json:"routed_from_run_id"`
	DurationMS            int64      `json:"duration_ms"`
	TotalTokens           int64      `json:"total_tokens"`
	CostUSD               *float64   `json:"cost_usd"`
	ToolCallCount         int        `json:"tool_call_count"`
	ErrorCount            int        `json:"error_count"`
	VerificationPassed    int        `json:"verification_passed"`
	VerificationTotal     int        `json:"verification_total"`
	Evidence              *string    `json:"evidence"`
	EvidenceChecks        int32      `json:"evidence_checks"`
	DiffAdditions         int        `json:"diff_additions"`
	DiffDeletions         int        `json:"diff_deletions"`
	DiffFiles             int        `json:"diff_files"`
	FinalText             string     `json:"final_text"`
	ToolSequence          []string   `json:"tool_sequence"`
	ToolSequenceTruncated bool       `json:"tool_sequence_truncated,omitempty"`
}

type RunCompareDeltas struct {
	DurationMS    int64    `json:"duration_ms"`
	TotalTokens   int64    `json:"total_tokens"`
	CostUSD       *float64 `json:"cost_usd"`
	ToolCallCount int      `json:"tool_call_count"`
}

type RunCompareToolDiffItem struct {
	Op   string `json:"op"` // "same", "added", "removed"
	Tool string `json:"tool"`
}

type RunCompareResult struct {
	Left     RunCompareSide           `json:"left"`
	Right    RunCompareSide           `json:"right"`
	Deltas   RunCompareDeltas         `json:"deltas"`
	ToolDiff []RunCompareToolDiffItem `json:"tool_diff"`
}

func (s *RunService) CompareRuns(ctx context.Context, wsID, userID, leftID, rightID uuid.UUID) (RunCompareResult, error) {
	if leftID == uuid.Nil {
		return RunCompareResult{}, ErrValidation{Field: "left", Message: "expected a run UUID"}
	}
	if rightID == uuid.Nil {
		return RunCompareResult{}, ErrValidation{Field: "right", Message: "expected a run UUID"}
	}
	var out RunCompareResult
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		leftRow, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: leftID})
		if err != nil {
			return runLookupError(err)
		}
		rightRow, err := q.GetRunInternal(ctx, db.GetRunInternalParams{WorkspaceID: wsID, ID: rightID})
		if err != nil {
			return runLookupError(err)
		}
		for _, r := range []db.Run{leftRow, rightRow} {
			switch {
			case r.IssueID.Valid:
				if err := checkRunIssueVisible(ctx, q, wsID, r.IssueID.Bytes); err != nil {
					return err
				}
			case r.ChatID.Valid:
				_, err := q.GetChat(ctx, db.GetChatParams{WorkspaceID: wsID, OwnerUserID: userID, ID: r.ChatID.Bytes})
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrRunNotFound
				}
				if err != nil {
					return fmt.Errorf("verify chat run visibility: %w", err)
				}
			default:
				return ErrRunNotFound
			}
		}

		ids := []uuid.UUID{leftID}
		if rightID != leftID {
			ids = append(ids, rightID)
		}
		summaries, err := q.ListRunSummariesByIDs(ctx, db.ListRunSummariesByIDsParams{
			WorkspaceID: wsID,
			Ids:         ids,
		})
		if err != nil {
			return fmt.Errorf("load run compare usage summaries: %w", err)
		}
		summaryByID := make(map[uuid.UUID]db.ListRunSummariesByIDsRow, len(summaries))
		for _, row := range summaries {
			summaryByID[row.ID] = row
		}

		leftSide, err := s.buildCompareSide(ctx, q, wsID, leftRow, summaryByID[leftID])
		if err != nil {
			return err
		}
		rightSide, err := s.buildCompareSide(ctx, q, wsID, rightRow, summaryByID[rightID])
		if err != nil {
			return err
		}

		deltas := RunCompareDeltas{
			DurationMS:    rightSide.DurationMS - leftSide.DurationMS,
			TotalTokens:   rightSide.TotalTokens - leftSide.TotalTokens,
			ToolCallCount: rightSide.ToolCallCount - leftSide.ToolCallCount,
		}
		if leftSide.CostUSD != nil && rightSide.CostUSD != nil {
			diff := *rightSide.CostUSD - *leftSide.CostUSD
			deltas.CostUSD = &diff
		}
		out = RunCompareResult{
			Left:     leftSide,
			Right:    rightSide,
			Deltas:   deltas,
			ToolDiff: diffToolSequences(leftSide.ToolSequence, rightSide.ToolSequence),
		}
		return nil
	})
	return out, err
}

func (s *RunService) buildCompareSide(ctx context.Context, q *db.Queries, wsID uuid.UUID, row db.Run, summary db.ListRunSummariesByIDsRow) (RunCompareSide, error) {
	side := RunCompareSide{
		RunID:           row.ID,
		Status:          row.Status,
		AgentID:         row.AgentID,
		RuntimeID:       pgconv.PtrUUID(row.RuntimeID),
		RouteIndex:      row.RouteIndex,
		RouteReason:     row.RouteReason,
		RoutedFromRunID: pgconv.PtrUUID(row.RoutedFromRunID),
		TotalTokens:     summary.TotalTokens,
		CostUSD:         reportedCost(summary.CostUsd, summary.CostReportedRows),
		ToolSequence:    []string{},
	}
	if row.StartedAt.Valid && row.FinishedAt.Valid {
		side.DurationMS = max(int64(0), row.FinishedAt.Time.Sub(row.StartedAt.Time).Milliseconds())
	} else if row.StartedAt.Valid {
		side.DurationMS = max(int64(0), s.now().Sub(row.StartedAt.Time).Milliseconds())
	}
	side.VerificationPassed, side.VerificationTotal = countRunVerification(row.VerificationResults)
	if row.Evidence != "" {
		side.Evidence, side.EvidenceChecks = &row.Evidence, row.EvidenceChecks
	}

	if row.RuntimeID.Valid {
		if rt, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: row.RuntimeID.Bytes}); err == nil {
			side.CLIKind = rt.CliKind
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return RunCompareSide{}, fmt.Errorf("read compare runtime: %w", err)
		}
	}

	model := row.EffectiveModel
	if model == "" && row.IssueID.Valid {
		if usageRows, err := q.ListRunUsage(ctx, db.ListRunUsageParams{WorkspaceID: wsID, RunID: row.ID}); err == nil && len(usageRows) > 0 {
			model = usageRows[0].Model
		}
	}
	if model == "" {
		if agentRow, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: row.AgentID}); err == nil {
			model = agentRow.Model
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return RunCompareSide{}, fmt.Errorf("read compare agent: %w", err)
		}
	}
	side.Model = model

	var completedText []string
	var trailingText strings.Builder
	var afterSeq int64 = -1
	for {
		chunk, err := q.ListRunEventsInternalAfterSeq(ctx, db.ListRunEventsInternalAfterSeqParams{
			WorkspaceID: wsID,
			RunID:       row.ID,
			AfterSeq:    afterSeq,
			PageSize:    compareEventChunkSize,
		})
		if err != nil {
			return RunCompareSide{}, fmt.Errorf("load compare run events: %w", err)
		}
		if len(chunk) == 0 {
			break
		}
		for _, ev := range chunk {
			afterSeq = ev.Seq
			norm := protocol.NormalizeRunEvent(ev.Kind, ev.Payload)
			switch norm.Kind {
			case protocol.EventKindToolStart:
				if norm.Tool != nil {
					name := norm.Tool.Name
					if name == "" {
						name = norm.Tool.CallID
					}
					side.ToolCallCount++
					if len(side.ToolSequence) < maxCompareRunEvents {
						side.ToolSequence = append(side.ToolSequence, name)
					} else {
						side.ToolSequenceTruncated = true
					}
				}
			case protocol.EventKindToolEnd:
				if norm.Tool != nil && norm.Tool.IsError {
					side.ErrorCount++
				}
			case protocol.EventKindError:
				side.ErrorCount++
			case protocol.EventKindMessage:
				if norm.Text != nil {
					switch t := norm.Text; t.Type {
					case protocol.TextDelta:
						trailingText.WriteString(t.Delta)
					case protocol.TextBlock:
						if trailingText.Len() != 0 {
							completedText = append(completedText, trailingText.String())
							trailingText.Reset()
						}
						if t.Text != "" {
							completedText = append(completedText, t.Text)
						}
					case protocol.TextTurnEnd:
						trailingText.Reset()
						if joined := strings.Join(t.Texts, ""); joined != "" {
							completedText = append(completedText, joined)
						}
					}
				}
			}
		}
		if len(chunk) < compareEventChunkSize {
			break
		}
	}
	if trailingText.Len() != 0 {
		completedText = append(completedText, trailingText.String())
	}
	if len(completedText) > 0 {
		var joined strings.Builder
		for _, seg := range completedText {
			if joined.Len() != 0 && !compareSegmentsSeparated(joined.String(), seg) {
				joined.WriteString("\n\n")
			}
			joined.WriteString(seg)
		}
		if text := joined.String(); text != "" {
			side.FinalText = truncateExportText(text, 16000)
		}
	}

	if diffRow, err := q.GetRunDiff(ctx, db.GetRunDiffParams{WorkspaceID: wsID, RunID: row.ID}); err == nil {
		view := decodeRunDiffView(diffRow)
		side.DiffAdditions = view.TotalAdditions
		side.DiffDeletions = view.TotalDeletions
		side.DiffFiles = len(view.Files)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return RunCompareSide{}, fmt.Errorf("read compare run diff: %w", err)
	}

	return side, nil
}

func compareSegmentsSeparated(before, after string) bool {
	last, _ := utf8.DecodeLastRuneInString(before)
	first, _ := utf8.DecodeRuneInString(after)
	return unicode.IsSpace(last) || unicode.IsSpace(first)
}

func diffToolSequences(left, right []string) []RunCompareToolDiffItem {
	n, m := len(left), len(right)
	if n == 0 && m == 0 {
		return []RunCompareToolDiffItem{}
	}
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if left[i] == right[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	out := make([]RunCompareToolDiffItem, 0, n+m)
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && left[i] == right[j]:
			out = append(out, RunCompareToolDiffItem{Op: "same", Tool: left[i]})
			i++
			j++
		case j < m && (i == n || dp[i][j+1] >= dp[i+1][j]):
			out = append(out, RunCompareToolDiffItem{Op: "added", Tool: right[j]})
			j++
		default:
			out = append(out, RunCompareToolDiffItem{Op: "removed", Tool: left[i]})
			i++
		}
	}
	if slices.Equal(left, right) && len(out) == 0 {
		return []RunCompareToolDiffItem{}
	}
	return out
}
