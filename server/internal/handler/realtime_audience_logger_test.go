package handler_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestHandlerSuppressesOwnerlessChatRunEventWithWarning(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	run := f.bundle.Run
	// Model a run whose owner lookup returns no chat row.
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET issue_id = NULL, chat_id = gen_random_uuid(),
		chat_turn_seq = 1 WHERE workspace_id = $1 AND id = $2`, f.ws, run.ID); err != nil {
		t.Fatal(err)
	}
	conn := openRealtime(t, f.projectFixture)
	before := f.server.Logs.String()
	in, err := json.Marshal(protocol.StartRunRequest{RuntimeID: run.RuntimeID, Generation: run.Generation})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/"+run.ID.String()+"/start", string(in), f.ws.String())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start chat run = %d %s", resp.StatusCode, body)
	}
	f.server.Realtime.Publish(f.ws, nil, []byte(`{"type":"sentinel","workspace_id":"`+f.ws.String()+`","actor":{},"payload":{}}`))
	expectRealtime(t, conn, f.ws, "sentinel")
	logs := strings.TrimPrefix(f.server.Logs.String(), before)
	var warnings []string
	for line := range strings.SplitSeq(logs, "\n") {
		if strings.Contains(line, "level=WARN") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "suppress chat run event without owner") ||
		!strings.Contains(warnings[0], run.ID.String()) {
		t.Fatalf("expected one warning for run %s, got %q", run.ID, logs)
	}
}
