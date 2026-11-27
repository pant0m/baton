package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"baton/server/pkg/agent/pi"
	"baton/server/pkg/protocol"
)

func rpcDecode[T any](t *testing.T, out protocol.RPCResponsePayload) (value T) {
	t.Helper()
	if !out.OK || out.Error != nil {
		t.Fatalf("RPC failed: %+v", out.Error)
	}
	if err := json.Unmarshal(out.Result, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestBrowseDirsLimitAndEscape(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 501; i > 0; i-- {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("dir-%03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir-001", filepath.Join(root, "inside")); err != nil {
		t.Fatal(err)
	}
	out := rpcDecode[protocol.BrowseDirsResponse](t, browseDirs(t.Context(), root, ""))
	if out.CurrentPath != root || out.HomePath != root || out.ParentPath != "" ||
		len(out.Entries) != 500 || !out.Truncated || out.Entries[0].Name != "dir-001" || out.Entries[499].Name != "dir-500" {
		t.Fatalf("incorrect root directory response: %s %d %t", out.CurrentPath, len(out.Entries), out.Truncated)
	}
	for i, entry := range out.Entries {
		if entry.Name != fmt.Sprintf("dir-%03d", i+1) {
			t.Fatalf("directory %d was out of order: %s", i, entry.Name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if response := browseDirs(ctx, root, ""); response.OK || response.Error.Code != "cancelled" {
		t.Fatal("directory listing did not observe cancellation")
	}
	child := rpcDecode[protocol.BrowseDirsResponse](t, browseDirs(t.Context(), root, "inside"))
	if child.CurrentPath != filepath.Join(root, "dir-001") || child.ParentPath != root {
		t.Fatalf("directory path not canonical: %+v", child)
	}
	for _, path := range []string{outside, "escape", "../escape"} {
		if out := browseDirs(t.Context(), root, path); out.OK || out.Error.Code != "forbidden" {
			t.Fatalf("accepted escaped path %q", path)
		}
	}
}

func TestSkillRPCOpaqueCandidateAndLimits(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "local-name")
	doc := "---\nname: useful\ndescription: Helpful tool\n---\nInstructions."
	writeTestFile(t, filepath.Join(dir, "SKILL.md"), doc)
	writeTestFile(t, filepath.Join(dir, "docs", "readme.txt"), "guide")
	writeTestFile(t, filepath.Join(base, "too-big", "SKILL.md"), doc+strings.Repeat("a", 1<<20))
	writeTestFile(t, filepath.Join(base, "bad-utf8", "SKILL.md"), doc+"\xff")
	if err := os.Symlink(dir, filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SkillScanDirs: []string{base}}
	rpc := rpcHandler{cfg: cfg}
	scan := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCScanSkills})
	out := rpcDecode[protocol.ScanSkillsResponse](t, scan)
	if len(out.Skills) != 1 || out.Skills[0].FileCount != 2 || out.Skills[0].TotalBytes != int64(len(doc)+5) ||
		out.Skills[0].Name != "useful" || strings.Contains(string(scan.Result), "local-name") || strings.Contains(string(scan.Result), base) {
		t.Fatalf("incorrect scan: %s", scan.Result)
	}
	candidate := out.Skills[0].CandidateID
	params, _ := json.Marshal(protocol.ReadSkillRequest{CandidateID: candidate})
	request := protocol.RPCRequestPayload{Method: protocol.RPCReadSkill, Params: params}
	extracted := rpcDecode[protocol.ReadSkillResponse](t, rpc.handle(t.Context(), request)).Skill
	if extracted.Content != doc || len(extracted.Files) != 1 ||
		extracted.Files[0] != (protocol.SkillFileBundle{RelPath: "docs/readme.txt", Content: "guide"}) {
		t.Fatalf("incorrect skill: %+v", extracted)
	}
	nextGeneration := rpcHandler{cfg: cfg}
	if out := nextGeneration.handle(t.Context(), request); out.OK || out.Error.Code != "candidate_not_found" {
		t.Fatal("candidate carried forward to another generation")
	}
	writeTestFile(t, filepath.Join(dir, "invalid.txt"), strings.Repeat("a", (1<<20)+1))
	if out := rpc.handle(t.Context(), request); out.OK || out.Error.Code != "invalid_skill" {
		t.Fatal("oversized file added after scan bypassed the read limit")
	}
}

func TestGenerateAgentRPCWithFakePi(t *testing.T) {
	path := fakePi(t, `
case " $* " in *" --no-tools "*" --no-extensions "*) ;; *) exit 1 ;; esac
/bin/cat | /usr/bin/grep -q 'Triage issues'
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"{\"name\":\"Triage\",\"description\":\"Helps triage\",\"instructions\":\"File relevant issues\",\"suggested_skill_ids\":[]}"}]}]}' '{"type":"agent_settled"}'
`)
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}}
	input, _ := json.Marshal(protocol.GenerateAgentRequest{Prompt: "Triage issues"})
	out := rpcDecode[protocol.GenerateAgentResponse](t, rpc.handle(t.Context(),
		protocol.RPCRequestPayload{Method: protocol.RPCGenerateAgent, Params: input}))
	if out.Name != "Triage" || out.Instructions != "File relevant issues" {
		t.Fatalf("unexpected draft: %+v", out)
	}
}

func TestGenerateAgentRPCPassesCurrentDraft(t *testing.T) {
	path := fakePi(t, `
/bin/cat | /usr/bin/grep -Fq '"current_draft":{"name":"Edited name"'
printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"{\"name\":\"Edited name\",\"description\":\"Strict\",\"instructions\":\"Check\",\"suggested_skill_ids\":[]}"}]}]}' '{"type":"agent_settled"}'
`)
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}}
	input, _ := json.Marshal(protocol.GenerateAgentRequest{Prompt: "Make it stricter", CurrentDraft: &protocol.AgentDraft{Name: "Edited name"}})
	out := rpcDecode[protocol.GenerateAgentResponse](t, rpc.handle(t.Context(),
		protocol.RPCRequestPayload{Method: protocol.RPCGenerateAgent, Params: input}))
	if out.Name != "Edited name" || out.Description != "Strict" {
		t.Fatalf("unexpected draft: %+v", out)
	}
}

