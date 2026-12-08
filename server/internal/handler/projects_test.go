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

func newProjectFixture(t *testing.T, opts ...testutil.Option) projectFixture {
	t.Helper()
	s := testutil.NewServer(t, opts...)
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
	t.Parallel()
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
		"name": `"Releases"`, "status": `"planned"`, "priority": `"none"`,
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
	t.Parallel()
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
		{"workflow_id", `{"name":"A","workflow_id":"not-a-uuid"}`},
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	path, _ = creator.create(t, `{"name":"C"}`)
	resp, body = f.request(t, http.MethodDelete, path, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("owner delete = %d %s", resp.StatusCode, body)
	}
}

func TestProjectsAreWorkspaceScoped(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	assertWorkflowKeys(t, first, "id", "project_id", "kind", "ref", "label", "position", "verification_policy", "created_by", "created_at", "updated_at")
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
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resources := path + "/resources"
	prefix := "https://x/"
	boundary := prefix + strings.Repeat("a", 1990)
	utf8Boundary := prefix + strings.Repeat("界", 663) + "a"
	label := strings.Repeat("a", 63)
	longHost := strings.Join([]string{label, label, label, strings.Repeat("b", 61)}, ".")
	for i, value := range []string{
		"http://host", " https://sample-host.com:443/org/repo.git ", "ssh://host/repo",
		"ssh://git_user.name-1@[2001:db8::1]:2222/repo.git", "https://[::1]/repo",
		"git_user.name-1@host-1.example:Org/Repo.git", boundary,
		"https://github.com/a/b", "https://github.com/a/b.git", "ssh://git@github.com:22/a/b.git",
		"git@github.com:a/b.git", "git@host:/srv/git/repo.git", "https://host/~user/repo", "https://[::1]:8443/a/b",
		"http://127.0.0.1:1/a+b_2.git", "https://host:65535/a", "https://" + longHost + "/repo",
	} {
		t.Run(fmt.Sprintf("valid URL %d", i), func(t *testing.T) {
			path, _ := f.create(t, `{"name":"Accept"}`)
			resp, body := f.request(t, http.MethodPost, path+"/resources", resourceInput("repository", map[string]string{"url": value}))
			fields := projectFields(t, resp, body, http.StatusCreated)
			var ref struct{ URL string }
			if err := json.Unmarshal(fields["ref"], &ref); err != nil || ref.URL != strings.TrimSpace(value) {
				t.Fatalf("stored url = %q, %v", ref.URL, err)
			}
		})
	}
	for _, tc := range []struct{ name, url string }{
		{"empty", ""}, {"invalid", "not a url"}, {"missing host", "https://"},
		{"no authority", "https:host/repo"}, {"no scp user", "host:path"}, {"empty scp path", "git@host:"},
		{"file", "file:///etc/passwd"}, {"ftp", "ftp://x"}, {"javascript", "javascript:alert(1)"},
		{"option-like scp value", "-oProxyCommand=x@host:path"},
		{"upload pack scp value", "--upload-pack=x@host:y"},
		{"option-like scp host", "git@-oProxyCommand=x:path"},
		{"option-like ssh host", "ssh://-oProxyCommand=x/path"},
		{"leading dash in http host", "https://-x/y"},
		{"leading dash in ssh user", "ssh://-git@host/repo"},
		{"invalid scp user", "a+b@host:path"},
		{"encoded ssh user", "ssh://%67it@host/repo"},
		{"extra at-sign in ssh user", "ssh://git@extra@host/repo"},
		{"invalid scp host", "git@h_ost:path"},
		{"non-ASCII host", "https://界/repo"},
		{"invalid port", "https://host:no/repo"},
		{"empty port", "https://host:/repo"},
		{"invalid bracketed host", "ssh://[host]/repo"},
		{"unbracketed IPv6", "ssh://2001:db8::1/repo"},
		{"scp IPv6", "git@[::1]:repo"},
		{"IPv6 zone", "https://[fe80::1%25en0]/repo"},
		{"dot host", "https://./x"}, {"multiple dot host", "https://.../x"},
		{"empty host label", "https://a..b/x"}, {"leading dot host", "https://.host/x"},
		{"trailing dot host", "https://host./x"}, {"dot scp host", "git@.:x"},
		{"leading hyphen in nonfirst host label", "https://a.-b/x"},
		{"trailing hyphen host", "https://host-/x"}, {"trailing hyphen scp host", "git@a-.example:x"},
		{"overlong DNS label", "https://" + label + "a/repo"}, {"overlong DNS name", "https://" + longHost + "b/repo"},
		{"zero port", "https://host:0/x"}, {"oversized port", "https://host:99999/x"},
		{"IPv6 oversized port", "https://[::1]:99999999/x"}, {"port above maximum", "https://host:65536/x"},
		{"plus port", "https://host:+1/x"},
		{"scp host in path", "git@host:a@[-oProxyCommand=x]:b"},
		{"ssh host in path", "ssh://host/a@[-oProxyCommand=x]/b"},
		{"encoded ssh host in path", "ssh://git@host/a%40%5b-oX%5d/b"},
		{"encoded path separator", "https://host/a%2Fb"}, {"encoded host", "https://ho%73t/a"},
		{"at-sign in HTTP path", "https://host/a@b"}, {"colon in SSH path", "ssh://host/a:b"},
		{"colon in scp path", "git@host:a:b"}, {"second scp at-sign", "git@extra@host:a"},
		{"leading dash in scp path", "git@host:-x/y"}, {"leading dash in HTTP path", "https://host/-x/y"},
		{"dash in later path segment", "ssh://host/a/-x/y"}, {"leading dash in absolute scp path", "git@host:/-x/y"},
		{"parent segment", "https://host/a/../b"}, {"dot segment", "https://host/a/./b"},
		{"non-ASCII path", "https://host/组织/repo.git"},
		{"invalid path punctuation", "https://host/a;b"}, {"backslash in path", `https://host/a\b`},
		{"space", "https://host/a b"}, {"Unicode space", "git@host:a\u00a0b"},
		{"control", "git@host:a\u007fb"}, {"format", "https://host/a\u200bb"},
		{"query", "https://host/repo?q=x"}, {"empty query", "https://host/repo?"},
		{"fragment", "git@host:repo#tag"}, {"empty fragment", "ssh://host/repo#"},
		{"2001 ASCII bytes", prefix + strings.Repeat("a", 1991)},
		{"2000 UTF-8 bytes", utf8Boundary},
		{"2001 UTF-8 bytes", utf8Boundary + "b"},
		{"over btree limit", prefix + strings.Repeat("界", 1000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, resources, resourceInput("repository", map[string]string{"url": tc.url}))
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "url")
		})
	}
}

