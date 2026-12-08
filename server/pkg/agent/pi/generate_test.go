//go:build unix

package pi

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

func TestGenerateDraft(t *testing.T) {
	const id = "b6b526fd-c99d-4e88-995b-ce8ae08d6c09"
	a := fakePi(t, `
test "$(ls -A)" = ""
test "$*" = "--mode json --print --no-approve --no-session --no-tools --no-mcp --no-extensions --no-skills --no-context-files"
test -f "$PI_CODING_AGENT_DIR/models.json"
test ! -e "$PI_CODING_AGENT_DIR/mcp.json"
test ! -e "$PI_CODING_AGENT_DIR/settings.json"
test -z "${BATON_RUN_TOKEN-}"
/bin/cat > stdin
/usr/bin/grep -Fq '"prompt":"Review the backlog"' stdin
/usr/bin/grep -Fq '"id":"`+id+`"' stdin
if /usr/bin/grep -Fq 'do not include' stdin; then exit 88; fi
if /usr/bin/grep -Fq 'current_draft' stdin; then exit 89; fi
/bin/cat <<'STREAM'
{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"\u0060\u0060\u0060json\n{\"name\":\"Triage\",\"description\":\"Reviews backlog\",\"instructions\":\"Check issues\",\"suggested_skill_ids\":[\"`+id+`\"]}\n\u0060\u0060\u0060"}]}}
{"type":"agent_end"}
{"type":"agent_settled"}
STREAM
`)
	writeTestFile(t, a.LocalUserConfigDir, "models.json", "{}", 0600)
	writeTestFile(t, a.LocalUserConfigDir, "settings.json", "{}", 0600)
	writeTestFile(t, a.LocalUserConfigDir, "mcp.json", "{}", 0600)
	t.Setenv("BATON_RUN_TOKEN", "parent-run-secret")
	skills := make([]protocol.SkillCatalogHint, cliproc.MaxDraftSkills+1)
	skills[0] = protocol.SkillCatalogHint{ID: uuid.MustParse(id), Name: "Triage", Description: "Backlog"}
	skills[cliproc.MaxDraftSkills].Name = "do not include"
	got, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{
		Prompt: "Review the backlog", ExistingSkills: skills, Timeout: 5 * time.Second,
	})
	if err != nil || got.Name != "Triage" || got.Description != "Reviews backlog" ||
		got.Instructions != "Check issues" || len(got.SuggestedSkillIDs) != 1 || got.SuggestedSkillIDs[0].String() != id {
		t.Fatalf("draft = %+v, %v", got, err)
	}
}

func TestGenerateDraftRevisesCurrentDraft(t *testing.T) {
	t.Parallel()
	const id = "b6b526fd-c99d-4e88-995b-ce8ae08d6c09"
	a := fakePi(t, `
/bin/cat > stdin
/usr/bin/grep -Fq 'Update the Baton agent in current_draft' stdin
/usr/bin/grep -Fq '"prompt":"Make it stricter"' stdin
/usr/bin/grep -Fq '"current_draft":{"name":"Edited","description":"","instructions":"Check releases","suggested_skill_ids":["`+id+`"]}' stdin
/bin/cat <<'STREAM'
{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"{\"name\":\"Edited\",\"description\":\"Strict\",\"instructions\":\"Check releases strictly\",\"suggested_skill_ids\":[]}"}]}}
{"type":"agent_end"}
{"type":"agent_settled"}
STREAM
`)
	got, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{
		Prompt: "Make it stricter", Timeout: 5 * time.Second,
		CurrentDraft: &protocol.AgentDraft{Name: "Edited", Instructions: "Check releases", SuggestedSkillIDs: []uuid.UUID{uuid.MustParse(id)}},
	})
	if err != nil || got.Instructions != "Check releases strictly" {
		t.Fatalf("draft = %+v, %v", got, err)
	}
}

func TestGenerateDraftMalformed(t *testing.T) {
	t.Parallel()
	a := fakePi(t, `
/bin/cat >/dev/null
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"faked private draft"}]}]}' '{"type":"agent_settled"}'
`)
	_, err := a.GenerateDraft(t.Context(), agent.GenerateOptions{Prompt: "description"})
	if err == nil || !strings.Contains(err.Error(), "invalid agent draft") || strings.Contains(err.Error(), "faked private draft") {
		t.Fatalf("unexpected draft error: %v", err)
	}
}
