package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func seedInboxItem(t *testing.T, f projectFixture, ws, userID uuid.UUID, snoozedUntil *time.Time, archived bool) uuid.UUID {
	t.Helper()
	now := f.server.Clock.Now()
	var id uuid.UUID
	err := f.server.Pool.QueryRow(t.Context(), `
		INSERT INTO inbox_items (workspace_id, user_id, kind, title, body, actor_type, created_at, snoozed_until, archived_at)
		VALUES ($1, $2, 'comment_mention', 'Note', '', 'system', $3, $4, CASE WHEN $5 THEN $3::timestamptz END)
		RETURNING id`, ws, userID, now, snoozedUntil, archived).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestInboxSnoozeAcceptsAPickedTimeWithinAYear(t *testing.T) {
	f := newProjectFixture(t)
	item := seedInboxItem(t, f, f.ws, f.userID(t), nil, false)
	now := f.server.Clock.Now()
	snooze := func(until time.Time) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost,
			"/api/inbox/"+item.String()+"/snooze", `{"until":"`+until.Format(time.RFC3339)+`"}`)
	}
	resp, body := snooze(now.Add(-time.Minute))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "until")
	resp, body = snooze(now.Add(366 * 24 * time.Hour))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "until")
	picked := now.Add(200 * 24 * time.Hour).Truncate(time.Second)
	resp, body = snooze(picked)
	fields := projectFields(t, resp, body, http.StatusOK)
	var got time.Time
	if err := json.Unmarshal(fields["snoozed_until"], &got); err != nil || !got.Equal(picked) {
		t.Fatalf("snoozed_until = %s, want %s", fields["snoozed_until"], picked)
	}
}
