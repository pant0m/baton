package handler_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"baton/server/internal/service"
)

func skillRequest(t *testing.T, f projectFixture, method, path, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, path, input)
}

func TestSkillRoutesRolesBindingAndFiles(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	admin, _ := f.member(t, f.ws, "skill-admin@x.com", "admin")
	member, _ := f.member(t, f.ws, "skill-member@x.com", "member")
	const create = `{"name":"review","description":"Review changes","content":"# Review","files":[{"rel_path":"docs/a.md","content":"a"}]}`
	resp, body := skillRequest(t, admin, "POST", "/api/skills", create)
	created := projectFields(t, resp, body, 201)
	id := strings.Trim(string(created["id"]), `"`)
	path := "/api/skills/" + id
	agent := createAgent(t, f, `{"name":"Reviewer"}`)
	bindingsPath := "/api/agents/" + agent + "/skills"
	bindingPath := bindingsPath + "/" + id

	resp, body = skillRequest(t, member, "GET", "/api/skills", "")
	if resp.StatusCode != 200 || !strings.Contains(body, id) || strings.Contains(body, `"content"`) {
		t.Fatalf("list skills = %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, member, "GET", path, "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"rel_path":"docs/a.md"`) {
		t.Fatalf("read skill = %d %s", resp.StatusCode, body)
	}
	for _, req := range []struct{ method, path string }{
		{"POST", "/api/skills"}, {"PATCH", path}, {"DELETE", path}, {"PUT", path + "/files"},
		{"DELETE", path + "/files?path=docs/a.md"}, {"POST", path + "/refresh"},
		{"POST", "/api/skills/import/upload"}, {"POST", "/api/skills/import/github"},
		{"PUT", bindingPath}, {"DELETE", bindingPath},
	} {
		resp, body = skillRequest(t, member, req.method, req.path, "")
		assertStatusError(t, resp, body, 403, "forbidden", "")
	}
	resp, body = skillRequest(t, f, "POST", "/api/skills", create)
	assertStatusError(t, resp, body, 409, "skill_name_conflict", "")
	if !strings.Contains(body, `"existing_id":"`+id+`"`) {
		t.Fatalf("conflict body = %s", body)
	}

	resp, body = skillRequest(t, admin, "PUT", bindingPath, `{"enabled":false}`)
	if resp.StatusCode != 200 || !strings.Contains(body, `"enabled":false`) {
		t.Fatalf("bind = %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, member, "GET", bindingsPath, "")
	if resp.StatusCode != 200 || !strings.Contains(body, id) || !strings.Contains(body, `"enabled":false`) {
		t.Fatalf("bindings = %d %s", resp.StatusCode, body)
	}

	resp, body = skillRequest(t, admin, "PATCH", path, `{"name":"review-v2"}`)
	if resp.StatusCode != 200 || !strings.Contains(body, `"name":"review-v2"`) ||
		!strings.Contains(body, `name: \"review-v2\"`) {
		t.Fatalf("patch skill = %d %s", resp.StatusCode, body)
	}
	var large service.SkillFileInput
	large.RelPath, large.Content = "docs/b.md", strings.Repeat("b", 70<<10)
	fileJSON, err := json.Marshal(large)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = skillRequest(t, admin, "PUT", path+"/files", string(fileJSON))
	if resp.StatusCode != 200 || !strings.Contains(body, `"size_bytes":71680`) {
		t.Fatalf("put file status = %d", resp.StatusCode)
	}
	resp, body = skillRequest(t, admin, "PUT", path+"/files", `{"rel_path":"DOCS/B.md","content":"replacement","create_only":true}`)
	assertStatusError(t, resp, body, 409, "skill_file_exists", "")
	resp, body = skillRequest(t, admin, "GET", path, "")
	if resp.StatusCode != 200 || !strings.Contains(body, strings.Repeat("b", 70<<10)) || strings.Contains(body, "replacement") {
		t.Fatal("create-only conflict changed the existing file")
	}
	resp, body = skillRequest(t, admin, "PUT", path+"/files", `{"rel_path":"docs/a.md/child","content":"bad"}`)
	assertStatusError(t, resp, body, 400, "validation", "files")
	resp, body = skillRequest(t, admin, "DELETE", path+"/files?path=docs%2Fa.md", "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete file = %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, member, "GET", path, "")
	if resp.StatusCode != 200 || strings.Contains(body, "docs/a.md") || !strings.Contains(body, "docs/b.md") {
		t.Fatalf("file list after deletion status = %d", resp.StatusCode)
	}

	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = skillRequest(t, other, "GET", path, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = skillRequest(t, admin, "DELETE", bindingPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("unbind = %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, admin, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete skill = %d %s", resp.StatusCode, body)
	}
}

func TestSkillMultipartRoutes(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const manifest = "---\nname: checklist\ndescription: Review release notes\nmetadata: {author: team}\n---\n# Checklist"
	upload := func(write func(*multipart.Writer)) (*http.Response, string) {
		t.Helper()
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		write(w)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/skills/import/upload", &body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("X-Workspace-ID", f.ws.String())
		return performAuthRequest(t, f.client, req, f.csrf)
	}
	writeFile := func(w *multipart.Writer, field, filename, content string) {
		t.Helper()
		part, err := w.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := upload(func(w *multipart.Writer) {
		writeFile(w, "files", "SKILL.md", manifest)
		writeFile(w, "files", "guide.md", "guide")
		for _, path := range []string{"SKILL.md", "docs/guide.md"} {
			if err := w.WriteField("paths", path); err != nil {
				t.Fatal(err)
			}
		}
	})
	if resp.StatusCode != 201 || !strings.Contains(body, `"action":"created"`) || !strings.Contains(body, "docs/guide.md") {
		t.Fatalf("files upload = %d %s", resp.StatusCode, body)
	}

	if !strings.Contains(body, `metadata: {author: team}\n---\n# Checklist`) {
		t.Fatalf("upload changed manifest bytes: %s", body)
	}
	for _, tc := range []struct {
		header string
		status int
	}{
		{"name: 2026-11-27\nsummary: &summary Release notes\ndescription: *summary\nmetadata: {true: a, \"TRUE\": b}\n", 201},
		{"name: duplicate-key\ndescription: Release notes\nmetadata: {true: a, TRUE: b}\n", 400},
		{"name: int-duplicate\ndescription: Release notes\nmetadata: {!!int 010: a, 10: b}\n", 400},
		{"name: int-distinct\ndescription: Release notes\nmetadata: {!!int 010: a, 8: b}\n", 201},
		{"name: octal-duplicate\ndescription: Release notes\nmetadata: {!!int 0o10: a, 8: b}\n", 400},
		{"name: hex-duplicate\ndescription: Release notes\nmetadata: {!!int 0x10: a, 16: b}\n", 400},
		{"name: float-string-duplicate\ndescription: Release notes\nmetadata: {!!float 10: a, \"10\": b}\n", 400},
		{"name: float-int-distinct\ndescription: Release notes\nmetadata: {!!float 10: a, 10: b}\n", 201},
		{"name: float-decimal-duplicate\ndescription: Release notes\nmetadata: {!!float 10.: a, 10: b}\n", 400},
		{"name: float-exponent-duplicate\ndescription: Release notes\nmetadata: {!!float 1e1: a, 10: b}\n", 400},
		{"name: nan-distinct\ndescription: Release notes\nmetadata: {!!float .nan: a, .NaN: b}\n", 201},
		{"name: aliases-allowed\ndescription: &summary Release notes\nmetadata: [" + strings.Repeat("*summary, ", 99) + "]\n", 201},
		{"name: aliases-excessive\ndescription: &summary Release notes\nmetadata: [" + strings.Repeat("*summary, ", 101) + "]\n", 400},
	} {
		content := "---\n" + tc.header + "---\n"
		resp, body := upload(func(w *multipart.Writer) {
			writeFile(w, "files", "SKILL.md", content)
			if err := w.WriteField("paths", "SKILL.md"); err != nil {
				t.Fatal(err)
			}
		})
		if tc.status == 400 {
			assertStatusError(t, resp, body, 400, "validation", "content")
			continue
		}
		var stored struct{ Skill service.SkillDetail }
		if err := json.Unmarshal([]byte(body), &stored); resp.StatusCode != 201 || err != nil ||
			stored.Skill.Description != "Release notes" || stored.Skill.Content != content {
			t.Fatalf("upload = %d %s", resp.StatusCode, body)
		}
	}

	resp, body = upload(func(w *multipart.Writer) {
		writeFile(w, "files", "SKILL.md", strings.Replace(manifest, "{author: team}", "]", 1))
		if err := w.WriteField("paths", "SKILL.md"); err != nil {
			t.Fatal(err)
		}
	})
	assertStatusError(t, resp, body, 400, "validation", "content")

	resp, body = upload(func(w *multipart.Writer) {
		var archive bytes.Buffer
		z := zip.NewWriter(&archive)
		part, err := z.Create("wrapper/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(manifest)); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		writeFile(w, "archive", "skill.zip", archive.String())
		if err := w.WriteField("on_conflict", "skip"); err != nil {
			t.Fatal(err)
		}
	})
	if resp.StatusCode != 200 || !strings.Contains(body, `"action":"skipped"`) || !strings.Contains(body, "existing_id") {
		t.Fatalf("ZIP upload = %d %s", resp.StatusCode, body)
	}
}

func TestSkillCreateValidatesYAMLFrontmatter(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for _, tc := range []struct {
		key, value string
		valid      bool
	}{
		{"metadata", "{author: team}", true},
		{"metadata", "]", false},
		{"description", "Duplicate description", false},
	} {
		input := service.SkillImportBundle{
			Name: "checklist", Description: "Review release notes",
			Content: "---\r\nname: checklist\r\ndescription: Review release notes\r\n" + tc.key + ": " + tc.value + "\r\n---\r\n# Checklist",
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := skillRequest(t, f, "POST", "/api/skills", string(raw))
		if !tc.valid {
			assertStatusError(t, resp, body, 400, "validation", "content")
			continue
		}
		var stored service.SkillDetail
		if err := json.Unmarshal([]byte(body), &stored); resp.StatusCode != 201 || err != nil || stored.Content != input.Content {
			t.Fatalf("create changed valid manifest = %d %s", resp.StatusCode, body)
		}
	}
}

func TestSkillCreateAcceptsBundleAtSizeLimits(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const header = "---\nname: large\ndescription: Full bundle\n---\n"
	input := service.SkillImportBundle{
		Name: "large", Description: "Full bundle",
		Content: header + strings.Repeat("x", service.MaxSkillFileBytes-len(header)),
	}
	content := strings.Repeat("s", service.MaxSkillFileBytes)
	for i := range service.MaxSkillSupportingBytes / service.MaxSkillFileBytes {
		input.Files = append(input.Files, service.SkillFileInput{RelPath: fmt.Sprintf("file-%d", i), Content: content})
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := skillRequest(t, f, "POST", "/api/skills", string(raw))
	if resp.StatusCode != 201 {
		t.Fatalf("full bundle = %d %.300s", resp.StatusCode, body)
	}
	var stored service.SkillDetail
	if err := json.Unmarshal([]byte(body), &stored); err != nil ||
		len(stored.Content) != service.MaxSkillFileBytes || len(stored.Files) != len(input.Files) {
		t.Fatalf("full bundle response has bad limits: %v", err)
	}
}

func TestSkillFileJSONSurrogates(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	resp, body := skillRequest(t, f, "POST", "/api/skills",
		`{"name":"unicode","description":"Review changes","files":[{"rel_path":"guide.md","content":"original"}]}`)
	created := projectFields(t, resp, body, 201)
	path := "/api/skills/" + strings.Trim(string(created["id"]), `"`)
	put := func(content string) (*http.Response, string) {
		return skillRequest(t, f, "PUT", path+"/files", `{"rel_path":"guide.md","content":"`+content+`"}`)
	}
	for _, invalid := range []string{`\uD800`, `\uDFFF`, `\uD800\u0041`} {
		resp, body = put(invalid)
		assertStatusError(t, resp, body, 400, "validation", "")
	}
	resp, body = skillRequest(t, f, "GET", path, "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"content":"original"`) {
		t.Fatalf("rejected edit changed file = %d %s", resp.StatusCode, body)
	}
	for _, pair := range [][2]string{{`\uD83D\uDE80`, "🚀"}, {`\uFFFD`, "�"}, {`\\uD800`, `\uD800`}} {
		resp, body = put(pair[0])
		var file service.SkillFile
		if err := json.Unmarshal([]byte(body), &file); resp.StatusCode != 200 || err != nil || file.Content != pair[1] {
			t.Fatalf("put %s = %d %s", pair[0], resp.StatusCode, body)
		}
	}
}

func TestSkillPatchPreservesNameAliasedToDescription(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const manifest = "---\ndescription: &label checklist\nname: *label\n---\n# Checklist"
	raw, err := json.Marshal(service.SkillImportBundle{Name: "checklist", Description: "checklist", Content: manifest})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := skillRequest(t, f, "POST", "/api/skills", string(raw))
	created := projectFields(t, resp, body, 201)
	path := "/api/skills/" + strings.Trim(string(created["id"]), `"`)
	resp, body = skillRequest(t, f, "PATCH", path, `{"description":"New description"}`)
	var stored service.SkillDetail
	if err := json.Unmarshal([]byte(body), &stored); resp.StatusCode != 200 || err != nil ||
		stored.Name != "checklist" || stored.Description != "New description" ||
		!strings.Contains(stored.Content, "name: \"checklist\"") || !strings.HasSuffix(stored.Content, "# Checklist") {
		t.Fatalf("patch = %d %s", resp.StatusCode, body)
	}
}

func TestSkillAutoBindAndAgentDefaultBinding(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)

	// Create one skill with auto_bind: true and one with default (false).
	resp, body := skillRequest(t, f, "POST", "/api/skills",
		`{"name":"default-guide","description":"Auto-bound skill","content":"# Guide","auto_bind":true}`)
	var defaultSkill service.SkillDetail
	if err := json.Unmarshal([]byte(body), &defaultSkill); resp.StatusCode != 201 || err != nil || !defaultSkill.AutoBind {
		t.Fatalf("create auto_bind skill = %d %s (err=%v)", resp.StatusCode, body, err)
	}

	resp, body = skillRequest(t, f, "POST", "/api/skills",
		`{"name":"optional-guide","description":"Opt-in skill","content":"# Optional"}`)
	var optSkill service.SkillDetail
	if err := json.Unmarshal([]byte(body), &optSkill); resp.StatusCode != 201 || err != nil || optSkill.AutoBind {
		t.Fatalf("create default-false skill = %d %s (err=%v)", resp.StatusCode, body, err)
	}

	// Create an auto_bind skill in another workspace to ensure workspace isolation.
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = skillRequest(t, other, "POST", "/api/skills",
		`{"name":"foreign-default","description":"Other workspace","content":"# Foreign","auto_bind":true}`)
	if resp.StatusCode != 201 {
		t.Fatalf("create foreign skill = %d %s", resp.StatusCode, body)
	}

	// List skills returns accurate auto_bind values.
	resp, body = skillRequest(t, f, "GET", "/api/skills", "")
	var listed struct {
		Skills []service.SkillSummary `json:"skills"`
	}
	if err := json.Unmarshal([]byte(body), &listed); resp.StatusCode != 200 || err != nil || len(listed.Skills) != 2 {
		t.Fatalf("list skills = %d %s (err=%v)", resp.StatusCode, body, err)
	}
	autoBindByName := map[string]bool{}
	for _, s := range listed.Skills {
		autoBindByName[s.Name] = s.AutoBind
	}
	if !autoBindByName["default-guide"] || autoBindByName["optional-guide"] {
		t.Fatalf("unexpected auto_bind flags in list: %+v", autoBindByName)
	}

	// PATCH toggles auto_bind and preserves it on unrelated edits.
	optPath := "/api/skills/" + optSkill.ID.String()
	resp, body = skillRequest(t, f, "PATCH", optPath, `{"auto_bind":true}`)
	var patched service.SkillDetail
	if err := json.Unmarshal([]byte(body), &patched); resp.StatusCode != 200 || err != nil || !patched.AutoBind {
		t.Fatalf("patch auto_bind true = %d %s (err=%v)", resp.StatusCode, body, err)
	}
	resp, body = skillRequest(t, f, "PATCH", optPath, `{"description":"Still auto bound"}`)
	if err := json.Unmarshal([]byte(body), &patched); resp.StatusCode != 200 || err != nil ||
		!patched.AutoBind || patched.Description != "Still auto bound" {
		t.Fatalf("patch description lost auto_bind = %d %s (err=%v)", resp.StatusCode, body, err)
	}
	resp, body = skillRequest(t, f, "PATCH", optPath, `{"auto_bind":false}`)
	if err := json.Unmarshal([]byte(body), &patched); resp.StatusCode != 200 || err != nil || patched.AutoBind {
		t.Fatalf("patch auto_bind false = %d %s (err=%v)", resp.StatusCode, body, err)
	}

	listAgentSkills := func(agentID string) []service.AgentSkill {
		t.Helper()
		resp, body := skillRequest(t, f, "GET", "/api/agents/"+agentID+"/skills", "")
		var out struct {
			Skills []service.AgentSkill `json:"skills"`
		}
		if err := json.Unmarshal([]byte(body), &out); resp.StatusCode != 200 || err != nil {
			t.Fatalf("list agent skills = %d %s (err=%v)", resp.StatusCode, body, err)
		}
		return out.Skills
	}

	// Creating an agent without auto_bind_defaults binds workspace auto_bind skills automatically.
	agentDefault := createAgent(t, f, `{"name":"AutoBoundAgent"}`)
	bound := listAgentSkills(agentDefault)
	if len(bound) != 1 || bound[0].SkillID != defaultSkill.ID || !bound[0].Enabled || !bound[0].AutoBind {
		t.Fatalf("default agent bindings = %+v, want only %s enabled with auto_bind=true", bound, defaultSkill.ID)
	}

	// Creating an agent with auto_bind_defaults: false binds no default skills.
	agentOptOut := createAgent(t, f, `{"name":"OptOutAgent","auto_bind_defaults":false}`)
	if bound := listAgentSkills(agentOptOut); len(bound) != 0 {
		t.Fatalf("opt-out agent bindings = %+v, want none", bound)
	}

	// Creating an agent with auto_bind_defaults: true binds default skills.
	agentExplicit := createAgent(t, f, `{"name":"ExplicitAgent","auto_bind_defaults":true}`)
	if bound := listAgentSkills(agentExplicit); len(bound) != 1 || bound[0].SkillID != defaultSkill.ID || !bound[0].Enabled {
		t.Fatalf("explicit-true agent bindings = %+v, want %s", bound, defaultSkill.ID)
	}

	// Validation rejects non-boolean / null auto_bind_defaults and unknown fields.
	for _, payload := range []string{
		`{"name":"BadType","auto_bind_defaults":"false"}`,
		`{"name":"NullFlag","auto_bind_defaults":null}`,
	} {
		resp, body = agentRequest(t, f, "POST", "", payload)
		assertStatusError(t, resp, body, 400, "validation", "auto_bind_defaults")
	}
	resp, body = agentRequest(t, f, "POST", "", `{"name":"UnknownField","no_such_field":true}`)
	assertStatusError(t, resp, body, 400, "validation", "no_such_field")
}
