package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestV100Phase3HandlerEndpoints(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	peerFixture, peerID := f.member(t, f.ws, "phase3-handler-peer@example.com", "member")
	peer := issueFixture{peerFixture}

	// 1. Issue dates (including empty string clearing) + Gantt saved view.
	path1, issue1 := f.create(t, `{"title":"Phase 3 Primary","start_date":"2026-12-01","due_date":"2026-12-10"}`)
	issueField(t, issue1, "start_date", `"2026-12-01"`)
	issueField(t, issue1, "due_date", `"2026-12-10"`)
	issueField(t, issue1, "unread", "false")
	issueField(t, issue1, "subscribed", "true")

	clearedDates := f.write(t, "PATCH", path1, `{"start_date":"","due_date":""}`, http.StatusOK)
	issueField(t, clearedDates, "start_date", "null")
	issueField(t, clearedDates, "due_date", "null")

	resp, body := collaborationRequest(t, f.projectFixture, "POST", "/api/issue-views", `{"name":"Sprint Gantt","layout":"gantt","filters":{}}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create gantt view = %d %s", resp.StatusCode, body)
	}

	// 2. Subscribe & Read endpoints.
	peerGot := peer.write(t, "GET", path1, "", http.StatusOK)
	issueField(t, peerGot, "unread", "true")
	issueField(t, peerGot, "subscribed", "false")

	subBody := peer.write(t, "POST", path1+"/subscribe", `{"subscribed":true}`, http.StatusOK)
	issueField(t, subBody, "subscribed", "true")

	f.server.Clock.Advance(time.Minute)
	peer.write(t, "POST", path1+"/read", "", http.StatusOK)
	peerAfterRead := peer.write(t, "GET", path1, "", http.StatusOK)
	issueField(t, peerAfterRead, "unread", "false")
	issueField(t, peerAfterRead, "subscribed", "true")

	// 3. Comment Resolve & Emoji Reactions.
	comment := f.createComment(t, path1+"/comments", `{"body":"Please verify timeline"}`)
	commentID := fieldID(t, comment["id"])
	reply := peer.createComment(t, path1+"/comments", fmt.Sprintf(`{"body":"Looks good","reply_to_id":%q}`, commentID))
	replyID := fieldID(t, reply["id"])

	// Reply cannot be resolved.
	resp, body = f.request(t, "PATCH", path1+"/comments/"+replyID+"/resolve", `{"resolved":true}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "id")

	resolved := f.write(t, "PATCH", path1+"/comments/"+commentID+"/resolve", `{"resolved":true}`, http.StatusOK)
	if string(resolved["resolved_at"]) == "null" || string(resolved["resolved_by"]) == "null" {
		t.Fatalf("expected comment resolved fields set, got %v", resolved)
	}

	// Reaction toggle & idempotent delete.
	reactOn := peer.write(t, "POST", path1+"/comments/"+commentID+"/reactions", `{"emoji":"🚀"}`, http.StatusOK)
	var reactions []struct {
		Emoji       string      `json:"emoji"`
		Count       int         `json:"count"`
		UserIDs     []uuid.UUID `json:"user_ids"`
		ReactedByMe bool        `json:"reacted_by_me"`
	}
	if err := json.Unmarshal(reactOn["reactions"], &reactions); err != nil || len(reactions) != 1 || reactions[0].Count != 1 || !reactions[0].ReactedByMe || reactions[0].UserIDs[0] != peerID {
		t.Fatalf("reactions after toggle on = %s, %v", reactOn["reactions"], err)
	}
	f.write(t, "POST", path1+"/comments/"+commentID+"/reactions", `{"emoji":"🚀"}`, http.StatusOK)
	reactAfterDel := peer.write(t, "DELETE", path1+"/comments/"+commentID+"/reactions/"+url.PathEscape("🚀"), "", http.StatusOK)
	if err := json.Unmarshal(reactAfterDel["reactions"], &reactions); err != nil || len(reactions) != 1 || reactions[0].Count != 1 || reactions[0].ReactedByMe {
		t.Fatalf("reactions after peer delete = %s, %v", reactAfterDel["reactions"], err)
	}
	// Malformed comment UUID answers 404 via readResourceIDWith.
	resp, body = f.request(t, "POST", path1+"/comments/not-a-uuid/reactions", `{"emoji":"🚀"}`)
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// 4. Duplicate auto-cancel & Batch actions.
	path2, _ := f.create(t, `{"title":"Duplicate Task"}`)
	var ident1 string
	_ = json.Unmarshal(issue1["identifier"], &ident1)
	dup := f.write(t, "POST", path2+"/duplicate", fmt.Sprintf(`{"duplicate_of":%q}`, ident1), http.StatusOK)
	issueField(t, dup, "status_key", `"cancelled"`)
	issueField(t, dup, "duplicate_of_identifier", jsonString(ident1))

	_, issue3 := f.create(t, `{"title":"Batch Target 1"}`)
	_, issue4 := f.create(t, `{"title":"Batch Target 2"}`)
	id3 := fieldID(t, issue3["id"])
	id4 := fieldID(t, issue4["id"])
	missingID := uuid.NewString()

	batchUpdate := collaborationFields(t, f.projectFixture, "POST", "/api/issues/batch",
		fmt.Sprintf(`{"issue_ids":[%q,%q,%q],"action":"update","priority":"urgent"}`, id3, id4, missingID), http.StatusOK)
	var updatedIDs []string
	var skipped []map[string]any
	_ = json.Unmarshal(batchUpdate["updated_ids"], &updatedIDs)
	_ = json.Unmarshal(batchUpdate["skipped"], &skipped)
	if len(updatedIDs) != 2 || len(skipped) != 1 {
		t.Fatalf("batch update = %v", batchUpdate)
	}

	batchDelete := collaborationFields(t, f.projectFixture, "POST", "/api/issues/batch",
		fmt.Sprintf(`{"issue_ids":[%q,%q],"action":"delete"}`, id3, id4), http.StatusOK)
	var deletedIDs []string
	_ = json.Unmarshal(batchDelete["deleted_ids"], &deletedIDs)
	if len(deletedIDs) != 2 {
		t.Fatalf("batch delete = %v", batchDelete)
	}

	// 5. Wakeups HTTP endpoints (Issue + Chat + PATCH + DELETE).
	agentID := createAgent(t, f.projectFixture, `{"name":"Wakeup Bot"}`)

	createdWakeup := collaborationFields(t, f.projectFixture, "POST", "/api/issues"+path1+"/wakeups",
		fmt.Sprintf(`{"delay_minutes":15,"prompt":"Check staging deploy","agent_id":%q}`, agentID), http.StatusCreated)
	wakeupID := fieldID(t, createdWakeup["id"])
	issueField(t, createdWakeup, "status", `"pending"`)

	listedWakeups := collaborationFields(t, f.projectFixture, "GET", "/api/issues"+path1+"/wakeups", "", http.StatusOK)
	if len(attachmentRows(t, listedWakeups["wakeups"])) != 1 {
		t.Fatalf("listed issue wakeups = %s", listedWakeups["wakeups"])
	}

	cancelledWakeup := collaborationFields(t, f.projectFixture, "PATCH", "/api/wakeups/"+wakeupID,
		`{"status":"cancelled"}`, http.StatusOK)
	issueField(t, cancelledWakeup, "status", `"cancelled"`)

	deletedWakeup := collaborationFields(t, f.projectFixture, "DELETE", "/api/wakeups/"+wakeupID, "", http.StatusOK)
	issueField(t, deletedWakeup, "deleted", "true")

	// Chat wakeup endpoints.
	chatEnv := collaborationFields(t, f.projectFixture, "POST", "/api/chats",
		fmt.Sprintf(`{"agent_id":%q,"title":"Wakeup Chat"}`, agentID), http.StatusCreated)
	var chatObj map[string]json.RawMessage
	_ = json.Unmarshal(chatEnv["chat"], &chatObj)
	chatID := fieldID(t, chatObj["id"])

	chatWakeup := collaborationFields(t, f.projectFixture, "POST", "/api/chats/"+chatID+"/wakeups",
		`{"delay_minutes":20,"prompt":"Follow up with summary"}`, http.StatusCreated)
	issueField(t, chatWakeup, "status", `"pending"`)
	chatWakeupList := collaborationFields(t, f.projectFixture, "GET", "/api/chats/"+chatID+"/wakeups", "", http.StatusOK)
	if len(attachmentRows(t, chatWakeupList["wakeups"])) != 1 {
		t.Fatalf("listed chat wakeups = %s", chatWakeupList["wakeups"])
	}
}
