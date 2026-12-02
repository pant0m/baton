package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

const (
	FailureCodeRunBudgetExceeded = "run_budget_exceeded"
	FailureCodeRunDoomLoop       = "run_doom_loop"

	doomLoopIdenticalThreshold   = 4
	doomLoopAlternatingThreshold = 6
	doomLoopEditChurnThreshold   = 6
	doomLoopErrorStreakThreshold = 5

	doomLoopCorrectionMessage = "Guardrail notice: you have repeated the exact same tool call sequence multiple times without making progress. Do not repeat those same tool calls again. Re-evaluate the problem, try a different strategy, or summarize the blocker clearly."
)

type usageModelKey struct {
	provider string
	model    string
}

// BudgetTracker tracks cumulative run usage across (provider, model) pairs and
// checks single-run hard token and USD limits.
type BudgetTracker struct {
	mu         sync.Mutex
	maxTokens  *int64
	maxCostUSD *float64
	byModel    map[usageModelKey]protocol.UsageSnapshot
}

func NewBudgetTracker(maxTokens *int64, maxCostUSD *float64) *BudgetTracker {
	return &BudgetTracker{
		maxTokens:  maxTokens,
		maxCostUSD: maxCostUSD,
		byModel:    make(map[usageModelKey]protocol.UsageSnapshot),
	}
}

func (b *BudgetTracker) Record(snapshot protocol.UsageSnapshot) (exceeded bool, sumTokens int64, sumCostUSD float64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	key := usageModelKey{provider: snapshot.Provider, model: snapshot.Model}
	if prev, exists := b.byModel[key]; !exists || snapshot.ObservationSeq == 0 || snapshot.ObservationSeq >= prev.ObservationSeq {
		b.byModel[key] = snapshot
	}

	for _, snap := range b.byModel {
		tokens := snap.TotalTokens
		if tokens == 0 {
			tokens = snap.InputTokens + snap.OutputTokens + snap.CacheReadTokens + snap.CacheWriteTokens
		}
		sumTokens += tokens
		if snap.CostUSD != nil {
			sumCostUSD += *snap.CostUSD
		}
	}

	if b.maxTokens != nil && *b.maxTokens > 0 && sumTokens > *b.maxTokens {
		exceeded = true
	}
	if b.maxCostUSD != nil && *b.maxCostUSD > 0 && sumCostUSD > *b.maxCostUSD {
		exceeded = true
	}
	return exceeded, sumTokens, sumCostUSD
}

type toolCallSignature struct {
	name     string
	argsHash string
}

// DoomLoopDetector inspects tool_start and tool_end events for:
//   - repeated identical (A,A,A,A) or alternating (A,B,A,B,A,B) tool invocations;
//   - same-target edit churn (6+ consecutive write/edit calls on the same file path);
//   - consecutive tool error streaks (5+ consecutive tool_end events with isError/is_error == true).
type DoomLoopDetector struct {
	mu             sync.Mutex
	enabled        bool
	window         []toolCallSignature
	lastEditPath   string
	editChurnCount int
	errorStreak    int
}

func NewDoomLoopDetector(enabled bool) *DoomLoopDetector {
	return &DoomLoopDetector{enabled: enabled}
}

func (d *DoomLoopDetector) InspectEvent(kind string, payload json.RawMessage) bool {
	if !d.enabled {
		return false
	}

	switch kind {
	case protocol.EventKindToolStart:
		sig, targetPath, ok := extractToolCallInfo(payload)
		if !ok {
			return false
		}
		d.mu.Lock()
		defer d.mu.Unlock()

		d.window = append(d.window, sig)
		if len(d.window) > doomLoopAlternatingThreshold {
			d.window = d.window[len(d.window)-doomLoopAlternatingThreshold:]
		}
		windowTripped := isDoomLoopWindow(d.window)

		churnTripped := false
		if isFileEditTool(sig.name) && targetPath != "" {
			if targetPath == d.lastEditPath {
				d.editChurnCount++
			} else {
				d.lastEditPath = targetPath
				d.editChurnCount = 1
			}
			if d.editChurnCount >= doomLoopEditChurnThreshold {
				churnTripped = true
			}
		} else {
			d.lastEditPath = ""
			d.editChurnCount = 0
		}
		return windowTripped || churnTripped

	case protocol.EventKindToolEnd:
		isErr, ok := extractToolEndIsError(payload)
		if !ok {
			return false
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if isErr {
			d.errorStreak++
			return d.errorStreak >= doomLoopErrorStreakThreshold
		}
		d.errorStreak = 0
		return false

	default:
		return false
	}
}

func (d *DoomLoopDetector) ResetWindow() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.window = d.window[:0]
	d.lastEditPath = ""
	d.editChurnCount = 0
	d.errorStreak = 0
}

