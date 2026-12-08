package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/pkg/protocol"
)

type pendingDaemonHTTP struct {
	response *http.Response
	body     string
	err      error
}

func startDaemonHTTP(t *testing.T, f projectFixture, method, path, input string) func() (*http.Response, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, method, f.server.URL+path, strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("X-CSRF-Token", f.csrf)
	req.Header.Set("Content-Type", "application/json")
	done := make(chan pendingDaemonHTTP, 1)
	go func() {
		resp, err := f.client.Do(req)
		if err != nil {
			done <- pendingDaemonHTTP{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- pendingDaemonHTTP{resp, string(body), err}
	}()
	return func() (*http.Response, string) {
		t.Helper()
		defer cancel()
		got := <-done
		if got.err != nil {
			t.Fatal(got.err)
		}
		return got.response, got.body
	}
}

func readDaemonRPC(t *testing.T, conn *websocket.Conn, method string) (string, json.RawMessage) {
	t.Helper()
	frame := readDaemonMessage(t, conn, protocol.TypeRPCRequest)
	var req protocol.RPCRequestPayload
	if json.Unmarshal(frame.Payload, &req) != nil || req.Method != method || frame.RequestID == "" {
		t.Fatalf("expected RPC %q, got %q", method, req.Method)
	}
	return frame.RequestID, req.Params
}

func answerDaemonRPC(t *testing.T, conn *websocket.Conn, id string, payload any) {
	t.Helper()
	result, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{OK: true, Result: result})
}

// answerDraftModels answers the model list request a draft sends while the runtime's models are not cached.
func answerDraftModels(t *testing.T, conn *websocket.Conn, ids ...string) {
	t.Helper()
	id, _ := readDaemonRPC(t, conn, protocol.RPCListModels)
	models := make([]protocol.RuntimeModel, len(ids))
	for i, model := range ids {
		models[i] = protocol.RuntimeModel{ID: model, Provider: "test", ModelID: model, Name: model}
	}
	answerDaemonRPC(t, conn, id, protocol.ListModelsResponse{Models: models})
}

func TestDaemonRPCBrowseScanAndErrors(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "rpc-member@example.test", "member")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	browse := "/api/runtimes/" + rt.ID.String() + "/browse-dirs"
	scan := "/api/runtimes/" + rt.ID.String() + "/local-skills"
	models := "/api/runtimes/" + rt.ID.String() + "/models"
	for _, route := range []struct{ method, path string }{
		{"GET", scan}, {"GET", models}, {"POST", "/api/skills/import/runtime"}, {"POST", "/api/agents/generate"},
	} {
		resp, body := skillRequest(t, member, route.method, route.path, "{}")
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body := skillRequest(t, member, "POST", browse, "{}")
	assertStatusError(t, resp, body, 409, "runtime_offline", "")
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = skillRequest(t, other, "POST", browse, "{}")
	assertStatusError(t, resp, body, 404, "not_found", "")

	conn := openDaemon(t, f, token.Token, rt)
	uncsrf := member
	uncsrf.csrf = ""
	resp, _ = skillRequest(t, uncsrf, "POST", browse, "{}")
	if resp.StatusCode != 403 {
		t.Fatalf("cookie RPC without CSRF returned %d", resp.StatusCode)
	}
	get := startDaemonHTTP(t, member, "POST", browse, `{"path":"/projects"}`)
	id, params := readDaemonRPC(t, conn, protocol.RPCBrowseDirs)
	var req protocol.BrowseDirsRequest
	if json.Unmarshal(params, &req) != nil || req.Path != "/projects" {
		t.Fatalf("wrong browse parameters: %s", params)
	}
	answerDaemonRPC(t, conn, id, protocol.BrowseDirsResponse{CurrentPath: "/projects", HomePath: "/home"})
	resp, body = get()
	issueField(t, projectFields(t, resp, body, 200), "entries", `[]`)

	get = startDaemonHTTP(t, f, "GET", scan, "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCScanSkills)
	answerDaemonRPC(t, conn, id, protocol.ScanSkillsResponse{Skills: []protocol.LocalSkillCandidate{{CandidateID: "opaque", Name: "review"}}})
	resp, body = get()
	if resp.StatusCode != 200 || !strings.Contains(body, `"candidate_id":"opaque"`) {
		t.Fatalf("scan returned %d %s", resp.StatusCode, body)
	}

	get = startDaemonHTTP(t, f, "GET", models, "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCListModels)
	answerDaemonRPC(t, conn, id, protocol.ListModelsResponse{
		DefaultModel: "magpie/claude/claude-opus-4-6",
		Models: []protocol.RuntimeModel{{
			ID: "magpie/claude/claude-opus-4-6", Provider: "magpie", ModelID: "claude/claude-opus-4-6",
			Name: "Claude Opus 4.6", Reasoning: true,
		}},
	})
	resp, body = get()
	if resp.StatusCode != 200 || !strings.Contains(body, `"id":"magpie/claude/claude-opus-4-6"`) {
		t.Fatalf("models returned %d %s", resp.StatusCode, body)
	}

	for _, value := range []string{"1", "TRUE", "", "%zz", "true&refresh=1"} {
		resp, body = skillRequest(t, f, "GET", models+"?refresh="+value, "")
		assertStatusError(t, resp, body, 400, "validation", "refresh")
	}
	resp, body = skillRequest(t, f, "GET", models+"?refresh=false", "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"id":"magpie/claude/claude-opus-4-6"`) {
		t.Fatalf("cached models returned %d %s", resp.StatusCode, body)
	}

	get = startDaemonHTTP(t, f, "GET", models+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCListModels)
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{"models":null}`)})
	resp, body = get()
	if resp.StatusCode != 200 || !strings.Contains(body, `"models":[]`) {
		t.Fatalf("null models returned %d %s", resp.StatusCode, body)
	}

	get = startDaemonHTTP(t, f, "GET", models+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCListModels)
	answerDaemonRPC(t, conn, id, protocol.ListModelsResponse{Models: []protocol.RuntimeModel{{ID: " "}}})
	resp, body = get()
	assertStatusError(t, resp, body, 502, "invalid_daemon_response", "")

	get = startDaemonHTTP(t, f, "GET", models+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCListModels)
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{
		Error: &protocol.RPCError{Code: "list_models_failed", Message: "private-daemon-detail"},
	})
	resp, body = get()
	assertStatusError(t, resp, body, 502, "daemon_rpc_failed", "")
	if strings.Contains(body, "private-daemon-detail") {
		t.Fatal("daemon error text was exposed")
	}

	get = startDaemonHTTP(t, f, "GET", scan, "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCScanSkills)
	answerDaemonRPC(t, conn, id, protocol.ScanSkillsResponse{Skills: []protocol.LocalSkillCandidate{{Name: "missing-id"}}})
	resp, body = get()
	assertStatusError(t, resp, body, 502, "invalid_daemon_response", "")

	for _, tc := range []struct {
		code, public string
		status       int
	}{{"invalid_path", "invalid_path", 400}, {"runtime_busy", "runtime_busy", 409}, {"not_found", "not_found", 404},
		{"forbidden", "forbidden", 403}, {"private-daemon-detail", "daemon_rpc_failed", 502}} {
		get = startDaemonHTTP(t, f, "POST", browse, "{}")
		id, _ = readDaemonRPC(t, conn, protocol.RPCBrowseDirs)
		sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{
			Error: &protocol.RPCError{Code: tc.code, Message: "private-daemon-detail"},
		})
		resp, body = get()
		assertStatusError(t, resp, body, tc.status, tc.public, "")
		if strings.Contains(body, "private-daemon-detail") {
			t.Fatal("daemon error text was exposed")
		}
	}

	get = startDaemonHTTP(t, f, "POST", browse, "{}")
	readDaemonRPC(t, conn, protocol.RPCBrowseDirs)
	_ = conn.Close()
	resp, body = get()
	assertStatusError(t, resp, body, 409, "runtime_offline", "")
}

func TestDaemonRPCImportReusesSkillPoliciesAndValidation(t *testing.T) {
	// Writes a >16 MiB WebSocket frame under -race with a 15s write deadline; keep serial on small CI runners.
	f := newProjectFixture(t)
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	conn := openDaemon(t, f, token.Token, rt)
	importSkill := func(policy string, skill protocol.SkillBundle) (*http.Response, string) {
		t.Helper()
		get := startDaemonHTTP(t, f, "POST", "/api/skills/import/runtime",
			fmt.Sprintf(`{"runtime_id":%q,"candidate_id":"opaque","on_conflict":%q}`, rt.ID, policy))
		id, params := readDaemonRPC(t, conn, protocol.RPCReadSkill)
		var req protocol.ReadSkillRequest
		if json.Unmarshal(params, &req) != nil || req.CandidateID != "opaque" {
			t.Fatalf("wrong skill request: %s", params)
		}
		answerDaemonRPC(t, conn, id, protocol.ReadSkillResponse{Skill: skill})
		return get()
	}
	skill := protocol.SkillBundle{Name: "review", Description: "Review changes", Content: "# Review",
		Files: []protocol.SkillFileBundle{{RelPath: "docs/check.md", Content: "Check"}}}
	for _, tc := range []struct {
		policy, action string
		status         int
	}{{"", "created", 201}, {"abort", "", 409}, {"overwrite", "overwritten", 200}, {"rename", "renamed", 200}, {"skip", "skipped", 200}} {
		resp, body := importSkill(tc.policy, skill)
		if tc.status == 409 {
			assertStatusError(t, resp, body, tc.status, "skill_name_conflict", "")
			continue
		}
		data := projectFields(t, resp, body, tc.status)
		issueField(t, data, "action", fmt.Sprintf("%q", tc.action))
		if tc.action != "skipped" && (!strings.Contains(body, `"source_kind":"runtime"`) ||
			!strings.Contains(body, `"source_url":""`) || !strings.Contains(body, `"source_ref":""`)) {
			t.Fatalf("runtime import source fields: %s", body)
		}
	}
	bad := skill
	bad.Content = "---\nname: [\n---\nInvalid"
	resp, body := importSkill("overwrite", bad)
	assertStatusError(t, resp, body, 400, "validation", "content")

	const manifest = "---\nname: large\ndescription: Large file\n---\n"
	bad.Name, bad.Description, bad.Content = "large", "Large file", manifest+strings.Repeat("a", (1<<20)-len(manifest))
	bad.Files = nil
	const htmlLine = "<p>A & B</p>\n"
	html := strings.Repeat(htmlLine, (1<<20)/len(htmlLine)) + strings.Repeat(" ", (1<<20)%len(htmlLine))
	// The angle brackets and ampersands push the wire message beyond 16 MiB.
	for i := range 8 {
		bad.Files = append(bad.Files, protocol.SkillFileBundle{RelPath: fmt.Sprintf("part-%d.html", i), Content: html})
	}
	resp, body = importSkill("", bad)
	if resp.StatusCode != 201 || !strings.Contains(body, `"action":"created"`) {
		t.Fatalf("9 MiB runtime skill import returned %d", resp.StatusCode)
	}
	resp, body = importSkill("skip", skill)
	issueField(t, projectFields(t, resp, body, 200), "action", `"skipped"`)
	for i := range bad.Files {
		bad.Files[i].Content = bad.Content
	}
	bad.Files = append(bad.Files, protocol.SkillFileBundle{RelPath: "overflow.md", Content: "x"})
	resp, body = importSkill("overwrite", bad)
	assertStatusError(t, resp, body, 400, "validation", "files")
}

func TestDaemonRPCGenerateFiltersSkillSuggestions(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "rpc-admin@example.test", "admin")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	conn := openDaemon(t, f, token.Token, rt)
	other := f.otherWorkspace(t)
	seed := func(ws uuid.UUID, count int) {
		t.Helper()
		_, err := f.server.Pool.Exec(t.Context(), `INSERT INTO skills (workspace_id, name, description, content, source_kind, created_by, created_at, updated_at)
			SELECT $1, 'skill-' || lpad(n::text, 3, '0'), 'Hint', '', 'manual', $2, now(), now()
			FROM generate_series(1,$3::int) AS n`, ws, rt.OwnerUserID, count)
		if err != nil {
			t.Fatal(err)
		}
	}
	seed(f.ws, 201)
	seed(other, 1)
	var foreign, omitted uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id FROM skills WHERE workspace_id=$1", other).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT id FROM skills WHERE workspace_id=$1 AND name='skill-201'", f.ws).Scan(&omitted); err != nil {
		t.Fatal(err)
	}
	path := "/api/agents/generate"
	genBody := func(prompt string) string {
		return fmt.Sprintf(`{"runtime_id":%q,"prompt":%q}`, rt.ID, prompt)
	}
	for _, prompt := range []string{"  ", strings.Repeat("你", 8001)} {
		resp, body := skillRequest(t, admin, "POST", path, genBody(prompt))
		assertStatusError(t, resp, body, 400, "validation", "prompt")
	}
	get := startDaemonHTTP(t, admin, "POST", path, genBody("  Draft an agent  "))
	answerDraftModels(t, conn)
	id, params := readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	var req protocol.GenerateAgentRequest
	if json.Unmarshal(params, &req) != nil || req.Prompt != "Draft an agent" || len(req.ExistingSkills) != 200 ||
		req.ExistingSkills[0].Name != "skill-001" || req.ExistingSkills[199].Name != "skill-200" {
		t.Fatalf("bad draft request: prompt=%q skills=%d", req.Prompt, len(req.ExistingSkills))
	}
	for _, key := range []string{"history", "available_models", "current_draft"} {
		if strings.Contains(string(params), `"`+key+`"`) {
			t.Fatalf("first draft request carries %s: %s", key, params)
		}
	}
	allowed := req.ExistingSkills[0].ID
	answerDaemonRPC(t, conn, id, protocol.GenerateAgentResponse{
		Name: " Reviewer ", Description: " Review ", Instructions: " Find errors ",
		SuggestedSkillIDs: []uuid.UUID{foreign, allowed, uuid.New(), omitted, allowed},
	})
	resp, body := get()
	data := projectFields(t, resp, body, 200)
	issueField(t, data, "suggested_skill_ids", fmt.Sprintf("[%q]", allowed))
	issueField(t, data, "name", `"Reviewer"`)
	issueField(t, data, "description", `"Review"`)
	issueField(t, data, "instructions", `"Find errors"`)
	// A daemon that predates the conversational fields gets the defaults.
	issueField(t, data, "visibility", `"workspace"`)
	for _, key := range []string{"reply", "model", "conversation_starters"} {
		if _, ok := data[key]; ok {
			t.Fatalf("an older daemon's draft gained %s: %s", key, body)
		}
	}

	for _, draft := range []protocol.GenerateAgentResponse{
		{Name: strings.Repeat("你", 81)},
		{Name: "Reviewer\tAgent"},
		{Name: "Reviewer\n"},
		{Name: "Reviewer", Description: "Review\x00"},
		{Name: "Reviewer", Instructions: "Find\x00 errors"},
	} {
		get = startDaemonHTTP(t, admin, "POST", path, genBody("draft"))
		id, _ = readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
		answerDaemonRPC(t, conn, id, draft)
		resp, body = get()
		assertStatusError(t, resp, body, 502, "invalid_daemon_response", "")
	}
}

func TestDaemonRPCGenerateRevisesCurrentDraft(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "rpc-reviser@example.test", "admin")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	conn := openDaemon(t, f, token.Token, rt)
	var skill uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), `INSERT INTO skills (workspace_id, name, description, content, source_kind, created_by, created_at, updated_at)
		VALUES ($1, 'release-check', 'Hint', '', 'manual', $2, now(), now()) RETURNING id`, f.ws, rt.OwnerUserID).Scan(&skill); err != nil {
		t.Fatal(err)
	}
	path := "/api/agents/generate"
	body := func(draft string) string {
		return fmt.Sprintf(`{"runtime_id":%q,"prompt":"Make it stricter","current_draft":%s}`, rt.ID, draft)
	}
	for field, draft := range map[string]string{
		"current_draft.name":         fmt.Sprintf(`{"name":%q,"description":"","instructions":"","suggested_skill_ids":[]}`, strings.Repeat("你", 81)),
		"current_draft.description":  fmt.Sprintf(`{"name":"Reviewer","description":%q,"instructions":"","suggested_skill_ids":[]}`, strings.Repeat("a", 501)),
		"current_draft.instructions": fmt.Sprintf(`{"name":"Reviewer","description":"","instructions":%q,"suggested_skill_ids":[]}`, strings.Repeat("a", 32001)),
	} {
		resp, out := skillRequest(t, admin, "POST", path, body(draft))
		assertStatusError(t, resp, out, 400, "validation", field)
	}
	resp, out := skillRequest(t, admin, "POST", path, body(`{"name":"Reviewer\u0000","description":"","instructions":"","suggested_skill_ids":[]}`))
	assertStatusError(t, resp, out, 400, "validation", "current_draft.name")

	get := startDaemonHTTP(t, admin, "POST", path, body(fmt.Sprintf(
		`{"name":" Edited name ","description":"","instructions":"Check releases","suggested_skill_ids":[%q,%q]}`, skill, uuid.New())))
	answerDraftModels(t, conn)
	id, params := readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	var req protocol.GenerateAgentRequest
	if json.Unmarshal(params, &req) != nil || req.Prompt != "Make it stricter" || req.CurrentDraft == nil ||
		req.CurrentDraft.Name != "Edited name" || req.CurrentDraft.Description != "" ||
		req.CurrentDraft.Instructions != "Check releases" || len(req.CurrentDraft.SuggestedSkillIDs) != 1 ||
		req.CurrentDraft.SuggestedSkillIDs[0] != skill {
		t.Fatalf("bad revision request: %+v", req.CurrentDraft)
	}
	answerDaemonRPC(t, conn, id, protocol.GenerateAgentResponse{
		Name: "Edited name", Description: "Strict reviewer", Instructions: "Check releases strictly", SuggestedSkillIDs: []uuid.UUID{skill},
	})
	resp, out = get()
	data := projectFields(t, resp, out, 200)
	issueField(t, data, "instructions", `"Check releases strictly"`)

	get = startDaemonHTTP(t, admin, "POST", path, fmt.Sprintf(`{"runtime_id":%q,"prompt":"Draft"}`, rt.ID))
	id, params = readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	var first protocol.GenerateAgentRequest
	if json.Unmarshal(params, &first) != nil || first.CurrentDraft != nil || strings.Contains(string(params), "current_draft") {
		t.Fatalf("first generation carried a draft: %s", params)
	}
	answerDaemonRPC(t, conn, id, protocol.GenerateAgentResponse{Name: "Reviewer", Description: "d", Instructions: "i", SuggestedSkillIDs: []uuid.UUID{}})
	resp, out = get()
	projectFields(t, resp, out, 200)
}

func TestDaemonRPCGenerateConversationalDraft(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "rpc-builder@example.test", "admin")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	conn := openDaemon(t, f, token.Token, rt)
	const path = "/api/agents/generate"

	// The first message passes the runtime's models. The server keeps a listed model and the first three
	// valid starters.
	get := startDaemonHTTP(t, admin, "POST", path, fmt.Sprintf(`{"runtime_id":%q,"prompt":"Draft a release reviewer"}`, rt.ID))
	answerDraftModels(t, conn, "test/opus", "test/haiku")
	id, params := readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	var req protocol.GenerateAgentRequest
	if json.Unmarshal(params, &req) != nil || !slices.Equal(req.AvailableModels, []string{"test/opus", "test/haiku"}) ||
		req.History != nil || req.CurrentDraft != nil {
		t.Fatalf("bad first request: %s", params)
	}
	answerDaemonRPC(t, conn, id, protocol.GenerateAgentResponse{
		Name: "Release reviewer", Description: "Reviews releases", Instructions: "Check the notes", SuggestedSkillIDs: []uuid.UUID{},
		Model: "test/haiku", Visibility: "private", Reply: "  Drafted a release reviewer.\x07\n  ",
		ConversationStarters: []protocol.AgentConversationStarter{
			{Label: " Notes ", Prompt: " Check the release notes "}, {Label: "Empty", Prompt: " "},
			{Label: strings.Repeat("长", 81), Prompt: "Label too long"}, {Label: "Tag", Prompt: "Tag the release"},
			{Label: "Diff", Prompt: "Review the diff"}, {Label: "Fourth", Prompt: "Over the limit"},
		},
	})
	resp, body := get()
	data := projectFields(t, resp, body, 200)
	issueField(t, data, "model", `"test/haiku"`)
	issueField(t, data, "visibility", `"private"`)
	issueField(t, data, "reply", `"Drafted a release reviewer."`)
	issueField(t, data, "conversation_starters",
		`[{"label":"Notes","prompt":"Check the release notes"},{"label":"Tag","prompt":"Tag the release"},{"label":"Diff","prompt":"Review the diff"}]`)

	// A revision carries the conversation and the edited draft, beyond the default body limit. A daemon that
	// predates the new fields leaves them out, so the hand-typed model, visibility and starters stay.
	history := make([]protocol.AgentBuilderTurn, 12)
	for i := range history {
		history[i] = protocol.AgentBuilderTurn{Role: []string{"user", "assistant"}[i%2], Text: strings.Repeat("你", 4000)}
	}
	history[0].Text = "  Draft a release reviewer  "
	revision, err := json.Marshal(map[string]any{
		"runtime_id": rt.ID, "prompt": "Make it stricter", "history": history,
		"current_draft": map[string]any{
			"name": "Release reviewer", "description": "", "instructions": strings.Repeat("a", 30000), "suggested_skill_ids": []string{},
			"model": " custom/hand-typed ", "visibility": "private",
			"conversation_starters": []map[string]string{{"label": " Notes ", "prompt": " Check the release notes "}},
		},
	})
	if err != nil || len(revision) <= 64<<10 {
		t.Fatalf("the revision must exceed the default body limit: %d %v", len(revision), err)
	}
	get = startDaemonHTTP(t, admin, "POST", path, string(revision))
	id, params = readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	req = protocol.GenerateAgentRequest{}
	if json.Unmarshal(params, &req) != nil || len(req.History) != 12 ||
		req.History[0] != (protocol.AgentBuilderTurn{Role: "user", Text: "Draft a release reviewer"}) || req.History[1].Role != "assistant" ||
		req.CurrentDraft == nil || req.CurrentDraft.Model != "custom/hand-typed" || req.CurrentDraft.Visibility != "private" ||
		!slices.Equal(req.CurrentDraft.ConversationStarters, []protocol.AgentConversationStarter{{Label: "Notes", Prompt: "Check the release notes"}}) ||
		!slices.Equal(req.AvailableModels, []string{"test/opus", "test/haiku"}) {
		t.Fatalf("bad revision request: history=%d models=%v", len(req.History), req.AvailableModels)
	}
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(
		`{"name":"Release reviewer","description":"Strict","instructions":"Check strictly","suggested_skill_ids":[]}`)})
	resp, body = get()
	data = projectFields(t, resp, body, 200)
	issueField(t, data, "model", `"custom/hand-typed"`)
	issueField(t, data, "visibility", `"private"`)
	issueField(t, data, "conversation_starters", `[{"label":"Notes","prompt":"Check the release notes"}]`)
	if _, ok := data["reply"]; ok {
		t.Fatalf("an older daemon's revision gained a reply: %s", body)
	}

	// An invented model, an unknown visibility and invalid starters keep the current draft's values.
	get = startDaemonHTTP(t, admin, "POST", path, fmt.Sprintf(`{"runtime_id":%q,"prompt":"Use a faster model","current_draft":`+
		`{"name":"Release reviewer","description":"","instructions":"Check","suggested_skill_ids":[],"model":"test/opus","visibility":"private"}}`, rt.ID))
	id, _ = readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	answerDaemonRPC(t, conn, id, protocol.GenerateAgentResponse{
		Name: "Release reviewer", Description: "Fast", Instructions: "Check", SuggestedSkillIDs: []uuid.UUID{},
		Model: "made-up/model", Visibility: "team", ConversationStarters: []protocol.AgentConversationStarter{{Prompt: "No label"}},
	})
	resp, body = get()
	data = projectFields(t, resp, body, 200)
	issueField(t, data, "model", `"test/opus"`)
	issueField(t, data, "visibility", `"private"`)
	if _, ok := data["conversation_starters"]; ok {
		t.Fatalf("invalid starters leaked: %s", body)
	}
}

func TestDaemonRPCGenerateChecksModelsAfterAColdList(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "rpc-builder-models@example.test", "admin")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	conn := openDaemon(t, f, token.Token, rt)
	body := fmt.Sprintf(`{"runtime_id":%q,"prompt":"Draft a reviewer"}`, rt.ID)
	draft := protocol.GenerateAgentResponse{Name: "Reviewer", Description: "Reviews", Instructions: "Check", SuggestedSkillIDs: []uuid.UUID{}}

	// Without a model list the daemon lists its own models, and the server checks the choice once the list loads.
	get := startDaemonHTTP(t, admin, "POST", "/api/agents/generate", body)
	id, _ := readDaemonRPC(t, conn, protocol.RPCListModels)
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{
		Error: &protocol.RPCError{Code: "list_models_failed", Message: "not ready"},
	})
	id, params := readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	if strings.Contains(string(params), "available_models") {
		t.Fatalf("an unavailable model list was sent: %s", params)
	}
	draft.Model = "test/local"
	answerDaemonRPC(t, conn, id, draft)
	answerDraftModels(t, conn, "test/local")
	resp, out := get()
	issueField(t, projectFields(t, resp, out, 200), "model", `"test/local"`)

	get = startDaemonHTTP(t, admin, "POST", "/api/agents/generate", body)
	id, _ = readDaemonRPC(t, conn, protocol.RPCGenerateAgent)
	draft.Model = "test/unlisted"
	answerDaemonRPC(t, conn, id, draft)
	resp, out = get()
	if data := projectFields(t, resp, out, 200); data["model"] != nil {
		t.Fatalf("an unlisted model was accepted: %s", out)
	}
}

func TestDaemonRPCGenerateValidatesConversationInput(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "rpc-builder-validation@example.test", "admin")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	withHistory := func(count int, role, text string) string {
		turns := make([]protocol.AgentBuilderTurn, count)
		for i := range turns {
			turns[i] = protocol.AgentBuilderTurn{Role: role, Text: text}
		}
		raw, _ := json.Marshal(map[string]any{"runtime_id": rt.ID, "prompt": "Revise", "history": turns})
		return string(raw)
	}
	withDraft := func(extra string) string {
		return fmt.Sprintf(`{"runtime_id":%q,"prompt":"Revise","current_draft":{"name":"Reviewer","description":"",`+
			`"instructions":"","suggested_skill_ids":[]%s}}`, rt.ID, extra)
	}
	for _, tc := range []struct{ body, field string }{
		{withHistory(13, "user", "Hi"), "history"},
		{withHistory(1, "system", "Hi"), "history"},
		{withHistory(1, "user", "  "), "history"},
		{withHistory(1, "assistant", strings.Repeat("你", 4001)), "history"},
		{withDraft(`,"visibility":"team"`), "current_draft.visibility"},
		{withDraft(fmt.Sprintf(`,"model":%q`, strings.Repeat("m", 129))), "current_draft.model"},
		{withDraft(`,"model":"bad\u0007model"`), "current_draft.model"},
		{withDraft(`,"conversation_starters":[{"label":"a","prompt":"a"},{"label":"b","prompt":"b"},` +
			`{"label":"c","prompt":"c"},{"label":"d","prompt":"d"}]`), "current_draft.conversation_starters"},
		{withDraft(`,"conversation_starters":[{"label":" ","prompt":"a"}]`), "current_draft.conversation_starters"},
		{withDraft(`,"reply":"Drafted"`), ""},
	} {
		resp, body := skillRequest(t, admin, "POST", "/api/agents/generate", tc.body)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
}
