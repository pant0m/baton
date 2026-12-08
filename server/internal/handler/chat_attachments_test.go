package handler_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"baton/server/internal/cli"
	"baton/server/pkg/protocol"

	"github.com/google/uuid"
)

func attachmentChat(t *testing.T, f projectFixture, agent, visibility string) string {
	t.Helper()
	row := collaborationFields(t, f, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":%q}`, agent, visibility), 201)
	return "/api/chats/" + fieldID(t, nestedFields(t, row["chat"])["id"])
}

func sendChatAttachment(t *testing.T, f projectFixture, chat, id, text string) map[string]json.RawMessage {
	t.Helper()
	return collaborationFields(t, f, "POST", chat+"/messages", fmt.Sprintf(`{"body":%q,"attachment_ids":[%q]}`, text, id), 201)
}

func TestChatAttachmentBindingAndRecovery(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	other, _ := f.member(t, f.ws, "chat-files-member@example.test", "member")
	foreign := f.projectFixture
	foreign.ws = f.otherWorkspace(t)
	agent := createAgent(t, f.projectFixture, `{"name":"Chat file reader"}`)
	chat := attachmentChat(t, f.projectFixture, agent, "private")
	own := uploadAttachment(t, f.projectFixture, "own.txt", []byte("owner contents"))
	theirs := uploadAttachment(t, other, "other.txt", []byte("other contents"))
	wrongWS := uploadAttachment(t, foreign, "foreign.txt", []byte("other workspace"))
	send := func(file string) (*http.Response, string) {
		t.Helper()
		return collaborationRequest(t, f.projectFixture, "POST", chat+"/messages", fmt.Sprintf(`{"body":"file","attachment_ids":[%q]}`, file))
	}
	for _, id := range []string{wrongWS, theirs, uuid.NewString()} {
		resp, body := send(id)
		assertStatusError(t, resp, body, 400, "validation", "attachment_ids")
	}
	resp, body := collaborationRequest(t, f.projectFixture, "POST", chat+"/messages", `{"body":"  ","attachment_ids":[]}`)
	assertStatusError(t, resp, body, 400, "validation", "body")
	for _, input := range []string{`null`, `[1]`, `["invalid"]`} {
		resp, body := collaborationRequest(t, f.projectFixture, "POST", chat+"/messages", `{"body":"file","attachment_ids":`+input+`}`)
		assertStatusError(t, resp, body, 400, "validation", "attachment_ids")
	}

	msg := sendChatAttachment(t, f.projectFixture, chat, own, "  ")
	posted := nestedFields(t, msg["message"])
	issueField(t, posted, "body", `""`)
	checkAttachmentIDs(t, posted["attachments"], own)
	detail := collaborationFields(t, f.projectFixture, "GET", chat, "", 200)
	checkAttachmentIDs(t, attachmentRows(t, detail["messages"])[0]["attachments"], own)
	resp, body = send(own)
	assertStatusError(t, resp, body, 400, "validation", "attachment_ids")

	for _, action := range []string{"", "edit", "delete"} {
		run := fieldID(t, nestedFields(t, msg["run"])["id"])
		payload := ""
		if action != "" {
			payload = fmt.Sprintf(`{"queued_action":%q}`, action)
		}
		stopped := collaborationFields(t, f.projectFixture, "POST", chat+"/runs/"+run+"/stop", payload, 200)
		if action == "delete" {
			issueField(t, stopped, "restored_draft", "null")
			drainAttachments(t, f.projectFixture)
			checkAttachmentFile(t, f.projectFixture, own, false)
			break
		}
		checkAttachmentIDs(t, stopped["restored_attachments"], own)
		detail = collaborationFields(t, f.projectFixture, "GET", chat, "", 200)
		checkAttachmentIDs(t, detail["draft_attachments"], own)
		resp, body := collaborationRequest(t, f.projectFixture, "POST", chat+"/draft-recovery/ack", fmt.Sprintf(`{"run_id":%q}`, run))
		if resp.StatusCode != 204 {
			t.Fatalf("ack draft = %d %s", resp.StatusCode, body)
		}
		detail = collaborationFields(t, f.projectFixture, "GET", chat, "", 200)
		checkAttachmentIDs(t, detail["draft_attachments"], own)
		msg = sendChatAttachment(t, f.projectFixture, chat, own, "send again")
	}
	cleanup := uploadAttachment(t, f.projectFixture, "cleanup.txt", []byte("cleanup"))
	sendChatAttachment(t, f.projectFixture, chat, cleanup, "")
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", chat, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete chat = %d %s", resp.StatusCode, body)
	}
	checkAttachmentFile(t, f.projectFixture, cleanup, true)
	drainAttachments(t, f.projectFixture)
	checkAttachmentFile(t, f.projectFixture, cleanup, false)
}

