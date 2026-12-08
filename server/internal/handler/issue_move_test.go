package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func moveBody(status, before, after string) string {
	body := map[string]any{"status_key": status, "before_id": nil, "after_id": nil}
	if before != "" {
		body["before_id"] = before[1:]
	}
	if after != "" {
		body["after_id"] = after[1:]
	}
	encoded, _ := json.Marshal(body)
	return string(encoded)
}

func (f issueFixture) move(t *testing.T, path, status, before, after string) map[string]json.RawMessage {
	t.Helper()
	return f.write(t, "POST", path+"/move", moveBody(status, before, after), 200)
}

func (f issueFixture) assertColumnOrder(t *testing.T, status string, want []int) []map[string]json.RawMessage {
	t.Helper()
	rows, cursor := f.list(t, "?sort=position&limit=200&status_key="+status)
	if got := issueNumbers(rows); cursor != nil || !slices.Equal(got, want) {
		t.Fatalf("column %s = %v, want %v", status, got, want)
	}
	return rows
}

func TestMoveBetweenNeighbours(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	top, _ := f.create(t, `{"title":"Top"}`)
	card, original := f.create(t, `{"title":"Card"}`)
	f.server.Clock.Advance(time.Second)
	row := f.move(t, "/"+strings.Trim(string(original["identifier"]), `"`), "todo", top, bottom)
	issueField(t, row, "id", jsonString(card[1:]))
	issueField(t, row, "position", "-512")
	issueField(t, row, "rebalanced", "false")
	issueField(t, row, "revision", "1")
	assertIssueUpdatedAt(t, f, row)
	f.assertColumnOrder(t, "todo", []int{2, 3, 1})
	persisted := f.write(t, "GET", card, "", 200)
	for _, detailOnly := range []string{"attachments", "reactions", "duplicates", "done_checks"} {
		issueField(t, row, detailOnly, "")
		delete(persisted, detailOnly)
	}
	delete(row, "rebalanced")
	if len(row) != len(persisted) {
		t.Fatalf("move and GET fields differ: %v vs %v", row, persisted)
	}
	for key, value := range persisted {
		issueField(t, row, key, string(value))
	}
}

func TestMoveToTopAndBottom(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	middle, _ := f.create(t, `{"title":"Middle"}`)
	card, _ := f.create(t, `{"title":"Card"}`)
	f.move(t, card, "todo", bottom, "")
	f.assertColumnOrder(t, "todo", []int{2, 1, 3})
	f.write(t, "POST", card+"/move", `{"status_key":"todo"}`, 200)
	f.assertColumnOrder(t, "todo", []int{3, 2, 1})
	f.move(t, card, "todo", "", bottom)
	f.assertColumnOrder(t, "todo", []int{2, 3, 1})
	f.move(t, middle, "todo", card, "")
	f.assertColumnOrder(t, "todo", []int{3, 2, 1})
	f.move(t, bottom, "todo", "", card)
	f.assertColumnOrder(t, "todo", []int{1, 3, 2})
}

func TestMoveAcrossColumnsChangesStatusAndFiresHandoff(t *testing.T) {
	t.Parallel()
	f, project, source, target := handoffFixture(t)
	f.create(t, `{"title":"Already reviewing","status_key":"in_review"}`)
	path, before := f.create(t, fmt.Sprintf(`{"title":"Card","project_id":"%s"}`, project))
	issueField(t, before, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, source))
	f.server.Clock.Advance(time.Second)
	row := f.move(t, path, "in_review", "", "")
	issueField(t, row, "status_key", `"in_review"`)
	issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, target))
	issueField(t, row, "revision", "1")
	assertIssueUpdatedAt(t, f, row)
	f.assertColumnOrder(t, "in_review", []int{2, 1})
	f.assertColumnOrder(t, "todo", nil)
}

func TestMoveWithinColumnDoesNotHandOff(t *testing.T) {
	t.Parallel()
	f, project, _, _ := handoffFixture(t)
	card, _ := f.create(t, fmt.Sprintf(`{"title":"Card","project_id":"%s","assignee":null}`, project))
	f.create(t, `{"title":"At the top"}`)
	row := f.move(t, card, "todo", "", "")
	issueField(t, row, "assignee", "null")
	f.assertColumnOrder(t, "todo", []int{1, 2})
}

