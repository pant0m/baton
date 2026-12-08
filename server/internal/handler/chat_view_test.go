package handler_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

func TestChatViewStateHTTP(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	peer, _ := f.member(t, f.ws, "chat-view-peer@example.com", "member")
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f, pat, testDaemonRegistration())
	agent := createAgent(t, f, fmt.Sprintf(`{"name":"Chat view agent","runtime_id":%q}`, rt.ID))
	createChat := func(visibility string) string {
		out := collaborationFields(t, f, "POST", "/api/chats", fmt.Sprintf(`{"agent_id":%q,"visibility":%q}`, agent, visibility), 201)
		return fieldID(t, nestedFields(t, out["chat"])["id"])
	}
	shared := createChat("workspace")
	f.server.Clock.Advance(time.Second)
	private := createChat("private")
	path := "/api/chats/" + shared

	assistant := func(chatID, status string, turnSeq int64) string {
		t.Helper()
		msg, err := db.New(f.server.Pool).InsertChatMessage(t.Context(), db.InsertChatMessageParams{
			WorkspaceID: f.ws, ChatID: uuid.MustParse(chatID), TurnSeq: turnSeq,
			Role: "assistant", AuthorType: "agent", AuthorID: uuid.MustParse(agent),
			Body: "A reply", Status: status, CreatedAt: f.server.Clock.Now().UTC(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return msg.ID.String()
	}
	privateReply := assistant(private, "committed", 1)
	assistant(shared, "failed", 1)
	summary := func(member projectFixture, unread, running string) {
		t.Helper()
		out := collaborationFields(t, member, "GET", "/api/chats/summary", "", 200)
		issueField(t, out, "unread_count", unread)
		issueField(t, out, "running_count", running)
	}
	summary(peer, "0", "0")
	reply := assistant(shared, "committed", 2)
	summary(f, "2", "0")
	summary(peer, "1", "0")

	read := func(member projectFixture, id string) {
		t.Helper()
		resp, body := collaborationRequest(t, member, "POST", path+"/read", fmt.Sprintf(`{"message_id":%q}`, id))
		if resp.StatusCode != 204 {
			t.Fatalf("mark chat read = %d %s", resp.StatusCode, body)
		}
	}
	resp, body := collaborationRequest(t, peer, "POST", path+"/read", fmt.Sprintf(`{"message_id":%q}`, privateReply))
	assertStatusError(t, resp, body, 400, "validation", "message_id")
	peerSocket, ownerSocket := openRealtime(t, peer), openRealtime(t, f)
	read(peer, reply)
	expectPayload(t, peerSocket, f.ws, service.EventChatViewChanged, `{}`)
	summary(peer, "0", "0")
	summary(f, "2", "0")
	next := assistant(shared, "committed", 3)
	read(peer, reply)
	summary(peer, "1", "0")
	read(peer, next)
	read(peer, reply)
	summary(peer, "0", "0")

	resp, body = collaborationRequest(t, peer, "PUT", "/api/chats/"+private+"/pin", `{"pinned":true}`)
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = collaborationRequest(t, f, "PUT", path+"/pin", `{"pinned":null}`)
	assertStatusError(t, resp, body, 400, "validation", "pinned")
	resp, body = collaborationRequest(t, f, "PUT", path+"/pin", `{"pinned":true}`)
	if resp.StatusCode != 204 {
		t.Fatalf("pin chat = %d %s", resp.StatusCode, body)
	}
	expectPayload(t, ownerSocket, f.ws, service.EventChatViewChanged, `{}`)
	peerList := collaborationFields(t, peer, "GET", "/api/chats", "", 200)
	issueField(t, attachmentRows(t, peerList["chats"])[0], "pinned_at", "null")
	page := collaborationFields(t, f, "GET", "/api/chats?limit=1", "", 200)
	issueField(t, attachmentRows(t, page["chats"])[0], "id", jsonString(shared))
	var cursor string
	if err := json.Unmarshal(page["next_cursor"], &cursor); err != nil || cursor == "" {
		t.Fatalf("missing cursor after pinned chat: %s (%v)", page["next_cursor"], err)
	}
	nextPage := collaborationFields(t, f, "GET", "/api/chats?limit=1&cursor="+url.QueryEscape(cursor), "", 200)
	issueField(t, attachmentRows(t, nextPage["chats"])[0], "id", jsonString(private))
	resp, body = collaborationRequest(t, f, "PUT", path+"/pin", `{"pinned":false}`)
	if resp.StatusCode != 204 {
		t.Fatalf("unpin chat = %d %s", resp.StatusCode, body)
	}
	expectPayload(t, ownerSocket, f.ws, service.EventChatViewChanged, `{}`)
	page = collaborationFields(t, f, "GET", "/api/chats?limit=1", "", 200)
	issueField(t, attachmentRows(t, page["chats"])[0], "id", jsonString(private))

	collaborationFields(t, f, "POST", path+"/messages", `{"body":"Run this"}`, 201)
	summary(peer, "0", "0")
	resp, body = daemonRequest(t, f, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	projectFields(t, resp, body, 200)
	summary(peer, "0", "1")
	running := collaborationFields(t, peer, "GET", "/api/chats", "", 200)
	issueField(t, attachmentRows(t, running["chats"])[0], "running", "true")
	expectRealtime(t, ownerSocket, f.ws, service.EventChatChanged, service.EventChatMessageChanged, service.EventRunChanged, service.EventRunChanged)
}
