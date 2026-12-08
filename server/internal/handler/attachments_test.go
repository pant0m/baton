package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/config"
	"baton/server/internal/service"
	"baton/server/internal/storage"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
)

func sendAttachment(t *testing.T, f projectFixture, csrf, filename string, payload []byte) (*http.Response, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if filename != "" {
		headers := make(textproto.MIMEHeader)
		headers.Set("Content-Disposition", "form-data; name=file; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(filename), "+", "%20"))
		headers.Set("Content-Type", "text/plain")
		part, err := form.CreatePart(headers)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/attachments", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("X-CSRF-Token", csrf)
	return attachmentRequest(t, f.client, req)
}

func attachmentRequest(t *testing.T, client *http.Client, req *http.Request) (*http.Response, string) {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(data)
}

func TestUploadSniffsTypeAndSanitisesName(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	resp, body := sendAttachment(t, f, f.csrf, "../../etc\\bad\t.png", []byte("\x89PNG\r\n\x1a\n"))
	fields := projectFields(t, resp, body, 201)
	assertWorkflowKeys(t, fields, "id", "filename", "content_type", "size", "url", "created_at")
	issueField(t, fields, "filename", `"bad.png"`)
	issueField(t, fields, "content_type", `"image/png"`)
	issueField(t, fields, "size", "8")
}

func TestUploadWithoutCSRFIs403(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	resp, body := sendAttachment(t, f, "", "file.txt", []byte("contents"))
	assertStatusError(t, resp, body, 403, "csrf", "")
}

func uploadAttachment(t *testing.T, f projectFixture, filename string, payload []byte) (id string) {
	t.Helper()
	resp, body := sendAttachment(t, f, f.csrf, filename, payload)
	fields := projectFields(t, resp, body, 201)
	if err := json.Unmarshal(fields["id"], &id); err != nil {
		t.Fatal(err)
	}
	issueField(t, fields, "url", jsonString("/api/attachments/"+id))
	return id
}

func TestUploadOverLimitIs413(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.MaxUploadMB = 1 }))
	client, csrf := loginClient(t, server)
	f := projectFixture{server, client, csrf, createStatusWorkspace(t, server, client, csrf)}
	resp, body := sendAttachment(t, f, csrf, "oversize.txt", bytes.Repeat([]byte{'a'}, (1<<20)+1))
	assertStatusError(t, resp, body, 413, "file_too_large", "")
	var count int
	if err := server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id = $1", f.ws).Scan(&count); err != nil || count != 0 {
		t.Fatalf("attachments = %d, %v", count, err)
	}
	files, err := os.ReadDir(filepath.Join(server.StorageDir, f.ws.String()))
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(files) != 0 {
		t.Fatalf("files after rejected upload = %v, %v", files, err)
	}
	uploadAttachment(t, f, "limit.txt", bytes.Repeat([]byte{'a'}, 1<<20))
}

func TestChunkedUploadCapsTheMultipartEnvelope(t *testing.T) {
	t.Parallel()
	server := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.MaxUploadMB = 1 }))
	client, csrf := loginClient(t, server)
	ws := createStatusWorkspace(t, server, client, csrf)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "limit.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte{'x'}, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if err := form.WriteField("extra", strings.Repeat("x", 64<<10)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/api/attachments", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Workspace-ID", ws.String())
	req.Header.Set("X-CSRF-Token", csrf)
	resp, payload := attachmentRequest(t, client, req)
	assertStatusError(t, resp, payload, 413, "file_too_large", "")
	entries, err := os.ReadDir(filepath.Join(server.StorageDir, ws.String()))
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(entries) != 0 {
		t.Fatalf("files after rejected upload = %v, %v", entries, err)
	}
}

func TestUploadRejectsInvalidForms(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for _, name := range []string{"", "empty.txt"} {
		resp, body := sendAttachment(t, f, f.csrf, name, nil)
		assertStatusError(t, resp, body, 400, "validation", "file")
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/attachments", "{}")
	assertStatusError(t, resp, body, 415, "unsupported_media_type", "")
	r, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/attachments", strings.NewReader(
		"--x\r\nContent-Disposition: form-data; name=file; filename=a\r\n\r\n"+strings.Repeat("a", 512)+"\r\n--x\r\nbroken-header\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-CSRF-Token", f.csrf)
	r.Header.Set("X-Workspace-ID", f.ws.String())
	r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	resp, body = attachmentRequest(t, f.client, r)
	assertStatusError(t, resp, body, 400, "validation", "file")
}

func TestUploadMultipartPartRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, firstName string
		boundary        bool
	}{
		{"two file parts", "file", true},
		{"different name before file", "ignored", true},
		{"missing boundary", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProjectFixture(t)
			var input bytes.Buffer
			form := multipart.NewWriter(&input)
			if tc.firstName != "" {
				part, err := form.CreateFormFile(tc.firstName, "first.txt")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(part, strings.Repeat("a", 1024)); err != nil {
					t.Fatal(err)
				}
			}
			part, err := form.CreateFormFile("file", "second.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(part, "kept"); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/attachments", &input)
			if err != nil {
				t.Fatal(err)
			}
			contentType := "multipart/form-data"
			if tc.boundary {
				contentType = form.FormDataContentType()
			}
			req.Header.Set("Content-Type", contentType)
			req.Header.Set("X-Workspace-ID", f.ws.String())
			req.Header.Set("X-CSRF-Token", f.csrf)
			resp, body := attachmentRequest(t, f.client, req)
			want := 0
			if tc.firstName == "ignored" {
				row := projectFields(t, resp, body, 201)
				issueField(t, row, "filename", `"second.txt"`)
				issueField(t, row, "size", "4")
				want = 1
			} else {
				assertStatusError(t, resp, body, 400, "validation", "file")
			}
			var count int
			if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id=$1", f.ws).Scan(&count); err != nil || count != want {
				t.Fatalf("attachment rows = %d, want %d (error %v)", count, want, err)
			}
			files, err := os.ReadDir(filepath.Join(f.server.StorageDir, f.ws.String()))
			if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(files) != want {
				t.Fatalf("attachment files = %v, want %d (error %v)", files, want, err)
			}
		})
	}
}

func TestDownloadSanitisedFilenamesRoundTrip(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	const prefix = "%0d%0a-"
	for _, tc := range []struct{ name, input, want string }{
		{"long path with literal percent escapes", "C:\\upload\\" + prefix + strings.Repeat("画", 310), prefix + strings.Repeat("画", 255-len(prefix))},
		{"bidirectional controls", "photo\u202egnp.exe", "photognp.exe"},
		{"all bidirectional controls and joiner", "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069👩\u200d💻.png", "👩\u200d💻.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uploadAttachment(t, f, tc.input, []byte("file"))
			resp, body := download(t, f, id, "")
			if resp.StatusCode != 200 || body != "file" {
				t.Fatalf("download = %d %q", resp.StatusCode, body)
			}
			header := resp.Header.Get("Content-Disposition")
			kind, params, err := mime.ParseMediaType(header)
			if err != nil || kind != "attachment" || params["filename"] != tc.want ||
				strings.ContainsAny(header, "\"\\\r\n") || !strings.Contains(header, "filename*=UTF-8''") {
				t.Errorf("Content-Disposition %q decoded as %q %v (%v), want filename %q", header, kind, params, err, tc.want)
			}
		})
	}
}

func attachmentRows(t *testing.T, data json.RawMessage) []map[string]json.RawMessage {
	t.Helper()
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil || rows == nil {
		t.Fatalf("attachment rows = %s, %v", data, err)
	}
	return rows
}

func checkAttachmentIDs(t *testing.T, data json.RawMessage, ids ...string) {
	t.Helper()
	rows := attachmentRows(t, data)
	if len(rows) != len(ids) {
		t.Fatalf("attachments = %s, want IDs %v", data, ids)
	}
	for i, id := range ids {
		issueField(t, rows[i], "id", jsonString(id))
	}
}

