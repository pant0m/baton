package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pinFixture struct{ projectFixture }

func (f pinFixture) request(t *testing.T, method, suffix, input string) (*http.Response, string) {
	t.Helper()
	return workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, method, "/api/pins"+suffix, input)
}

func pinInput(kind string, item json.RawMessage) string {
	return fmt.Sprintf(`{"item_type":%q,"item_id":%s}`, kind, item)
}

func (f pinFixture) create(t *testing.T, kind string, item json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	resp, body := f.request(t, "POST", "", pinInput(kind, item))
	return projectFields(t, resp, body, 201)
}

func pinList(t *testing.T, resp *http.Response, body string) []map[string]json.RawMessage {
	t.Helper()
	fields := projectFields(t, resp, body, 200)
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(fields["pins"], &rows); err != nil || rows == nil || len(fields) != 1 {
		t.Fatalf("pin list = %s, %v", body, err)
	}
	return rows
}

func (f pinFixture) list(t *testing.T) []map[string]json.RawMessage {
	t.Helper()
	resp, body := f.request(t, "GET", "", "")
	return pinList(t, resp, body)
}

func assertPinOrder(t *testing.T, rows []map[string]json.RawMessage, ids ...json.RawMessage) {
	t.Helper()
	if len(rows) != len(ids) {
		t.Fatalf("got %d pins, want %d", len(rows), len(ids))
	}
	for i, id := range ids {
		issueField(t, rows[i], "id", string(id))
		issueField(t, rows[i], "position", fmt.Sprint(i))
	}
}

func TestPinAndListInOrder(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	issuePath, issue := f.create(t, `{"title":"Fix it"}`)
	projectPath, project := f.projectFixture.create(t, `{"name":"Release","icon":"🚀"}`)
	f.server.Clock.Advance(time.Second)
	first := pins.create(t, "issue", issue["id"])
	second := pins.create(t, "project", project["id"])
	for i, tc := range []struct {
		pin, target                       map[string]json.RawMessage
		itemType, title, identifier, icon string
	}{
		{first, issue, `"issue"`, `"Fix it"`, string(issue["identifier"]), "null"},
		{second, project, `"project"`, `"Release"`, "null", `"🚀"`},
	} {
		assertWorkflowKeys(t, tc.pin, "id", "item_type", "item_id", "title", "identifier", "icon", "position", "created_at")
		var id uuid.UUID
		if err := json.Unmarshal(tc.pin["id"], &id); err != nil || id == uuid.Nil {
			t.Errorf("invalid pin id %s", tc.pin["id"])
		}
		for field, want := range map[string]string{
			"item_type": tc.itemType, "item_id": string(tc.target["id"]), "title": tc.title,
			"identifier": tc.identifier, "icon": tc.icon, "position": fmt.Sprint(i),
		} {
			issueField(t, tc.pin, field, want)
		}
		var createdAt time.Time
		if err := json.Unmarshal(tc.pin["created_at"], &createdAt); err != nil || !createdAt.Equal(f.server.Clock.Now()) {
			t.Errorf("created_at = %s, want %s", tc.pin["created_at"], f.server.Clock.Now())
		}
	}
	assertPinOrder(t, pins.list(t), first["id"], second["id"])
	f.write(t, "PATCH", issuePath, `{"title":"Fixed","project_id":`+string(project["id"])+`}`, 200)
	resp, body := f.projectFixture.request(t, "PATCH", projectPath, `{"name":"Roadmap"}`)
	projectFields(t, resp, body, 200)
	rows := pins.list(t)
	assertPinOrder(t, rows, first["id"], second["id"])
	issueField(t, rows[0], "title", `"Fixed"`)
	issueField(t, rows[0], "identifier", string(issue["identifier"]))
	issueField(t, rows[1], "title", `"Roadmap"`)
}

