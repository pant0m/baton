package agent

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestKindConstantsNameEveryEngine(t *testing.T) {
	kinds := []string{
		KindPi, KindClaude, KindCodex, KindGrok, KindPraisonAI, KindOpenCode, KindGemini, KindCursor,
		KindQwen, KindCopilot, KindCline, KindAmp, KindKiro, KindAntigravity,
		KindKimi, KindTraeCLI, KindQoder, KindQoderCLICN, KindCodeBuddy, KindCodeArts, KindDevEco,
		KindZCode, KindMCode, KindDSH, KindQwenPaw, KindOMP, KindHermes,
		KindOpenClaw, KindZeroClaw, KindDroid, KindDevin, KindReasonix, KindDim, KindMuse,
	}
	if len(kinds) != 34 {
		t.Fatalf("len(kinds) = %d, want 34", len(kinds))
	}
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
		"claude", "codex", "opencode", "gemini", "antigravity", "cursor_cli", "pi", "omp",
		"kimi", "hermes", "traecli", "qoder", "qoderclicn", "codebuddy", "codearts",
		"deveco", "zcode", "mcode", "dsh", "qwenpaw", "reasonix", "dim", "muse",
		"grok", "qwen", "copilot", "cline", "amp", "kiro", "praisonai",
		"droid", "devin", "openclaw", "zeroclaw",
	}
	got := PreferredChiefOrder()
	if !slices.Equal(got, want) {
		t.Fatalf("PreferredChiefOrder() = %v, want %v", got, want)
	}
	sortedGot := slices.Clone(got)
	sortedAll := EngineKinds()
	slices.Sort(sortedGot)
	slices.Sort(sortedAll)
	if !slices.Equal(sortedGot, sortedAll) {
		t.Fatalf("PreferredChiefOrder() is not a permutation of EngineKinds(): got %v, all %v", sortedGot, sortedAll)
	}
}

func TestSkillDirsAndSource(t *testing.T) {
	dirs := DefaultSkillScanDirs("/home/user")
	for _, want := range []string{
		filepath.Join("/home/user", ".kimi", "skills"),
		filepath.Join("/home/user", ".qoder", "skills"),
		filepath.Join("/home/user", ".omp", "agent", "skills"),
		filepath.Join("/home/user", ".trae", "skills"),
	} {
		if !slices.Contains(dirs, want) {
			t.Errorf("DefaultSkillScanDirs missing %q: %v", want, dirs)
		}
	}
	for dir, want := range map[string]string{
		"/home/user/.kimi/skills":       KindKimi,
		"/home/user/.qoder/skills":      KindQoder,
		"/home/user/.omp/agent/skills":  KindOMP,
		"/home/user/.trae/skills":       KindTraeCLI,
		"/home/user/.pi/agent/skills":   KindPi,
		"/home/user/.claude/skills":     KindClaude,
		"/home/user/custom/my-skills":   "local",
	} {
		if got := SkillDirSource(dir); got != want {
			t.Errorf("SkillDirSource(%q) = %q, want %q", dir, got, want)
		}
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
