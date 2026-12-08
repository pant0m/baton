package handler_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type inboxRowFields struct {
	ID             uuid.UUID  `json:"id"`
	IssueID        *uuid.UUID `json:"issue_id"`
	Title          string     `json:"title"`
	ReadAt         *time.Time `json:"read_at"`
	ItemsCount     int        `json:"items_count"`
	Unread         bool       `json:"unread"`
	SnoozeArrivals int        `json:"snooze_arrivals"`
	IssueStatusKey string     `json:"issue_status_key"`
	IssueTitle     string     `json:"issue_title"`
	AssignedToMe   bool       `json:"assigned_to_me"`
}

type inboxSeed struct {
	f  projectFixture
	ws uuid.UUID
}

func (s inboxSeed) add(t *testing.T, user uuid.UUID, issue string, title string, age time.Duration, read bool, snoozedUntil *time.Time) uuid.UUID {
	t.Helper()
	var issueID *string
	if issue != "" {
		issueID = &issue
	}
	created := s.f.server.Clock.Now().Add(-age)
	var id uuid.UUID
	if err := s.f.server.Pool.QueryRow(t.Context(), `
		INSERT INTO inbox_items (workspace_id, user_id, issue_id, kind, title, body, actor_type, created_at, read_at, snoozed_until, returned_at)
		VALUES ($1, $2, $3, 'comment_mention', $4, '', 'system', $5, CASE WHEN $6 THEN $5::timestamptz END, $7, $7)
		RETURNING id`, s.ws, user, issueID, title, created, read, snoozedUntil).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f projectFixture) createInboxIssue(t *testing.T, title string) string {
	t.Helper()
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/issues", `{"title":"`+title+`","status_key":"todo"}`)
	return strings.Trim(string(projectFields(t, resp, body, http.StatusCreated)["id"]), `"`)
}