func TestMoveToStatusOutsideWorkflowIs409(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, _ := f.projectWithWorkflow(t, replacementWorkflowBody)
	card, _ := f.create(t, fmt.Sprintf(`{"title":"Card","project_id":"%s"}`, project))
	resp, body := f.request(t, "POST", card+"/move", `{"status_key":"in_review"}`)
	assertStatusError(t, resp, body, 409, "status_not_in_workflow", "")
	row := f.write(t, "GET", card, "", 200)
	issueField(t, row, "status_key", `"todo"`)
}

func TestMoveMayKeepStatusMissingFromWorkflow(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	project, workflow := f.projectWithWorkflow(t, workflowBody)
	card, _ := f.create(t, fmt.Sprintf(`{"title":"Card","project_id":"%s","status_key":"in_review"}`, project))
	f.create(t, `{"title":"Top","status_key":"in_review"}`)
	if _, err := f.server.Pool.Exec(t.Context(), "DELETE FROM workflow_steps WHERE workspace_id=$1 AND workflow_id=$2 AND status_key='in_review'", f.ws, workflow); err != nil {
		t.Fatal(err)
	}
	f.move(t, card, "in_review", "", "")
	f.assertColumnOrder(t, "in_review", []int{1, 2})
}

func TestMoveValidatesRequest(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	card, _ := f.create(t, `{"title":"Card"}`)
	archived := f.createIssueStatus(t, "Archived for move", "started")
	resp, body := statusRequest(t, f.client, f.server, f.ws, f.csrf, "DELETE", "/"+archived, "")
	if resp.StatusCode != 204 {
		t.Fatalf("archive = %d %s", resp.StatusCode, body)
	}
	for _, tc := range []struct{ body, field string }{
		{`{}`, "status_key"},
		{`{"status_key":null}`, "status_key"},
		{`{"status_key":"unknown"}`, "status_key"},
		{moveBody(archived, "", ""), "status_key"},
		{`{"status_key":"todo","after_id":"BAD-1"}`, "after_id"},
		{`{"status_key":"todo","position":0}`, "position"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			resp, body := f.request(t, "POST", card+"/move", tc.body)
			assertStatusError(t, resp, body, 400, "validation", tc.field)
		})
	}
}

func TestStaleNeighboursAre409(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	middle, _ := f.create(t, `{"title":"Middle"}`)
	top, _ := f.create(t, `{"title":"Top"}`)
	card, original := f.create(t, `{"title":"Card"}`)
	outsideColumn, _ := f.create(t, `{"title":"Other column","status_key":"done"}`)
	other := f
	other.ws = f.otherWorkspace(t)
	foreign, _ := other.create(t, `{"title":"Other workspace"}`)
	unknown := "/" + uuid.NewString()
	for _, tc := range []struct{ name, before, after string }{
		{"wrong column before", outsideColumn, ""}, {"wrong column after", "", outsideColumn},
		{"foreign before", foreign, ""}, {"foreign after", "", foreign},
		{"unknown before", unknown, ""}, {"unknown after", "", unknown},
		{"self before", card, ""}, {"self after", "", card},
		{"reversed", bottom, middle}, {"reversed with a hidden card", bottom, top}, {"same neighbour", middle, middle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := f.request(t, "POST", card+"/move", moveBody("todo", tc.before, tc.after))
			assertStatusError(t, resp, body, 409, "stale_neighbours", "")
			row := f.write(t, "GET", card, "", 200)
			for _, key := range []string{"position", "status_key", "revision", "updated_at"} {
				issueField(t, row, key, string(original[key]))
			}
		})
	}
	f.assertColumnOrder(t, "todo", []int{4, 3, 2, 1})
}

