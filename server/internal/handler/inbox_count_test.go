package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestInboxCountReportsNextVisibleSnooze(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	_, member := f.member(t, f.ws, "inbox-member@example.test", "member")
	now := f.server.Clock.Now()
	seed := func(ws, userID uuid.UUID, kind string, delay time.Duration, read, archived bool) {
		t.Helper()
		_, err := f.server.Pool.Exec(t.Context(), `
			INSERT INTO inbox_items (workspace_id, user_id, kind, title, body, actor_type, created_at,
			    snoozed_until, read_at, archived_at)
			VALUES ($1, $2, $3, 'Reminder', '', 'system', $4, $5,
			    CASE WHEN $6 THEN $4::timestamptz END, CASE WHEN $7 THEN $4::timestamptz END)`,
			ws, userID, kind, now, now.Add(delay), read, archived)
		if err != nil {
			t.Fatal(err)
		}
	}
	seed(f.ws, member, "comment_mention", time.Second, false, false)
	seed(f.otherWorkspace(t), owner, "comment_mention", time.Second, false, false)
	seed(f.ws, owner, "doc_comment", time.Second, false, false)
	seed(f.ws, owner, "comment_mention", time.Second, false, true)
	seed(f.ws, owner, "comment_mention", 5*time.Second, true, false)
	seed(f.ws, owner, "comment_mention", 10*time.Second, false, false)

	check := func(unread string, wake *time.Time) {
		t.Helper()
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/inbox/count", "")
		fields := projectFields(t, resp, body, http.StatusOK)
		var got *time.Time
		if err := json.Unmarshal(fields["next_snooze_wake_at"], &got); err != nil || string(fields["unread_count"]) != unread ||
			(got == nil) != (wake == nil) || got != nil && !got.Equal(*wake) {
			t.Fatalf("inbox count = %s, want unread %s and wake %v", body, unread, wake)
		}
	}
	check("0", new(now.Add(5*time.Second)))
	f.server.Clock.Advance(5 * time.Second)
	check("0", new(now.Add(10*time.Second)))
	f.server.Clock.Advance(5 * time.Second)
	check("1", nil)
}
