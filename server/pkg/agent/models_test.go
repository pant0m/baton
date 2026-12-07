package agent

import (
	"errors"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func testCatalog() protocol.ListModelsResponse {
	return protocol.ListModelsResponse{
		DefaultModel: "grok-4.7",
		Models: []protocol.RuntimeModel{
			{ID: "grok-4.7", ModelID: "grok-4.7", Name: "Grok 4.7"},
			{ID: "opus", ModelID: "claude-opus-5-5", Name: "Opus 5.5", ThinkingLevels: []string{"low", "medium", "high"}},
			{ID: "sonnet", ModelID: "claude-sonnet-5-5", Name: "Sonnet 5.5"},
		},
		Unavailable: []protocol.UnavailableModel{
			{ID: "claude-fable-5-2", Name: "Fable 5.2", Reason: "Requires a newer version of Claude Code"},
		},
	}
}

func TestCheckModelAcceptsListedIDsAndAliases(t *testing.T) {
	for _, model := range []string{"grok-4.7", "opus", "claude-opus-5-5", "Claude-Opus-5-5", "sonnet", ""} {
		if err := CheckModel(testCatalog(), model, ""); err != nil {
			t.Errorf("CheckModel(%q) = %v, want accepted", model, err)
		}
	}
}

func TestCheckModelRejectsAModelOutsideAVerifiedCatalog(t *testing.T) {
	err := CheckModel(testCatalog(), "grok-9-preview", "")
	var check *ModelCheckError
	if !errors.As(err, &check) || check.Code != FailureCodeModelUnavailable || check.Model != "grok-9-preview" || check.Reason != "" {
		t.Fatalf("CheckModel = %#v, want model_unavailable for grok-9-preview", err)
	}
	if ClassifyFailureCode(err.Error()) != FailureCodeModelUnavailable || ClassifyFailure(err.Error()) != FailurePermanent {
		t.Fatalf("message %q must classify as a permanent model_unavailable failure", err)
	}
}

func TestCheckModelReportsTheCLIReasonForAnUnavailableModel(t *testing.T) {
	err := CheckModel(testCatalog(), "claude-fable-5-2", "")
	var check *ModelCheckError
	if !errors.As(err, &check) || check.Code != FailureCodeModelUnavailable || check.Reason != "Requires a newer version of Claude Code" {
		t.Fatalf("CheckModel = %#v, want the CLI's reason", err)
	}
	if !strings.Contains(err.Error(), "Requires a newer version of Claude Code") {
		t.Fatalf("message %q lacks the CLI's reason", err)
	}
}

func TestCheckModelNeverRejectsWithAnEmptyCatalog(t *testing.T) {
	if err := CheckModel(protocol.ListModelsResponse{}, "anything-at-all", "max"); err != nil {
		t.Fatalf("CheckModel(empty catalog) = %v, want accepted", err)
	}
	onlyUnavailable := protocol.ListModelsResponse{Unavailable: []protocol.UnavailableModel{{ID: "claude-fable-5-2", Reason: "Requires a newer version"}}}
	if err := CheckModel(onlyUnavailable, "claude-fable-5-2", ""); err != nil {
		t.Fatalf("CheckModel(only unavailable rows) = %v, want accepted", err)
	}
}

func TestCheckModelThinkingLevels(t *testing.T) {
	if err := CheckModel(testCatalog(), "opus", "high"); err != nil {
		t.Fatalf("listed level rejected: %v", err)
	}
	// A model that lists no levels leaves every level to the CLI.
	if err := CheckModel(testCatalog(), "sonnet", "max"); err != nil {
		t.Fatalf("level of a model without listed levels rejected: %v", err)
	}
	// An empty model is the catalog's default model.
	if err := CheckModel(testCatalog(), "", "max"); err != nil {
		t.Fatalf("level of a default model without listed levels rejected: %v", err)
	}
	err := CheckModel(testCatalog(), "claude-opus-5-5", "max")
	var check *ModelCheckError
	if !errors.As(err, &check) || check.Code != FailureCodeThinkingLevelUnsupported || check.Model != "claude-opus-5-5" || check.Level != "max" {
		t.Fatalf("CheckModel = %#v, want thinking_level_unsupported", err)
	}
}
