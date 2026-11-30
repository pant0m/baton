package catalog

import (
	"slices"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/pi"
)

func TestEveryEngineHasAnAdapter(t *testing.T) {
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
	if !slices.Equal(agent.EngineKinds(), []string{agent.KindPi, agent.KindClaude, agent.KindCodex, agent.KindGrok, agent.KindPraisonAI, agent.KindOpenCode, agent.KindGemini, agent.KindCursor, agent.KindQwen, agent.KindCopilot, agent.KindCline, agent.KindAmp, agent.KindKiro, agent.KindAntigravity}) {
		t.Fatalf("engine order = %v", agent.EngineKinds())
	}
}

func TestNewPassesOptions(t *testing.T) {
	adapter, err := New(agent.KindPi, Options{Binary: "/bin/pi", LocalUserConfigDir: "/cfg"})
	if err != nil {
		t.Fatal(err)
	}
	if got := adapter.(pi.Adapter); got.BinaryPath != "/bin/pi" || got.LocalUserConfigDir != "/cfg" {
		t.Fatalf("pi adapter = %+v", got)
	}
}

func TestUnknownKindIsAnError(t *testing.T) {
	for _, kind := range []string{"", "missing-engine", "Codex", "codex "} {
		if adapter, err := New(kind, Options{}); err == nil || adapter != nil {
			t.Fatalf("New(%q) = %v, %v; want an error without a fallback adapter", kind, adapter, err)
		}
	}
}
