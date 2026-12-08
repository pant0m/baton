//go:build real_agent_smoke

package pi

import (
	"os"
	"testing"
)

func TestRealPiSmoke(t *testing.T) {
	t.Parallel()
	if os.Getenv("BATON_RUN_REAL_AGENT_SMOKE") != "1" {
		t.Skip("set BATON_RUN_REAL_AGENT_SMOKE=1 to probe the installed Pi")
	}
	info, err := (Adapter{}).Probe(t.Context())
	if err != nil || !info.Available || info.Version == "" || !info.MidRunInput {
		t.Fatalf("expected available Pi with version and mid-run input: %+v, %v", info, err)
	}
	t.Logf("Pi %s available (mid_run_input=%t)", info.Version, info.MidRunInput)
}