func (f projectFixture) inboxRows(t *testing.T, query string) ([]inboxRowFields, int) {
	t.Helper()
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/inbox"+query, "")
	var list struct {
		Items       []inboxRowFields `json:"items"`
		UnreadCount int              `json:"unread_count"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil {
		t.Fatalf("list inbox %s = %d %s", query, resp.StatusCode, body)
	}
	return list.Items, list.UnreadCount
}

func (f projectFixture) inboxAction(t *testing.T, id uuid.UUID, action, payload string) map[string]json.RawMessage {
	t.Helper()
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/inbox/"+id.String()+"/"+action, payload)
	return projectFields(t, resp, body, http.StatusOK)
}

func inboxState(t *testing.T, f projectFixture, id uuid.UUID) (read, archived, snoozed bool) {
	t.Helper()
	if err := f.server.Pool.QueryRow(t.Context(), `
		SELECT read_at IS NOT NULL, archived_at IS NOT NULL, COALESCE(snoozed_until > $2, false)
		FROM inbox_items WHERE id = $1`, id, f.server.Clock.Now()).Scan(&read, &archived, &snoozed); err != nil {
		t.Fatal(err)
	}
	return
}

func TestInboxListsOneRowPerIssue(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	_, member := f.member(t, f.ws, "inbox-rows@example.test", "member")
	busy, quiet := f.createInboxIssue(t, "Busy"), f.createInboxIssue(t, "Quiet")
	seed := inboxSeed{f, f.ws}
	later := f.server.Clock.Now().Add(time.Hour)

	seed.add(t, owner, busy, "first", 5*time.Minute, true, nil)
	seed.add(t, owner, busy, "second", 4*time.Minute, false, nil)
	busyLatest := seed.add(t, owner, busy, "third", time.Minute, true, nil)
	quietOnly := seed.add(t, owner, quiet, "quiet", 3*time.Minute, true, nil)
	loose := seed.add(t, owner, "", "loose", 2*time.Minute, false, nil)
	otherLoose := seed.add(t, owner, "", "other loose", 6*time.Minute, false, nil)
	seed.add(t, owner, quiet, "snoozed", 10*time.Minute, false, &later)
	seed.add(t, member, busy, "someone else's", 0, false, nil)

	rows, unread := f.inboxRows(t, "")
	if len(rows) != 4 || rows[0].ID != busyLatest || rows[1].ID != loose || rows[2].ID != quietOnly || rows[3].ID != otherLoose {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].ItemsCount != 3 || !rows[0].Unread || rows[0].ReadAt != nil || rows[0].IssueStatusKey != "todo" || rows[0].IssueTitle != "Busy" {
		t.Fatalf("busy row = %+v, want three notifications, unread and the issue status", rows[0])
	}
	if rows[2].ItemsCount != 1 || rows[2].Unread || rows[2].ReadAt == nil {
		t.Fatalf("quiet row = %+v, want one read notification", rows[2])
	}
	if unread != 3 {
		t.Fatalf("unread rows = %d, want 3", unread)
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/inbox/count", "")
	if got := string(projectFields(t, resp, body, http.StatusOK)["unread_count"]); got != "3" {
		t.Fatalf("count = %s, want unread rows", got)
	}

	page, _ := f.inboxRows(t, "?limit=1")
	if len(page) != 1 || page[0].ID != busyLatest || page[0].ItemsCount != 3 {
		t.Fatalf("first page = %+v, want the whole busy issue in one row", page)
	}
	snoozed, _ := f.inboxRows(t, "?tab=snoozed")
	if len(snoozed) != 1 || snoozed[0].Title != "snoozed" || snoozed[0].ItemsCount != 1 {
		t.Fatalf("snoozed rows = %+v", snoozed)
	}
}

func TestInboxActionsCoverTheMembersNotificationsOnTheIssue(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	_, member := f.member(t, f.ws, "inbox-actions@example.test", "member")
	issue, other := f.createInboxIssue(t, "Grouped"), f.createInboxIssue(t, "Other")
	seed := inboxSeed{f, f.ws}
	later := f.server.Clock.Now().Add(time.Hour)
	older := seed.add(t, owner, issue, "older", 3*time.Minute, false, nil)
	newer := seed.add(t, owner, issue, "newer", time.Minute, false, nil)
	waiting := seed.add(t, owner, issue, "waiting", 5*time.Minute, false, &later)
	others := seed.add(t, member, issue, "member's", time.Minute, false, nil)
	elsewhere := seed.add(t, owner, other, "elsewhere", time.Minute, false, nil)

	got := f.inboxAction(t, older, "read", "")
	if string(got["changed"]) != "2" {
		t.Fatalf("read changed = %s, want 2", got["changed"])
	}
	for id, want := range map[uuid.UUID]bool{older: true, newer: true, waiting: false, others: false, elsewhere: false} {
		if read, _, _ := inboxState(t, f, id); read != want {
			t.Fatalf("after read, %s read = %v, want %v", id, read, want)
		}
	}

	got = f.inboxAction(t, older, "unread", "")
	if string(got["changed"]) != "1" {
		t.Fatalf("unread changed = %s, want only the latest", got["changed"])
	}
	if read, _, _ := inboxState(t, f, newer); read {
		t.Fatal("mark unread left the latest notification read")
	}
	if read, _, _ := inboxState(t, f, older); !read {
		t.Fatal("mark unread changed an older notification")
	}

	f.inboxAction(t, newer, "snooze", `{"until":"`+later.Add(time.Hour).Format(time.RFC3339)+`"}`)
	for id, want := range map[uuid.UUID]bool{older: true, newer: true, elsewhere: false, others: false} {
		if _, _, snoozed := inboxState(t, f, id); snoozed != want {
			t.Fatalf("after snooze, %s snoozed = %v, want %v", id, snoozed, want)
		}
	}
	got = f.inboxAction(t, older, "unsnooze", "")
	if string(got["changed"]) != "3" {
		t.Fatalf("unsnooze changed = %s, want the three snoozed notifications", got["changed"])
	}
	got = f.inboxAction(t, waiting, "archive", "")
	if string(got["changed"]) != "3" {
		t.Fatalf("archive changed = %s, want 3", got["changed"])
	}
	if _, archived, _ := inboxState(t, f, others); archived {
		t.Fatal("archive reached another member's notification")
	}
	if _, archived, _ := inboxState(t, f, elsewhere); archived {
		t.Fatal("archive reached another issue")
	}
	rows, _ := f.inboxRows(t, "?tab=archived")
	if len(rows) != 1 || rows[0].ItemsCount != 3 {
		t.Fatalf("archived rows = %+v", rows)
	}
	got = f.inboxAction(t, older, "unarchive", "")
	if string(got["changed"]) != "3" {
		t.Fatalf("unarchive changed = %s, want 3", got["changed"])
	}

	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPost, "/api/inbox/archive-all",
		`{"tab":"inbox","ids":["`+newer.String()+`","`+others.String()+`"]}`)
	if fields := projectFields(t, resp, body, http.StatusOK); string(fields["archived"]) != "1" {
		t.Fatalf("archive all = %s, want one row", body)
	}
	for id, want := range map[uuid.UUID]bool{older: true, newer: true, waiting: true, others: false, elsewhere: false} {
		if _, archived, _ := inboxState(t, f, id); archived != want {
			t.Fatalf("after archive all, %s archived = %v, want %v", id, archived, want)
		}
	}
}

func TestInboxHidesIssuesTheMemberCannotSee(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	guestFixture, guest := f.member(t, f.ws, "inbox-guest@example.test", "guest")
	issue := f.createInboxIssue(t, "Private plan")
	seed := inboxSeed{f, f.ws}
	hidden := seed.add(t, guest, issue, "Private plan", time.Minute, false, nil)
	seed.add(t, guest, "", "Workspace note", 2*time.Minute, false, nil)

	rows, unread := guestFixture.inboxRows(t, "")
	if len(rows) != 1 || rows[0].Title != "Workspace note" || unread != 1 {
		t.Fatalf("guest rows = %+v unread %d", rows, unread)
	}
	resp, body := workspaceResourceRequest(t, guestFixture.client, f.server, f.ws, guestFixture.csrf, http.MethodPost, "/api/inbox/"+hidden.String()+"/read", "")
	if resp.StatusCode != http.StatusNotFound || strings.Contains(body, "Private plan") {
		t.Fatalf("reading a hidden notification = %d %s", resp.StatusCode, body)
	}
}

func TestAutoArchiveFollowsTheMembersSetting(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	seed := inboxSeed{f, f.ws}
	setLevel := func(level string) (*http.Response, string) {
		return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/me/notification-preferences", `{"auto_archive":"`+level+`"}`)
	}
	resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodGet, "/api/me/notification-preferences", "")
	if !strings.Contains(body, `"auto_archive":"done_or_trigger"`) {
		t.Fatalf("default preferences = %d %s", resp.StatusCode, body)
	}
	resp, body = setLevel("sometimes")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "auto_archive")

	resp, body = setLevel("never")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set never = %d %s", resp.StatusCode, body)
	}
	kept := f.createInboxIssue(t, "Kept")
	keptMention := seed.add(t, owner, kept, "mention", time.Minute, false, nil)
	var failed uuid.UUID
	if err := f.server.Pool.QueryRow(t.Context(), `
		INSERT INTO inbox_items (workspace_id, user_id, issue_id, kind, title, body, actor_type, created_at)
		VALUES ($1, $2, $3, 'run_failed', 'Failed', '', 'system', $4) RETURNING id`, f.ws, owner, kept, f.server.Clock.Now()).Scan(&failed); err != nil {
		t.Fatal(err)
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+kept, `{"status_key":"in_review"}`)
	projectFields(t, resp, body, http.StatusOK)
	if _, archived, _ := inboxState(t, f, failed); !archived {
		t.Fatal("moving the issue to review left the failed-run notice open")
	}
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+kept, `{"status_key":"done"}`)
	projectFields(t, resp, body, http.StatusOK)
	if _, archived, _ := inboxState(t, f, keptMention); archived {
		t.Fatal("a member who chose never had a notification archived")
	}

	resp, body = setLevel("done")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"auto_archive":"done"`) {
		t.Fatalf("set done = %d %s", resp.StatusCode, body)
	}
	finished := f.createInboxIssue(t, "Finished")
	finishedMention := seed.add(t, owner, finished, "mention", time.Minute, false, nil)
	resp, body = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, http.MethodPatch, "/api/issues/"+finished, `{"status_key":"done"}`)
	projectFields(t, resp, body, http.StatusOK)
	if _, archived, _ := inboxState(t, f, finishedMention); !archived {
		t.Fatal("finishing the issue left the member's notification open")
	}
}

func TestAPageOfInboxRowsCountsIssuesNotNotifications(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	owner := f.userID(t)
	busy, quiet, third := f.createInboxIssue(t, "Busy"), f.createInboxIssue(t, "Quiet"), f.createInboxIssue(t, "Third")
	seed := inboxSeed{f, f.ws}
	// The busy issue has more notifications than a page holds, all newer than the other issues.
	for i := range 5 {
		seed.add(t, owner, busy, "busy", time.Duration(i)*time.Second, false, nil)
	}
	seed.add(t, owner, quiet, "quiet", time.Minute, false, nil)
	seed.add(t, owner, third, "third", 2*time.Minute, false, nil)

	for limit, want := range map[int][]string{2: {busy, quiet}, 3: {busy, quiet, third}} {
		rows, _ := f.inboxRows(t, "?limit="+strconv.Itoa(limit))
		var issues []string
		for _, row := range rows {
			issues = append(issues, row.IssueID.String())
		}
		if !slices.Equal(issues, want) || rows[0].ItemsCount != 5 {
			t.Fatalf("limit %d rows = %+v, want one row per issue %v with all five busy notifications", limit, rows, want)
		}
	}
}
