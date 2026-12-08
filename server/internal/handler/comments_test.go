package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCommentResponseShape(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Issue"}`)
	var identifier string
	if err := json.Unmarshal(issue["identifier"], &identifier); err != nil {
		t.Fatal(err)
	}
	editor, user := f.member(t, f.ws, "comment-author@x.com", "member")
	member := issueFixture{editor}
	f.server.Clock.Advance(time.Second)
	body := fmt.Sprintf(" /NOTE [@Me](mention://member/%s)", user)
	root := member.createComment(t, "/"+identifier+"/comments", fmt.Sprintf(`{"body":%s,"attachment_ids":[]}`, jsonString(body)))
	var rootID uuid.UUID
	if err := json.Unmarshal(root["id"], &rootID); err != nil || rootID == uuid.Nil {
		t.Fatalf("comment id = %s, %v", root["id"], err)
	}
	if len(root) != 18 {
		t.Errorf("comment fields = %v", root)
	}
	for field, want := range map[string]string{
		"issue_id": string(issue["id"]), "root_id": "null", "reply_to_id": "null",
		"author": fmt.Sprintf(`{"type":"member","id":"%s"}`, user), "body": jsonString(body),
		"is_note": "true", "mentions": fmt.Sprintf(`[{"type":"member","id":"%s"}]`, user),
		"deleted": "false", "revision": "1", "resolved_at": "null", "resolved_by": "null", "pinned_at": "null", "pinned_by": "null", "reactions": "[]", "attachments": "[]",
	} {
		issueField(t, root, field, want)
	}
	for _, field := range []string{"created_at", "updated_at"} {
		var stamp time.Time
		if err := json.Unmarshal(root[field], &stamp); err != nil || !stamp.Equal(f.server.Clock.Now().Truncate(time.Microsecond)) {
			t.Errorf("%s = %s, want clock time %s", field, root[field], f.server.Clock.Now())
		}
	}
	list := f.write(t, "GET", path+"/comments", "", 200)
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(list["comments"], &rows); err != nil || len(rows) != 1 || len(list) != 1 {
		t.Fatalf("comment list = %v, %v", list, err)
	}
	issueField(t, rows[0], "id", string(root["id"]))
	reply := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":"%s"}`, rootID))
	issueField(t, reply, "root_id", string(root["id"]))
	issueField(t, reply, "reply_to_id", string(root["id"]))
	resp, response := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/api/comments/"+rootID.String(), "")
	if resp.StatusCode != 204 || response != "" {
		t.Fatalf("delete = %d %s", resp.StatusCode, response)
	}
	list = f.write(t, "GET", path+"/comments", "", 200)
	if err := json.Unmarshal(list["comments"], &rows); err != nil || len(rows) != 2 {
		t.Fatalf("list after delete = %v, %v", list, err)
	}
	for _, row := range rows {
		if string(row["id"]) == string(root["id"]) {
			issueField(t, row, "deleted", "true")
			issueField(t, row, "body", `""`)
			issueField(t, row, "mentions", "[]")
		}
	}
	persisted := f.write(t, "GET", path, "", 200)
	issueField(t, persisted, "updated_at", string(issue["updated_at"]))
	issueField(t, persisted, "revision", string(issue["revision"]))
	f.assertActivities(t, path, issue, "", "")
}

func TestCommentWriteWithoutCSRFIs403(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	root := f.createComment(t, path+"/comments", `{"body":"Root"}`)
	var id string
	if err := json.Unmarshal(root["id"], &id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/issues" + path + "/comments", `{"body":"Root"}`},
		{"PATCH", "/api/comments/" + id, `{"body":"Edit","revision":1}`},
		{"DELETE", "/api/comments/" + id, ""},
	} {
		t.Run(tc.method, func(t *testing.T) {
			resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, "", tc.method, tc.path, tc.body)
			assertStatusError(t, resp, body, 403, "csrf", "")
		})
	}
}

func TestCommentWriteErrors(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	root := f.createComment(t, path+"/comments", `{"body":"Current"}`)
	var id string
	if err := json.Unmarshal(root["id"], &id); err != nil {
		t.Fatal(err)
	}
	comment := "/api/comments/" + id
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", comment, `{"body":"New"}`)
	assertStatusError(t, resp, body, 400, "validation", "revision")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", comment, `{"body":"New","revision":0}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	var failure struct {
		Error struct{ Current map[string]json.RawMessage }
	}
	if err := json.Unmarshal([]byte(body), &failure); err != nil || len(failure.Error.Current) != 2 {
		t.Fatalf("stale response = %s, %v", body, err)
	}
	issueField(t, failure.Error.Current, "body", `"Current"`)
	issueField(t, failure.Error.Current, "revision", "1")
	resp, body = f.request(t, "POST", path+"/comments", fmt.Sprintf(`{"body":"New","attachment_ids":["%s"]}`, uuid.New()))
	assertStatusError(t, resp, body, 400, "validation", "attachment_ids")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/api/comments/not-a-uuid", "")
	assertStatusError(t, resp, body, 400, "validation", "id")
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.otherWorkspace(t), f.csrf, "DELETE", comment, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestCommentCreateRejectsMalformedReplyID(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	resp, body := f.request(t, "POST", path+"/comments", `{"body":"Reply","reply_to_id":"not-a-uuid"}`)
	assertStatusError(t, resp, body, 400, "validation", "reply_to_id")
}

