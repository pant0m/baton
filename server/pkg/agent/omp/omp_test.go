//go:build unix

package omp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

func TestOMPModelsJSONAndRPCMode(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "omp")
	script := `#!/usr/bin/env python3
import json, sys

if sys.argv[1:] == ["--version"]:
    print("omp 1.4.2")
    sys.exit(0)

if sys.argv[1:] == ["models", "--json"]:
    print(json.dumps({
        "defaultModel": "anthropic/claude-sonnet-4-5",
        "models": [
            {
                "provider": "openai",
                "id": "gpt-5.4",
                "selector": "openai/gpt-5.4",
                "name": "GPT-5.4",
                "reasoning": True,
                "contextWindow": 200000,
                "maxTokens": 16384
            },
            {
                "provider": "anthropic",
                "id": "claude-sonnet-4-5",
                "selector": "anthropic/claude-sonnet-4-5",
                "name": "Claude Sonnet 4.5",
                "reasoning": True,
                "contextWindow": 200000,
                "maxTokens": 8192
            }
        ]
    }))
    sys.exit(0)

# RPC mode test
if "--mode" in sys.argv and sys.argv[sys.argv.index("--mode") + 1] == "rpc":
    for line in sys.stdin:
        cmd = json.loads(line)
        cid = cmd.get("id", "")
        ctype = cmd.get("type", "")
        if ctype == "get_state":
            sys.stdout.write(json.dumps({"type": "response", "id": cid, "command": "get_state", "success": True, "data": {"sessionId": "omp-sess-1"}}) + "\n")
            sys.stdout.flush()
        elif ctype == "prompt":
            sys.stdout.write(json.dumps({"type": "response", "id": cid, "command": "prompt", "success": True, "data": {"disposition": "started"}}) + "\n")
            sys.stdout.write(json.dumps({"type": "message_start", "message": {"role": "assistant", "provider": "anthropic", "model": "claude-sonnet-4-5"}}) + "\n")
            sys.stdout.write(json.dumps({"type": "message_update", "assistantMessageEvent": {"type": "text_delta", "delta": "OMP reply"}}) + "\n")
            sys.stdout.write(json.dumps({"type": "message_end", "message": {"role": "assistant", "provider": "anthropic", "model": "claude-sonnet-4-5", "stopReason": "stop", "content": [{"type": "text", "text": "OMP reply"}]}}) + "\n")
            sys.stdout.write(json.dumps({"type": "agent_end", "messages": []}) + "\n")
            sys.stdout.write(json.dumps({"type": "agent_settled", "aborted": False}) + "\n")
            sys.stdout.flush()
            break
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	a := Adapter{BinaryPath: bin, LocalUserConfigDir: t.TempDir()}
	if a.Kind() != agent.KindOMP {
		t.Fatalf("Kind() = %q", a.Kind())
	}

	probe, err := a.Probe(t.Context())
	if err != nil || !probe.Available || !probe.MidRunInput {
		t.Fatalf("Probe = %+v, %v", probe, err)
	}

	modelsResp, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if modelsResp.DefaultModel != "anthropic/claude-sonnet-4-5" || len(modelsResp.Models) != 2 {
		t.Fatalf("unexpected models: %+v", modelsResp)
	}
	if modelsResp.Models[0].ID != "anthropic/claude-sonnet-4-5" || modelsResp.Models[1].ID != "openai/gpt-5.4" {
		t.Fatalf("unexpected sorted model IDs: %+v", modelsResp.Models)
	}

	sess, err := a.Start(context.Background(), agent.RunOptions{
		WorkDir:    t.TempDir(),
		SessionDir: t.TempDir(),
		Prompt:     "hello omp",
		Mode:       "rpc",
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start RPC: %v", err)
	}
	if _, ok := sess.(agent.SteerableSession); !ok {
		t.Fatal("expected SteerableSession in rpc mode")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range sess.Events() {
		}
	}()
	for range sess.Usage() {
	}
	for range sess.SessionID() {
	}
	<-done
	res, err := sess.Wait()
	if err != nil || res.Outcome != "completed" || res.SessionID != "omp-sess-1" || res.FinalText != "OMP reply" {
		t.Fatalf("RPC result = %+v, err=%v", res, err)
	}
}