func TestMoveBetweenNonAdjacentAnchors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rebalanced string
		gap              float64
	}{
		{"gap available", "false", 512},
		{"gap exhausted", "true", 1e-7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIssueFixture(t)
			after, _ := f.create(t, `{"title":"Lower anchor"}`)
			f.create(t, `{"title":"Third hidden card"}`)
			f.create(t, `{"title":"Second hidden card"}`)
			hidden, _ := f.create(t, `{"title":"First hidden card"}`)
			before, _ := f.create(t, `{"title":"Upper anchor"}`)
			card, _ := f.create(t, `{"title":"Card","status_key":"backlog"}`)
			if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=$3 WHERE workspace_id=$1 AND id=$2",
				f.ws, hidden[1:], -4096+tc.gap); err != nil {
				t.Fatal(err)
			}
			f.assertColumnOrder(t, "todo", []int{5, 4, 3, 2, 1})
			resp, body := f.request(t, "POST", card+"/move", moveBody("todo", after, before))
			assertStatusError(t, resp, body, 409, "stale_neighbours", "")
			row := f.move(t, card, "todo", before, after)
			issueField(t, row, "rebalanced", tc.rebalanced)
			want := []int{5, 6, 4, 3, 2, 1}
			rows := f.assertColumnOrder(t, "todo", want)
			if tc.rebalanced == "true" {
				for i, card := range rows {
					issueField(t, card, "position", fmt.Sprint(i*1024))
				}
			}
			f.server.Clock.Advance(time.Second)
			noop := f.move(t, card, "todo", before, after)
			issueField(t, noop, "rebalanced", "false")
			for _, field := range []string{"position", "revision", "updated_at"} {
				issueField(t, noop, field, string(row[field]))
			}
			f.assertColumnOrder(t, "todo", want)
		})
	}
}

func TestMoveCardAlreadyBetweenNonAdjacentAnchors(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	after, _ := f.create(t, `{"title":"After anchor"}`)
	f.create(t, `{"title":"Second intervening card"}`)
	card, _ := f.create(t, `{"title":"Moved card"}`)
	f.create(t, `{"title":"First intervening card"}`)
	before, _ := f.create(t, `{"title":"Before anchor"}`)
	f.assertColumnOrder(t, "todo", []int{5, 4, 3, 2, 1})
	f.move(t, card, "todo", before, after)
	f.assertColumnOrder(t, "todo", []int{5, 3, 4, 2, 1})
}

func TestListAndMoveUseSameColumnOrder(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	tied := [...]string{
		"/00000000-0000-4000-8000-000000000001",
		"/00000000-0000-4000-8000-000000000002",
		"/00000000-0000-4000-8000-000000000003",
	}
	// Store the tied pair in descending ID order so a scan without the
	// ID sort key sees them in the opposite order. The third card is newer.
	for _, i := range []int{1, 0, 2} {
		if i == 2 {
			f.server.Clock.Advance(time.Microsecond)
		}
		path, _ := f.create(t, `{"title":"Tied card"}`)
		if _, err := f.server.Pool.Exec(t.Context(), `
			UPDATE issues SET id = $2, position = 0
			WHERE workspace_id = $1 AND id = $3`, f.ws, tied[i][1:], path[1:]); err != nil {
			t.Fatal(err)
		}
	}
	const query = "?sort=position&status_key=todo&limit=2"
	first, cursor := f.list(t, query)
	if len(first) != 2 || cursor == nil || *cursor == "" {
		t.Fatalf("first page has %d rows and cursor %v, want two rows and a cursor", len(first), cursor)
	}
	second, next := f.list(t, query+"&cursor="+*cursor)
	if len(second) != 1 || next != nil {
		t.Fatalf("second page has %d rows and cursor %v, want one row and no cursor", len(second), next)
	}
	issueField(t, first[0], "id", jsonString(tied[2][1:]))
	issueField(t, first[1], "id", jsonString(tied[0][1:]))
	issueField(t, second[0], "id", jsonString(tied[1][1:]))

	card, _ := f.create(t, `{"title":"Moved card","status_key":"backlog"}`)
	resp, body := f.request(t, "POST", card+"/move", moveBody("todo", tied[1], tied[0]))
	assertStatusError(t, resp, body, 409, "stale_neighbours", "")
	f.move(t, card, "todo", tied[0], tied[1])
	rows, _ := f.list(t, "?sort=position&status_key=todo")
	if len(rows) != 4 {
		t.Fatalf("column has %d rows, want four", len(rows))
	}
	for i, path := range []string{tied[2], tied[0], card, tied[1]} {
		issueField(t, rows[i], "id", jsonString(path[1:]))
	}
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position = 0 WHERE workspace_id = $1 AND status_key = 'todo'", f.ws); err != nil {
		t.Fatal(err)
	}
	f.move(t, card, "todo", tied[2], tied[1])
}

