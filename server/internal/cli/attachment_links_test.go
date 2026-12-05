package cli

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

const (
	linkTestRunToken = "bat_run_0123456789abcdef0123456789abcdef01234567"
	pngBytes         = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	chartID          = "aaaaaaaa-0000-4000-8000-000000000001"
	logID            = "aaaaaaaa-0000-4000-8000-000000000002"
	givenID          = "aaaaaaaa-0000-4000-8000-000000000003"
	keptID           = "aaaaaaaa-0000-4000-8000-000000000004"
	testDocID        = "99999999-1111-2222-3333-444444444444"
)

// apiCall is one request a fake API expects, answered in order.
type apiCall struct {
	method, path string
	// upload and content are the file name and bytes of a multipart upload.
	upload, content string
	// body is the JSON request body, compared after decoding.
	body     any
	status   int
	response string
}

func fakeAttachmentAPI(t *testing.T, token string, calls ...apiCall) string {
	t.Helper()
	var served atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(served.Add(1)) - 1
		if i >= len(calls) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		call := calls[i]
		if r.Method != call.method || r.URL.RequestURI() != call.path {
			t.Errorf("request %d = %s %s, want %s %s", i+1, r.Method, r.URL.RequestURI(), call.method, call.path)
		}
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Workspace-ID") != workspaceID {
			t.Errorf("request %d carried the wrong credentials", i+1)
		}
		if call.upload != "" {
			checkUpload(t, r, call.upload, call.content)
		} else {
			checkJSONBody(t, r, call.body)
		}
		w.Header().Set("Content-Type", "application/json")
		if call.status != 0 {
			w.WriteHeader(call.status)
		}
		io.WriteString(w, call.response)
	}))
	t.Cleanup(func() {
		server.Close()
		if got := int(served.Load()); got != len(calls) {
			t.Errorf("served %d requests, want %d", got, len(calls))
		}
	})
	return server.URL
}

func checkUpload(t *testing.T, r *http.Request, name, content string) {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Errorf("upload content type = %q", r.Header.Get("Content-Type"))
		return
	}
	form := multipart.NewReader(r.Body, params["boundary"])
	part, err := form.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() != name {
		t.Errorf("upload part = %v, want file %q", err, name)
		return
	}
	data, err := io.ReadAll(part)
	if err != nil || string(data) != content {
		t.Errorf("uploaded %q, %v, want %q", data, err, content)
	}
	if _, err := form.NextPart(); err != io.EOF {
		t.Errorf("upload has more than one part: %v", err)
	}
}

func checkJSONBody(t *testing.T, r *http.Request, want any) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return
	}
	if want == nil {
		if len(raw) != 0 {
			t.Errorf("request body = %s, want none", raw)
		}
		return
	}
	expected, err := json.Marshal(want)
	if err != nil {
		t.Errorf("encode expected body: %v", err)
		return
	}
	var got, wantValue any
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal(expected, &wantValue) != nil || !reflect.DeepEqual(got, wantValue) {
		t.Errorf("request body = %s, want %s", raw, expected)
	}
}

func uploadResponse(id, name, content string) string {
	data, _ := json.Marshal(map[string]any{
		"id": id, "filename": name, "content_type": http.DetectContentType([]byte(content)),
		"size": len(content), "url": "/api/attachments/" + id, "created_at": "2026-12-05T08:00:00Z",
	})
	return string(data)
}

func uploadCall(id, name, content string) apiCall {
	return apiCall{method: "POST", path: "/api/attachments", upload: name, content: content, status: 201, response: uploadResponse(id, name, content)}
}

func useRunToken(t *testing.T, serverURL string) {
	t.Helper()
	testHome(t)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", linkTestRunToken)
	t.Setenv("BATON_API_URL", serverURL)
	t.Setenv("BATON_WORKSPACE_ID", workspaceID)
}

func useLogin(t *testing.T, serverURL string) {
	t.Helper()
	path := testHome(t)
	t.Setenv("BATON_RUN_ENV_FILE", "")
	t.Setenv("BATON_RUN_TOKEN", "")
	writeTestConfig(t, path, Config{ServerURL: serverURL, Token: testToken, WorkspaceID: workspaceID})
}

// workDir makes a temporary working directory holding files.
func workDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func commentEnvelope(body string) string {
	data, _ := json.Marshal(map[string]any{"comment": map[string]any{"id": "c1", "body": body}, "triggered_runs": []any{}, "run_inputs": []any{}})
	return string(data)
}

