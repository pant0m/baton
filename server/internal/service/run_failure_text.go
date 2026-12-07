package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
)

const (
	runModelUnavailable         = "run failed (the model is not available in the runtime's CLI)"
	runThinkingLevelUnsupported = "run failed (the thinking level is not available for the model)"
	runModelUnresponsive        = "run failed (the model did not respond in time; check the model name and the provider, then retry)"
	runContextExhausted         = "run failed (the conversation no longer fits the model's context window)"
	runContentFiltered          = "run failed (the model provider refused the content)"
)

// The model checks name what a person has to change. The values come from the server's own
// records, never from the executor's message, and each has a strict shape so clients can read
// them back out of the stored text.
var (
	runModelName       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:@\[\]-]{0,199}$`)
	runThinkingName    = regexp.MustCompile(`^[a-z]{1,16}$`)
	runModelDetail     = regexp.MustCompile(`^run failed \(model "([A-Za-z0-9][A-Za-z0-9_./:@\[\]-]{0,199})" is not available in ([^()"]{1,64}?) on ([^"\n]{1,100})\)$`)
	runThinkingDetail  = regexp.MustCompile(`^run failed \(thinking level "([a-z]{1,16})" is not available for model "([A-Za-z0-9][A-Za-z0-9_./:@\[\]-]{0,199})" in ([^()"]{1,64}?) on ([^"\n]{1,100})\)$`)
	maxRunMachineRunes = 100
)

func isDetailedModelFailure(stored string) bool {
	return runModelDetail.MatchString(stored) || runThinkingDetail.MatchString(stored)
}

// modelFailureMessage names the model, thinking level, CLI and machine of a run that failed one of
// the model checks, or returns the plain text when one of them is unknown.
func (s *RunService) modelFailureMessage(ctx context.Context, wsID, runID uuid.UUID, code string) string {
	plain := failureMessageForCode(code)
	run, err := s.getRunScope(ctx, wsID, runID)
	if err != nil || !run.RuntimeID.Valid {
		return plain
	}
	model, level := run.EffectiveModel, run.EffectiveThinkingLevel
	if model == "" || code == agent.FailureCodeThinkingLevelUnsupported && level == "" {
		configured, err := s.queries.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: run.AgentID})
		if err != nil {
			return plain
		}
		if model == "" {
			model = configured.Model
		}
		if level == "" {
			level = configured.ThinkingLevel
		}
	}
	runtime, err := s.queries.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: run.RuntimeID.Bytes})
	if err != nil {
		return plain
	}
	cli := runtime.CliKind
	if engine, ok := agent.LookupEngine(runtime.CliKind); ok && engine.DisplayName != "" {
		cli = engine.DisplayName
	}
	machine := runtime.CustomMachineName
	if strings.TrimSpace(machine) == "" {
		machine = runtime.MachineName
	}
	machine = runMachineLabel(machine)
	model = strings.TrimSpace(model)
	if !runModelName.MatchString(model) || machine == "" || strings.ContainsAny(cli, "()\"") {
		return plain
	}
	var message string
	if code == agent.FailureCodeThinkingLevelUnsupported {
		if !runThinkingName.MatchString(level) {
			return plain
		}
		message = fmt.Sprintf("run failed (thinking level %q is not available for model %q in %s on %s)", level, model, cli, machine)
	} else {
		message = fmt.Sprintf("run failed (model %q is not available in %s on %s)", model, cli, machine)
	}
	if !isDetailedModelFailure(message) {
		return plain
	}
	return message
}

// runMachineLabel keeps a machine name to one short line without quotes.
func runMachineLabel(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if runes := []rune(name); len(runes) > maxRunMachineRunes {
		name = string(runes[:maxRunMachineRunes])
	}
	return strings.TrimSpace(name)
}

// namedFailureKind is the retry kind a failure code fixes regardless of what the executor sent.
func namedFailureKind(code string) string {
	switch code {
	case agent.FailureCodeRateLimited:
		return agent.FailureTransient
	case agent.FailureCodeQuotaExceeded:
		return agent.FailurePermanent
	}
	return agent.FailureKindForCode(code)
}
