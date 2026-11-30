package agent

import (
	"slices"
	"testing"
)

func TestKindConstantsNameEveryEngine(t *testing.T) {
	kinds := []string{KindPi, KindClaude, KindCodex, KindGrok, KindPraisonAI, KindOpenCode, KindGemini, KindCursor, KindQwen, KindCopilot, KindCline, KindAmp, KindKiro, KindAntigravity}
	if !slices.Equal(EngineKinds(), kinds) {
		t.Fatalf("EngineKinds() = %v, want %v", EngineKinds(), kinds)
	}
	for _, kind := range kinds {
		if engine := MustEngine(kind); engine.Kind != kind || engine.DisplayName == "" || engine.DefaultBinary == "" {
			t.Errorf("MustEngine(%q) = %+v", kind, engine)
		}
	}
	if engine := MustEngine(KindClaude); engine.DisplayName != "Claude Code" {
		t.Errorf("Claude display name = %q, want the product name Claude Code", engine.DisplayName)
	}
}

func TestPreferredChiefOrder(t *testing.T) {
	want := []string{
		"claude", "codex", "opencode", "gemini", "antigravity", "cursor_cli", "pi", "grok",
		"qwen", "copilot", "cline", "amp", "kiro", "praisonai",
	}
	if got := PreferredChiefOrder(); !slices.Equal(got, want) {
		t.Fatalf("PreferredChiefOrder() = %v, want %v", got, want)
	}
}

func TestMustEnginePanicsOnUnknownKind(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("MustEngine(unknown) did not panic")
		}
	}()
	MustEngine("missing-engine")
}