func extractToolCallInfo(payload json.RawMessage) (toolCallSignature, string, bool) {
	var raw struct {
		Name       string          `json:"name"`
		Args       json.RawMessage `json:"args"`
		Input      json.RawMessage `json:"input"`
		Path       string          `json:"path"`
		FilePath   string          `json:"file_path"`
		TargetFile string          `json:"target_file"`
	}
	if len(payload) == 0 || json.Unmarshal(payload, &raw) != nil || raw.Name == "" {
		return toolCallSignature{}, "", false
	}
	args := bytes.TrimSpace(raw.Args)
	if len(args) == 0 {
		args = bytes.TrimSpace(raw.Input)
	}
	target := extractTargetFilePath(args)
	if target == "" {
		target = firstNonEmptyPath(raw.Path, raw.FilePath, raw.TargetFile)
	}
	if target != "" {
		target = filepath.Clean(target)
	}
	return toolCallSignature{
		name:     raw.Name,
		argsHash: canonicalJSONSHA256(args),
	}, target, true
}

func extractTargetFilePath(rawArgs []byte) string {
	if len(rawArgs) == 0 {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(rawArgs, &fields) != nil || len(fields) == 0 {
		return ""
	}
	for _, key := range []string{"path", "file_path", "target_file", "filePath", "targetFile", "TargetFile"} {
		if val, ok := fields[key].(string); ok {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func firstNonEmptyPath(candidates ...string) string {
	for _, c := range candidates {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func isFileEditTool(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	// Strip namespace prefixes like "mcp__fs__edit_file" or "fs:write_file".
	if idx := strings.LastIndex(lower, "__"); idx >= 0 {
		lower = lower[idx+2:]
	}
	if idx := strings.LastIndexAny(lower, ":/"); idx >= 0 {
		lower = lower[idx+1:]
	}
	switch lower {
	case "edit", "write", "multiedit", "multi_edit", "notebookedit", "notebook_edit",
		"patch", "apply_patch", "replace", "str_replace", "str_replace_editor",
		"str_replace_based_edit_tool", "edit_file", "write_file", "write_to_file",
		"create_file", "update_file", "file_edit", "file_write",
		"replace_file_content", "multi_replace_file_content", "insert_edit_into_file":
		return true
	}
	for _, token := range strings.FieldsFunc(lower, func(r rune) bool { return r == '_' || r == '-' || r == '.' }) {
		switch token {
		case "edit", "write", "patch", "replace":
			return true
		}
	}
	return false
}

func extractToolEndIsError(payload json.RawMessage) (bool, bool) {
	if len(payload) == 0 {
		return false, false
	}
	var raw struct {
		IsError    *bool `json:"isError"`
		IsErrorAlt *bool `json:"is_error"`
	}
	if json.Unmarshal(payload, &raw) != nil {
		return false, false
	}
	if raw.IsError != nil {
		return *raw.IsError, true
	}
	if raw.IsErrorAlt != nil {
		return *raw.IsErrorAlt, true
	}
	// Canonical ToolEventPayload omits isError when false (omitempty).
	var obj map[string]json.RawMessage
	if json.Unmarshal(payload, &obj) == nil && len(obj) > 0 {
		return false, true
	}
	return false, false
}

func canonicalJSONSHA256(raw []byte) string {
	var canonical []byte
	if len(raw) == 0 {
		canonical = []byte("null")
	} else {
		var val any
		if err := json.Unmarshal(raw, &val); err == nil {
			if encoded, mErr := json.Marshal(val); mErr == nil {
				canonical = encoded
			}
		}
		if canonical == nil {
			canonical = bytes.TrimSpace(raw)
		}
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

func isDoomLoopWindow(w []toolCallSignature) bool {
	n := len(w)
	if n >= doomLoopIdenticalThreshold {
		last := w[n-1]
		identical := true
		for i := n - doomLoopIdenticalThreshold; i < n-1; i++ {
			if w[i] != last {
				identical = false
				break
			}
		}
		if identical {
			return true
		}
	}
	if n >= doomLoopAlternatingThreshold {
		a, b := w[n-6], w[n-5]
		if a != b && w[n-4] == a && w[n-3] == b && w[n-2] == a && w[n-1] == b {
			return true
		}
	}
	return false
}

// RunGuardrails coordinates hard budget cutoffs and doom-loop auto-correction /
// termination for a single daemon run execution.
type RunGuardrails struct {
	// Only the main turn feeds this observer. Session creation alone does not confirm delivery.
	promptAccepted bool
	budget         *BudgetTracker
	doomLoop       *DoomLoopDetector
	session        agent.Session
	steerable      agent.SteerableSession

	mu          sync.Mutex
	steeredOnce bool
	trippedCode string
	trippedMsg  string
	steerWG     sync.WaitGroup
}

func NewRunGuardrails(cfg protocol.AgentExecutionConfig, session agent.Session, steerable agent.SteerableSession) *RunGuardrails {
	return &RunGuardrails{
		budget:    NewBudgetTracker(cfg.MaxRunTokens, cfg.MaxRunCostUSD),
		doomLoop:  NewDoomLoopDetector(cfg.DoomLoopProtection),
		session:   session,
		steerable: steerable,
	}
}

func (g *RunGuardrails) trip(code, message string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	first := g.trippedCode == ""
	if first {
		g.trippedCode = code
		g.trippedMsg = message
	}
	session := g.session
	g.mu.Unlock()

	if first && session != nil {
		session.Cancel()
	}
}

// OnUsage evaluates the updated budget snapshot and cancels the session if the
// agent's single-run token or cost budget has been exceeded.
func (g *RunGuardrails) OnUsage(snapshot protocol.UsageSnapshot) bool {
	if g == nil {
		return false
	}
	exceeded, sumTokens, sumCost := g.budget.Record(snapshot)
	if !exceeded {
		return false
	}
	g.trip(FailureCodeRunBudgetExceeded, fmt.Sprintf("single-run budget exceeded (tokens=%d, cost_usd=%.6f)", sumTokens, sumCost))
	return true
}

// OnEvent inspects a canonical run event for doom-loop patterns. On the first
// trip of a live steerable session, it resets the window and dispatches a live
// steering correction asynchronously so event draining never blocks. Otherwise,
// or on a second trip, it cancels the session with FailureCodeRunDoomLoop.
func (g *RunGuardrails) OnEvent(ctx context.Context, kind string, payload json.RawMessage) (terminated bool) {
	if g == nil {
		return false
	}
	if !g.promptAccepted {
		event := protocol.NormalizeRunEvent(kind, payload)
		g.promptAccepted = event.Tool != nil || event.Text != nil && (event.Text.Delta != "" || event.Text.Text != "" || len(event.Text.Texts) > 0 || len(event.Text.Thinkings) > 0)
	}
	if !g.doomLoop.InspectEvent(kind, payload) {
		return false
	}

	g.mu.Lock()
	ss := g.steerable
	canSteer := !g.steeredOnce && g.trippedCode == "" && ss != nil && ss.IsSteerable()
	if canSteer {
		g.steeredOnce = true
		g.doomLoop.ResetWindow()
		g.steerWG.Add(1)
		g.mu.Unlock()
		go func() {
			defer g.steerWG.Done()
			steerCtx, cancel := context.WithTimeout(ctx, steerWait(ss))
			defer cancel()
			_, _ = ss.Steer(steerCtx, uuid.NewString(), doomLoopCorrectionMessage)
		}()
		return false
	}
	g.mu.Unlock()

	g.trip(FailureCodeRunDoomLoop, "doom-loop detected: repeated tool calls without progress")
	return true
}

func (g *RunGuardrails) Wait() {
	if g != nil {
		g.steerWG.Wait()
	}
}

func (g *RunGuardrails) Tripped() (code, message string) {
	if g == nil {
		return "", ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trippedCode, g.trippedMsg
}
