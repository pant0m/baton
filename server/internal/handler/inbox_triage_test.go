package handler_test

import (
	"encoding/json"
	"net/http"
	"strings"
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

func inboxArchivedAt(t *testing.T, f projectFixture, id uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT archived_at FROM inbox_items WHERE id = $1`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestInboxSnoozeAcceptsAPickedTimeWithinAYear(t *testing.T) {
	t.Parallel()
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

func TestInboxArchiveAllTouchesOnlyTheCallersItemsInTheRequestedTab(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	_, member := f.member(t, f.ws, "inbox-archive-all@example.test", "member")
	later := f.server.Clock.Now().Add(time.Hour)
	active := seedInboxItem(t, f, f.ws, owner, nil, false)
	secondActive := seedInboxItem(t, f, f.ws, owner, nil, false)
	snoozed := seedInboxItem(t, f, f.ws, owner, &later, false)
	notListed := seedInboxItem(t, f, f.ws, owner, nil, false)
	othersItem := seedInboxItem(t, f, f.ws, member, nil, false)
	otherWorkspace := seedInboxItem(t, f, f.otherWorkspace(t), owner, nil, false)

	archiveAll := func(payload string) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/inbox/archive-all", payload)
	}
	resp, body := archiveAll(`{"tab":"archived","ids":[]}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "tab")
	resp, body = archiveAll(`{"tab":"inbox","ids":["not-a-uuid"]}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "ids")
	resp, body = archiveAll(`{"tab":"inbox","ids":[],"everything":true}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", resp.StatusCode, body)
	}

	ids := `["` + active.String() + `","` + secondActive.String() + `","` + snoozed.String() + `","` + othersItem.String() + `","` + otherWorkspace.String() + `"]`
	resp, body = archiveAll(`{"tab":"inbox","ids":` + ids + `}`)
	fields := projectFields(t, resp, body, http.StatusOK)
	if string(fields["archived"]) != "2" {
		t.Fatalf("archive all inbox = %s", body)
	}
	for _, id := range []uuid.UUID{active, secondActive} {
		if inboxArchivedAt(t, f, id) == nil {
			t.Fatalf("listed active item %s was not archived", id)
		}
	}
	for _, id := range []uuid.UUID{snoozed, notListed, othersItem, otherWorkspace} {
		if inboxArchivedAt(t, f, id) != nil {
			t.Fatalf("item %s outside the request was archived", id)
		}
	}

	resp, body = archiveAll(`{"tab":"snoozed","ids":["` + snoozed.String() + `","` + notListed.String() + `"]}`)
	fields = projectFields(t, resp, body, http.StatusOK)
	if string(fields["archived"]) != "1" || inboxArchivedAt(t, f, snoozed) == nil || inboxArchivedAt(t, f, notListed) != nil {
		t.Fatalf("archive all snoozed = %s", body)
	}
}

func TestInboxItemsSayWhetherTheMemberFollowsTheIssue(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues", `{"title":"Followed issue"}`)
	issueID := strings.Trim(string(projectFields(t, resp, body, http.StatusCreated)["id"]), `"`)
	if _, err := f.server.Pool.Exec(t.Context(), `
		INSERT INTO inbox_items (workspace_id, user_id, issue_id, kind, title, body, actor_type, created_at)
		VALUES ($1, $2, $3, 'comment_mention', 'Note', '', 'system', $4)`, f.ws, f.userID(t), issueID, f.server.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	subscribed := func() string {
		t.Helper()
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/inbox", "")
		var list struct {
			Items []map[string]json.RawMessage `json:"items"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil || len(list.Items) != 1 {
			t.Fatalf("list inbox = %d %s", resp.StatusCode, body)
		}
		return string(list.Items[0]["subscribed"])
	}
	if got := subscribed(); got != "true" {
		t.Fatalf("creator's item subscribed = %s, want true", got)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues/"+issueID+"/subscribe", `{"subscribed":false}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unsubscribe = %d %s", resp.StatusCode, body)
	}
	if got := subscribed(); got != "false" {
		t.Fatalf("item subscribed after unsubscribing = %s, want false", got)
	}
}

func TestFinishingAnIssueArchivesTheActingMembersNotifications(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	_, member := f.member(t, f.ws, "inbox-auto-archive@example.test", "member")
	createIssue := func(title string) string {
		t.Helper()
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues", `{"title":"`+title+`","status_key":"todo"}`)
		return strings.Trim(string(projectFields(t, resp, body, http.StatusCreated)["id"]), `"`)
	}
	finished, other := createIssue("Finished"), createIssue("Still open")
	now := f.server.Clock.Now()
	later := now.Add(time.Hour)
	seed := func(user uuid.UUID, issue, kind string, read bool, snoozedUntil *time.Time) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := f.server.Pool.QueryRow(t.Context(), `
			INSERT INTO inbox_items (workspace_id, user_id, issue_id, kind, title, body, actor_type, created_at, read_at, snoozed_until)
			VALUES ($1, $2, $3, $4, 'Note', '', 'system', $5, CASE WHEN $6 THEN $5::timestamptz END, $7)
			RETURNING id`, f.ws, user, issue, kind, now, read, snoozedUntil).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	failedRun := seed(owner, finished, "run_failed", false, nil)
	ownMention := seed(owner, finished, "comment_mention", false, nil)
	ownSnoozed := seed(owner, finished, "issue_assigned", false, &later)
	othersFailedRun := seed(member, finished, "run_failed", false, nil)
	readMention := seed(member, finished, "comment_mention", true, nil)
	unreadMention := seed(member, finished, "comment_mention", false, nil)
	review := seed(owner, finished, "review_requested", false, nil)
	otherIssue := seed(owner, other, "run_failed", true, nil)

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+finished, `{"status_key":"done"}`)
	projectFields(t, resp, body, http.StatusOK)
	for _, id := range []uuid.UUID{failedRun, ownMention, ownSnoozed, othersFailedRun} {
		if inboxArchivedAt(t, f, id) == nil {
			t.Fatalf("notification %s of the member who finished the issue, or about a failed run, stayed open", id)
		}
	}
	for _, id := range []uuid.UUID{readMention, unreadMention, review, otherIssue} {
		if inboxArchivedAt(t, f, id) != nil {
			t.Fatalf("notification %s of another member, a review request or another issue was archived", id)
		}
	}
	var read bool
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT read_at IS NOT NULL FROM inbox_items WHERE id = $1`, failedRun).Scan(&read); err != nil || read {
		t.Fatalf("auto-archive changed the read state: read=%v err=%v", read, err)
	}

	cancelledLater := seed(owner, other, "issue_blocked", false, nil)
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+other, `{"status_key":"in_progress"}`)
	projectFields(t, resp, body, http.StatusOK)
	if inboxArchivedAt(t, f, cancelledLater) != nil {
		t.Fatal("a move to a started status archived notifications")
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+other, `{"status_key":"cancelled"}`)
	projectFields(t, resp, body, http.StatusOK)
	if inboxArchivedAt(t, f, cancelledLater) == nil || inboxArchivedAt(t, f, otherIssue) == nil {
		t.Fatal("cancelling the issue left its notifications open")
	}
}