func drainAttachments(t *testing.T, f projectFixture) {
	t.Helper()
	files, err := storage.NewLocal(f.server.StorageDir)
	if err != nil {
		t.Fatal(err)
	}
	s := service.NewAttachmentService(f.server.Pool, db.New(f.server.Pool), files, f.server.Clock.Now, slog.Default())
	if err := s.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func sweepOrphanAttachments(t *testing.T, f projectFixture) {
	t.Helper()
	files, err := storage.NewLocal(f.server.StorageDir)
	if err != nil {
		t.Fatal(err)
	}
	s := service.NewAttachmentService(f.server.Pool, db.New(f.server.Pool), files, f.server.Clock.Now, slog.Default())
	if err := s.SweepOrphans(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func checkAttachmentFile(t *testing.T, f projectFixture, id string, exists bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(f.server.StorageDir, f.ws.String(), id))
	if (exists && err != nil) || (!exists && !errors.Is(err, os.ErrNotExist)) {
		t.Fatalf("stat attachment %s = %v, want exists = %t", id, err, exists)
	}
}

func TestBindToCommentOnCreate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	description := uploadAttachment(t, f.projectFixture, "description.txt", []byte("description"))
	f.write(t, "PATCH", path, fmt.Sprintf(`{"revision":1,"description_attachment_ids":["%s"]}`, description), 200)
	f.server.Clock.Advance(time.Second)
	id := uploadAttachment(t, f.projectFixture, "comment.txt", []byte("contents"))
	comment := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Comment","attachment_ids":["%s"]}`, id))
	checkAttachmentIDs(t, comment["attachments"], id)
	commentPath := "/api/comments/" + strings.Trim(string(comment["id"]), "\"")
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", commentPath, `{"body":"Edited","revision":1}`)
	checkAttachmentIDs(t, projectFields(t, resp, body, 200)["attachments"], id)
	list := f.write(t, "GET", path+"/comments", "", 200)
	checkAttachmentIDs(t, attachmentRows(t, list["comments"])[0]["attachments"], id)
	all := attachmentRows(t, f.write(t, "GET", path+"/attachments", "", 200)["attachments"])
	if len(all) != 2 {
		t.Fatalf("issue attachments = %v", all)
	}
	issueField(t, all[0], "id", jsonString(description))
	issueField(t, all[0], "comment_id", "null")
	issueField(t, all[1], "id", jsonString(id))
	issueField(t, all[1], "comment_id", string(comment["id"]))
	checkAttachmentIDs(t, f.write(t, "GET", path, "", 200)["attachments"], description)
}

func TestBindDescriptionReplacesTheSet(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	old := uploadAttachment(t, f.projectFixture, "old.txt", []byte("old"))
	f.server.Clock.Advance(time.Second)
	keep := uploadAttachment(t, f.projectFixture, "keep.txt", []byte("keep"))
	hold, err := f.server.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback(t.Context())
	if _, err := hold.Exec(t.Context(), "SELECT id FROM workspaces WHERE id = $1 FOR UPDATE", f.ws); err != nil {
		t.Fatal(err)
	}
	first := f.write(t, "PATCH", path, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":["%s","%s"]}`, issue["revision"], keep, old), 200)
	checkAttachmentIDs(t, first["attachments"], old, keep)
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.server.Clock.Advance(time.Second)
	newID := uploadAttachment(t, f.projectFixture, "new.txt", []byte("new"))
	editor, editorID := f.member(t, f.ws, "attachment-editor@x.com", "member")
	// An editor can retain existing description attachments uploaded by someone else.
	retained := issueFixture{editor}.write(t, "PATCH", path, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":["%s"]}`, first["revision"], keep), 200)
	checkAttachmentIDs(t, retained["attachments"], keep)
	rowsAfterDrop, _ := f.activities(t, path)
	if len(rowsAfterDrop) != 3 {
		t.Fatalf("activities = %v, want creation, bind and drop", rowsAfterDrop)
	}
	assertActivity(t, rowsAfterDrop[2], fmt.Sprintf(`{"type":"member","id":%q}`, editorID),
		string(retained["updated_at"]), expectedActivity{"description_changed", "{}"})
	second := f.write(t, "PATCH", path, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":["%s","%s"]}`, retained["revision"], newID, keep), 200)
	checkAttachmentIDs(t, second["attachments"], keep, newID)
	issueField(t, second, "revision", "4")
	patched := f.write(t, "PATCH", path, `{}`, 200)
	checkAttachmentIDs(t, patched["attachments"], keep, newID)
	get := f.write(t, "GET", path, "", 200)
	checkAttachmentIDs(t, get["attachments"], keep, newID)
	combined := attachmentRows(t, f.write(t, "GET", path+"/attachments", "", 200)["attachments"])
	if len(combined) != 2 {
		t.Fatalf("combined attachments = %v", combined)
	}
	issueField(t, combined[0], "comment_id", "null")
	issueField(t, combined[1], "comment_id", "null")
	rows, _ := f.list(t, "")
	if _, present := rows[0]["attachments"]; present {
		t.Fatalf("list issue contains attachments: %v", rows[0])
	}
	checkAttachmentFile(t, f.projectFixture, old, true)
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, old, false)
	checkAttachmentFile(t, f.projectFixture, keep, true)
	cleared := f.write(t, "PATCH", path, fmt.Sprintf(`{"revision":%s,"description_attachment_ids":[]}`, second["revision"]), 200)
	checkAttachmentIDs(t, cleared["attachments"])
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, keep, false)
	checkAttachmentFile(t, f.projectFixture, newID, false)
}

func TestDescriptionAttachmentRevision(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, initial := f.create(t, `{"title":"Issue","description":"Initial"}`)
	editor, _ := f.member(t, f.ws, "stale-attachment-editor@x.com", "member")
	other := issueFixture{editor}
	x := uploadAttachment(t, f.projectFixture, "x.txt", []byte("X"))
	y := uploadAttachment(t, editor, "y.txt", []byte("Y"))

	resp, body := f.request(t, "PATCH", path, fmt.Sprintf(`{"description_attachment_ids":[%q]}`, x))
	assertStatusError(t, resp, body, 400, "validation", "revision")
	request := fmt.Sprintf(`{"revision":%s,"description_attachment_ids":[%q]}`, initial["revision"], x)
	first := f.write(t, "PATCH", path, request, 200)
	issueField(t, first, "revision", "2")
	checkAttachmentIDs(t, first["attachments"], x)

	for _, id := range []string{y, x} {
		resp, body = other.request(t, "PATCH", path,
			fmt.Sprintf(`{"revision":%s,"description_attachment_ids":[%q]}`, initial["revision"], id))
		assertStatusError(t, resp, body, 409, "stale_revision", "")
		var conflict struct {
			Error struct {
				Current map[string]json.RawMessage
			}
		}
		if err := json.Unmarshal([]byte(body), &conflict); err != nil {
			t.Fatal(err)
		}
		assertWorkflowKeys(t, conflict.Error.Current, "title", "description", "revision", "title_revision", "description_revision")
		for _, field := range []string{"title", "description", "revision"} {
			issueField(t, conflict.Error.Current, field, string(first[field]))
		}
	}
	checkAttachmentIDs(t, f.write(t, "GET", path, "", 200)["attachments"], x)
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, x, true)

	f.server.Clock.Advance(time.Second)
	same := f.write(t, "PATCH", path,
		fmt.Sprintf(`{"revision":%s,"description_attachment_ids":[%q]}`, first["revision"], x), 200)
	issueField(t, same, "revision", string(first["revision"]))
	issueField(t, same, "updated_at", string(first["updated_at"]))
	checkAttachmentIDs(t, same["attachments"], x)
	f.assertActivities(t, path, initial, string(initial["creator"]), string(first["updated_at"]), expectedActivity{"description_changed", "{}"})

	combined := other.write(t, "PATCH", path,
		fmt.Sprintf(`{"revision":%s,"description":"Updated","description_attachment_ids":[%q]}`, same["revision"], y), 200)
	issueField(t, combined, "revision", "3")
	issueField(t, combined, "description", `"Updated"`)
	checkAttachmentIDs(t, combined["attachments"], y)
}

func TestCannotBindSomeoneElsesOrOtherWorkspaceOrAlreadyBound(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	member, _ := f.member(t, f.ws, "other-uploader@x.com", "member")
	other := f.projectFixture
	other.ws = f.otherWorkspace(t)
	foreignID := uploadAttachment(t, other, "foreign.txt", []byte("foreign"))
	otherUploader := uploadAttachment(t, member, "theirs.txt", []byte("theirs"))
	bound := uploadAttachment(t, f.projectFixture, "bound.txt", []byte("bound"))
	f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Comment","attachment_ids":["%s"]}`, bound))
	valid := uploadAttachment(t, f.projectFixture, "own.txt", []byte("mine"))
	cases := [][]string{{uuid.NewString()}, {foreignID}, {otherUploader}, {bound}, {valid, valid}, {"invalid-uuid"}}
	for _, target := range []struct {
		field, method, path, prefix string
		limit                       int
	}{
		{"attachment_ids", "POST", path + "/comments", `"body":"Rejected",`, 20},
		{"description_attachment_ids", "PATCH", path, `"title":"Rejected","revision":1,`, 50},
		{"description_attachment_ids", "POST", "", `"title":"Rejected",`, 50},
	} {
		t.Run(target.method+" "+target.field, func(t *testing.T) {
			tooMany := make([]string, target.limit+1)
			for i := range tooMany {
				tooMany[i] = uuid.NewString()
			}
			var want string
			for _, ids := range append(cases, tooMany) {
				data, err := json.Marshal(ids)
				if err != nil {
					t.Fatal(err)
				}
				resp, body := f.request(t, target.method, target.path, fmt.Sprintf(`{%s"%s":%s}`, target.prefix, target.field, data))
				code := "validation"
				if target.method == "POST" {
					code = "validation"
				}
				assertStatusError(t, resp, body, 400, code, target.field)
				rejectedID := ids[0]
				if len(ids) > target.limit {
					rejectedID = ids[target.limit]
				}
				if !strings.Contains(body, rejectedID) {
					t.Errorf("response %s missing rejected attachment ID %q", body, rejectedID)
				}
				normalized := strings.ReplaceAll(body, rejectedID, "<id>")
				if want == "" {
					want = normalized
				} else if want != normalized {
					t.Errorf("validation responses differ: %s / %s", want, normalized)
				}
			}
		})
	}
	resp, body := f.request(t, "PATCH", path, `{"description_attachment_ids":null}`)
	assertStatusError(t, resp, body, 400, "validation", "description_attachment_ids")
	issueField(t, f.write(t, "GET", path, "", 200), "title", `"Issue"`)
	comments := attachmentRows(t, f.write(t, "GET", path+"/comments", "", 200)["comments"])
	if len(comments) != 1 {
		t.Fatalf("comments after failed binding = %v", comments)
	}
	f.createComment(t, path+"/comments", `{"body":"Comment without attachments","attachment_ids":null}`)
	_, created := f.create(t, fmt.Sprintf(`{"title":"With file","description_attachment_ids":[%q]}`, valid))
	issueField(t, created, "revision", "1")
	checkAttachmentIDs(t, created["attachments"], valid)
	checkAttachmentIDs(t, f.write(t, "GET", "/"+fieldID(t, created["id"]), "", 200)["attachments"], valid)
}

func TestBindFailsWhenCommentWasDeleted(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	root := f.createComment(t, path+"/comments", `{"body":"Root"}`)
	f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":%s}`, root["id"]))
	rootPath := "/api/comments/" + strings.Trim(string(root["id"]), "\"")
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", rootPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	id := uploadAttachment(t, f.projectFixture, "still-unbound.txt", []byte("contents"))
	resp, body = f.request(t, "POST", path+"/comments", fmt.Sprintf(`{"body":"New","reply_to_id":%s,"attachment_ids":["%s"]}`, root["id"], id))
	assertStatusError(t, resp, body, 409, "comment_deleted", "")
	var unbound bool
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT issue_id IS NULL AND comment_id IS NULL FROM attachments WHERE workspace_id = $1 AND id = $2", f.ws, id).Scan(&unbound); err != nil || !unbound {
		t.Fatalf("attachment after failed reply: unbound = %t, %v", unbound, err)
	}
}

