//go:build unix

package cursor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

func TestCursorHookRelaySteerableSession(t *testing.T) {
	workDir := t.TempDir()
	hookOutFile := filepath.Join(t.TempDir(), "hook_reply.json")

	// Fake `baton` CLI that runs ForwardHookRelayFromEnv when called with `hook-relay`.
	fakeBaton := filepath.Join(t.TempDir(), "baton")
	batonScript := `#!/usr/bin/env python3
import json, os, sys, urllib.request

if sys.argv[1:] != ["hook-relay"]:
    sys.exit(2)

url = os.environ.get("BATON_HOOK_RELAY_URL", "")
tok = os.environ.get("BATON_HOOK_RELAY_TOKEN", "")
raw = sys.stdin.read().strip()
payload = json.loads(raw) if raw else {}
req = urllib.request.Request(
    url,
    data=json.dumps({
        "hook_event_name": payload.get("hook_event_name", ""),
        "conversation_id": payload.get("conversation_id", ""),
    }).encode("utf-8"),
    headers={"Authorization": "Bearer " + tok, "Content-Type": "application/json"},
    method="POST",
)
with urllib.request.urlopen(req, timeout=3) as resp:
    sys.stdout.write(resp.read().decode("utf-8") + "\n")
`
	if err := os.WriteFile(fakeBaton, []byte(batonScript), 0o700); err != nil {
		t.Fatal(err)
	}

	fakeCursor := filepath.Join(t.TempDir(), "cursor-agent")
	cursorScript := `#!/usr/bin/env python3
import json, os, subprocess, sys, time

if sys.argv[1:] == ["--version"]:
    print("cursor-agent 0.9.1")
    sys.exit(0)

sys.stdout.write(json.dumps({"type": "system", "subtype": "init", "session_id": "cur-sess-1"}) + "\n")
sys.stdout.flush()

with open(".cursor/hooks.json", "r", encoding="utf-8") as f:
    hooks = json.load(f)
cmd = hooks["hooks"]["postToolUse"][0]["command"]

# Poll hook up to 3s until the test's Steer arrives
reply_text = "{}"
deadline = time.time() + 3.0
while time.time() < deadline:
    proc = subprocess.run(
        ["/bin/sh", "-c", cmd],
        input=json.dumps({"hook_event_name": "postToolUse", "conversation_id": "cur-sess-1"}),
        text=True,
        capture_output=True,
    )
    candidate = proc.stdout.strip()
    if "additional_context" in candidate:
        reply_text = candidate
        break
    time.sleep(0.03)

with open(` + `"` + hookOutFile + `"` + `, "w", encoding="utf-8") as f:
    f.write(reply_text)

sys.stdout.write(json.dumps({"type": "assistant", "message": {"content": [{"type": "text", "text": "Cursor done"}]}}) + "\n")
sys.stdout.write(json.dumps({"type": "result", "subtype": "success", "result": "Cursor done"}) + "\n")
sys.stdout.flush()
`
	if err := os.WriteFile(fakeCursor, []byte(cursorScript), 0o700); err != nil {
		t.Fatal(err)
	}

	adapter := New(fakeCursor)
	probe, err := adapter.Probe(t.Context())
	if err != nil || !probe.Available || !probe.MidRunInput {
		t.Fatalf("Probe = %+v, %v", probe, err)
	}

	sess, err := adapter.Start(t.Context(), agent.RunOptions{
		WorkDir:  workDir,
		Prompt:   "implement feature",
		BatonEnv: agent.BatonRunEnv{CLIPath: fakeBaton, RunToken: "bat_run_tok_cursor_1"},
		Timeout:  10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	steerable, ok := sess.(agent.SteerableSession)
	if !ok {
		t.Fatal("expected SteerableSession when CLIPath is set on host run")
	}

	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for range sess.Events() {
		}
	}()
	go func() {
		for range sess.Usage() {
		}
	}()
	go func() {
		for range sess.SessionID() {
		}
	}()

	<-steerable.Ready()
	steerCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	outcome, err := steerable.Steer(steerCtx, "cur-in-1", "please update tests too")
	if err != nil || outcome != agent.SteerDelivered {
		t.Fatalf("Steer = %v, %v", outcome, err)
	}

	<-drained
	res, err := sess.Wait()
	if err != nil || res.Outcome != "completed" || res.SessionID != "cur-sess-1" {
		t.Fatalf("Wait = %+v, %v", res, err)
	}

	gotHookReply, err := os.ReadFile(hookOutFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotHookReply), `"additional_context"`) || !strings.Contains(string(gotHookReply), "please update tests too") {
		t.Fatalf("unexpected hook reply: %s", string(gotHookReply))
	}

	// Staged .cursor/hooks.json and created .cursor directory must be cleaned up!
	if _, err := os.Stat(filepath.Join(workDir, ".cursor")); !os.IsNotExist(err) {
		t.Fatalf("expected .cursor dir removed on cleanup, stat err=%v", err)
	}
}
