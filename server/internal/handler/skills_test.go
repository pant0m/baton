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
