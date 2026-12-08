//go:build unix

package acpcli

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

const kimiKey = "sk-kimi-test-0123456789abcdef"

const kimiProviders = `{
  "providers": {
    "cc-switch-kimi-for-coding": {"type": "kimi", "base_url": "https://api.example.test/v1", "api_key": "` + kimiKey + `", "oauth": {"access_token": "` + kimiKey + `-oauth"}}
  },
  "models": {
    "cc-switch-kimi-for-coding/kimi-for-coding": {"provider": "cc-switch-kimi-for-coding", "model": "kimi-for-coding", "displayName": "Kimi for Coding", "max_context_size": 262144},
    "moonshot/kimi-k2": {"provider": "moonshot", "model": "kimi-k2", "max_context_size": 131072},
    "bad key": {"provider": "moonshot", "model": "x", "displayName": "Bad"}
  }
}`

func fakeKimi(t *testing.T, script string) (agent.Adapter, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "kimi")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" >" + filepath.Join(dir, "args.txt") + "\n" + script
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return New(agent.KindKimi, path), dir
}

func TestKimiListModelsReadsOnlyTheModelSection(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	a, dir := fakeKimi(t, "cat <<'EOF'\n"+kimiProviders+"\nEOF\n")
	out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	if string(args) != "provider\nlist\n--json\n" {
		t.Fatalf("args = %q", args)
	}
	if len(out.Models) != 2 {
		t.Fatalf("models = %+v", out.Models)
	}
	first, second := out.Models[0], out.Models[1]
	if first.ID != "cc-switch-kimi-for-coding/kimi-for-coding" || first.ModelID != first.ID || first.Name != "Kimi for Coding" {
		t.Fatalf("first model = %+v", first)
	}
	if second.ID != "moonshot/kimi-k2" || second.ModelID != second.ID || second.Name != "moonshot/kimi-k2" {
		t.Fatalf("second model = %+v", second)
	}
	raw, _ := json.Marshal(out)
	for _, leaked := range []string{kimiKey, "api.example.test"} {
		if strings.Contains(string(raw), leaked) || strings.Contains(logs.String(), leaked) {
			t.Fatalf("leaked %q: %s %s", leaked, raw, logs.String())
		}
	}
}

func TestKimiListModelsFailures(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		script  string
		timeout time.Duration
	}{
		"exits with error":  {script: "echo 'cannot read config api_key=" + kimiKey + "' >&2\nexit 2\n"},
		"error with output": {script: "echo '{\"providers\":{\"p\":{\"api_key\":\"" + kimiKey + "\"}}' \nexit 2\n"},
		"no models":         {script: "echo '{\"providers\":{\"p\":{\"api_key\":\"" + kimiKey + "\"}},\"models\":{}}'\n"},
		"missing models":    {script: "echo '{\"providers\":{\"p\":{\"api_key\":\"" + kimiKey + "\"}}}'\n"},
		"malformed":         {script: "echo '{\"providers\":{\"p\":{\"api_key\":\"" + kimiKey + "\"}},\"models\":[\"x\"]}'\n"},
		"not json":          {script: "echo 'usage: kimi " + kimiKey + "'\n"},
		"never answers":     {script: "exec sleep 30\n", timeout: 300 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := fakeKimi(t, test.script)
			out, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: test.timeout})
			if err == nil || err.Error() != "Kimi Code model discovery failed" {
				t.Fatalf("err = %v, models = %+v", err, out)
			}
			if len(out.Models) != 0 {
				t.Fatalf("models on failure = %+v", out)
			}
		})
	}
}