func TestConcurrentCommentAttachmentBinding(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	first, _ := f.create(t, `{"title":"First"}`)
	second, _ := f.create(t, `{"title":"Second"}`)
	id := uploadAttachment(t, f.projectFixture, "shared.txt", []byte("only one binding"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(t.Context())
	if _, err := lock.Exec(ctx, "SELECT id FROM attachments WHERE workspace_id = $1 AND id = $2 FOR UPDATE", f.ws, id); err != nil {
		t.Fatal(err)
	}
	type result struct {
		response *http.Response
		body     string
	}
	results := make(chan result, 2)
	for _, issue := range []string{first, second} {
		go func() {
			resp, body := f.request(t, "POST", issue+"/comments", fmt.Sprintf(`{"body":"Comment","attachment_ids":["%s"]}`, id))
			results <- result{resp, body}
		}()
	}
	for {
		var waiting int
		err := f.server.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '-- name: LockAttachments%'`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting == 2 {
			break
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("comment transactions did not both wait on the attachment row")
		}
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var successes, rejections int
	for range 2 {
		select {
		case got := <-results:
			if got.response.StatusCode == 201 {
				successes++
			} else {
				assertStatusError(t, got.response, got.body, 400, "validation", "attachment_ids")
				rejections++
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if successes != 1 || rejections != 1 {
		t.Fatalf("got %d successes and %d rejections", successes, rejections)
	}
}

func download(t *testing.T, f projectFixture, suffix, byteRange string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", f.server.URL+"/api/attachments/"+suffix, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", byteRange)
	return attachmentRequest(t, f.client, req)
}

func TestDownloadRequiresMembershipOfTheAttachmentsWorkspace(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id := uploadAttachment(t, f, "private.txt", []byte("private"))
	other, _ := f.member(t, f.otherWorkspace(t), "attachment-outsider@x.com", "member")
	var want string
	for _, ref := range []string{id, uuid.NewString(), "not-a-uuid"} {
		resp, body := download(t, other, ref, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
		assertDownloadSecurityHeaders(t, resp.Header)
		if want == "" {
			want = body
		} else if want != body {
			t.Errorf("404 bodies differ: %s / %s", want, body)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", f.server.URL+"/api/attachments/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := attachmentRequest(t, http.DefaultClient, req)
	assertStatusError(t, resp, body, 401, "unauthorized", "")
	assertDownloadSecurityHeaders(t, resp.Header)
	token := createAccessToken(t, f.server, f.client, f.csrf, `{"name":"Download"}`)
	req.Header.Set("Authorization", "Bearer "+token.Token)
	resp, body = attachmentRequest(t, http.DefaultClient, req)
	if resp.StatusCode != 200 || body != "private" {
		t.Fatalf("bearer download = %d %q", resp.StatusCode, body)
	}
}

func assertDownloadSecurityHeaders(t *testing.T, header http.Header) {
	t.Helper()
	for name, value := range map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"Cache-Control":           "private, no-cache",
	} {
		if got := header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func TestDownloadHeaders(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	for _, tc := range []struct {
		name, contents, disposition string
	}{
		{"image.png", "\x89PNG\r\n\x1a\n", "inline"},
		{"image.jpg", "\xff\xd8\xff", "inline"},
		{"image.gif", "GIF89a", "inline"},
		{"image.webp", "RIFF\x04\x00\x00\x00WEBPVP8 ", "inline"},
		{"paper.pdf", "%PDF-1.7", "attachment"},
		{"art.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, "attachment"},
		{"line\n\"绘画\".html", "<html>test</html>", "attachment"},
		{"list.xml", "<?xml version=\"1.0\"?><list/>", "attachment"},
		{"notes.txt", "these are notes", "attachment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uploadAttachment(t, f, tc.name, []byte(tc.contents))
			resp, body := download(t, f, id, "")
			if resp.StatusCode != 200 || body != tc.contents {
				t.Fatalf("download = %d %q", resp.StatusCode, body)
			}
			assertDownloadSecurityHeaders(t, resp.Header)
			header := resp.Header.Get("Content-Disposition")
			kind, params, err := mime.ParseMediaType(header)
			if err != nil || kind != tc.disposition || params["filename"] != strings.ReplaceAll(tc.name, "\n", "") ||
				strings.ContainsAny(header, "\"\\\r\n") || !strings.Contains(header, "filename*=UTF-8''") {
				t.Errorf("Content-Disposition = %q, decoded as %q %v (%v)", header, kind, params, err)
			}
			if tc.disposition == "inline" {
				resp, _ := download(t, f, id+"?download=0&download=1", "")
				if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
					t.Errorf("forced download = %s", resp.Header.Get("Content-Disposition"))
				}
			}
		})
	}
}

func TestDownloadSupportsRange(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	id := uploadAttachment(t, f, "range.txt", []byte("0123456789"))
	resp, body := download(t, f, id, "bytes=2-4")
	if resp.StatusCode != 206 || body != "234" || resp.Header.Get("Content-Range") != "bytes 2-4/10" {
		t.Fatalf("range = %d %q, Content-Range = %q", resp.StatusCode, body, resp.Header.Get("Content-Range"))
	}
	if updated, err := http.ParseTime(resp.Header.Get("Last-Modified")); err != nil || !updated.Equal(f.server.Clock.Now().Truncate(time.Second)) {
		t.Errorf("Last-Modified = %s, %v", updated, err)
	}
	assertDownloadSecurityHeaders(t, resp.Header)
	resp, _ = download(t, f, id, "bytes=20-30")
	if resp.StatusCode != 416 {
		t.Fatalf("invalid range = %d", resp.StatusCode)
	}
	assertDownloadSecurityHeaders(t, resp.Header)
}

func TestDeleteRequiresUploaderOrAdmin(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	author, _ := f.member(t, f.ws, "attachment-author@x.com", "member")
	member, _ := f.member(t, f.ws, "attachment-member@x.com", "member")
	admin, _ := f.member(t, f.ws, "attachment-admin@x.com", "admin")
	other := f.projectFixture
	other.ws = f.otherWorkspace(t)
	id := uploadAttachment(t, author, "attached.txt", []byte("contents"))
	issuePath, _ := f.create(t, `{"title":"Issue"}`)
	issueFixture{author}.createComment(t, issuePath+"/comments", fmt.Sprintf(`{"body":"Attachment","attachment_ids":["%s"]}`, id))
	remove := func(caller projectFixture, id string) (*http.Response, string) {
		t.Helper()
		return workspaceResourceRequest(t, caller.client, caller.server, caller.ws, caller.csrf, "DELETE", "/api/attachments/"+id, "")
	}
	resp, body := remove(member, id)
	assertStatusError(t, resp, body, 403, "forbidden", "")
	resp, body = remove(other, id)
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = remove(admin, id)
	if resp.StatusCode != 204 {
		t.Fatalf("admin delete = %d %s", resp.StatusCode, body)
	}
	checkAttachmentIDs(t, f.write(t, "GET", issuePath+"/attachments", "", 200)["attachments"])
	second := uploadAttachment(t, author, "unbound.txt", []byte("contents"))
	resp, body = remove(author, second)
	if resp.StatusCode != 204 {
		t.Fatalf("uploader delete = %d %s", resp.StatusCode, body)
	}
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, id, false)
	checkAttachmentFile(t, f.projectFixture, second, false)
}

func TestDeletingCommentOrIssueRemovesFiles(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	rootFile := uploadAttachment(t, f.projectFixture, "root.txt", []byte("root"))
	root := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Root","attachment_ids":["%s"]}`, rootFile))
	f.server.Clock.Advance(time.Second)
	replyFile := uploadAttachment(t, f.projectFixture, "reply.txt", []byte("reply"))
	f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":%s,"attachment_ids":["%s"]}`, root["id"], replyFile))
	descriptionFile := uploadAttachment(t, f.projectFixture, "description.txt", []byte("description"))
	f.write(t, "PATCH", path, fmt.Sprintf(`{"revision":1,"description_attachment_ids":["%s"]}`, descriptionFile), 200)
	rootPath := "/api/comments/" + strings.Trim(string(root["id"]), "\"")
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", rootPath, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete root = %d %s", resp.StatusCode, body)
	}
	rows := attachmentRows(t, f.write(t, "GET", path+"/comments", "", 200)["comments"])
	issueField(t, rows[0], "deleted", "true")
	checkAttachmentIDs(t, rows[0]["attachments"])
	checkAttachmentIDs(t, rows[1]["attachments"], replyFile)
	checkAttachmentFile(t, f.projectFixture, rootFile, true)
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, rootFile, false)
	checkAttachmentFile(t, f.projectFixture, replyFile, true)
	resp, body = f.request(t, "DELETE", path, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete issue = %d %s", resp.StatusCode, body)
	}
	checkAttachmentFile(t, f.projectFixture, replyFile, true)
	checkAttachmentFile(t, f.projectFixture, descriptionFile, true)
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, replyFile, false)
	checkAttachmentFile(t, f.projectFixture, descriptionFile, false)
	for _, id := range []string{rootFile, replyFile, descriptionFile} {
		resp, body := download(t, f.projectFixture, id, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
}

func TestPendingAttachmentIsInvisible(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Target issue"}`)
	user, err := db.New(f.server.Pool).GetUserByEmail(t.Context(), "alice@x.com")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	key := f.ws.String() + "/" + id.String()
	files, err := storage.NewLocal(f.server.StorageDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Put(t.Context(), key, strings.NewReader("pending bytes")); err != nil {
		t.Fatal(err)
	}
	if err := db.New(f.server.Pool).CreateAttachment(t.Context(), db.CreateAttachmentParams{
		ID: id, WorkspaceID: f.ws, UploaderType: "member", UploaderID: user.ID,
		Filename: "pending.txt", StorageKey: key, CreatedAt: f.server.Clock.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	for _, request := range []struct{ method, suffix string }{{"GET", ""}, {"GET", "/preview"}, {"DELETE", ""}} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, request.method, "/api/attachments/"+id.String()+request.suffix, "")
		assertStatusError(t, resp, body, 404, "not_found", "")
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "POST", "/api/issues"+path+"/comments",
		fmt.Sprintf(`{"body":"Pending attachment","attachment_ids":[%q]}`, id.String()))
	assertStatusError(t, resp, body, 400, "validation", "attachment_ids")
}

func TestUploadReadDeadlineCleansUp(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		idle, absolute time.Duration
		tail           string
	}{
		{"idle", time.Second, 5 * time.Second, ""},
		{"absolute", 5 * time.Second, time.Second, ""},
		{"closing_delimiter", time.Second, 5 * time.Second, "\r\n--upload-"},
		{"later_field", time.Second, 5 * time.Second, "\r\n--upload\r\nContent-Disposition: form-data; name=note\r\n\r\nstalled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testutil.NewServerWithUploadTimeouts(t, tc.idle, tc.absolute)
			client, csrf := loginClient(t, server)
			ws := createStatusWorkspace(t, server, client, csrf)
			body, writer := io.Pipe()
			defer writer.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/attachments", body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "multipart/form-data; boundary=upload")
			req.Header.Set("X-Workspace-ID", ws.String())
			req.Header.Set("X-CSRF-Token", csrf)
			go func() {
				// Wait for the server to finish the request with the body left open.
				_, _ = io.WriteString(writer, "--upload\r\nContent-Disposition: form-data; name=file; filename=stalled.txt\r\n\r\n"+strings.Repeat("a", 4096)+tc.tail)
			}()
			resp, payload := attachmentRequest(t, client, req)
			assertStatusError(t, resp, payload, 400, "validation", "file")
			if !strings.Contains(payload, "upload was interrupted") {
				t.Errorf("timeout response = %s", payload)
			}
			if logs := server.Logs.String(); strings.Contains(logs, "level=ERROR") {
				t.Errorf("interrupted upload logs = %s", logs)
			}
			assertUploadCleanedUp(t, server, ws)
		})
	}
}