func TestMoveWithProjectFilteredAnchors(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	projectA, _ := f.projectFixture.create(t, `{"name":"Project A"}`)
	projectB, _ := f.projectFixture.create(t, `{"name":"Project B"}`)
	create := func(title, project string) string {
		card, _ := f.create(t, fmt.Sprintf(`{"title":"%s","project_id":"%s"}`, title, project[1:]))
		return card
	}
	a3 := create("A3", projectA)
	create("B2", projectB)
	a2 := create("A2", projectA)
	create("B1", projectB)
	a1 := create("A1", projectA)
	f.assertColumnOrder(t, "todo", []int{5, 4, 3, 2, 1})
	visible, _ := f.list(t, "?sort=position&status_key=todo&project_id="+projectA[1:])
	if got := issueNumbers(visible); !slices.Equal(got, []int{5, 3, 1}) {
		t.Fatalf("visible cards = %v, want A1 A2 A3", got)
	}
	row := f.move(t, a3, "todo", a1, a2)
	issueField(t, row, "rebalanced", "false")
	f.assertColumnOrder(t, "todo", []int{5, 1, 4, 3, 2})
}

func TestMoveOntoCurrentSlotIsNoOp(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	card, original := f.create(t, `{"title":"Card"}`)
	top, topRow := f.create(t, `{"title":"Top"}`)
	f.server.Clock.Advance(time.Second)
	for _, tc := range []struct {
		path, before, after string
		original            map[string]json.RawMessage
	}{
		{card, top, bottom, original},
		{card, top, "", original},
		{card, "", bottom, original},
		{top, "", "", topRow},
	} {
		row := f.move(t, tc.path, "todo", tc.before, tc.after)
		for _, detailOnly := range []string{"attachments", "reactions", "duplicates", "done_checks"} {
			issueField(t, row, detailOnly, "")
		}
		for key, value := range tc.original {
			if key != "attachments" && key != "reactions" && key != "duplicates" && key != "done_checks" {
				issueField(t, row, key, string(value))
			}
		}
		issueField(t, row, "rebalanced", "false")
	}
	f.assertColumnOrder(t, "todo", []int{3, 2, 1})
}

func TestRepeatedInsertsTriggerTransparentRebalance(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	after, _ := f.create(t, `{"title":"Bottom boundary"}`)
	before, _ := f.create(t, `{"title":"Top boundary"}`)
	want := []int{2, 1}
	rebalances := 0
	for i := range 80 {
		card, _ := f.create(t, `{"title":"Inserted","status_key":"backlog"}`)
		row := f.move(t, card, "todo", before, after)
		after = card
		want = slices.Insert(want, 1, i+3)
		rows := f.assertColumnOrder(t, "todo", want)
		rebalanced := string(row["rebalanced"])
		if rebalanced != "true" && rebalanced != "false" {
			t.Fatalf("move %d rebalanced = %s", i+1, rebalanced)
		}
		if rebalanced == "true" {
			rebalances++
		}
		last := 0.0
		for j, row := range rows {
			var pos float64
			if err := json.Unmarshal(row["position"], &pos); err != nil || (j > 0 && pos <= last) {
				t.Fatalf("move %d position %d = %s after %v", i+1, j, row["position"], last)
			}
			last = pos
			if rebalanced == "true" {
				issueField(t, row, "position", fmt.Sprint(j*1024))
			}
		}
	}
	// 1024 / 2^29 >= 1e-6, but 1024 / 2^30 < 1e-6. Each rebalance
	// restores a gap of 1024, so inserts 31 and 62 rebalance.
	if rebalances != 2 {
		t.Fatalf("80 inserts triggered %d rebalances, want 2", rebalances)
	}
}

