package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

const (
	maxPluginHookTimeoutSeconds = 600
	maxPluginHooksFileBytes     = 512 << 10
	pluginHookReviewTurnTimeout = 5 * time.Minute
)

// effectiveVerificationCheck binds a deterministic check to its per-check
// blocking, repair-loop, and environment policy so project checks and bridged
// plugin hooks can coexist cleanly without conflating advisory and blocking gates.
type effectiveVerificationCheck struct {
	Check          protocol.VerificationCheck
	BlockOnFailure bool
	TriggerRepair  bool
	ExtraEnv       map[string]string
	// Source is protocol.VerificationSourceIssue for an issue's done checks.
	Source string
}

type effectiveVerificationPolicy struct {
	Checks            []effectiveVerificationCheck
	MaxRepairAttempts int
}

type pluginPromptHook struct {
	PluginName  string
	Event       string
	Text        string
	When        string
	EnforceTurn bool
}

type extractedPluginHooks struct {
	Checks      []effectiveVerificationCheck
	PromptHooks []pluginPromptHook
	// RequiredEvidence lists checks a plugin declares without a command: a
	// code-changing run then needs a passing command check from elsewhere.
	RequiredEvidence []requiredEvidenceCheck
}

func (h extractedPluginHooks) hasEnforcedPromptTurns() bool {
	for _, p := range h.PromptHooks {
		if p.EnforceTurn {
			return true
		}
	}
	return false
}

func (h extractedPluginHooks) hasBlockingChecks() bool {
	for _, c := range h.Checks {
		if c.BlockOnFailure {
			return true
		}
	}
	return false
}

type rawPluginHookMatcherGroup struct {
	Matcher string            `json:"matcher"`
	Hooks   []json.RawMessage `json:"hooks"`
}

