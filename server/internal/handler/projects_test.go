package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

type projectFixture struct {
	server *testutil.Server
	client *http.Client
	csrf   string
	ws     uuid.UUID
}

func newProjectFixture(t *testing.T) projectFixture {
	t.Helper()
	s := testutil.NewServer(t)
	client, csrf := loginClient(t, s)
	return projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
}

func (f projectFixture) request(t *testing.T, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/projects"+suffix, input)
}

func projectFields(t *testing.T, resp *http.Response, body string, status int) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil || resp.StatusCode != status {
		t.Fatalf("response = %d %s, want %d", resp.StatusCode, body, status)
	}
	return fields
}

func (f projectFixture) create(t *testing.T, input string) (string, map[string]json.RawMessage) {
	t.Helper()
	resp, body := f.request(t, http.MethodPost, "", input)
	fields := projectFields(t, resp, body, http.StatusCreated)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("project ID = %s", fields["id"])
	}
	return "/" + id.String(), fields
}

func TestCreateProjectDefaults(t *testing.T) {
	f := newProjectFixture(t)
	_, fields := f.create(t, `{"name":"  Releases  "}`)
	q := db.New(f.server.Pool)
	defaultID, err := q.GetDefaultWorkflowID(t.Context(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	var owner uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT user_id FROM members WHERE workspace_id = $1 AND role = 'owner'", f.ws).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"name": `"Releases"`, "status": `"planned"`, "priority": `"none"`, "uses_default": "true",
		"workflow_id": fmt.Sprintf("%q", defaultID),
		"creator":     fmt.Sprintf(`{"type":"member","id":"%s"}`, owner),
	} {
		if string(fields[key]) != want {
			t.Errorf("%s = %s, want %s", key, fields[key], want)
		}
	}
	for _, key := range []string{"created_at", "updated_at"} {
		var at time.Time
		if err := json.Unmarshal(fields[key], &at); err != nil || !at.Equal(f.server.Clock.Now()) {
			t.Errorf("%s = %s, want %s", key, fields[key], f.server.Clock.Now())
		}
	}
}

func TestProjectValidation(t *testing.T) {
	f := newProjectFixture(t)
	for _, tc := range []struct{ field, input string }{
		{"name", `{"name":" "}`},
		{"status", `{"name":"A","status":"active"}`},
		{"priority", `{"name":"A","priority":"normal"}`},
		{"target_date", `{"name":"A","start_date":"2026-12-11","target_date":"2026-12-10"}`},
		{"start_date", `{"name":"A","start_date":"2026-2-01"}`},
		{"start_date", `{"name":"A","start_date":20260201}`},
		{"start_date", `{"name":"A","start_date":"2026-02-30"}`},
		{"icon", `{"name":"A","icon":"🧪🚀"}`},
		{"icon", `{"name":"A","icon":"👨‍👩‍👧‍👦"}`},
		{"icon", `{"name":"A","icon":"<img>"}`},
		{"workflow_id", `{"name":"A","workflow_id":null}`},
	} {
		resp, body := f.request(t, http.MethodPost, "", tc.input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	path, _ := f.create(t, `{"name":"A","icon":"🏳️‍🌈","target_date":"2026-12-10"}`)
	resp, body := f.request(t, http.MethodPatch, path, `{"start_date":"2026-12-11"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_date")
	resp, body = f.request(t, http.MethodPatch, path, `{"workflow_id":"`+uuid.NewString()+`"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "workflow_id")
}

func (f projectFixture) otherWorkspace(t *testing.T) uuid.UUID {
	t.Helper()
	resp, body := authRequest(t, f.client, f.server, http.MethodPost, "/api/workspaces", `{"name":"Other","slug":"project-other"}`, f.csrf)
	fields := projectFields(t, resp, body, http.StatusCreated)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f projectFixture) member(t *testing.T, ws uuid.UUID, email, role string) (projectFixture, uuid.UUID) {
	t.Helper()
	client, csrf := loginClientForEmail(t, f.server, email)
	user, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AddWorkspaceMember(t, f.server.Pool, ws, user.ID, role)
	return projectFixture{f.server, client, csrf, ws}, user.ID
}

func TestLeadMustBeAMember(t *testing.T) {
	f := newProjectFixture(t)
	_, outsider := f.member(t, f.otherWorkspace(t), "project-outsider@x.com", "member")
	var rejected string
	for _, id := range []uuid.UUID{outsider, uuid.New()} {
		resp, body := f.request(t, http.MethodPost, "", fmt.Sprintf(`{"name":"A","lead":{"type":"member","id":"%s"}}`, id))
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "lead")
		if rejected != "" && rejected != body {
			t.Errorf("different validation bodies %s / %s", rejected, body)
		}
		rejected = body
	}
	for _, kind := range []string{"agent", "squad"} {
		resp, body := f.request(t, http.MethodPost, "", fmt.Sprintf(`{"name":"A","lead":{"type":"%s","id":"%s"}}`, kind, uuid.New()))
		assertStatusError(t, resp, body, http.StatusBadRequest, "not_supported_yet", "")
	}
	_, member := f.member(t, f.ws, "project-member@x.com", "member")
	lead := fmt.Sprintf(`{"type":"member","id":"%s"}`, member)
	path, fields := f.create(t, `{"name":"A","lead":`+lead+`}`)
	if string(fields["lead"]) != lead {
		t.Errorf("lead = %s", fields["lead"])
	}
	resp, body := f.request(t, http.MethodPatch, path, `{"lead":null}`)
	if got := string(projectFields(t, resp, body, http.StatusOK)["lead"]); got != "null" {
		t.Errorf("cleared lead = %s", got)
	}
}

func TestUpdateIsPartialAndNullClearsDates(t *testing.T) {
	f := newProjectFixture(t)
	path, original := f.create(t, `{"name":"A","start_date":"2026-02-05","target_date":"2026-03-05","description":"Original","priority":"high"}`)
	resp, body := f.request(t, http.MethodPatch, path, `{"name":"B","start_date":null}`)
	fields := projectFields(t, resp, body, http.StatusOK)
	for key, want := range map[string]string{"name": `"B"`, "start_date": "null", "target_date": `"2026-03-05"`, "description": `"Original"`, "priority": `"high"`} {
		if string(fields[key]) != want {
			t.Errorf("%s = %s, want %s", key, fields[key], want)
		}
	}
	if string(fields["created_at"]) != string(original["created_at"]) {
		t.Error("patch changed created_at")
	}
}

func TestDeleteProjectRequiresCreatorOrAdmin(t *testing.T) {
	f := newProjectFixture(t)
	creator, _ := f.member(t, f.ws, "project-creator@x.com", "member")
	member, _ := f.member(t, f.ws, "project-noncreator@x.com", "member")
	path, _ := creator.create(t, `{"name":"A"}`)
	resource := creator.addResource(t, path, repositoryResource)
	resp, body := member.request(t, http.MethodDelete, path, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = creator.request(t, http.MethodDelete, path, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("creator delete = %d %s", resp.StatusCode, body)
	}
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM project_resources WHERE workspace_id = $1 AND id = $2", f.ws, strings.TrimPrefix(resource, "/")).Scan(&count); err != nil || count != 0 {
		t.Fatalf("resources left = %d, %v", count, err)
	}
	path, _ = creator.create(t, `{"name":"B"}`)
	admin, _ := f.member(t, f.ws, "project-admin@x.com", "admin")
	resp, body = admin.request(t, http.MethodDelete, path, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("admin delete = %d %s", resp.StatusCode, body)
	}
}

func TestProjectsAreWorkspaceScoped(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resource := f.addResource(t, path, repositoryResource)
	sameWorkspace, _ := f.create(t, `{"name":"B"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		resp, body := other.request(t, method, path, `{"name":"change"}`)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		resp, body := other.request(t, method, path+"/resources", repositoryResource)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	}
	otherPath, _ := other.create(t, `{"name":"Other"}`)
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		for fixture, prefix := range map[projectFixture]string{other: otherPath, f: sameWorkspace} {
			resp, body := fixture.request(t, method, prefix+"/resources"+resource, `{"label":"changed"}`)
			assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
		}
	}
}

const repositoryResource = `{"kind":"repository","ref":{"url":"https://example.com/Org/Repo.git"},"label":"Source"}`

func (f projectFixture) addResource(t *testing.T, path, input string) string {
	t.Helper()
	resp, body := f.request(t, http.MethodPost, path+"/resources", input)
	fields := projectFields(t, resp, body, http.StatusCreated)
	var id uuid.UUID
	if err := json.Unmarshal(fields["id"], &id); err != nil || id == uuid.Nil {
		t.Fatalf("resource ID = %s", fields["id"])
	}
	return "/" + id.String()
}

func TestAddRepositoryResource(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resources := path + "/resources"
	id := f.addResource(t, path, repositoryResource)
	f.addResource(t, path, `{"kind":"repository","ref":{"url":"https://example.com/second"}}`)
	resp, body := f.request(t, http.MethodGet, resources, "")
	var list map[string][]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != http.StatusOK || len(list) != 1 || len(list["resources"]) != 2 {
		t.Fatalf("resources = %d %s", resp.StatusCode, body)
	}
	first, second := list["resources"][0], list["resources"][1]
	assertWorkflowKeys(t, first, "id", "project_id", "kind", "ref", "label", "position", "created_by", "created_at", "updated_at")
	if string(first["id"]) != fmt.Sprintf("%q", id[1:]) || string(first["position"]) != "0" || string(second["position"]) != "1" || string(first["label"]) != `"Source"` {
		t.Fatalf("resources out of order: %s", body)
	}
	resp, body = f.request(t, http.MethodPatch, resources+id, `{"position":9,"label":"Main","ref":{"git_ref":"main"}}`)
	fields := projectFields(t, resp, body, http.StatusOK)
	var ref map[string]string
	if err := json.Unmarshal(fields["ref"], &ref); err != nil || ref["git_ref"] != "main" || ref["url"] != "https://example.com/Org/Repo.git" ||
		string(fields["position"]) != "9" || string(fields["label"]) != `"Main"` {
		t.Errorf("patch resource = %s", body)
	}
	resp, body = f.request(t, http.MethodDelete, resources+id, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete resource = %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodDelete, resources+id, "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
}

func TestRepositoryUrlValidation(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	for _, url := range []string{"ftp://x", "not a url", "https://", "https://x/" + strings.Repeat("a", 1991)} {
		resp, body := f.request(t, http.MethodPost, path+"/resources", fmt.Sprintf(`{"kind":"repository","ref":{"url":%q}}`, url))
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "url")
	}
	for _, url := range []string{" https://example.com/Org/Repo.git ", "ssh://git@example.com/Org/Repo.git", "git@example.com:Org/Repo.git"} {
		f.addResource(t, path, fmt.Sprintf(`{"kind":"repository","ref":{"url":%q}}`, url))
	}
	for _, ref := range []string{"has space", "a\u0085b", strings.Repeat("r", 201)} {
		input, err := json.Marshal(map[string]any{"kind": "repository", "ref": map[string]string{"url": "https://example.com/unique", "git_ref": ref}})
		if err != nil {
			t.Fatal(err)
		}
		resp, body := f.request(t, http.MethodPost, path+"/resources", string(input))
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "git_ref")
	}
}

func TestLocalDirectoryRules(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	for _, tc := range []struct{ field, ref string }{
		{"path", `{"machine_id":"machine","path":"relative"}`},
		{"machine_id", `{"machine_id":"","path":"/dir"}`},
		{"machine_id", `{"machine_id":"bad\u0000machine","path":"/dir"}`},
		{"mode", `{"machine_id":"machine","path":"/dir","mode":"invalid"}`},
	} {
		resp, body := f.request(t, http.MethodPost, path+"/resources", `{"kind":"local_directory","ref":`+tc.ref+`}`)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
	}
	res := f.addResource(t, path, `{"kind":"local_directory","ref":{"machine_id":"machine","path":"/dir///"}}`)
	f.addResource(t, path, `{"kind":"local_directory","ref":{"machine_id":"windows","path":"C:\\dir\\"}}`)
	resp, body := f.request(t, http.MethodGet, path+"/resources", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"path":"/dir"`) ||
		!strings.Contains(body, `"mode":"in_place"`) || !strings.Contains(body, `"path":"C:\\dir"`) {
		t.Fatalf("local directories = %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodPatch, path+"/resources"+res, `{"ref":{"mode":"worktree"}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"mode":"worktree"`) {
		t.Fatalf("update mode = %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodPost, path+"/resources", `{"kind":"local_directory","ref":{"machine_id":"machine","path":"/another"}}`)
	assertStatusError(t, resp, body, http.StatusConflict, "duplicate_resource", "")
}

func TestDuplicateResourceIs409(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	f.addResource(t, path, repositoryResource)
	resp, body := f.request(t, http.MethodPost, path+"/resources", `{"kind":"repository","ref":{"url":" https://example.com/Org/Repo/ "}}`)
	assertStatusError(t, resp, body, http.StatusConflict, "duplicate_resource", "")
	f.addResource(t, path, `{"kind":"repository","ref":{"url":"https://example.com/Org/repo"}}`)
}

func TestResourceKindCannotChange(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	res := f.addResource(t, path, repositoryResource)
	resp, body := f.request(t, http.MethodPatch, path+"/resources"+res, `{"kind":"local_directory"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "kind")
	resp, body = f.request(t, http.MethodPatch, path+"/resources"+res, `{"kind":"repository","ref":{"url":"https://example.com/different"}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "url")
}

func TestWorkflowUsedByProjectCannotBeDeleted(t *testing.T) {
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	workflow := createWorkflowViaHTTP(t, f.client, f.server, f.ws, f.csrf)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE projects SET workflow_id = $1 WHERE workspace_id = $2 AND id = $3",
		workflow[1:], f.ws, path[1:]); err != nil {
		t.Fatal(err)
	}
	resp, body := f.request(t, http.MethodGet, path, "")
	fields := projectFields(t, resp, body, http.StatusOK)
	if string(fields["workflow_id"]) != fmt.Sprintf("%q", workflow[1:]) || string(fields["uses_default"]) != "false" {
		t.Errorf("explicit workflow = %s", body)
	}
	resp, body = workflowRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, workflow, "")
	assertStatusError(t, resp, body, http.StatusConflict, "workflow_in_use", "")
	resp, body = f.request(t, http.MethodDelete, path, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("project delete = %d %s", resp.StatusCode, body)
	}
	resp, body = workflowRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodDelete, workflow, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("workflow delete = %d %s", resp.StatusCode, body)
	}
}

func TestProjectResponseShape(t *testing.T) {
	f := newProjectFixture(t)
	_, fields := f.create(t, `{"name":"A"}`)
	assertWorkflowKeys(t, fields, "id", "name", "icon", "description", "status", "priority", "lead",
		"start_date", "target_date", "workflow_id", "uses_default", "creator", "created_at", "updated_at")
	for _, key := range []string{"lead", "start_date", "target_date"} {
		if string(fields[key]) != "null" {
			t.Errorf("%s = %s", key, fields[key])
		}
	}
	f.server.Clock.Advance(time.Second)
	f.create(t, `{"name":"B"}`)
	resp, body := f.request(t, http.MethodGet, "", "")
	var list map[string][]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != http.StatusOK ||
		len(list) != 1 || len(list["projects"]) != 2 || string(list["projects"][0]["name"]) != `"B"` {
		t.Fatalf("project list = %d %s", resp.StatusCode, body)
	}
}
