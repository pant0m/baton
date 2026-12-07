package agent

import (
	"fmt"
	"slices"
	"strings"

	"baton/server/pkg/protocol"
)

// ModelChecker is implemented by adapters whose ListModels answer is the CLI's own list of the
// models it runs, so a model outside a non-empty answer cannot start. Adapters whose list is
// partial, filtered, or not produced by the CLI do not implement it: for them a model the list
// does not name is unknown, not unsupported.
type ModelChecker interface {
	// ModelCheckForm returns the model and thinking level the way the CLI receives them for a
	// run with these agent variables, and false when a catalog discovered with the executor's own
	// environment does not decide what such a run may use.
	ModelCheckForm(model, thinkingLevel string, envVars map[string]string) (cliModel, cliLevel string, ok bool)
}

// ModelCheckError rejects a run whose model or thinking level a verified catalog does not offer.
type ModelCheckError struct {
	Code   string // FailureCodeModelUnavailable or FailureCodeThinkingLevelUnsupported
	Model  string
	Level  string
	Reason string // the CLI's own explanation for a model it names but cannot run
}

func (e *ModelCheckError) Error() string {
	if e.Code == FailureCodeThinkingLevelUnsupported {
		return fmt.Sprintf("thinking level %q is not available for model %q", e.Level, e.Model)
	}
	if e.Reason != "" {
		return fmt.Sprintf("model not available: %q (%s)", e.Model, e.Reason)
	}
	return fmt.Sprintf("model not available: %q is not in the CLI's model list", e.Model)
}

// CheckModel compares a model and thinking level, both already in the CLI's form, with a catalog
// the CLI itself answered. A catalog without usable models decides nothing. An empty model is the
// CLI's default; only its thinking level is checked, against the catalog's default model.
func CheckModel(catalog protocol.ListModelsResponse, model, level string) error {
	if len(catalog.Models) == 0 {
		return nil
	}
	model = strings.TrimSpace(model)
	lookup := model
	if lookup == "" {
		lookup = strings.TrimSpace(catalog.DefaultModel)
	}
	entry, found := findModel(catalog.Models, lookup)
	if model != "" && !found {
		for _, unavailable := range catalog.Unavailable {
			if strings.EqualFold(unavailable.ID, model) {
				return &ModelCheckError{Code: FailureCodeModelUnavailable, Model: model, Reason: strings.TrimSpace(unavailable.Reason)}
			}
		}
		return &ModelCheckError{Code: FailureCodeModelUnavailable, Model: model}
	}
	level = strings.TrimSpace(level)
	if found && level != "" && len(entry.ThinkingLevels) > 0 && !slices.Contains(entry.ThinkingLevels, level) {
		return &ModelCheckError{Code: FailureCodeThinkingLevelUnsupported, Model: lookup, Level: level}
	}
	return nil
}

// findModel accepts a listed ID or the model ID that a listed alias resolves to. Case is ignored
// so the check never refuses a spelling the CLI may still accept.
func findModel(models []protocol.RuntimeModel, model string) (protocol.RuntimeModel, bool) {
	if model == "" {
		return protocol.RuntimeModel{}, false
	}
	for _, entry := range models {
		if strings.EqualFold(entry.ID, model) || entry.ModelID != "" && strings.EqualFold(entry.ModelID, model) {
			return entry, true
		}
	}
	return protocol.RuntimeModel{}, false
}