func TestMarkdownLinksSkipCode(t *testing.T) {
	source := "Intro ![chart](./chart.png \"Chart\") and [log](run.log).\n\n" +
		"Inline `![chart](./chart.png)` stays.\n\n" +
		"```sh\ncat ![chart](./chart.png) [log](run.log)\n```\n\n" +
		"~~~\n[log](run.log)\n~~~\n\n" +
		"    [indented](run.log)\n\n" +
		"- item ![nested](<./my chart.png>)\n\n" +
		"> quote [q](run\\_one.log)\n\n" +
		"[ref][r]\n\n" +
		"[r]: /tmp/report.html\n\n" +
		"<file:///Users/alice/out.png>\n"
	type found struct {
		dest   string
		image  bool
		inline bool
	}
	var got []found
	for _, link := range markdownLinks([]byte(source)) {
		got = append(got, found{link.dest, link.image, link.start >= 0})
		if link.start >= 0 && !strings.Contains(source[link.start:link.end], strings.TrimPrefix(link.dest, "./")[:3]) {
			t.Errorf("span %q does not hold %q", source[link.start:link.end], link.dest)
		}
	}
	want := []found{
		{"./chart.png", true, true},
		{"run.log", false, true},
		{"./my chart.png", true, true},
		{"run_one.log", false, true},
		{"/tmp/report.html", false, false},
		{"file:///Users/alice/out.png", false, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %+v\nwant %+v", got, want)
	}
}

func TestRewriteAttachmentLinksPointsInlineLinksAtUploads(t *testing.T) {
	dir := workDir(t, map[string]string{"chart.png": pngBytes, "run.log": "ok", "out/shot.png": pngBytes, "old/shot.png": pngBytes, "my chart.png": pngBytes, "old/chart.png": pngBytes})
	args, err := parseAttachmentArgs([]string{"./chart.png", "run.log", "out/shot.png", "my chart.png", filepath.Join(dir, "chart.png")})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 4 {
		t.Fatalf("got %d attachments, want the repeated chart once", len(args))
	}
	for i, contentType := range []string{"image/png", "text/plain; charset=utf-8", "image/png", "image/png"} {
		args[i].id, args[i].contentType = uuid.MustParse("bbbbbbbb-0000-4000-8000-00000000000"+strconv.Itoa(i)), contentType
	}
	url := func(i int) string { return "/api/attachments/" + args[i].id.String() }
	source := "![chart](./chart.png \"Chart\") [log](run.log) [chart link](chart.png) ![abs](" + filepath.Join(dir, "chart.png") + ")\n" +
		"![shot](shot.png) ![spaced](<./my chart.png>) ![encoded](my%20chart.png) ![file](file://" + filepath.Join(dir, "run.log") + ")\n" +
		"[older](old/chart.png) [web](https://example.com/chart.png) `![chart](./chart.png)`\n\n" +
		"```\n![chart](./chart.png)\n```\n"
	want := "![chart](" + url(0) + " \"Chart\") [log](" + url(1) + "?download=1) [chart link](" + url(0) + ") ![abs](" + url(0) + ")\n" +
		"![shot](" + url(2) + ") ![spaced](" + url(3) + ") ![encoded](" + url(3) + ") ![file](" + url(1) + ")\n" +
		"[older](old/chart.png) [web](https://example.com/chart.png) `![chart](./chart.png)`\n\n" +
		"```\n![chart](./chart.png)\n```\n"
	if got := rewriteAttachmentLinks(source, args, dir); got != want {
		t.Fatalf("rewritten =\n%s\nwant\n%s", got, want)
	}
	twins, err := parseAttachmentArgs([]string{"out/shot.png", "old/shot.png"})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range twins {
		arg.id = uuid.New()
	}
	if got := rewriteAttachmentLinks("![a](shot.png) ![b](missing/shot.png)", twins, dir); got != "![a](shot.png) ![b](missing/shot.png)" {
		t.Fatalf("a file name two attachments share, or a path, must not match by name: %s", got)
	}
}

func TestLocalFileLinksFlagsOnlyThisMachine(t *testing.T) {
	dir := workDir(t, map[string]string{"existing.png": pngBytes, "my file.png": pngBytes, "notes/existing.md": "x"})
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{
		"file:///Users/alice/out.png", "FILE://localhost/tmp/out.png", "/tmp/report.html", "/Users/alice/project/out.png",
		"/home/alice/out.png", "/var/folders/ab/T/out.png", "/private/tmp/out.png", "./existing.png", "existing.png",
		"existing.png?raw=1", "./existing.png#top", "my%20file.png", "notes/existing.md", "../" + filepath.Base(dir) + "/existing.png",
		`C:\Users\alice\out.png`, "C:/Users/alice/out.png", "~/out.png", filepath.Join(dir, "missing.png"),
	} {
		if got := localFileLinks("[x]("+escapeDestination(dest)+")", nil, dir); !reflect.DeepEqual(got, []string{dest}) {
			t.Errorf("%s: found %q, want it rejected", dest, got)
		}
	}
	for _, dest := range []string{
		"/api/attachments/" + chartID, "/api/attachments/" + chartID + "?download=1", "https://example.com/out.png",
		"http://localhost:3000/out.png", "mailto:dev@example.com", "mention://agent/" + testAgentID, "#results", "?tab=docs",
		"./missing.png", "folder", "/acme/issues/ALP-1", "/tmp/issues/TMP-1", "/tmp/docs/" + testDocID, "//cdn.example.com/out.png",
		"/tmp", "data:image/png;base64,AAAA",
	} {
		if got := localFileLinks("[x]("+escapeDestination(dest)+")", nil, dir); len(got) != 0 {
			t.Errorf("%s: found %q, want it allowed", dest, got)
		}
	}
	quoted := "`[x](/tmp/report.html)` and `file:///Users/alice/out.png`\n\n```\n![x](./existing.png)\n```\n\n~~~md\n[x](/tmp/a)\n~~~\n"
	if got := localFileLinks(quoted, nil, dir); len(got) != 0 {
		t.Errorf("code was treated as links: %q", got)
	}
	other := "<file:///Users/alice/out.png> [ref][r] [again](/tmp/report.html) [twice](/tmp/report.html)\n\n[r]: /tmp/report.html\n"
	if got := localFileLinks(other, nil, dir); !reflect.DeepEqual(got, []string{"file:///Users/alice/out.png", "/tmp/report.html"}) {
		t.Errorf("autolink and reference targets = %q", got)
	}
}

func escapeDestination(dest string) string {
	if strings.ContainsAny(dest, " ") {
		return "<" + dest + ">"
	}
	return dest
}

func TestCommentAttachmentsUploadFilesAndRewriteLinks(t *testing.T) {
	workDir(t, map[string]string{"chart.png": pngBytes, "run.log": "build ok\n", "body.md": "Results: ![chart](./chart.png) and [log](run.log \"Run log\").\n" +
		"Keep `./chart.png` as text.\n\n```sh\nopen ./chart.png [log](run.log)\n```\n"})
	want := "Results: ![chart](/api/attachments/" + chartID + ") and [log](/api/attachments/" + logID + "?download=1 \"Run log\").\n" +
		"Keep `./chart.png` as text.\n\n```sh\nopen ./chart.png [log](run.log)\n```\n"
	for _, tc := range []struct {
		name  string
		token string
		use   func(*testing.T, string)
	}{
		{"member", testToken, useLogin},
		{"agent run", linkTestRunToken, useRunToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			envelope := commentEnvelope(want)
			url := fakeAttachmentAPI(t, tc.token,
				uploadCall(chartID, "chart.png", pngBytes),
				uploadCall(logID, "run.log", "build ok\n"),
				apiCall{method: "POST", path: "/api/issues/ALP-12/comments", body: map[string]any{
					"body": want, "attachment_ids": []string{givenID, chartID, logID},
				}, status: 201, response: envelope},
			)
			tc.use(t, url)
			stdout, stderr, err := runIssueCLI(t, "", "issue", "comment", "add", "ALP-12", "--body-file", "body.md", "--output", "json",
				"--attachment", givenID, "--attachment", "./chart.png", "--attachment", "run.log", "--attachment", "chart.png")
			if err != nil || stderr != "" || stdout != envelope+"\n" {
				t.Fatalf("comment add = %q, %q, %v", stdout, stderr, err)
			}
		})
	}
}

