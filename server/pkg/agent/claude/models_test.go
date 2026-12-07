//go:build unix

package claude

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const listModelsLine = `{"type":"control_request","request_id":"baton-list-models","request":{"subtype":"list_models"}}`

const listedModels = `[
{"value":"default","displayName":"Default (recommended)","description":"Opus 5.5","resolvedModel":"claude-opus-5-5","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"opus","displayName":"Opus","description":"Opus 5.5 for complex work","resolvedModel":"claude-opus-5-5","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"],"supportsAdaptiveThinking":true,"supportsFastMode":true},
{"value":"claude-opus-4-8","displayName":"Opus 4.8","resolvedModel":"claude-opus-4-8","overflow":true,"supportsEffort":true,"supportedEffortLevels":["low","medium","high"]},
{"value":"claude-mythos-5-2","displayName":"Mythos 5.2","resolvedModel":"claude-mythos-5-2","supportsEffort":true,"supportedEffortLevels":["low","medium","turbo","high"]},
{"value":"haiku","displayName":"Haiku","resolvedModel":"claude-haiku-4-5-20251001","supportsThinkingOff":true},
{"value":"opus","displayName":"Opus duplicate","resolvedModel":"claude-opus-5-5"},
{"value":"bad model id","displayName":"Bad"}
]`

// answer prints one reply to the first standard input line, echoing its
// request_id, then keeps reading so the test sees whether stdin is closed.
func answerScript(dir, reply string) string {
	return `printf '%s\n' "$@" >` + filepath.Join(dir, "args.txt") + `
IFS= read -r line
printf '%s\n' "$line" >` + filepath.Join(dir, "stdin.txt") + `
id=$(printf '%s' "$line" | sed 's/.*"request_id":"\([^"]*\)".*/\1/')
printf '%s\n' '{"type":"system","subtype":"init"}' 'not json'
printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"other","response":{"models":[{"value":"wrong"}]}}}'
printf '{"type":"control_response","response":{"subtype":"%s","request_id":"%s",%s}}\n' ` + reply + ` "$id"
cat >>` + filepath.Join(dir, "stdin.txt") + "\n"
}

func TestListModelsAsksTheCLI(t *testing.T) {
	dir := t.TempDir()
	models := strings.ReplaceAll(listedModels, "\n", "")
	a := fakeClaude(t, answerScript(dir, `success "$id" '"response":{"models":`+models+`}' #`))
	out, err := a.ListModels(t.Context(), agent.ListModelsOptions{})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	wantArgs := "--print\n--verbose\n--input-format\nstream-json\n--output-format\nstream-json\n--strict-mcp-config\n"
	if args := readFile(t, dir, "args.txt"); args != wantArgs {
		t.Fatalf("args = %q, want %q", args, wantArgs)
	}
	if stdin := readFile(t, dir, "stdin.txt"); stdin != listModelsLine+"\n" {
		t.Fatalf("stdin = %q, want only the list_models request", stdin)
	}
	if out.DefaultModel != "claude-opus-5-5" {
		t.Fatalf("default model = %q", out.DefaultModel)
	}
	want := []protocol.RuntimeModel{
		{ID: "opus", ModelID: "claude-opus-5-5", Name: "Opus 5.5", Provider: "anthropic", Reasoning: true,
			ThinkingLevels: []string{"low", "medium", "high", "xhigh", "max"}},
		{ID: "claude-mythos-5-2", ModelID: "claude-mythos-5-2", Name: "Mythos 5.2", Provider: "anthropic", Reasoning: true,
			ThinkingLevels: []string{"low", "medium", "high"}},
		{ID: "haiku", ModelID: "claude-haiku-4-5-20251001", Name: "Haiku 4.5", Provider: "anthropic"},
		{ID: "claude-opus-4-8", ModelID: "claude-opus-4-8", Name: "Opus 4.8", Provider: "anthropic", Reasoning: true,
			ThinkingLevels: []string{"low", "medium", "high"}},
	}
	if len(out.Models) != len(want) {
		t.Fatalf("models = %+v", out.Models)
	}
	for i := range want {
		got := out.Models[i]
		if got.ID != want[i].ID || got.ModelID != want[i].ModelID || got.Name != want[i].Name || got.Provider != want[i].Provider ||
			got.Reasoning != want[i].Reasoning || !slices.Equal(got.ThinkingLevels, want[i].ThinkingLevels) {
			t.Fatalf("model %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestListModelsDiscoveryFailures(t *testing.T) {
	for name, test := range map[string]struct {
		script  string
		timeout time.Duration
	}{
		"older CLI":    {script: `error "$id" '"error":"Unsupported control request subtype: list_models"' #`},
		"empty":        {script: `success "$id" '"response":{"models":[]}' #`},
		"only default": {script: `success "$id" '"response":{"models":[{"value":"default","resolvedModel":"claude-opus-5-5"}]}' #`},
		"malformed":    {script: `success "$id" '"response":{"models":"opus"}' #`},
		"never answers": {
			script:  "IFS= read -r line\nexec sleep 30\n",
			timeout: 300 * time.Millisecond,
		},
		"exits":          {script: "IFS= read -r line\necho 'boom' >&2\nexit 3\n"},
		"exits silently": {script: "exit 0\n"},
	} {
		t.Run(name, func(t *testing.T) {
			script := test.script
			if strings.HasPrefix(script, `success`) || strings.HasPrefix(script, `error`) {
				script = answerScript(t.TempDir(), script)
			}
			a := fakeClaude(t, script)
			started := time.Now()
			out, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: test.timeout})
			if err == nil || err.Error() != "Claude Code model discovery failed" {
				t.Fatalf("err = %v, models = %+v", err, out)
			}
			if len(out.Models) != 0 || out.DefaultModel != "" {
				t.Fatalf("models on failure = %+v", out)
			}
			if elapsed := time.Since(started); elapsed > 10*time.Second {
				t.Fatalf("discovery took %v", elapsed)
			}
		})
	}
}

// Provider status runs within the daemon's short startup probe budget, so it
// never waits for model discovery and leaves the count unknown.
func TestProviderStatusDoesNotStartDiscovery(t *testing.T) {
	dir := t.TempDir()
	a := fakeClaude(t, `printf '%s\n' "$*" >>`+filepath.Join(dir, "calls.txt")+`
if [ "$1 $2" = "auth status" ]; then
  printf '%s\n' '{"loggedIn":true,"authMethod":"claude.ai"}'
  exit 0
fi
exec sleep 30
`)
	started := time.Now()
	out, err := a.ProviderStatus(t.Context(), agent.ProviderStatusOptions{Timeout: 2 * time.Second})
	if err != nil || len(out.Providers) != 1 {
		t.Fatalf("status = %+v, %v", out, err)
	}
	if p := out.Providers[0]; p.Status != "ready" || p.ModelCount != 0 {
		t.Fatalf("provider = %+v", p)
	}
	if calls := readFile(t, dir, "calls.txt"); calls != "auth status\n" {
		t.Fatalf("calls = %q", calls)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("provider status took %v", elapsed)
	}
}

func TestCLIModelNeverPassesDefault(t *testing.T) {
	for _, model := range []string{"default", " default ", "anthropic/default"} {
		if got := cliModel(model); got != "" {
			t.Fatalf("cliModel(%q) = %q", model, got)
		}
	}
}
