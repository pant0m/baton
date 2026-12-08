//go:build unix

package pi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/agent"
)

const stateLine = `{"id":"0","type":"response","command":"get_state","success":true,"data":{"model":{"provider":"magpie","id":"claude/claude-opus-4-6","name":"Claude Opus 4.6"}}}`

func TestListModels(t *testing.T) {
	a := fakePi(t, `
test "$(ls -A)" = ""
test "$*" = "--mode rpc --no-approve --offline --no-session --no-tools --no-mcp --no-extensions --no-skills --no-context-files"
test -f "$PI_CODING_AGENT_DIR/models.json"
test ! -e "$PI_CODING_AGENT_DIR/settings.json"
test -z "${BATON_RUN_TOKEN-}"
/bin/cat > "$PI_CODING_AGENT_DIR/stdin"
/usr/bin/grep -Fq '"type":"get_state"' "$PI_CODING_AGENT_DIR/stdin"
/usr/bin/grep -Fq '"type":"get_available_models"' "$PI_CODING_AGENT_DIR/stdin"
/bin/cat <<'STREAM'
`+stateLine+`
{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"magpie","id":"claude/claude-opus-4-6","name":"Claude Opus 4.6","reasoning":true,"contextWindow":1000000,"maxTokens":128000.5},{"provider":"alpha","id":"fast-1","name":" ","reasoning":false},{"provider":"","id":"local-model"},{"provider":"beta","id":" "},{"provider":"magpie","id":"claude/claude-opus-4-6","name":"Duplicate"}]}}
STREAM
`)
	writeTestFile(t, a.LocalUserConfigDir, "models.json", "{}", 0600)
	writeTestFile(t, a.LocalUserConfigDir, "settings.json", "{}", 0600)
	t.Setenv("BATON_RUN_TOKEN", "parent-run-secret")
	got, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	if got.DefaultModel != "magpie/claude/claude-opus-4-6" {
		t.Fatalf("DefaultModel = %q", got.DefaultModel)
	}
	ids := make([]string, 0, len(got.Models))
	for _, model := range got.Models {
		ids = append(ids, model.ID)
	}
	if strings.Join(ids, ",") != "local-model,alpha/fast-1,magpie/claude/claude-opus-4-6" {
		t.Fatalf("models = %v", ids)
	}
	if got.Models[1].Name != "fast-1" || got.Models[0].Provider != "" || got.Models[0].Name != "local-model" {
		t.Fatalf("name fallbacks = %+v", got.Models[:2])
	}
	last := got.Models[2]
	if !last.Reasoning || last.ContextWindow != 1000000 || last.MaxTokens != 0 || last.Name != "Claude Opus 4.6" {
		t.Fatalf("metadata = %+v", last)
	}
}

func TestListModelsCapsTheList(t *testing.T) {
	t.Parallel()
	models := make([]map[string]string, maxListedModels+5)
	for i := range models {
		models[i] = map[string]string{"provider": "p", "id": fmt.Sprintf("m-%04d", i)}
	}
	data, err := json.Marshal(map[string]any{"id": "1", "type": "response", "command": "get_available_models", "success": true,
		"data": map[string]any{"models": models}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeTestFile(t, dir, "models.jsonl", string(data)+"\n", 0600)
	a := fakePi(t, "/bin/cat >/dev/null\n/bin/cat "+filepath.Join(dir, "models.jsonl")+"\n")
	got, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: 5 * time.Second})
	if err != nil || len(got.Models) != maxListedModels || got.DefaultModel != "" {
		t.Fatalf("got %d models, default %q, err %v", len(got.Models), got.DefaultModel, err)
	}
}

func TestListModelsFailures(t *testing.T) {
	for name, tc := range map[string]struct{ script, want string }{
		"missing response": {
			script: "/bin/cat >/dev/null\necho '" + stateLine + "'\n",
			want:   "did not return available models",
		},
		"rejected": {
			script: `/bin/cat >/dev/null
echo '{"id":"1","type":"response","command":"get_available_models","success":false,"error":"no providers"}'
`,
			want: "rejected get_available_models",
		},
		"exit without output": {
			script: "/bin/cat >/dev/null\necho \"auth failed for $OPENAI_API_KEY\" >&2\nexit 3\n",
			want:   "list Pi models: auth failed for [REDACTED]",
		},
		"exit with partial output": {
			script: "/bin/cat >/dev/null\necho '" + stateLine + "'\nexit 4\n",
			want:   "list Pi models: exit status 4",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "provider-secret")
			_, err := fakePi(t, tc.script).ListModels(t.Context(), agent.ListModelsOptions{Timeout: 5 * time.Second})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "provider-secret") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestListModelsValidOutputSurvivesNonzeroExit(t *testing.T) {
	t.Parallel()
	a := fakePi(t, `/bin/cat >/dev/null
echo '{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"p","id":"m"}]}}'
exit 1
`)
	got, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: 5 * time.Second})
	if err != nil || len(got.Models) != 1 || got.Models[0].ID != "p/m" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestListModelsTimeout(t *testing.T) {
	t.Parallel()
	a := fakePi(t, "exec /bin/sleep 30\n")
	start := time.Now()
	if _, err := a.ListModels(t.Context(), agent.ListModelsOptions{Timeout: 200 * time.Millisecond}); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}