func TestAgentRunRejectsLocalFileLinks(t *testing.T) {
	workDir(t, map[string]string{"existing.png": pngBytes})
	url := fakeAttachmentAPI(t, linkTestRunToken)
	useRunToken(t, url)
	for _, target := range []string{"file:///Users/alice/out.png", "/tmp/report.html", "./existing.png"} {
		for _, args := range [][]string{
			{"comment", "add", "ALP-12", "--body", "See [it](" + target + ")"},
			{"issue", "create", "--title", "Report", "--description", "See ![it](" + target + ")"},
		} {
			_, stderr, err := runIssueCLI(t, "", args...)
			if ExitCode(err) != ExitUsage || !strings.Contains(stderr, strconv.Quote(target)) ||
				!strings.Contains(stderr, "--attachment <path>") || !strings.Contains(stderr, "baton attachment upload <path>") ||
				!strings.Contains(stderr, "backticks") {
				t.Errorf("%v: exit %d, stderr %q", args, ExitCode(err), stderr)
			}
		}
	}
	_, stderr, err := runIssueCLI(t, "", "doc", "create", "--title", "Report", "--content", "[a](/tmp/report.html) ![b](./existing.png)")
	if ExitCode(err) != ExitUsage || !strings.Contains(stderr, `"/tmp/report.html", "./existing.png"`) ||
		strings.Contains(stderr, "--attachment") || !strings.Contains(stderr, "baton attachment upload <path>") {
		t.Errorf("doc create: exit %d, stderr %q", ExitCode(err), stderr)
	}
}