func TestRebalanceIsLimitedToOneColumnAndWorkspace(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	other := f
	other.ws = f.otherWorkspace(t)
	type untouchedCard struct {
		fixture    issueFixture
		path, body string
	}
	var untouched []untouchedCard
	for _, group := range []struct {
		fixture issueFixture
		status  string
	}{
		{other, "todo"}, {f, "done"},
	} {
		for _, position := range []float64{7.5, 9.25, -4.75} {
			path, _ := group.fixture.create(t, fmt.Sprintf(`{"title":"Untouched","status_key":"%s"}`, group.status))
			if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=$3 WHERE workspace_id=$1 AND id=$2", group.fixture.ws, path[1:], position); err != nil {
				t.Fatal(err)
			}
			resp, body := group.fixture.request(t, "GET", path, "")
			if resp.StatusCode != 200 {
				t.Fatalf("read untouched issue = %d %s", resp.StatusCode, body)
			}
			untouched = append(untouched, untouchedCard{group.fixture, path, body})
		}
	}
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	f.server.Clock.Advance(time.Second)
	top, _ := f.create(t, `{"title":"Top"}`)
	far, farRow := f.create(t, `{"title":"Far above the slot"}`)
	card, _ := f.create(t, `{"title":"Card","status_key":"backlog"}`)
	cardRow := f.write(t, "PATCH", card, `{"title":"Edited"}`, 200)
	// Tied positions sort by newest creation time, then ID, just as on the board.
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=0 WHERE workspace_id=$1 AND id=$2", f.ws, top[1:]); err != nil {
		t.Fatal(err)
	}
	f.assertColumnOrder(t, "todo", []int{6, 5, 4})
	topRow := f.write(t, "GET", top, "", 200)
	bottomRow := f.write(t, "GET", bottom, "", 200)
	f.server.Clock.Advance(time.Second)
	row := f.move(t, card, "todo", top, bottom)
	issueField(t, row, "rebalanced", "true")
	issueField(t, row, "position", "2048")
	issueField(t, row, "revision", string(cardRow["revision"]))
	assertIssueUpdatedAt(t, f, row)
	f.assertColumnOrder(t, "todo", []int{6, 5, 7, 4})
	for _, tc := range []struct {
		f        issueFixture
		path     string
		old      map[string]json.RawMessage
		position string
	}{
		{f, top, topRow, "1024"}, {f, bottom, bottomRow, "3072"}, {f, far, farRow, "0"},
	} {
		row := tc.f.write(t, "GET", tc.path, "", 200)
		issueField(t, row, "position", tc.position)
		issueField(t, row, "updated_at", string(tc.old["updated_at"]))
		issueField(t, row, "revision", string(tc.old["revision"]))
	}
	for _, card := range untouched {
		resp, body := card.fixture.request(t, "GET", card.path, "")
		if resp.StatusCode != 200 || body != card.body {
			t.Errorf("untouched issue %s = %d %s, want 200 %s", card.path, resp.StatusCode, body, card.body)
		}
	}
}

func TestRebalanceWithinColumnIncludesMovedCardOnce(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	bottom, _ := f.create(t, `{"title":"Bottom"}`)
	f.server.Clock.Advance(time.Second)
	top, _ := f.create(t, `{"title":"Top"}`)
	card, _ := f.create(t, `{"title":"Card"}`)
	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE issues SET position=0 WHERE workspace_id=$1 AND id=$2", f.ws, top[1:]); err != nil {
		t.Fatal(err)
	}
	before := f.assertColumnOrder(t, "todo", []int{3, 2, 1})
	f.server.Clock.Advance(time.Second)
	row := f.move(t, card, "todo", top, bottom)
	issueField(t, row, "rebalanced", "true")
	assertIssueUpdatedAt(t, f, row)
	after := f.assertColumnOrder(t, "todo", []int{2, 3, 1})
	for i, pos := range []string{"0", "1024", "2048"} {
		issueField(t, after[i], "position", pos)
	}
	issueField(t, after[0], "updated_at", string(before[1]["updated_at"]))
	issueField(t, after[2], "updated_at", string(before[2]["updated_at"]))
}

func TestMovePreservesAssigneeCommittedWhileWaitingForIssueLock(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	_, member := f.member(t, f.ws, "move-while-editing@x.com", "member")
	card, _ := f.create(t, `{"title":"Card"}`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, `UPDATE issues SET assignee_type='member', assignee_id=$3
		WHERE workspace_id=$1 AND id=$2 RETURNING pg_backend_pid()`, f.ws, card[1:], member).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		row := f.move(t, card, "in_review", "", "")
		issueField(t, row, "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, member))
	}()
	waitForIssueBlocker(t, ctx, f, pid, "FROM issues")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	issueField(t, f.write(t, "GET", card, "", 200), "assignee", fmt.Sprintf(`{"type":"member","id":"%s"}`, member))
}

func TestMoveTakesWorkspaceRowLock(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	card, _ := f.create(t, `{"title":"Card"}`)
	f.create(t, `{"title":"Top"}`)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tx, err := f.server.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM workspaces WHERE id=$1 FOR UPDATE", f.ws).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		resp, body := f.request(t, "POST", card+"/move", `{"status_key":"todo"}`)
		if resp.StatusCode != 200 {
			t.Errorf("move = %d %s", resp.StatusCode, body)
		}
	}()
	waitForIssueBlocker(t, ctx, f, pid, "workspaces")
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	f.assertColumnOrder(t, "todo", []int{1, 2})
}
