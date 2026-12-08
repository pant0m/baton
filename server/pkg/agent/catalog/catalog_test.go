package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/pi"
)

func TestEveryEngineHasAnAdapter(t *testing.T) {
	t.Parallel()
	if len(constructors) != len(agent.Engines()) {
		t.Fatalf("catalog has %d constructors for %d engines", len(constructors), len(agent.Engines()))
	}
	for _, engine := range agent.Engines() {
		if _, ok := constructors[engine.Kind]; !ok {
			t.Fatalf("engine %q has no registered constructor", engine.Kind)
		}
		adapter, err := New(engine.Kind, Options{Binary: "/opt/" + engine.DefaultBinary})
		if err != nil || adapter.Kind() != engine.Kind {
			t.Fatalf("New(%q) = %v, %v", engine.Kind, adapter, err)
		}
		if got := agent.MustEngine(adapter.Kind()); got.Kind != engine.Kind || got.DisplayName != engine.DisplayName {
			t.Errorf("adapter %q resolves to engine %+v", adapter.Kind(), got)
		}
		if engine.BinaryFlag == "" || engine.BinaryEnv == "" || engine.DisplayName == "" || engine.DefaultBinary == "" {
			t.Errorf("engine %q is missing descriptor fields: %+v", engine.Kind, engine)
		}
	}
	wantOrder := []string{
		agent.KindPi, agent.KindClaude, agent.KindCodex, agent.KindGrok, agent.KindPraisonAI,
		agent.KindOpenCode, agent.KindGemini, agent.KindCursor, agent.KindQwen, agent.KindCopilot,
		agent.KindCline, agent.KindAmp, agent.KindKiro, agent.KindAntigravity,
		agent.KindKimi, agent.KindTraeCLI, agent.KindQoder, agent.KindQoderCLICN,
		agent.KindCodeBuddy, agent.KindCodeArts, agent.KindDevEco, agent.KindZCode,
		agent.KindMCode, agent.KindDSH, agent.KindQwenPaw, agent.KindOMP,
		agent.KindHermes, agent.KindOpenClaw, agent.KindZeroClaw, agent.KindDroid,
		agent.KindDevin, agent.KindReasonix, agent.KindDim, agent.KindMuse,
	}
	if !slices.Equal(agent.EngineKinds(), wantOrder) {
		t.Fatalf("engine order = %v, want %v", agent.EngineKinds(), wantOrder)
	}
}

func TestNewPassesOptions(t *testing.T) {
	t.Parallel()
	adapter, err := New(agent.KindPi, Options{Binary: "/bin/pi", LocalUserConfigDir: "/cfg"})
	if err != nil {
		t.Fatal(err)
	}
	if got := adapter.(pi.Adapter); got.BinaryPath != "/bin/pi" || got.LocalUserConfigDir != "/cfg" {
		t.Fatalf("pi adapter = %+v", got)
	}
}

func TestProfileWrapperPrependsFixedArgsAndMergesEnv(t *testing.T) {
	t.Parallel()
	outFile := filepath.Join(t.TempDir(), "captured.txt")
	bin := filepath.Join(t.TempDir(), "copilot")
	script := "#!/bin/sh\nprintf 'ARGS=%s\\nA=%s\\nB=%s\\n' \"$*\" \"$PROFILE_A\" \"$PROFILE_B\" > " + outFile + "\nprintf 'ok\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	adapter, err := New(agent.KindCopilot, Options{
		Binary:    bin,
		FixedArgs: []string{"--fixed-one", "--fixed-two"},
		EnvOverrides: map[string]string{
			"PROFILE_A": "from-profile",
			"PROFILE_B": "overridden-default",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	sess, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:    t.TempDir(),
		Prompt:     "hello",
		CustomArgs: []string{"--run-arg"},
		EnvVars:    map[string]string{"PROFILE_B": "from-run"},
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range sess.Events() {
	}
	for range sess.Usage() {
	}
	for range sess.SessionID() {
	}
	if _, err := sess.Wait(); err != nil {
		t.Fatal(err)
	}

	captured, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(captured)
	if !strings.Contains(got, "--fixed-one --fixed-two --run-arg") {
		t.Fatalf("expected FixedArgs prepended before CustomArgs, got:\n%s", got)
	}
	if !strings.Contains(got, "A=from-profile\nB=from-run") {
		t.Fatalf("expected EnvOverrides merged beneath RunOptions.EnvVars, got:\n%s", got)
	}
}

func TestUnknownKindIsAnError(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"", "missing-engine", "Codex", "codex "} {
		if adapter, err := New(kind, Options{}); err == nil || adapter != nil {
			t.Fatalf("New(%q) = %v, %v; want an error without a fallback adapter", kind, adapter, err)
		}
	}
}