func TestAgentRunPublishesLinksReadersCanOpen(t *testing.T) {
	workDir(t, map[string]string{"existing.png": pngBytes})
	body := "![a](/api/attachments/" + chartID + ") [b](/api/attachments/" + chartID + "?download=1) [c](https://example.com/report.html) " +
		"[@Builder](mention://agent/" + testAgentID + ") [d](#results) [e](/acme/issues/ALP-1) [f](./missing.png)\n" +
		"Built `./existing.png` and `[g](/tmp/report.html)`.\n\n```\n![h](file:///Users/alice/out.png)\n```\n"
	envelope := commentEnvelope(body)
	url := fakeAttachmentAPI(t, linkTestRunToken,
		apiCall{method: "POST", path: "/api/issues/ALP-12/comments", body: map[string]any{"body": body}, status: 201, response: envelope})
	useRunToken(t, url)
	stdout, stderr, err := runIssueCLI(t, "", "comment", "add", "ALP-12", "--body", body, "--output", "json")
	if err != nil || stderr != "" || stdout != envelope+"\n" {
		t.Fatalf("comment add = %q, %q, %v", stdout, stderr, err)
	}
}

func TestMemberLinksToLocalPathsAreNotChecked(t *testing.T) {
	workDir(t, map[string]string{"existing.png": pngBytes})
	body := "Shared at [report](/tmp/report.html), ![shot](./existing.png) and [raw](file:///Users/alice/out.png)."
	envelope := commentEnvelope(body)
	url := fakeAttachmentAPI(t, testToken,
		apiCall{method: "POST", path: "/api/issues/ALP-12/comments", body: map[string]any{"body": body}, status: 201, response: envelope})
	useLogin(t, url)
	stdout, stderr, err := runIssueCLI(t, "", "comment", "add", "ALP-12", "--body", body, "--output", "json")
	if err != nil || stderr != "" || stdout != envelope+"\n" {
		t.Fatalf("comment add = %q, %q, %v", stdout, stderr, err)
	}
}