func TestPinsArePerUser(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	issuePath, issue := f.create(t, `{"title":"Personal"}`)
	owner := pinFixture{f.projectFixture}
	member, _ := f.member(t, f.ws, "second-pin-user@x.com", "member")
	other := pinFixture{member}
	first := owner.create(t, "issue", issue["id"])
	assertPinOrder(t, other.list(t))
	resp, body := other.request(t, "DELETE", "/issue"+issuePath, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
	resp, body = other.request(t, "PUT", "/order", `{"ids":[]}`)
	assertPinOrder(t, pinList(t, resp, body))
	second := other.create(t, "issue", issue["id"])
	resp, foreign := other.request(t, "PUT", "/order", `{"ids":[`+string(first["id"])+`]}`)
	assertStatusError(t, resp, foreign, 400, "validation", "ids")
	resp, unknown := other.request(t, "PUT", "/order", fmt.Sprintf(`{"ids":[%q]}`, uuid.NewString()))
	assertStatusError(t, resp, unknown, 400, "validation", "ids")
	if foreign != unknown {
		t.Errorf("foreign pin response = %s, want %s", foreign, unknown)
	}
	assertPinOrder(t, owner.list(t), first["id"])
	assertPinOrder(t, other.list(t), second["id"])
	anotherWorkspace := pinFixture{projectFixture{f.server, f.client, f.csrf, f.otherWorkspace(t)}}
	assertPinOrder(t, anotherWorkspace.list(t))
}

func TestDuplicatePinIs409(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, issue := f.create(t, `{"title":"Only once"}`)
	pins := pinFixture{f.projectFixture}
	first := pins.create(t, "issue", issue["id"])
	resp, body := pins.request(t, "POST", "", pinInput("issue", issue["id"]))
	assertStatusError(t, resp, body, 409, "already_pinned", "")
	assertPinOrder(t, pins.list(t), first["id"])
}

func TestPinTargetMustExistInWorkspace(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	other := issueFixture{projectFixture{f.server, f.client, f.csrf, f.otherWorkspace(t)}}
	_, foreignIssue := other.create(t, `{"title":"Foreign issue"}`)
	_, foreignProject := other.projectFixture.create(t, `{"name":"Foreign project"}`)
	for kind, target := range map[string]json.RawMessage{"issue": foreignIssue["id"], "project": foreignProject["id"]} {
		resp, foreign := pins.request(t, "POST", "", pinInput(kind, target))
		assertStatusError(t, resp, foreign, 404, "not_found", "")
		resp, unknown := pins.request(t, "POST", "", pinInput(kind, json.RawMessage(jsonString(uuid.NewString()))))
		assertStatusError(t, resp, unknown, 404, "not_found", "")
		if foreign != unknown {
			t.Errorf("foreign target response = %s, want %s", foreign, unknown)
		}
		pinFixture{other.projectFixture}.create(t, kind, target)
	}
}

func TestReorderNeedsTheCompleteSet(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	_, issue := f.create(t, `{"title":"First"}`)
	_, project := f.projectFixture.create(t, `{"name":"Second"}`)
	first := string(pins.create(t, "issue", issue["id"])["id"])
	second := string(pins.create(t, "project", project["id"])["id"])
	for _, input := range []string{
		`{"ids":[]}`, `{"ids":null}`, `{}`,
		`{"ids":[` + first + `]}`, `{"ids":[` + first + "," + first + `]}`,
		`{"ids":[` + first + "," + jsonString(uuid.NewString()) + `]}`,
		`{"ids":[` + first + "," + second + `,"invalid"]}`,
	} {
		resp, body := pins.request(t, "PUT", "/order", input)
		assertStatusError(t, resp, body, 400, "validation", "ids")
	}
	assertPinOrder(t, pins.list(t), json.RawMessage(first), json.RawMessage(second))
	resp, body := pins.request(t, "PUT", "/order", `{"ids":[`+second+","+first+`]}`)
	assertPinOrder(t, pinList(t, resp, body), json.RawMessage(second), json.RawMessage(first))
	assertPinOrder(t, pins.list(t), json.RawMessage(second), json.RawMessage(first))
}

func seedPins(t *testing.T, f issueFixture, count int) {
	t.Helper()
	pins := pinFixture{f.projectFixture}
	for i := range count {
		_, issue := f.create(t, fmt.Sprintf(`{"title":"Issue %d"}`, i))
		pins.create(t, "issue", issue["id"])
	}
}

func TestPinLimit(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	seedPins(t, f, 50)
	pins := pinFixture{f.projectFixture}
	_, issue := f.create(t, `{"title":"Beyond limit"}`)
	resp, body := pins.request(t, "POST", "", pinInput("issue", issue["id"]))
	assertStatusError(t, resp, body, 409, "pin_limit", "")
	rows := pins.list(t)
	if len(rows) != 50 {
		t.Fatalf("pin count = %d, want 50", len(rows))
	}
	resp, body = pins.request(t, "POST", "", pinInput("issue", rows[0]["item_id"]))
	assertStatusError(t, resp, body, 409, "already_pinned", "")

	ids := make([]json.RawMessage, len(rows))
	for i, row := range rows {
		ids[i] = row["id"]
	}
	slices.Reverse(ids)
	input, err := json.Marshal(map[string][]json.RawMessage{"ids": ids})
	if err != nil {
		t.Fatal(err)
	}
	resp, body = pins.request(t, "PUT", "/order", string(input))
	assertPinOrder(t, pinList(t, resp, body), ids...)

	member, _ := f.member(t, f.ws, "independent-pin-limit@x.com", "member")
	memberPins := pinFixture{member}
	pin := memberPins.create(t, "issue", issue["id"])
	assertPinOrder(t, memberPins.list(t), pin["id"])
	issueField(t, pin, "position", "0")

	other := issueFixture{projectFixture{f.server, f.client, f.csrf, f.otherWorkspace(t)}}
	_, otherIssue := other.create(t, `{"title":"Another workspace"}`)
	otherPins := pinFixture{other.projectFixture}
	pin = otherPins.create(t, "issue", otherIssue["id"])
	assertPinOrder(t, otherPins.list(t), pin["id"])
	issueField(t, pin, "position", "0")
	assertPinOrder(t, pins.list(t), ids...)
}

func TestDeletedTargetDropsPin(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "deleted-pin-target@x.com", "member")
	owner, other := pinFixture{f.projectFixture}, pinFixture{member}
	issuePath, issue := f.create(t, `{"title":"Delete issue"}`)
	projectPath, project := f.projectFixture.create(t, `{"name":"Delete project"}`)
	for _, pins := range []pinFixture{owner, other} {
		pins.create(t, "issue", issue["id"])
		pins.create(t, "project", project["id"])
	}
	for _, target := range []string{"/api/issues" + issuePath, "/api/projects" + projectPath} {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", target, "")
		if resp.StatusCode != 204 {
			t.Fatalf("delete %s = %d %s", target, resp.StatusCode, body)
		}
		var count int
		if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM pins WHERE workspace_id = $1", f.ws).Scan(&count); err != nil {
			t.Fatal(err)
		}
		want := 0
		if target == "/api/issues"+issuePath {
			want = 2
		}
		if count != want {
			t.Fatalf("pin rows after deleting %s = %d, want %d", target, count, want)
		}
	}
	assertPinOrder(t, owner.list(t))
	assertPinOrder(t, other.list(t))
}

