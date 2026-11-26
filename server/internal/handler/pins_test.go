package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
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
	f := newIssueFixture(t)
	_, issue := f.create(t, `{"title":"Only once"}`)
	pins := pinFixture{f.projectFixture}
	first := pins.create(t, "issue", issue["id"])
	resp, body := pins.request(t, "POST", "", pinInput("issue", issue["id"]))
	assertStatusError(t, resp, body, 409, "already_pinned", "")
	assertPinOrder(t, pins.list(t), first["id"])
}

func TestPinTargetMustExistInWorkspace(t *testing.T) {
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
}

func TestDeletedTargetDropsPin(t *testing.T) {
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
	f := newIssueFixture(t)
	pins := pinFixture{f.projectFixture}
	issuePath, issue := f.create(t, `{"title":"Dangling target"}`)
	pin := pins.create(t, "issue", issue["id"])
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM issues WHERE workspace_id=$1 AND id=$2", f.ws, issuePath[1:]); err != nil {
		t.Fatal(err)
	}
	assertPinOrder(t, pins.list(t))
	var count int
	if err := f.server.Pool.QueryRow(t.Context(), "SELECT count(*) FROM pins WHERE workspace_id=$1", f.ws).Scan(&count); err != nil || count != 1 {
		t.Fatalf("dangling pin rows = %d, %v", count, err)
	}
	resp, body := pins.request(t, "PUT", "/order", `{"ids":[]}`)
	assertStatusError(t, resp, body, 400, "validation", "ids")
	resp, body = pins.request(t, "PUT", "/order", `{"ids":[`+string(pin["id"])+`]}`)
	assertPinOrder(t, pinList(t, resp, body))
	resp, body = pins.request(t, "DELETE", "/issue"+issuePath, "")
	if resp.StatusCode != 204 || body != "" {
		t.Fatalf("unpin dangling row = %d %s", resp.StatusCode, body)
	}
}

type pinRequest struct{ method, path, input string }
type pinResult struct {
	resp *http.Response
	body string
}

func racePinRequests(t *testing.T, f pinFixture, requests ...pinRequest) []pinResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(t.Context())
	if _, err := lock.Exec(ctx, "SELECT user_id FROM members WHERE workspace_id=$1 AND role='owner' FOR UPDATE", f.ws); err != nil {
		t.Fatal(err)
	}
	results := make([]chan pinResult, len(requests))
	for i, req := range requests {
		result := make(chan pinResult, 1)
		results[i] = result
		go func() {
			resp, body := f.request(t, req.method, req.path, req.input)
			result <- pinResult{resp, body}
		}()
	}
	for {
		var waiting int
		err := f.server.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '-- name: LockPinMember%'`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting == len(requests) {
			break
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("pin writes did not all wait on the member row")
		}
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	out := make([]pinResult, len(results))
	for i, result := range results {
		select {
		case out[i] = <-result:
		case <-ctx.Done():
			t.Fatal("pin write did not finish after releasing the member row")
		}
	}
	return out
}

func TestConcurrentPinCreatesRejectDuplicate(t *testing.T) {
	f := newIssueFixture(t)
	_, issue := f.create(t, `{"title":"Concurrent duplicate"}`)
	pins := pinFixture{f.projectFixture}
	req := pinRequest{"POST", "", pinInput("issue", issue["id"])}
	results := racePinRequests(t, pins, req, req)
	winner := assertPinCreateRace(t, results, "already_pinned")
	assertPinOrder(t, pins.list(t), winner["id"])
}

func TestConcurrentPinCreatesEnforceLimit(t *testing.T) {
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