func TestChatAttachmentDownloadAndCarry(t *testing.T) {
	f := newRunAuthFixture(t) // Keep an unrelated issue run active in the same workspace.
	admin, _ := f.member(t, f.ws, "private-files-admin@example.test", "admin")
	member, _ := f.member(t, f.ws, "private-files-member@example.test", "member")
	var agent string
	agents := collaborationFields(t, f.projectFixture, "GET", "/api/agents", "", 200)
	for _, row := range attachmentRows(t, agents["agents"]) {
		if string(row["is_chief_of_staff"]) == "true" {
			agent = fieldID(t, row["id"])
		}
	}
	if agent == "" {
		t.Fatal("chief of staff missing")
	}
	private := attachmentChat(t, f.projectFixture, agent, "private")
	shared := attachmentChat(t, f.projectFixture, agent, "workspace")
	original := uploadAttachment(t, f.projectFixture, "résumé.txt", []byte("file contents"))
	sharedFile := uploadAttachment(t, f.projectFixture, "shared.txt", []byte("shared contents"))
	sent := sendChatAttachment(t, f.projectFixture, private, original, "Create a task with this file")
	msg := fieldID(t, nestedFields(t, sent["message"])["id"])
	claim, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: f.bundle.Run.RuntimeID, Generation: f.bundle.Run.Generation})
	resp, body := f.bearer(t, f.pat, "POST", "/api/daemon/runs/claim", string(claim), f.ws.String())
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" || bundle.Chat == nil || bundle.Chat.TriggerMessageID.String() != msg {
		t.Fatalf("claim chat run = %d", resp.StatusCode)
	}
	if !strings.Contains(body, `"trigger_attachments":[{"id":"`+original+`","filename":"résumé.txt"`) {
		t.Fatal("claim omitted trigger attachment metadata")
	}
	sendChatAttachment(t, f.projectFixture, shared, sharedFile, "")

	assertDownload := func(reader projectFixture, id, want string) {
		t.Helper()
		resp, body := download(t, reader, id, "")
		if want == "" {
			assertStatusError(t, resp, body, 404, "not_found", "")
		} else if resp.StatusCode != 200 || body != want {
			t.Fatalf("download = %d %q, want %q", resp.StatusCode, body, want)
		}
		resp, body = download(t, reader, id+"/preview", "")
		var preview struct{ Content string }
		if want == "" {
			assertStatusError(t, resp, body, 404, "not_found", "")
		} else if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &preview) != nil || preview.Content != want {
			t.Fatalf("preview = %d %q, want content %q", resp.StatusCode, body, want)
		}
	}
	assertDownload(f.projectFixture, original, "file contents")
	assertDownload(member, original, "")
	assertDownload(admin, original, "")
	assertDownload(member, sharedFile, "shared contents")
	for _, tc := range []struct{ token, id string }{
		{f.bundle.RunToken, original}, {bundle.RunToken, sharedFile},
	} {
		for _, path := range []string{"/api/attachments/" + tc.id, "/api/attachments/" + tc.id + "/preview"} {
			resp, body := f.bearer(t, tc.token, "GET", path, "")
			assertStatusError(t, resp, body, 404, "not_found", "")
		}
	}

	t.Setenv("BATON_RUN_TOKEN", bundle.RunToken)
	t.Setenv("BATON_WORKSPACE_ID", f.ws.String())
	t.Setenv("BATON_API_URL", f.server.URL)
	t.Setenv("BATON_RUN_SCOPE", "chat")
	t.Setenv("BATON_IS_CHIEF", "1")
	t.Setenv("BATON_RUN_ENV_FILE", "")
	dir := t.TempDir()
	t.Setenv("BATON_ATTACHMENT_DIR", dir)
	run := func(input string, args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		cmd := cli.NewRootCmd(cli.Deps{Out: &out, Err: &out})
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader(input))
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	out, err := run("", "attachment", "download", original)
	if err != nil || out != "file contents" {
		t.Fatalf("run CLI download = %q, %v", out, err)
	}
	out, err = run("", "attachment", "download", original, "--output", "fetched.txt")
	payload, readErr := os.ReadFile(filepath.Join(dir, "fetched.txt"))
	if err != nil || readErr != nil || string(payload) != "file contents" {
		t.Fatalf("run CLI download to file = %q, %v; file %q, %v", out, err, payload, readErr)
	}
	if _, err = run("", "attachment", "download", original, "--output", "fetched.txt"); err == nil {
		t.Fatal("download overwrote a file")
	}
	if _, err = run("", "attachment", "download", original, "--output", "../outside.txt"); err == nil {
		t.Fatal("download accepted a path outside its scratch directory")
	}
	t.Setenv("BATON_IS_CHIEF", "")
	out, err = run(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"baton_download_attachment","arguments":{"attachment_id":%q,"output":"mcp.txt"}}}`+"\n", original), "mcp", "serve")
	payload, readErr = os.ReadFile(filepath.Join(dir, "mcp.txt"))
	if err != nil || readErr != nil || string(payload) != "file contents" || !strings.Contains(out, "mcp.txt") {
		t.Fatalf("run MCP download = %q, %v; file %q, %v", out, err, payload, readErr)
	}
	t.Setenv("BATON_IS_CHIEF", "1")

	out, err = run("", "issue", "create", "--title", "From chief", "--attachment", original, "--output", "json")
	var created map[string]json.RawMessage
	if err != nil || json.Unmarshal([]byte(out), &created) != nil {
		t.Fatalf("run CLI create with attachment = %s, %v", out, err)
	}
	published := collaborationFields(t, f.projectFixture, "POST", private+"/messages/"+msg+"/issue", `{"title":"From chat"}`, 200)
	copyID := func(issue map[string]json.RawMessage) string {
		t.Helper()
		rows := attachmentRows(t, issue["attachments"])
		if len(rows) != 1 {
			t.Fatalf("expected one issue attachment, got %s", issue["attachments"])
		}
		id := fieldID(t, rows[0]["id"])
		if id == original {
			t.Fatal("issue attachment used the private chat's download ID")
		}
		return id
	}
	publishedAttachment, createdAttachment := copyID(published), copyID(created)
	assertDownload(member, publishedAttachment, "file contents")
	assertDownload(member, createdAttachment, "file contents")
	assertDownload(member, original, "")
	deleteIssue := func(issue map[string]json.RawMessage) {
		t.Helper()
		resp, body := f.request(t, "DELETE", "/"+fieldID(t, issue["id"]), "")
		if resp.StatusCode != 204 {
			t.Fatalf("delete issue = %d %s", resp.StatusCode, body)
		}
		drainAttachments(t, f.projectFixture)
	}
	deleteIssue(created)
	assertDownload(f.projectFixture, original, "file contents")
	assertDownload(member, publishedAttachment, "file contents")
	assertDownload(f.projectFixture, createdAttachment, "")
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", private, "")
	if resp.StatusCode != 204 {
		t.Fatalf("delete private chat = %d %s", resp.StatusCode, body)
	}
	drainAttachments(t, f.projectFixture)
	assertDownload(f.projectFixture, original, "")
	assertDownload(member, publishedAttachment, "file contents")
	deleteIssue(published)
	checkAttachmentFile(t, f.projectFixture, original, false)
}