func TestUnpin(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	issuePath, issue := f.create(t, `{"title":"Unpin this"}`)
	_, project := f.projectFixture.create(t, `{"name":"Keep this"}`)
	pins.create(t, "issue", issue["id"])
	second := pins.create(t, "project", project["id"])
	result := racePinRequests(t, pins, pinRequest{"DELETE", "/issue" + issuePath, ""})[0]
	if result.resp.StatusCode != 204 || result.body != "" {
		t.Fatalf("unpin = %d %s", result.resp.StatusCode, result.body)
	}

	rows := pins.list(t)
	if len(rows) != 1 {
		t.Fatalf("remaining pins = %v", rows)
	}
	issueField(t, rows[0], "id", string(second["id"]))
	issueField(t, rows[0], "position", "1")
	readded := pins.create(t, "issue", issue["id"])
	issueField(t, readded, "position", "2")
	resp, body := pins.request(t, "DELETE", "/project"+issuePath, "")
	assertStatusError(t, resp, body, 404, "not_found", "")
}

func TestPinInputValidationAndCSRF(t *testing.T) {
	t.Parallel()
	f := pinFixture{newProjectFixture(t)}
	for _, tc := range []struct{ method, path, input, field string }{
		{"POST", "", `{"item_type":"ticket","item_id":"invalid"}`, "item_type"},
		{"POST", "", `{"item_type":"issue","item_id":"invalid"}`, "item_id"},
		{"POST", "", `{"item_type":"issue","item_id":7}`, "item_id"},
		{"POST", "", `{"item_type":7}`, "item_type"},
		{"DELETE", "/ticket/" + uuid.NewString(), "", "item_type"},
		{"DELETE", "/issue/invalid", "", "item_id"},
	} {
		resp, body := f.request(t, tc.method, tc.path, tc.input)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}
	f.csrf = ""
	for _, tc := range []struct{ method, path string }{{"POST", ""}, {"PUT", "/order"}, {"DELETE", "/issue/" + uuid.NewString()}} {
		resp, body := f.request(t, tc.method, tc.path, "")
		assertStatusError(t, resp, body, 403, "csrf", "")
	}
}