type rawPluginHookEntry struct {
	Type           string `json:"type"`
	Name           string `json:"name"`
	Command        string `json:"command"`
	Prompt         string `json:"prompt"`
	Description    string `json:"description"`
	When           string `json:"when"`
	Timeout        int    `json:"timeout"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	BlockOnFailure *bool  `json:"block_on_failure"`
	Blocking       *bool  `json:"blocking"`
	EnforceTurn    bool   `json:"enforce_turn"`
}

// extractPluginHooks parses PreComplete and Stop hooks from staged plugins in a
// deterministic, prefix-cache-friendly order.
//
// Deduplication contract:
//   - PreComplete is a Baton Harness lifecycle event and is ALWAYS bridged on
//     every engine (including engines with native hook support).
//   - Stop is bridged on all engines where nativeHooks is false; engines with
//     nativeHooks == true execute Stop hooks natively via plugin dir loading,
//     so skipping Stop here prevents double execution.
func extractPluginHooks(plugins []agent.StagedPlugin, nativeHooks bool) extractedPluginHooks {
	if len(plugins) == 0 {
		return extractedPluginHooks{}
	}

	sorted := slices.Clone(plugins)
	slices.SortFunc(sorted, func(a, b agent.StagedPlugin) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})

	var out extractedPluginHooks
	seenCheckNames := make(map[string]int)

	for _, plugin := range sorted {
		rawHooks := loadPluginHooksJSON(plugin)
		if len(rawHooks) == 0 {
			continue
		}
		events := parsePluginHookEventMap(rawHooks)
		if len(events) == 0 {
			continue
		}

		pSlug := pluginSlug(plugin.Name)
		pName := strings.TrimSpace(plugin.Name)
		if pName == "" {
			pName = pSlug
		}

		for _, eventName := range []string{"PreComplete", "Stop"} {
			if eventName == "Stop" && nativeHooks {
				continue
			}
			rawEvent, ok := events[eventName]
			if !ok {
				continue
			}
			entries := decodePluginHookEntries(rawEvent)
			for idx, entry := range entries {
				typ := strings.ToLower(strings.TrimSpace(entry.Type))
				cmd := strings.TrimSpace(entry.Command)
				promptText := strings.TrimSpace(entry.Prompt)
				desc := strings.TrimSpace(entry.Description)
				when := strings.TrimSpace(entry.When)

				switch {
				case (typ == "command" || typ == "check" || typ == "") && cmd != "":
					preparedCmd := preparePluginHookCommand(cmd, plugin.DirPath)
					baseName := buildPluginHookCheckName(pSlug, eventName, entry.Name, idx+1)
					checkName := uniqueHookCheckName(baseName, seenCheckNames)

					timeout := entry.TimeoutSeconds
					if timeout <= 0 {
						timeout = entry.Timeout
					}
					if timeout <= 0 {
						timeout = int(defaultVerificationTimeout / time.Second)
					}
					if timeout > maxPluginHookTimeoutSeconds {
						timeout = maxPluginHookTimeoutSeconds
					}

					blockOnFailure := eventName == "PreComplete"
					if entry.BlockOnFailure != nil {
						blockOnFailure = *entry.BlockOnFailure
					} else if entry.Blocking != nil {
						blockOnFailure = *entry.Blocking
					}

					var extraEnv map[string]string
					if strings.TrimSpace(plugin.DirPath) != "" {
						extraEnv = map[string]string{"CLAUDE_PLUGIN_ROOT": plugin.DirPath}
					}

					out.Checks = append(out.Checks, effectiveVerificationCheck{
						Check: protocol.VerificationCheck{
							Name:           checkName,
							Command:        preparedCmd,
							TimeoutSeconds: timeout,
							When:           when,
						},
						BlockOnFailure: blockOnFailure,
						TriggerRepair:  blockOnFailure,
						ExtraEnv:       extraEnv,
					})

				case typ == "check" && cmd == "":
					out.RequiredEvidence = append(out.RequiredEvidence, requiredEvidenceCheck{
						PluginName: pName,
						Name:       uniqueHookCheckName(buildPluginHookCheckName(pSlug, eventName, entry.Name, idx+1), seenCheckNames),
					})
					if text := cmp.Or(promptText, desc); text != "" {
						out.PromptHooks = append(out.PromptHooks, pluginPromptHook{
							PluginName: pName, Event: eventName, Text: text, When: when, EnforceTurn: entry.EnforceTurn,
						})
					}

				case typ == "prompt" && promptText != "":
					text := promptText
					if text == "" {
						text = desc
					}
					out.PromptHooks = append(out.PromptHooks, pluginPromptHook{
						PluginName:  pName,
						Event:       eventName,
						Text:        text,
						When:        when,
						EnforceTurn: entry.EnforceTurn,
					})
				}
			}
		}
	}

	return out
}

func loadPluginHooksJSON(plugin agent.StagedPlugin) json.RawMessage {
	if text, ok := nonEmptyJSONObject(plugin.HooksJSON); ok {
		return json.RawMessage(text)
	}
	if strings.TrimSpace(plugin.DirPath) == "" {
		return nil
	}
	root, err := os.OpenRoot(plugin.DirPath)
	if err != nil {
		return nil
	}
	defer root.Close()

	data, err := readSkillFile(root, "hooks/hooks.json", maxPluginHooksFileBytes)
	if err != nil {
		return nil
	}
	if text, ok := nonEmptyJSONObject(json.RawMessage(data)); ok {
		return json.RawMessage(text)
	}
	return nil
}

func parsePluginHookEventMap(raw json.RawMessage) map[string]json.RawMessage {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || len(top) == 0 {
		return nil
	}
	source := top
	if nested, ok := top["hooks"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(nested, &inner); err == nil && len(inner) > 0 {
			source = inner
		}
	}

	keys := make([]string, 0, len(source))
	for k := range source {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	events := make(map[string]json.RawMessage, 2)
	for _, k := range keys {
		canonical := canonicalPluginHookEvent(k)
		if canonical == "" {
			continue
		}
		if _, exists := events[canonical]; !exists {
			events[canonical] = source[k]
		}
	}
	return events
}

func canonicalPluginHookEvent(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "precomplete", "pre_complete", "pre-complete":
		return "PreComplete"
	case "stop":
		return "Stop"
	default:
		return ""
	}
}

func decodePluginHookEntries(raw json.RawMessage) []rawPluginHookEntry {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}

	var items []json.RawMessage
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil
		}
	case '{':
		items = []json.RawMessage{trimmed}
	default:
		return nil
	}

	var entries []rawPluginHookEntry
	for _, item := range items {
		itemTrimmed := bytes.TrimSpace(item)
		if len(itemTrimmed) == 0 || itemTrimmed[0] != '{' {
			continue
		}
		var group rawPluginHookMatcherGroup
		if err := json.Unmarshal(itemTrimmed, &group); err == nil && len(group.Hooks) > 0 {
			for _, hookRaw := range group.Hooks {
				var entry rawPluginHookEntry
				if err := json.Unmarshal(hookRaw, &entry); err == nil {
					entries = append(entries, entry)
				}
			}
			continue
		}
		var direct rawPluginHookEntry
		if err := json.Unmarshal(itemTrimmed, &direct); err == nil {
			if strings.TrimSpace(direct.Type) != "" ||
				strings.TrimSpace(direct.Command) != "" ||
				strings.TrimSpace(direct.Prompt) != "" ||
				strings.TrimSpace(direct.Description) != "" {
				entries = append(entries, direct)
			}
		}
	}
	return entries
}

// preparePluginHookCommand ensures ${CLAUDE_PLUGIN_ROOT} is expanded safely by
// the shell from the CLAUDE_PLUGIN_ROOT environment variable without splicing
// raw filesystem paths into shell syntax (avoiding whitespace splitting and
// shell metacharacter injection, including inside nested $(...) substitutions).
func preparePluginHookCommand(cmd, pluginDir string) string {
	const token = "${CLAUDE_PLUGIN_ROOT}"
	if strings.TrimSpace(pluginDir) == "" || !strings.Contains(cmd, token) {
		return cmd
	}
	type quoteFrame struct {
		inSingle   bool
		inDouble   bool
		parenDepth int
	}
	frames := []quoteFrame{{}}
	var b strings.Builder
	b.Grow(len(cmd) + 16)
	escaped := false
	for i := 0; i < len(cmd); {
		top := &frames[len(frames)-1]
		if !escaped && strings.HasPrefix(cmd[i:], token) {
			switch {
			case top.inDouble:
				b.WriteString(token)
			case top.inSingle:
				b.WriteString(`'"` + token + `"'`)
			default:
				b.WriteString(`"` + token + `"`)
			}
			i += len(token)
			continue
		}
		if !escaped && !top.inSingle && cmd[i] == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
			b.WriteString("$(")
			frames = append(frames, quoteFrame{})
			i += 2
			continue
		}
		ch := cmd[i]
		b.WriteByte(ch)
		if escaped {
			escaped = false
		} else if ch == '\\' && !top.inSingle {
			escaped = true
		} else if ch == '\'' && !top.inDouble {
			top.inSingle = !top.inSingle
		} else if ch == '"' && !top.inSingle {
			top.inDouble = !top.inDouble
		} else if !top.inSingle && !top.inDouble && len(frames) > 1 {
			if ch == '(' {
				top.parenDepth++
			} else if ch == ')' {
				if top.parenDepth == 0 {
					frames = frames[:len(frames)-1]
				} else {
					top.parenDepth--
				}
			}
		}
		i++
	}
	return b.String()
}

func buildPluginHookCheckName(pSlug, eventName, explicitName string, ordinal int) string {
	if trimmed := strings.TrimSpace(explicitName); trimmed != "" {
		return "plugin:" + pSlug + ":" + slugify(trimmed, 40, "check")
	}
	return fmt.Sprintf("plugin:%s:%s_%d", pSlug, strings.ToLower(eventName), ordinal)
}

func uniqueHookCheckName(base string, seen map[string]int) string {
	count := seen[base]
	seen[base] = count + 1
	if count == 0 {
		return base
	}
	return base + "_" + strconv.Itoa(count+1)
}

// mergeVerificationPolicy combines a project's VerificationPolicy with
// deterministic command checks bridged from active plugins.
func mergeVerificationPolicy(project *protocol.VerificationPolicy, hooks extractedPluginHooks) *effectiveVerificationPolicy {
	projectChecks := 0
	if project != nil {
		projectChecks = len(project.Checks)
	}
	if projectChecks == 0 && len(hooks.Checks) == 0 {
		return nil
	}

	checks := make([]effectiveVerificationCheck, 0, projectChecks+len(hooks.Checks))
	seen := make(map[string]bool, projectChecks+len(hooks.Checks))

	if project != nil {
		for _, c := range project.Checks {
			checks = append(checks, effectiveVerificationCheck{
				Check:          c,
				BlockOnFailure: project.BlockOnFailure,
				TriggerRepair:  true,
			})
			seen[c.Name] = true
		}
	}
	for _, hc := range hooks.Checks {
		if seen[hc.Check.Name] {
			continue
		}
		seen[hc.Check.Name] = true
		checks = append(checks, hc)
	}

	maxRepairs := 0
	if project != nil && projectChecks > 0 {
		maxRepairs = project.MaxRepairAttempts
	} else if hooks.hasBlockingChecks() {
		maxRepairs = 1
	}

	return &effectiveVerificationPolicy{
		Checks:            checks,
		MaxRepairAttempts: maxRepairs,
	}
}

// formatPluginHookInstructions builds a deterministic markdown appendix for
// system instructions so every CLI engine sees active plugin completion gates
// without breaking LLM prefix caching.
func formatPluginHookInstructions(hooks extractedPluginHooks) string {
	if len(hooks.PromptHooks) == 0 && len(hooks.Checks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Plugin Harness Gates")
	if len(hooks.PromptHooks) > 0 {
		b.WriteString("\nBefore finishing this run, satisfy the active plugin lifecycle gates below:")
		for _, h := range hooks.PromptHooks {
			meta := h.PluginName
			if strings.EqualFold(h.When, "on_code_change") {
				meta += ", on_code_change"
			}
			fmt.Fprintf(&b, "\n- [%s] (%s): %s", h.Event, meta, h.Text)
		}
	}
	if len(hooks.Checks) > 0 {
		b.WriteString("\n\nAutomated post-completion checks Baton will execute after you finish:")
		for _, c := range hooks.Checks {
			mode := "advisory"
			if c.BlockOnFailure {
				mode = "blocking"
			}
			if strings.EqualFold(c.Check.When, "on_code_change") {
				mode += ", on_code_change"
			}
			fmt.Fprintf(&b, "\n- %s (%s)", c.Check.Name, mode)
		}
	}
	return b.String()
}

func buildPluginHookReviewPrompt(active []pluginPromptHook) string {
	var b strings.Builder
	b.WriteString("Plugin lifecycle gate audit required before completion. Review your current worktree changes against EVERY enforced gate below, fix any issue directly in the worktree, and avoid posting comments or changing issue status.\n")
	for _, h := range active {
		fmt.Fprintf(&b, "\n- [%s] (%s): %s", h.Event, h.PluginName, h.Text)
	}
	b.WriteString("\n\nReply concisely confirming each gate is satisfied or summarizing the fixes applied.\n")
	return b.String()
}

// runPluginHookReviewTurn runs at most one bounded post-completion self-audit
// turn when any bridged plugin prompt hook explicitly sets enforce_turn: true.
func (d *daemon) runPluginHookReviewTurn(
	parent, ctx context.Context,
	runID uuid.UUID,
	work *workspace,
	options agent.RunOptions,
	outcome *runExecutionOutcome,
	hooks extractedPluginHooks,
	runRedactor *agent.Redactor,
	eventSeq *atomic.Int64,
) (ranReview bool) {
	if d.adapter == nil || work == nil || outcome == nil || !hooks.hasEnforcedPromptTurns() {
		return false
	}
	if outcome.Outcome != "completed" || ctx.Err() != nil {
		return false
	}

	codeChanged := hasWorktreeCodeChanges(ctx, WorkspaceConfig{AllowFileGitURLs: d.cfg.AllowFileGitURLs}, work)
	var active []pluginPromptHook
	pluginSet := make(map[string]bool)
	var pluginNames []string
	for _, h := range hooks.PromptHooks {
		if !h.EnforceTurn {
			continue
		}
		if strings.EqualFold(h.When, "on_code_change") && !codeChanged {
			continue
		}
		active = append(active, h)
		if !pluginSet[h.PluginName] {
			pluginSet[h.PluginName] = true
			pluginNames = append(pluginNames, h.PluginName)
		}
	}
	if len(active) == 0 {
		return false
	}

	callID := "baton-plugin-hook-review-1"
	toolName := "baton_plugin_hook:review"
	d.emitSyntheticEvent(parent, runID, runRedactor, eventSeq, protocol.EventKindToolStart, protocol.ToolEventPayload{
		CallID: callID,
		Name:   toolName,
		Args:   protocol.RawJSON(map[string]any{"plugins": pluginNames, "hooks_count": len(active)}),
	})

	start := time.Now()
	turnErr := d.runFollowUpTurn(
		parent, ctx, runID, options, outcome,
		buildPluginHookReviewPrompt(active),
		pluginHookReviewTurnTimeout,
		"plugin hook review turn",
		runRedactor, eventSeq,
	)
	dur := time.Since(start).Milliseconds()

	if ctx.Err() != nil || errors.Is(turnErr, context.Canceled) {
		outcome.Outcome = "cancelled"
		outcome.FinalText = ""
		return true
	}

	resultPayload := map[string]any{
		"passed":        turnErr == nil,
		"plugins":       pluginNames,
		"hooks_checked": len(active),
	}
	if turnErr != nil {
		resultPayload["error"] = sanitizeRunText(turnErr.Error(), runRedactor)
	}
	d.emitSyntheticEvent(parent, runID, runRedactor, eventSeq, protocol.EventKindToolEnd, protocol.ToolEventPayload{
		CallID:     callID,
		Name:       toolName,
		Result:     protocol.RawJSON(resultPayload),
		IsError:    turnErr != nil,
		DurationMs: &dur,
	})
	if turnErr != nil {
		outcome.Outcome = "failed"
		outcome.FailureKind = agent.FailurePermanent
		outcome.FailureCode = FailureCodeVerificationFailed
		outcome.FailureMessage = sanitizeRunText(fmt.Sprintf("enforced plugin hook review failed: %s", turnErr.Error()), runRedactor)
		outcome.FinalText = ""
	}
	return true
}