func TestIssueCreateAttachments(t *testing.T) {
	t.Run("chat attachment UUID", func(t *testing.T) {
		url := fakeAttachmentAPI(t, testToken, apiCall{method: "POST", path: "/api/issues", body: map[string]any{
			"title": "Carry", "attachment_ids": []string{givenID},
		}, status: 201, response: testIssue})
		useLogin(t, url)
		stdout, stderr, err := runIssueCLI(t, "", "issue", "create", "--title", "Carry", "--attachment", givenID, "--attachment", strings.ToUpper(givenID), "--output", "json")
		if err != nil || stderr != "" || stdout != testIssue+"\n" {
			t.Fatalf("create = %q, %q, %v", stdout, stderr, err)
		}
	})

	workDir(t, map[string]string{"shot.png": pngBytes})
	created := `{"id":"` + testIssueID + `","identifier":"ALP-12","revision":1,"attachments":[{"id":"` + keptID + `"}]}`
	final := `{"id":"` + testIssueID + `","identifier":"ALP-12","revision":2,"attachments":[{"id":"` + keptID + `"},{"id":"` + chartID + `"}]}`
	calls := func(bind apiCall) []apiCall {
		return []apiCall{
			uploadCall(chartID, "shot.png", pngBytes),
			{method: "POST", path: "/api/issues", body: map[string]any{
				"title": "Shot", "description": "Before ![shot](/api/attachments/" + chartID + ")", "attachment_ids": []string{givenID},
			}, status: 201, response: created},
			bind,
		}
	}
	bind := apiCall{method: "PATCH", path: "/api/issues/" + testIssueID, body: map[string]any{
		"revision": 1, "description_attachment_ids": []string{keptID, chartID},
	}}
	args := []string{"issue", "create", "--title", "Shot", "--description", "Before ![shot](./shot.png)", "--attachment", "shot.png", "--attachment", givenID, "--output", "json"}

	t.Run("local file", func(t *testing.T) {
		ok := bind
		ok.response = final
		useLogin(t, fakeAttachmentAPI(t, testToken, calls(ok)...))
		stdout, stderr, err := runIssueCLI(t, "", args...)
		if err != nil || stderr != "" || stdout != final+"\n" {
			t.Fatalf("create = %q, %q, %v", stdout, stderr, err)
		}
	})
	t.Run("binding fails", func(t *testing.T) {
		stale := bind
		stale.status, stale.response = 409, `{"error":{"code":"stale_revision","message":"stale"}}`
		useLogin(t, fakeAttachmentAPI(t, testToken, calls(stale)...))
		stdout, stderr, err := runIssueCLI(t, "", args...)
		if err == nil || stdout != "" || !strings.Contains(stderr, "created issue ALP-12, but attaching the uploaded files failed") || !strings.Contains(stderr, "stale_revision") {
			t.Fatalf("create = %q, %q, %v", stdout, stderr, err)
		}
	})
}

func TestIssueUpdateAttachments(t *testing.T) {
	workDir(t, map[string]string{"a.png": pngBytes})
	current := `{"id":"` + testIssueID + `","identifier":"ALP-12","revision":4,"description":"Old","attachments":[{"id":"` + keptID + `"}]}`
	url := fakeAttachmentAPI(t, testToken,
		apiCall{method: "GET", path: "/api/issues/ALP-12", response: current},
		uploadCall(chartID, "a.png", pngBytes),
		apiCall{method: "PATCH", path: "/api/issues/" + testIssueID, body: map[string]any{
			"description": "See ![a](/api/attachments/" + chartID + ")", "revision": 4,
			"description_attachment_ids": []string{keptID, chartID, givenID},
		}, response: testIssue},
		apiCall{method: "GET", path: "/api/issues/ALP-12", response: current},
		apiCall{method: "PATCH", path: "/api/issues/" + testIssueID, body: map[string]any{
			"revision": 3, "description_attachment_ids": []string{keptID, givenID},
		}, response: testIssue},
	)
	useLogin(t, url)
	for _, args := range [][]string{
		{"--description", "See ![a](./a.png)", "--attachment", "./a.png", "--attachment", givenID},
		{"--attachment", keptID, "--attachment", givenID, "--revision", "3"},
	} {
		stdout, stderr, err := runIssueCLI(t, "", append([]string{"issue", "update", "ALP-12", "--output", "json"}, args...)...)
		if err != nil || stderr != "" || stdout != testIssue+"\n" {
			t.Fatalf("update %v = %q, %q, %v", args, stdout, stderr, err)
		}
	}
	expectCLIError(t, "provide a title or description", "issue", "update", "ALP-12")
}