func TestListPinsHidesDanglingRowsWithoutWriting(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	itemID, pinID := uuid.New(), uuid.New()
	if _, err := f.server.Pool.Exec(t.Context(), `INSERT INTO pins (id, workspace_id, user_id, item_type, item_id, position, created_at)
		SELECT $2, workspace_id, user_id, 'issue', $3, 100, $4 FROM members WHERE workspace_id=$1 AND role='owner'`,
		f.ws, pinID, itemID, f.server.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	assertPinOrder(t, pins.list(t))
	assertStoredPinCount(t, pins, 1)
	resp, body := pins.request(t, "PUT", "/order", `{"ids":[]}`)
	assertPinOrder(t, pinList(t, resp, body))
	resp, body = pins.request(t, "PUT", "/order", fmt.Sprintf(`{"ids":[%q]}`, pinID.String()))
	assertStatusError(t, resp, body, 400, "validation", "ids")

	seedPins(t, f, 49)
	rows := pins.list(t)
	if len(rows) != 49 {
		t.Fatalf("visible pin count = %d, want 49", len(rows))
	}
	issueField(t, rows[0], "position", "101")
	_, fiftieth := f.create(t, `{"title":"Last visible slot"}`)
	pins.create(t, "issue", fiftieth["id"])
	assertStoredPinCount(t, pins, 51)
	resp, body = pins.request(t, "DELETE", "/issue/"+itemID.String(), "")
	if resp.StatusCode != 204 || body != "" {
		t.Fatalf("unpin dangling row = %d %s", resp.StatusCode, body)
	}
}

type pinRequest struct{ method, path, input string }
type pinResult struct {
	resp *http.Response
	body string
	err  error
}

func startPinRequest(t *testing.T, f pinFixture, req pinRequest) <-chan pinResult {
	// Keep the request alive until the test can inspect locks on timeout.
	ctx := t.Context()
	result := make(chan pinResult, 1)
	go func() {
		request, err := http.NewRequestWithContext(ctx, req.method, f.server.URL+req.path, strings.NewReader(req.input))
		if err != nil {
			result <- pinResult{err: err}
			return
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Workspace-ID", f.ws.String())
		request.Header.Set("X-CSRF-Token", f.csrf)
		resp, err := f.client.Do(request)
		if err != nil {
			result <- pinResult{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		result <- pinResult{resp, string(body), err}
	}()
	return result
}

func finishPinRequest(t *testing.T, ctx context.Context, result <-chan pinResult) pinResult {
	t.Helper()
	select {
	case out := <-result:
		if out.err != nil {
			t.Fatal(out.err)
		}
		return out
	case <-ctx.Done():
		t.Fatalf("pin request did not finish: %v", ctx.Err())
		return pinResult{}
	}
}

func waitForPinQuery(t *testing.T, ctx context.Context, f pinFixture, name string, count int, pending ...<-chan pinResult) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		err := f.server.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE $1`, "-- name: "+name+" %").Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting == count {
			return
		}
		for _, result := range pending {
			select {
			case out := <-result:
				if out.err != nil {
					t.Fatal(out.err)
				}
				t.Fatalf("%s did not block: request returned %d %s", name, out.resp.StatusCode, out.body)
			default:
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("%s did not acquire the expected lock wait: %v", name, ctx.Err())
		}
	}
}

func concurrencyTestContext(t *testing.T, pool *pgxpool.Pool) (context.Context, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	return ctx, func() {
		defer cancel()
		if ctx.Err() != context.DeadlineExceeded {
			return
		}
		activity, err := testDatabaseActivity(pool)
		if err != nil {
			t.Errorf("concurrency test timed out: pg_stat_activity unavailable: %v", err)
			return
		}
		t.Errorf("concurrency test timed out: pg_stat_activity for test database:\n%s", strings.Join(activity, "\n"))
	}
}

func testDatabaseActivity(pool *pgxpool.Pool) ([]string, error) {
	// A fresh connection keeps diagnostics available even if the test pool is busy.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `SELECT format('pid=%s state=%s wait_event=%s query=%s', pid, state, wait_event, query)
		FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid() ORDER BY pid`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func racePinRequests(t *testing.T, f pinFixture, requests ...pinRequest) []pinResult {
	t.Helper()
	ctx, finish := concurrencyTestContext(t, f.server.Pool)
	defer finish()
	lock := pinRaceGate(t, ctx, f, "SELECT user_id FROM members WHERE workspace_id=$1 AND role='owner' FOR UPDATE", f.ws)
	results := make([]<-chan pinResult, len(requests))
	for i, req := range requests {
		req.path = "/api/pins" + req.path
		results[i] = startPinRequest(t, f, req)
	}
	waitForPinQuery(t, ctx, f, "LockPinMember", len(requests), results...)
	releasePinRaceGate(t, ctx, lock)
	out := make([]pinResult, len(results))
	for i, result := range results {
		out[i] = finishPinRequest(t, ctx, result)
	}
	return out
}

func assertStoredPinCount(t *testing.T, f pinFixture, want int) {
	t.Helper()
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM pins WHERE workspace_id=$1", f.ws).Scan(&count); err != nil || count != want {
		t.Fatalf("stored pin rows = %d, want %d (error %v)", count, want, err)
	}
}

func pinRaceGate(t *testing.T, ctx context.Context, f pinFixture, query string, args ...any) pgx.Tx {
	t.Helper()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(ctx)) })
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		t.Fatal(err)
	}
	return tx
}

func releasePinRaceGate(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentPinCreateAndTargetDelete(t *testing.T) {
	t.Parallel()
	for _, target := range []struct{ kind, lockCreate, lockDelete string }{
		{"issue", "LockPinIssueTarget", "LockIssueAndChildren"},
		{"project", "LockPinProjectTarget", "LockProjectForWrite"},
	} {
		for _, order := range []string{"create first", "delete first"} {
			t.Run(target.kind+"/"+order, func(t *testing.T) {
				f := newIssueFixture(t)
				pins := pinFixture{f.projectFixture}
				var path string
				var row map[string]json.RawMessage
				if target.kind == "issue" {
					path, row = f.create(t, `{"title":"Pin/delete race"}`)
				} else {
					path, row = f.projectFixture.create(t, `{"name":"Pin/delete race"}`)
				}
				ctx, finish := concurrencyTestContext(t, f.server.Pool)
				defer finish()
				createReq := pinRequest{"POST", "/api/pins", pinInput(target.kind, row["id"])}
				deleteReq := pinRequest{"DELETE", "/api/" + target.kind + "s" + path, ""}
				var createResult, deleteResult <-chan pinResult
				if order == "create first" {
					gate := pinRaceGate(t, ctx, pins, "LOCK TABLE pins IN SHARE MODE")
					createResult = startPinRequest(t, pins, createReq)
					waitForPinQuery(t, ctx, pins, "CreatePin", 1, createResult)
					deleteResult = startPinRequest(t, pins, deleteReq)
					waitForPinQuery(t, ctx, pins, target.lockDelete, 1, deleteResult)
					releasePinRaceGate(t, ctx, gate)
				} else {
					member, _ := f.member(t, f.ws, "deleted-target-race@x.com", "member")
					pinFixture{member}.create(t, target.kind, row["id"])
					gate := pinRaceGate(t, ctx, pins, "SELECT id FROM pins WHERE workspace_id=$1 FOR UPDATE", f.ws)
					deleteResult = startPinRequest(t, pins, deleteReq)
					waitForPinQuery(t, ctx, pins, "DeletePinsForTarget", 1, deleteResult)
					createResult = startPinRequest(t, pins, createReq)
					waitForPinQuery(t, ctx, pins, target.lockCreate, 1, createResult)
					releasePinRaceGate(t, ctx, gate)
				}

				created := finishPinRequest(t, ctx, createResult)
				if order == "create first" {
					projectFields(t, created.resp, created.body, 201)
				} else {
					assertStatusError(t, created.resp, created.body, 404, "not_found", "")
				}
				deleted := finishPinRequest(t, ctx, deleteResult)
				if deleted.resp.StatusCode != 204 {
					t.Fatalf("target delete = %d %s, want 204", deleted.resp.StatusCode, deleted.body)
				}
				assertStoredPinCount(t, pins, 0)
			})
		}
	}
}

func TestConcurrentPinReorderAndTargetDelete(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	path, issue := f.create(t, `{"title":"Delete while reordering"}`)
	pin := pins.create(t, "issue", issue["id"])
	ctx, finish := concurrencyTestContext(t, f.server.Pool)
	defer finish()
	gate := pinRaceGate(t, ctx, pins, "DELETE FROM pins WHERE workspace_id=$1 AND item_id=$2", f.ws, path[1:])
	if _, err := gate.Exec(ctx, "DELETE FROM issues WHERE workspace_id=$1 AND id=$2", f.ws, path[1:]); err != nil {
		t.Fatal(err)
	}
	reorder := startPinRequest(t, pins, pinRequest{"PUT", "/api/pins/order", `{"ids":[` + string(pin["id"]) + `]}`})
	waitForPinQuery(t, ctx, pins, "ReorderPins", 1, reorder)
	releasePinRaceGate(t, ctx, gate)
	result := finishPinRequest(t, ctx, reorder)
	assertStatusError(t, result.resp, result.body, 400, "validation", "ids")
	assertPinOrder(t, pins.list(t))
}

func TestConcurrentPinUniqueIndexFallback(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	path, issue := f.create(t, `{"title":"Unique index fallback"}`)
	ctx, finish := concurrencyTestContext(t, f.server.Pool)
	defer finish()
	gate := pinRaceGate(t, ctx, pins, "LOCK TABLE pins IN SHARE MODE")
	create := startPinRequest(t, pins, pinRequest{"POST", "/api/pins", pinInput("issue", issue["id"])})
	waitForPinQuery(t, ctx, pins, "CreatePin", 1, create)
	_, err := gate.Exec(ctx, `INSERT INTO pins (workspace_id, user_id, item_type, item_id, position, created_at)
		SELECT workspace_id, user_id, 'issue', $2, 0, $3 FROM members WHERE workspace_id=$1 AND role='owner'`,
		f.ws, path[1:], f.server.Clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	releasePinRaceGate(t, ctx, gate)
	result := finishPinRequest(t, ctx, create)
	assertStatusError(t, result.resp, result.body, 409, "already_pinned", "")
	assertStoredPinCount(t, pins, 1)
}

func TestConcurrentPinCreatesRejectDuplicate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, issue := f.create(t, `{"title":"Concurrent duplicate"}`)
	pins := pinFixture{f.projectFixture}
	req := pinRequest{"POST", "", pinInput("issue", issue["id"])}
	results := racePinRequests(t, pins, req, req)
	winner := assertPinCreateRace(t, results, "already_pinned")
	assertPinOrder(t, pins.list(t), winner["id"])
}

func TestConcurrentPinCreatesEnforceLimit(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	seedPins(t, f, 49)
	pins := pinFixture{f.projectFixture}
	_, left := f.create(t, `{"title":"Left"}`)
	_, right := f.create(t, `{"title":"Right"}`)
	results := racePinRequests(t, pins,
		pinRequest{"POST", "", pinInput("issue", left["id"])},
		pinRequest{"POST", "", pinInput("issue", right["id"])},
	)
	winner := assertPinCreateRace(t, results, "pin_limit")
	rows := pins.list(t)
	if len(rows) != 50 {
		t.Fatalf("pin count = %d, want 50", len(rows))
	}
	issueField(t, rows[49], "id", string(winner["id"]))
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM pins WHERE workspace_id=$1", f.ws).Scan(&count); err != nil || count != 50 {
		t.Fatalf("pin rows = %d, %v", count, err)
	}
}

func assertPinCreateRace(t *testing.T, results []pinResult, conflict string) map[string]json.RawMessage {
	t.Helper()
	if results[0].resp.StatusCode != 201 {
		results[0], results[1] = results[1], results[0]
	}
	winner := projectFields(t, results[0].resp, results[0].body, 201)
	assertStatusError(t, results[1].resp, results[1].body, 409, conflict, "")
	return winner
}

func TestConcurrentPinReorderAndCreate(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	_, one := f.create(t, `{"title":"First"}`)
	_, two := f.create(t, `{"title":"Second"}`)
	_, three := f.create(t, `{"title":"Third"}`)
	first := pins.create(t, "issue", one["id"])["id"]
	second := pins.create(t, "issue", two["id"])["id"]
	results := racePinRequests(t, pins,
		pinRequest{"PUT", "/order", fmt.Sprintf(`{"ids":[%s,%s]}`, second, first)},
		pinRequest{"POST", "", pinInput("issue", three["id"])},
	)
	reorder, create := results[0], results[1]
	third := projectFields(t, create.resp, create.body, 201)["id"]
	if reorder.resp.StatusCode == 200 {
		assertPinOrder(t, pinList(t, reorder.resp, reorder.body), second, first)
		first, second = second, first
	} else {
		assertStatusError(t, reorder.resp, reorder.body, 400, "validation", "ids")
	}
	assertPinOrder(t, pins.list(t), first, second, third)
}
