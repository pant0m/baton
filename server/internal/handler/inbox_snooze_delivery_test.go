package handler_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (f projectFixture) postComment(t *testing.T, issueID, input string) string {
	t.Helper()
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues/"+issueID+"/comments", input)
	return fieldID(t, commentFromEnvelope(t, projectFields(t, resp, body, http.StatusCreated))["id"])
}

// issueInboxRows lists a member's rows for one issue in a tab.
func (f projectFixture) issueInboxRows(t *testing.T, tab, issueID string) []inboxRowFields {
	t.Helper()
	rows, _ := f.inboxRows(t, "?tab="+tab)
	var out []inboxRowFields
	for _, row := range rows {
		if row.IssueID != nil && row.IssueID.String() == issueID {
			out = append(out, row)
		}
	}
	return out
}

func TestADirectReplyToAMembersCommentReachesTheirInbox(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, memberID := f.member(t, f.ws, "inbox-reply-member@example.test", "member")
	issueID := f.createInboxIssue(t, "Assigned to the member")
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+issueID,
		fmt.Sprintf(`{"assignee":{"type":"member","id":%q}}`, memberID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign = %d %s", resp.StatusCode, body)
	}
	assigned := member.issueInboxRows(t, "inbox", issueID)
	if len(assigned) != 1 {
		t.Fatalf("member rows after assignment = %+v", assigned)
	}
	member.inboxAction(t, assigned[0].ID, "archive", "")

	asked := member.postComment(t, issueID, `{"body":"Which release does this target?"}`)
	f.server.Clock.Advance(time.Second)
	f.postComment(t, issueID, `{"body":"A comment on the issue that answers nobody"}`)
	if rows := member.issueInboxRows(t, "inbox", issueID); len(rows) != 0 {
		t.Fatalf("a comment that neither mentions nor replies to the member reached them: %+v", rows)
	}

	f.server.Clock.Advance(time.Second)
	reply := f.postComment(t, issueID, fmt.Sprintf(`{"body":"The next one","reply_to_id":%q}`, asked))
	rows := member.issueInboxRows(t, "inbox", issueID)
	if len(rows) != 1 || !rows[0].Unread {
		t.Fatalf("member rows after the reply = %+v", rows)
	}
	var details struct {
		CommentID uuid.UUID `json:"comment_id"`
		Mentioned bool      `json:"mentioned"`
	}
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT details FROM inbox_items WHERE id = $1`, rows[0].ID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if details.CommentID.String() != reply || details.Mentioned {
		t.Fatalf("reply notification details = %+v, want the reply without a mention", details)
	}
}

func TestNotificationsThatDoNotNeedTheMemberNowWaitWithASnoozedIssue(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "inbox-wait-member@example.test", "member")
	projPath, _ := f.createProject(t, `{"name":"Waiting room"}`)
	if resp, body := member.request(t, http.MethodPut, projPath+"/subscription", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("subscribe = %d %s", resp.StatusCode, body)
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Snoozed work","status_key":"todo","project_id":%q}`, strings.TrimPrefix(projPath, "/")))
	issueID := fieldID(t, projectFields(t, resp, body, http.StatusCreated)["id"])
	asked := member.postComment(t, issueID, `{"body":"I will look at this later"}`)
	rows := member.issueInboxRows(t, "inbox", issueID)
	if len(rows) != 1 {
		t.Fatalf("member rows before the snooze = %+v", rows)
	}
	until := f.server.Clock.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	member.inboxAction(t, rows[0].ID, "snooze", `{"until":"`+until+`"}`)

	f.server.Clock.Advance(time.Second)
	f.postComment(t, issueID, fmt.Sprintf(`{"body":"Noted","reply_to_id":%q}`, asked))
	f.server.Clock.Advance(time.Second)
	if resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+issueID,
		`{"status_key":"in_progress"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("status update = %d %s", resp.StatusCode, body)
	}
	if rows := member.issueInboxRows(t, "inbox", issueID); len(rows) != 0 {
		t.Fatalf("a notification on the snoozed issue reached the inbox: %+v", rows)
	}
	snoozed := member.issueInboxRows(t, "snoozed", issueID)
	if len(snoozed) != 1 || snoozed[0].ItemsCount != 3 {
		t.Fatalf("snoozed rows = %+v, want the reply and the project notice waiting with the issue", snoozed)
	}

	f.server.Clock.Advance(2 * time.Hour)
	back := member.issueInboxRows(t, "inbox", issueID)
	if len(back) != 1 || back[0].SnoozeArrivals != 2 || !back[0].Unread {
		t.Fatalf("returned rows = %+v, want two notifications that came in meanwhile", back)
	}
	var returned bool
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT returned_at IS NOT NULL FROM inbox_items WHERE id = $1`, back[0].ID).Scan(&returned); err != nil || !returned {
		t.Fatalf("returned_at set = %v %v", returned, err)
	}
}