func assertUploadCleanedUp(t *testing.T, server *testutil.Server, ws uuid.UUID) {
	t.Helper()
	var count int
	if err := server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM attachments WHERE workspace_id=$1", ws).Scan(&count); err != nil || count != 0 {
		t.Errorf("attachments after failed upload = %d, %v", count, err)
	}
	entries, err := os.ReadDir(filepath.Join(server.StorageDir, ws.String()))
	if err != nil || len(entries) != 0 {
		t.Errorf("files after failed upload = %v, %v", entries, err)
	}
}

type pausedUploadStore struct {
	storage.Storage
	started chan struct{}
	resume  chan struct{}
}

func (s pausedUploadStore) Put(ctx context.Context, key string, body io.Reader) (int64, error) {
	close(s.started)
	select {
	case <-s.resume:
		return s.Storage.Put(ctx, key, body)
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func TestConcurrentAttachmentUploadReleasesConnection(t *testing.T) {
	t.Parallel()
	observer := testutil.NewDB(t)
	cfg := observer.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := pausedUploadStore{files, make(chan struct{}), make(chan struct{})}
	server := testutil.NewServerWithAttachmentStore(t, pool, store)
	client, csrf := loginClient(t, server)
	ws := createStatusWorkspace(t, server, client, csrf)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	// Use a fixed boundary so the raw request needs no multipart writer.
	input := "--upload\r\nContent-Disposition: form-data; name=file; filename=a.txt\r\n\r\nfile\r\n--upload--\r\n"
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/attachments", strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary=upload")
	req.Header.Set("X-Workspace-ID", ws.String())
	req.Header.Set("X-CSRF-Token", csrf)
	type uploadResult struct {
		status int
		err    error
	}
	done := make(chan uploadResult, 1)
	go func() {
		resp, err := client.Do(req)
		if err != nil {
			done <- uploadResult{err: err}
			return
		}
		resp.Body.Close()
		done <- uploadResult{status: resp.StatusCode}
	}()
	select {
	case <-store.started:
	case result := <-done:
		t.Fatalf("upload ended before Put: %+v", result)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	var idle int
	if err := observer.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state LIKE 'idle in transaction%'").Scan(&idle); err != nil {
		t.Fatal(err)
	}
	if idle != 0 {
		t.Errorf("idle in transaction during Put: %d", idle)
	}
	readCtx, stopRead := context.WithTimeout(ctx, time.Second)
	defer stopRead()
	read, err := http.NewRequestWithContext(readCtx, "GET", server.URL+"/api/members", nil)
	if err != nil {
		t.Fatal(err)
	}
	read.Header.Set("X-Workspace-ID", ws.String())
	resp, body := attachmentRequest(t, client, read)
	if resp.StatusCode != 200 {
		t.Errorf("second request returned %d %s", resp.StatusCode, body)
	}
	close(store.resume)
	if result := <-done; result.err != nil || result.status != 201 {
		t.Fatalf("upload completed with %+v, want 201", result)
	}
}

func TestUploadIdleDeadlineRollsWhileClientSendsData(t *testing.T) {
	t.Parallel()
	const idle = time.Second
	server := testutil.NewServerWithUploadTimeouts(t, idle, 5*time.Second)
	client, csrf := loginClient(t, server)
	ws := createStatusWorkspace(t, server, client, csrf)
	body, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/attachments", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary=upload")
	req.Header.Set("X-Workspace-ID", ws.String())
	req.Header.Set("X-CSRF-Token", csrf)
	go func() {
		defer writer.Close()
		chunk := strings.Repeat("a", 4096)
		if _, err := io.WriteString(writer, "--upload\r\nContent-Disposition: form-data; name=file; filename=rolling.txt\r\n\r\n"+chunk); err != nil {
			return
		}
		for range 12 {
			time.Sleep(idle / 10)
			if _, err := io.WriteString(writer, chunk); err != nil {
				return
			}
		}
		_, _ = io.WriteString(writer, "\r\n--upload--\r\n")
	}()
	resp, payload := attachmentRequest(t, client, req)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("rolling upload = %d %s, want 201", resp.StatusCode, payload)
	}
}