func resourceInput(kind string, ref map[string]string) string {
	data, _ := json.Marshal(map[string]any{"kind": kind, "ref": ref})
	return string(data)
}

func TestRepositoryGitRefValidation(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	for i, ref := range []string{"", "main", "refs/heads/feature_1.2-beta", "9topic", strings.Repeat("r", 200)} {
		f.addResource(t, path, resourceInput("repository", map[string]string{"url": fmt.Sprintf("https://host/ref%d", i), "git_ref": ref}))
	}
	id := f.addResource(t, path, repositoryResource)
	for i, ref := range []string{
		"-b", "--upload-pack=x", "+refs/*:refs/*", "a..b", "a//b", "a/", "a.lock", ".main",
		"@", "a/.b", "main.", "a/.", "a./b", "a/b.", "_main", "/main", "a:b", "a^b", "a~b", "has space", "a\u0085b", "a\u200bb", "界", strings.Repeat("r", 201),
	} {
		t.Run(ref, func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, path+"/resources", resourceInput("repository", map[string]string{"url": fmt.Sprintf("https://host/invalid%d", i), "git_ref": ref}))
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "git_ref")
		})
	}
	resp, body := f.request(t, http.MethodPatch, path+"/resources"+id, `{"ref":{"git_ref":"-b"}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "git_ref")
}

func TestRepositoryCredentialsCannotBeStored(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	id := f.addResource(t, path, repositoryResource)
	resources := path + "/resources"
	for _, value := range []string{
		"http://user@host/repo", "https://@host/repo", "https://user:secret@host/repo",
		"ssh://git:secret@host/repo", "ssh://git:@host/repo", "git:secret@host:repo",
	} {
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			t.Run(method+"/"+value, func(t *testing.T) {
				suffix, input := resources, resourceInput("repository", map[string]string{"url": value})
				if method == http.MethodPatch {
					suffix, input = resources+id, fmt.Sprintf(`{"ref":{"url":%q}}`, value)
				}
				resp, body := f.request(t, method, suffix, input)
				assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "url")
				if strings.Contains(value, "://") && !strings.Contains(body, "credentials do not belong in a repository URL") {
					t.Errorf("credential error = %s", body)
				}
			})
		}
	}
	resp, body := f.request(t, http.MethodGet, resources, "")
	var list struct {
		Resources []struct{ Ref struct{ URL string } }
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil || resp.StatusCode != http.StatusOK ||
		len(list.Resources) != 1 || list.Resources[0].Ref.URL != "https://example.com/Org/Repo.git" {
		t.Fatalf("resources after rejecting credentials = %d %s", resp.StatusCode, body)
	}
}

func TestLocalDirectoryInputValidation(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resources := path + "/resources"
	dirInput := func(machine, dir string) string {
		return resourceInput("local_directory", map[string]string{"machine_id": machine, "path": dir})
	}
	long := "/" + strings.Repeat("界", 1365)
	for i, tc := range []struct{ input, want string }{
		{" /root/dir/// ", "/root/dir"},
		{"/root//dir///child", "/root/dir/child"},
		{`C:\\root//dir\\child`, `C:\root\dir\child`},
		{`C:\root\dir\\`, `C:\root\dir`},
		{" z:/root/dir/ ", `z:\root\dir`},
		{`X:\root/mixed/\`, `X:\root\mixed`},
		{"/root/..dir/child space", "/root/..dir/child space"},
		{long, long},
	} {
		t.Run(fmt.Sprintf("valid path %d", i), func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, resources, dirInput(fmt.Sprintf("m%d", i), tc.input))
			fields := projectFields(t, resp, body, http.StatusCreated)
			var ref struct{ Path string }
			if err := json.Unmarshal(fields["ref"], &ref); err != nil || ref.Path != tc.want {
				t.Errorf("stored path = %q, %v", ref.Path, err)
			}
		})
	}
	for i, dir := range []string{
		"", "relative", "./x", "~/x", "C:dir", `\\server\share`, "//server/share",
		"/", "C:/", `C:\\`, "/.", "/./", `C:\.`, "/a/./b", `C:\a\.\b`, `/a\..\b`, "/a/../b", "/a/..", `C:\a/../b`, "/a\nb", "/a\u007fb", "/a\u202eb", long + "a",
	} {
		t.Run(fmt.Sprintf("invalid path %d", i), func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, resources, dirInput(fmt.Sprintf("bad-path-%d", i), dir))
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "path")
		})
	}
	for _, tc := range []struct{ input, want string }{
		{" aA0._-: ", "aA0._-:"}, {strings.Repeat("m", 128), strings.Repeat("m", 128)},
	} {
		resp, body := f.request(t, http.MethodPost, resources, dirInput(tc.input, "/dir"))
		fields := projectFields(t, resp, body, http.StatusCreated)
		var ref map[string]string
		if err := json.Unmarshal(fields["ref"], &ref); err != nil || ref["machine_id"] != tc.want {
			t.Errorf("stored machine ID = %q, %v", ref["machine_id"], err)
		}
	}
	for _, machine := range []string{"", " ", "..", "-rf", ".x", ":x", "a b", "a/b", `a\b`, "a@b", "a\u0000b", "a\u200bb", "界", strings.Repeat("m", 129)} {
		t.Run("invalid machine "+machine, func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, resources, dirInput(machine, "/dir"))
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "machine_id")
		})
	}
	resp, body := f.request(t, http.MethodPost, resources, dirInput("aA0._-:", "/different"))
	assertStatusError(t, resp, body, http.StatusConflict, "duplicate_resource", "")
}

func TestResourceLabelAndPositionValidation(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resources := path + "/resources"
	create := func(slug, label string) string {
		data, _ := json.Marshal(label)
		return fmt.Sprintf(`{"kind":"repository","ref":{"url":"https://host/%s"},"label":%s}`, slug, data)
	}
	for i, label := range []string{" ", "a\u0000b", "a\u000ab", "a\u200bb", strings.Repeat("界", 81)} {
		t.Run(label, func(t *testing.T) {
			resp, body := f.request(t, http.MethodPost, resources, create(fmt.Sprint(i), label))
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "label")
		})
	}
	label := strings.Repeat("界", 80)
	resource := resources + f.addResource(t, path, create("valid", " "+label+" "))
	resp, body := f.request(t, http.MethodGet, resources, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`"label":%q`, label)) {
		t.Errorf("stored label = %d %s", resp.StatusCode, body)
	}
	for _, input := range []string{`{"position":-1}`, `{"position":1.5}`, `{"position":null}`, `{"position":2147483648}`, `{"label":"x\u202e"}`} {
		t.Run(input, func(t *testing.T) {
			field := "position"
			if strings.Contains(input, "label") {
				field = "label"
			}
			resp, body := f.request(t, http.MethodPatch, resource, input)
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", field)
		})
	}
	resp, body = f.request(t, http.MethodPatch, resource, `{"label":"  Main  ","position":0}`)
	fields := projectFields(t, resp, body, http.StatusOK)
	if string(fields["label"]) != `"Main"` || string(fields["position"]) != "0" {
		t.Errorf("patched resource = %s", body)
	}
	resp, body = f.request(t, http.MethodPatch, resource, `{"label":""}`)
	if fields := projectFields(t, resp, body, http.StatusOK); string(fields["label"]) != `""` {
		t.Errorf("cleared label = %s", fields["label"])
	}
}

func TestProjectWriteIndexSizeErrors(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	resources := path + "/resources"
	id := f.addResource(t, path, repositoryResource)
	if _, err := f.server.Pool.Exec(t.Context(), `
		CREATE FUNCTION fail_write_with_index_size_error() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'test index size limit' USING ERRCODE = '54000';
		END;
		$$;
		CREATE TRIGGER fail_project_write BEFORE INSERT OR UPDATE ON projects
			FOR EACH ROW EXECUTE FUNCTION fail_write_with_index_size_error();
		CREATE TRIGGER fail_resource_write BEFORE INSERT OR UPDATE ON project_resources
			FOR EACH ROW EXECUTE FUNCTION fail_write_with_index_size_error();
	`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, suffix, body string
		status                     int
		code, field                string
	}{
		{"create project", http.MethodPost, "", `{"name":"B"}`, http.StatusInternalServerError, "internal", ""},
		{"update project", http.MethodPatch, path, `{"name":"B"}`, http.StatusInternalServerError, "internal", ""},
		{"create resource", http.MethodPost, resources, `{"kind":"repository","ref":{"url":"https://host/repo"}}`, http.StatusBadRequest, "validation", "url"},
		{"update resource", http.MethodPatch, resources + id, `{"label":"Main"}`, http.StatusBadRequest, "validation", "url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := f.request(t, tc.method, tc.suffix, tc.body)
			assertStatusError(t, resp, body, tc.status, tc.code, tc.field)
		})
	}
}

func TestProjectJSONTypeErrors(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	id := f.addResource(t, path, repositoryResource)
	for _, tc := range []struct{ method, suffix, body, field string }{
		{http.MethodPost, "", `{"status":5}`, "status"},
		{http.MethodPatch, path, `{"description":true}`, "description"},
		{http.MethodPost, "", `{"lead":{"type":[]}}`, "lead"},
		{http.MethodPatch, path, `{"lead":{"type":false}}`, "lead"},
		{http.MethodPost, "", `{"lead":[]}`, "lead"},
		{http.MethodPost, "", `{`, ""},
		{http.MethodPost, "", `[]`, ""},
		{http.MethodPost, path + "/resources", `{"ref":{"url":3}}`, "ref"},
		{http.MethodPatch, path + "/resources" + id, `{"ref":{"git_ref":[]}}`, "ref"},
		{http.MethodPost, path + "/resources", `{"ref":3}`, "ref"},
		{http.MethodPatch, path + "/resources" + id, `{"position":"x"}`, "position"},
		{http.MethodPatch, path + "/resources" + id, `{} {}`, ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			resp, body := f.request(t, tc.method, tc.suffix, tc.body)
			assertStatusError(t, resp, body, http.StatusBadRequest, "validation", tc.field)
			if tc.field == "" && strings.Contains(body, `"field"`) {
				t.Errorf("generic validation named a field: %s", body)
			}
		})
	}
}

func TestLocalDirectoryRules(t *testing.T) {
	t.Parallel()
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
	assertStatusError(t, resp, body, http.StatusUnprocessableEntity, "runtime_worktree_unsupported", "")
	// Register a capable runtime for "machine" so worktree mode is allowed.
	if _, err := f.server.Pool.Exec(t.Context(), `
		INSERT INTO runtimes (workspace_id, owner_user_id, machine_id, machine_name, cli_kind, cli_version,
		    max_concurrency, capabilities, daemon_secret_hash, boot_id, generation, last_heartbeat_at, created_at, updated_at)
		VALUES ($1, (SELECT user_id FROM members WHERE workspace_id = $1 LIMIT 1), 'machine', 'Build Host', 'pi', '1.6.1',
		    4, '{"local_worktree":true}'::jsonb, 'hash', gen_random_uuid(), 1, now(), now(), now())`, f.ws); err != nil {
		t.Fatal(err)
	}
	resp, body = f.request(t, http.MethodPatch, path+"/resources"+res, `{"ref":{"mode":"worktree"}}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"mode":"worktree"`) {
		t.Fatalf("update mode = %d %s", resp.StatusCode, body)
	}
	resp, body = f.request(t, http.MethodPost, path+"/resources", `{"kind":"local_directory","ref":{"machine_id":"machine","path":"/another"}}`)
	assertStatusError(t, resp, body, http.StatusConflict, "duplicate_resource", "")
}

func TestDuplicateResourceIs409(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	f.addResource(t, path, repositoryResource)
	resp, body := f.request(t, http.MethodPost, path+"/resources", `{"kind":"repository","ref":{"url":" https://example.com/Org/Repo/ "}}`)
	assertStatusError(t, resp, body, http.StatusConflict, "duplicate_resource", "")
	f.addResource(t, path, `{"kind":"repository","ref":{"url":"https://example.com/Org/repo"}}`)
}

func TestResourceKindCannotChange(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	res := f.addResource(t, path, repositoryResource)
	resp, body := f.request(t, http.MethodPatch, path+"/resources"+res, `{"kind":"local_directory"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "kind")
	resp, body = f.request(t, http.MethodPatch, path+"/resources"+res, `{"kind":"repository","ref":{"url":"https://example.com/different"}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "url")
}

func TestWorkflowUsedByProjectCannotBeDeleted(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"A"}`)
	workflow := createWorkflowViaHTTP(t, f.client, f.server, f.ws, f.csrf)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE projects SET workflow_id = $1 WHERE workspace_id = $2 AND id = $3",
		workflow[1:], f.ws, path[1:]); err != nil {
		t.Fatal(err)
	}
	resp, body := f.request(t, http.MethodGet, path, "")
	fields := projectFields(t, resp, body, http.StatusOK)
	if string(fields["workflow_id"]) != fmt.Sprintf("%q", workflow[1:]) {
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
	t.Parallel()
	f := newProjectFixture(t)
	_, fields := f.create(t, `{"name":"A"}`)
	assertWorkflowKeys(t, fields, "id", "name", "icon", "description", "status", "priority", "visibility", "member_count", "lead",
		"start_date", "target_date", "workflow_id", "folder_id", "creator", "created_at", "updated_at", "archived_at", "archived_by", "progress")
	for _, key := range []string{"lead", "start_date", "target_date", "folder_id", "archived_at", "archived_by"} {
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

func TestProjectLeadChangeAuthorization(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	creator, _ := f.member(t, f.ws, "lead-creator@example.com", "member")
	lead, leadID := f.member(t, f.ws, "lead-current@example.com", "member")
	member, memberID := f.member(t, f.ws, "lead-regular@example.com", "member")
	admin, _ := f.member(t, f.ws, "lead-admin@example.com", "admin")
	original := fmt.Sprintf(`{"type":"member","id":%q}`, leadID)
	replacement := fmt.Sprintf(`{"type":"member","id":%q}`, memberID)
	path, _ := f.projectFixture.create(t, `{"name":"Original","lead":`+original+`}`)
	target := remapTarget(t, f, replacementWorkflowBody)
	resp, body := f.projectFixture.request(t, "PUT", path+"/workflow", switchBody(target, "{}"))
	before := projectFields(t, resp, body, 200)
	card := projectCard(t, f, path[1:], "todo")
	resp, body = member.request(t, "PUT", path+"/workflow", `{"workflow_id":null}`)
	if want := `{"error":{"code":"forbidden","message":"only an owner, admin, or the project's member lead may switch its workflow"}}`; resp.StatusCode != 403 || body != want {
		t.Fatalf("workflow switch = %d %s, want 403 %s", resp.StatusCode, body, want)
	}
	for _, value := range []string{replacement, "null"} {
		resp, body = member.request(t, "PATCH", path, `{"name":"Denied","lead":`+value+`}`)
		if want := `{"error":{"code":"forbidden","message":"only an owner, admin, creator, or current member lead may change the project lead"}}`; resp.StatusCode != 403 || body != want {
			t.Fatalf("lead change = %d %s, want 403 %s", resp.StatusCode, body, want)
		}
	}
	resp, body = f.projectFixture.request(t, "GET", path, "")
	fields := projectFields(t, resp, body, 200)
	for _, key := range []string{"lead", "name", "workflow_id", "updated_at"} {
		if string(fields[key]) != string(before[key]) {
			t.Errorf("%s changed on refusal: %s", key, fields[key])
		}
	}
	issueField(t, f.write(t, "GET", card, "", 200), "status_key", `"todo"`)
	for _, input := range []string{`{"name":"Renamed"}`, `{"name":"Renamed again","lead":` + original + `}`} {
		resp, body = member.request(t, "PATCH", path, input)
		projectFields(t, resp, body, 200)
	}
	for _, kind := range []string{"agent", "squad"} {
		resp, body = member.request(t, "PATCH", path, fmt.Sprintf(`{"lead":{"type":%q,"id":%q}}`, kind, memberID))
		assertStatusError(t, resp, body, 400, "not_supported_yet", "")
	}
	for _, actor := range []projectFixture{f.projectFixture, admin, creator, lead} {
		path, _ := creator.create(t, `{"name":"Allowed","lead":`+original+`}`)
		resp, body := actor.request(t, "PATCH", path, `{"lead":`+replacement+`}`)
		if got := string(projectFields(t, resp, body, 200)["lead"]); got != replacement {
			t.Errorf("lead = %s, want %s", got, replacement)
		}
	}
	member.create(t, `{"name":"Self-led","lead":`+replacement+`}`)
}

func TestPrivateProjectDeleteRequiresVisibilityAcknowledgement(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	path, _ := f.create(t, `{"name":"Private","visibility":"private"}`)
	for _, endpoint := range []string{"docs", "issues"} {
		collaborationFields(t, f, "POST", "/api/"+endpoint, fmt.Sprintf(`{"title":"Retained","project_id":%q}`, path[1:]), 201)
	}
	for _, query := range []string{"", "?acknowledge_public_tasks=0&acknowledge_public_docs=1"} {
		resp, body := f.request(t, "DELETE", path+query, "")
		fields := projectFields(t, resp, body, 409)
		var conflict struct {
			Code    string
			Details struct{ Tasks, Docs int }
		}
		if err := json.Unmarshal(fields["error"], &conflict); err != nil || !strings.Contains(body, "Update the app") || conflict.Code != "project_visibility_ack_required" || conflict.Details.Tasks != 1 || conflict.Details.Docs != 1 {
			t.Fatal(body, err)
		}
	}
	resp, body := f.request(t, "DELETE", path+"?acknowledge_public_tasks=1&acknowledge_public_docs=1", "")
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode, body)
	}
}