func TestCommentAuthorizationAndReplyErrors(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	other, _ := f.create(t, `{"title":"Other issue"}`)
	root := f.createComment(t, path+"/comments", `{"body":"Root"}`)
	var id string
	if err := json.Unmarshal(root["id"], &id); err != nil {
		t.Fatal(err)
	}
	comment := "/api/comments/" + id
	edit := `{"body":"Edit","revision":1}`
	reply := fmt.Sprintf(`{"body":"Reply","reply_to_id":"%s"}`, id)
	t.Run("non-author member", func(t *testing.T) {
		member, _ := f.member(t, f.ws, "comment-non-author@x.com", "member")
		want := `{"error":{"code":"forbidden","message":"only the comment author or a workspace admin can edit or delete this comment"}}`
		for _, tc := range []struct{ method, body string }{{"PATCH", edit}, {"DELETE", ""}} {
			resp, body := workspaceResourceRequest(t, member.client, member.server, member.ws, member.csrf, tc.method, comment, tc.body)
			if resp.StatusCode != 403 || body != want {
				t.Errorf("%s = %d %s, want 403 %s", tc.method, resp.StatusCode, body, want)
			}
		}
	})
	t.Run("wrong issue or unknown reply target", func(t *testing.T) {
		resp, body := f.request(t, "POST", other+"/comments", reply)
		assertStatusError(t, resp, body, 404, "not_found", "")
		resp, body = f.request(t, "POST", path+"/comments", fmt.Sprintf(`{"body":"Reply","reply_to_id":"%s"}`, uuid.New()))
		assertStatusError(t, resp, body, 404, "not_found", "")
	})
	t.Run("placeholder", func(t *testing.T) {
		f.createComment(t, path+"/comments", reply)
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", comment, "")
		if resp.StatusCode != 204 {
			t.Fatalf("delete root = %d %s", resp.StatusCode, body)
		}
		resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", comment, edit)
		assertStatusError(t, resp, body, 409, "comment_deleted", "")
		resp, body = f.request(t, "POST", path+"/comments", reply)
		assertStatusError(t, resp, body, 409, "comment_deleted", "")
	})
}

func TestCommentMemberMentionValidationHidesWorkspaceMembership(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	_, outsider := f.member(t, f.otherWorkspace(t), "comment-outsider@x.com", "member")
	for _, id := range []uuid.UUID{outsider, uuid.New()} {
		text := fmt.Sprintf("[@Member](mention://member/%s)", id)
		resp, body := f.request(t, "POST", path+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(text)))
		row := projectFields(t, resp, body, 201)
		issueField(t, commentFromEnvelope(t, row), "body", jsonString(text))
		issueField(t, row, "triggered_runs", "[]")
	}
}

func TestCommentEditValidatesNewMentionKindWithStoredID(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	id := path[1:]
	issueLink := fmt.Sprintf("[Issue](mention://issue/%s)", id)
	root := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(issueLink)))
	issueField(t, root, "mentions", fmt.Sprintf(`[{"type":"issue","id":"%s"}]`, id))
	var commentID string
	if err := json.Unmarshal(root["id"], &commentID); err != nil {
		t.Fatal(err)
	}
	edit := issueLink + fmt.Sprintf(" [Member](mention://member/%s)", id)
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "PATCH", "/api/comments/"+commentID,
		fmt.Sprintf(`{"body":%s,"revision":1}`, jsonString(edit)))
	issueField(t, projectFields(t, resp, body, 200), "body", jsonString(edit))
}

func TestCommentListTruncationHeader(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	_, err := f.server.Pool.Exec(t.Context(), `
		INSERT INTO comments (workspace_id, issue_id, author_type, author_id, body, created_at, updated_at)
		SELECT workspace_id, id, creator_type, creator_id, n::text, created_at, updated_at
		FROM issues CROSS JOIN generate_series(1, 1001) AS n WHERE workspace_id=$1 AND id=$2`, f.ws, path[1:])
	if err != nil {
		t.Fatal(err)
	}
	resp, body := f.request(t, "GET", path+"/comments", "")
	fields := projectFields(t, resp, body, 200)
	var comments []json.RawMessage
	if err := json.Unmarshal(fields["comments"], &comments); err != nil || len(comments) != 1000 || resp.Header.Get("X-Baton-Truncated") != "true" {
		t.Fatalf("list = %d rows, header %q, error %v", len(comments), resp.Header.Get("X-Baton-Truncated"), err)
	}
}

func TestHTMLCommentMentionsAreIgnoredOnWrite(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	target := uuid.New()
	hidden := fmt.Sprintf("<!-- [@Agent](mention://agent/%s)\n\n[@Member](mention://member/%s) -->", target, target)
	visible := fmt.Sprintf("[Issue](mention://issue/%s)", path[1:])
	row := f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":%s}`, jsonString(hidden+"\n"+visible)))
	want := fmt.Sprintf(`[{"type":"issue","id":%q}]`, path[1:])
	issueField(t, row, "mentions", want)
	list := f.write(t, "GET", path+"/comments", "", 200)
	issueField(t, attachmentRows(t, list["comments"])[0], "mentions", want)
}

func (f issueFixture) createComment(t *testing.T, path, input string) map[string]json.RawMessage {
	t.Helper()
	resp, body := f.request(t, "POST", path, input)
	return commentFromEnvelope(t, projectFields(t, resp, body, http.StatusCreated))
}

func commentFromEnvelope(t *testing.T, data map[string]json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var row map[string]json.RawMessage
	if err := json.Unmarshal(data["comment"], &row); err != nil || row == nil || len(data) != 3 {
		t.Fatalf("invalid comment envelope: %v (%v)", data, err)
	}
	return row
}