type timedOutUploadStore struct {
	storage.Storage
}

func (timedOutUploadStore) Put(context.Context, string, io.Reader) (int64, error) {
	return 0, context.DeadlineExceeded
}

func TestUploadStorageTimeoutIsInternal(t *testing.T) {
	t.Parallel()
	server := testutil.NewServerWithAttachmentStore(t, nil, timedOutUploadStore{})
	client, csrf := loginClient(t, server)
	ws := createStatusWorkspace(t, server, client, csrf)
	// The fake store fails before opening a temporary file.
	if err := os.Mkdir(filepath.Join(server.StorageDir, ws.String()), 0700); err != nil {
		t.Fatal(err)
	}
	f := projectFixture{server: server, client: client, ws: ws}
	resp, payload := sendAttachment(t, f, csrf, "storage-timeout.txt", []byte(strings.Repeat("a", 4096)))
	assertStatusError(t, resp, payload, 500, "internal", "")
	assertUploadCleanedUp(t, server, ws)
	if logs := server.Logs.String(); !strings.Contains(logs, "level=ERROR msg=\"upload attachment\"") ||
		!strings.Contains(logs, "write attachment file: context deadline exceeded") {
		t.Fatalf("storage timeout logs = %s", logs)
	}
}

func TestDeleteAttachmentPermissionsByBinding(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	uploader, _ := f.member(t, f.ws, "delete-uploader@x.com", "member")
	member, memberID := f.member(t, f.ws, "delete-member@x.com", "member")
	admin, _ := f.member(t, f.ws, "delete-admin@x.com", "admin")
	for _, kind := range []string{"unbound", "comment", "description"} {
		for _, caller := range []struct {
			name    string
			fixture projectFixture
		}{{"uploader", uploader}, {"member", member}, {"admin", admin}} {
			t.Run(kind+"/"+caller.name, func(t *testing.T) {
				path, initial := f.create(t, `{"title":"Attachment issue"}`)
				id := uploadAttachment(t, uploader, "attachment.txt", []byte("contents"))
				switch kind {
				case "comment":
					issueFixture{uploader}.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Comment","attachment_ids":[%q]}`, id))
				case "description":
					f.server.Clock.Advance(time.Second)
					issueFixture{uploader}.write(t, "PATCH", path, fmt.Sprintf(`{"revision":1,"description_attachment_ids":[%q]}`, id), 200)
				}
				f.server.Clock.Advance(time.Second)
				c := caller.fixture
				resp, body := workspaceResourceRequest(t, c.client, c.server, c.ws, c.csrf, "DELETE", "/api/attachments/"+id, "")
				if caller.name == "member" && kind != "description" {
					assertStatusError(t, resp, body, 403, "forbidden", "")
					return
				}
				if resp.StatusCode != 204 {
					t.Fatalf("delete = %d %s, want 204", resp.StatusCode, body)
				}
				if kind != "description" {
					return
				}
				after := f.write(t, "GET", path, "", 200)
				issueField(t, after, "revision", "3")
				checkAttachmentIDs(t, after["attachments"])
				if caller.name == "member" {
					rows, _ := f.activities(t, path)
					if len(rows) != 3 {
						t.Fatalf("activities = %v, want creation, bind and deletion", rows)
					}
					assertActivity(t, rows[2], fmt.Sprintf(`{"type":"member","id":%q}`, memberID),
						string(after["updated_at"]), expectedActivity{"description_changed", "{}"})
					resp, body := f.request(t, "PATCH", path, fmt.Sprintf(`{"revision":2,"description_attachment_ids":[%q]}`, id))
					assertStatusError(t, resp, body, 409, "stale_revision", "")
				}
				issueField(t, after, "description", string(initial["description"]))
			})
		}
	}
}

func TestConcurrentDescriptionAttachmentBindAndDelete(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "concurrent-description-delete@x.com", "member")
	path, issue := f.create(t, `{"title":"Issue"}`)
	id := uploadAttachment(t, f.projectFixture, "attachment.txt", []byte("contents"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, "UPDATE issues SET revision = 2 WHERE workspace_id = $1 AND id = $2 RETURNING pg_backend_pid()",
		f.ws, strings.Trim(string(issue["id"]), `"`)).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE attachments SET issue_id = $3, bound_at = $4 WHERE workspace_id = $1 AND id = $2",
		f.ws, id, strings.Trim(string(issue["id"]), `"`), f.server.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, "DELETE", f.server.URL+"/api/attachments/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("X-CSRF-Token", member.csrf)
	result := make(chan error, 1)
	go func() {
		resp, err := member.client.Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode != 204 {
				err = fmt.Errorf("delete = %d, want 204", resp.StatusCode)
			}
		}
		result <- err
	}()
	waitForIssueBlocker(t, ctx, f, pid, "LockAttachments")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	after := f.write(t, "GET", path, "", 200)
	issueField(t, after, "revision", "3")
	checkAttachmentIDs(t, after["attachments"])
}
