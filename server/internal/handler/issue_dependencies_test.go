package handler_test

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestIssueDependenciesEndpoints(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	first, blocker := f.create(t, `{"title":"Prerequisite","status_key":"cancelled"}`)
	second, dependent := f.create(t, fmt.Sprintf(`{"title":"Dependent","depends_on":[%s]}`, blocker["identifier"]))
	issueField(t, dependent, "waiting_count", "1")
	issueField(t, dependent, "has_cancelled_blocker", "true")

	links := f.write(t, "GET", second+"/dependencies", "", 200)
	var waiting []map[string]json.RawMessage
	if err := json.Unmarshal(links["waiting_on"], &waiting); err != nil || len(waiting) != 1 {
		t.Fatalf("waiting_on = %s: %v", links["waiting_on"], err)
	}
	issueField(t, waiting[0], "id", string(blocker["id"]))
	issueField(t, waiting[0], "state", `"cancelled"`)
	links = f.write(t, "GET", first+"/dependencies", "", 200)
	var blocking []map[string]json.RawMessage
	if err := json.Unmarshal(links["blocking"], &blocking); err != nil || len(blocking) != 1 {
		t.Fatalf("blocking = %s: %v", links["blocking"], err)
	}
	issueField(t, blocking[0], "id", string(dependent["id"]))

	resp, body := f.request(t, "POST", second+"/dependencies", fmt.Sprintf(`{"blocker":%s}`, blocker["id"]))
	assertStatusError(t, resp, body, 409, "dependency_exists", "")
	resp, body = f.request(t, "POST", first+"/dependencies", fmt.Sprintf(`{"blocker":%s}`, dependent["identifier"]))
	assertStatusError(t, resp, body, 409, "dependency_cycle", "")
	resp, body = f.request(t, "DELETE", second+"/dependencies"+first, "")
	if resp.StatusCode != 204 {
		t.Fatalf("remove dependency = %d: %s", resp.StatusCode, body)
	}

	got := f.write(t, "GET", second, "", 200)
	issueField(t, got, "waiting_count", "0")
	issueField(t, got, "has_cancelled_blocker", "false")
}
