//go:build real_agent_smoke

package pi

import (
	"os"
	"testing"
)

func TestRealPiSmoke(t *testing.T) {
	if os.Getenv("BATON_RUN_REAL_AGENT_SMOKE") != "1" {
		t.Skip("set BATON_RUN_REAL_AGENT_SMOKE=1 to probe the installed Pi")
	}
	info, err := (Adapter{}).Probe(t.Context())
	if err != nil || !info.Available || info.Version != "1.6.1" {
		t.Fatalf("expected Pi 1.6.1: %+v, %v", info, err)
	}
}