func TestAgentEditsKeepLinksTheTextAlreadyHad(t *testing.T) {
	workDir(t, nil)
	shared := "Logs: [shared](/home/alice/shared.log)"
	doc := `{"id":"` + testDocID + `","title":"Runbook","content":"` + shared + `","revision":2}`
	issue := `{"id":"` + testIssueID + `","identifier":"ALP-12","revision":2,"description":"` + shared + `"}`
	url := fakeAttachmentAPI(t, linkTestRunToken,
		apiCall{method: "GET", path: "/api/docs/" + testDocID, response: doc},
		apiCall{method: "PATCH", path: "/api/docs/" + testDocID, body: map[string]any{"content": shared + " and more", "expected_revision": 2}, response: doc},
		apiCall{method: "GET", path: "/api/docs/" + testDocID, response: doc},
		apiCall{method: "POST", path: "/api/docs/" + testDocID + "/edit", body: map[string]any{
			"old": shared, "new": shared + " (rotated daily)", "replace_all": false, "summary": "",
		}, response: `{"revision":3}`},
		apiCall{method: "GET", path: "/api/issues/ALP-12", response: issue},
		apiCall{method: "PATCH", path: "/api/issues/ALP-12", body: map[string]any{"description": shared + ". Fixed."}, response: testIssue},
	)
	useRunToken(t, url)
	if _, _, err := runIssueCLI(t, "", "doc", "update", testDocID, "--expected-revision", "2", "--content", shared+" and more"); err != nil {
		t.Fatalf("kept link: %v", err)
	}
	_, stderr, err := runIssueCLI(t, "", "doc", "update", testDocID, "--expected-revision", "2", "--content", shared+" [new](/tmp/new.html)")
	if ExitCode(err) != ExitUsage || !strings.Contains(stderr, `"/tmp/new.html"`) || strings.Contains(stderr, "shared.log") {
		t.Fatalf("added link: exit %d, stderr %q", ExitCode(err), stderr)
	}
	if _, _, err := runIssueCLI(t, "", "doc", "edit", testDocID, "--old", shared, "--new", shared+" (rotated daily)"); err != nil {
		t.Fatalf("edit keeping a quoted link: %v", err)
	}
	_, stderr, err = runIssueCLI(t, "", "doc", "edit", testDocID, "--old", "x", "--new", "[n](/tmp/b.html)")
	if ExitCode(err) != ExitUsage || !strings.Contains(stderr, `"/tmp/b.html"`) || !strings.Contains(stderr, "new text") {
		t.Fatalf("edit adding a link: exit %d, stderr %q", ExitCode(err), stderr)
	}
	if _, _, err := runIssueCLI(t, "", "issue", "update", "ALP-12", "--description", shared+". Fixed."); err != nil {
		t.Fatalf("issue update keeping a link: %v", err)
	}
}

func TestAttachmentUploadCommand(t *testing.T) {
	workDir(t, map[string]string{"chart.png": pngBytes})
	response := uploadResponse(chartID, "chart.png", pngBytes)
	url := fakeAttachmentAPI(t, testToken, uploadCall(chartID, "chart.png", pngBytes), uploadCall(chartID, "chart.png", pngBytes),
		apiCall{method: "POST", path: "/api/attachments", upload: "chart.png", content: pngBytes, status: 403, response: `{"error":{"code":"forbidden","message":"forbidden"}}`})
	useLogin(t, url)
	stdout, stderr, err := runIssueCLI(t, "", "attachment", "upload", "chart.png")
	if err != nil || stderr != "" || !strings.HasPrefix(stdout, "ID") || !strings.Contains(stdout, "CONTENT TYPE") ||
		!strings.Contains(stdout, chartID+"  chart.png  image/png") || !strings.Contains(stdout, "/api/attachments/"+chartID) {
		t.Fatalf("upload table = %q, %q, %v", stdout, stderr, err)
	}
	stdout, stderr, err = runIssueCLI(t, "", "attachment", "upload", "./chart.png", "--json")
	if err != nil || stderr != "" || stdout != response+"\n" {
		t.Fatalf("upload JSON = %q, %q, %v", stdout, stderr, err)
	}
	_, stderr, err = runIssueCLI(t, "", "attachment", "upload", "chart.png")
	if ExitCode(err) != ExitAuth || !strings.Contains(stderr, "upload chart.png") {
		t.Fatalf("forbidden upload: exit %d, stderr %q", ExitCode(err), stderr)
	}
}

func TestAttachmentValuesMustBeUUIDsOrFiles(t *testing.T) {
	workDir(t, map[string]string{"folder/a.txt": "x"})
	useLogin(t, fakeAttachmentAPI(t, testToken))
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"comment", "add", "ALP-12", "--body", "x", "--attachment", "missing.png"}, `--attachment takes an attachment UUID or a local file: "missing.png" is not a readable file`},
		{[]string{"issue", "create", "--title", "x", "--attachment", "folder"}, `"folder" is not a regular file`},
		{[]string{"issue", "update", "ALP-12", "--attachment", "not-a-uuid"}, "--attachment takes an attachment UUID or a local file"},
		{[]string{"attachment", "upload", "folder"}, `"folder" is not a regular file`},
	} {
		_, stderr, err := runIssueCLI(t, "", tc.args...)
		if ExitCode(err) != ExitUsage || !strings.Contains(stderr, tc.message) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, ExitCode(err), stderr)
		}
	}
}