func TestListModelsRPCWithFakePi(t *testing.T) {
	path := fakePi(t, `
case " $* " in *" --mode rpc "*" --no-session "*) ;; *) exit 1 ;; esac
/bin/cat >/dev/null
echo '{"id":"1","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"p","id":"m","name":"Model"}]}}'
`)
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}}
	out := rpcDecode[protocol.ListModelsResponse](t, rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCListModels}))
	if len(out.Models) != 1 || out.Models[0].ID != "p/m" || out.Models[0].Name != "Model" {
		t.Fatalf("unexpected models: %+v", out)
	}
}

func TestListModelsRPCFailureIsLoggedButGenericOnTheWire(t *testing.T) {
	path := fakePi(t, "/bin/cat >/dev/null\necho 'no providers configured in /home/me/.pi' >&2\nexit 2\n")
	var logged []error
	rpc := rpcHandler{adapter: pi.Adapter{BinaryPath: path, LocalUserConfigDir: t.TempDir()}, log: func(err error) { logged = append(logged, err) }}
	out := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCListModels})
	if out.OK || out.Error == nil || out.Error.Code != "list_models_failed" || strings.Contains(out.Error.Message, "/home/me") {
		t.Fatalf("unexpected response: %+v", out)
	}
	if len(logged) != 1 || !strings.Contains(logged[0].Error(), "models.list: list Pi models: no providers configured") {
		t.Fatalf("logged = %v", logged)
	}
}

func TestScanRootSymlinkRejected(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := filepath.Join(home, ".agents", "skills")
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "one", "SKILL.md"), "---\nname: one\ndescription: One\n---\nbody")
	if err := os.MkdirAll(filepath.Dir(base), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, base); err != nil {
		t.Fatal(err)
	}
	rpc := rpcHandler{cfg: Config{SkillScanDirs: []string{base}}}
	out := rpcDecode[protocol.ScanSkillsResponse](t, rpc.scanSkills(t.Context()))
	if len(out.Skills) != 0 {
		t.Fatalf("scanned a symlinked root: %+v", out.Skills)
	}
}

func TestSkillRPCSupportingBudget(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "one")
	writeTestFile(t, filepath.Join(dir, "SKILL.md"), "---\nname: one\ndescription: One\n---\nbody")
	rpc := rpcHandler{cfg: Config{SkillScanDirs: []string{base}}}
	out := rpcDecode[protocol.ScanSkillsResponse](t, rpc.scanSkills(t.Context()))
	if len(out.Skills) != 1 {
		t.Fatalf("expected one skill: %+v", out)
	}
	params, _ := json.Marshal(protocol.ReadSkillRequest{CandidateID: out.Skills[0].CandidateID})
	content := strings.Repeat("a", 1<<20)
	for i := range 8 {
		writeTestFile(t, filepath.Join(dir, fmt.Sprintf("part-%d", i)), content)
	}
	writeTestFile(t, filepath.Join(dir, "extra"), "x")
	response := rpc.handle(t.Context(), protocol.RPCRequestPayload{Method: protocol.RPCReadSkill, Params: params})
	if response.OK || response.Error.Code != "invalid_skill" {
		t.Fatal("read accepted more than 8 MiB of supporting files")
	}
	if out := rpcDecode[protocol.ScanSkillsResponse](t, rpc.scanSkills(t.Context())); len(out.Skills) != 0 {
		t.Fatal("scan advertised more than 8 MiB of supporting files")
	}
}
