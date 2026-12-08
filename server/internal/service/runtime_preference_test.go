package service

import (
	"testing"

	"baton/server/pkg/agent"
)

func TestChiefRuntimeProviderPreference(t *testing.T) {
	t.Parallel()
	first, second := agent.KindClaude, agent.KindCodex
	runtimes := []Runtime{{CLIKind: second}, {CLIKind: first}}
	for _, tc := range []struct{ firstStatus, secondStatus, want string }{
		{"not_ready", "ready", second},
		{"not_ready", "", second},
		{"", "ready", second},
		{"", "", first},
		{"ready", "ready", first},
		{"not_ready", "not_ready", first},
	} {
		got := selectPreferredChiefRuntime(runtimes, map[string]string{first: tc.firstStatus, second: tc.secondStatus})
		if got.CLIKind != tc.want {
			t.Errorf("statuses %q and %q: selected %s, want %s", tc.firstStatus, tc.secondStatus, got.CLIKind, tc.want)
		}
	}
}
