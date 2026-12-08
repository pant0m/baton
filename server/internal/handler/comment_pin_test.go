package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestCommentPinRoute(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, _ := f.create(t, `{"title":"Issue"}`)
	ids := make([]string, 4)
	for i := range ids {
		ids[i] = fieldID(t, f.createComment(t, path+"/comments", fmt.Sprintf(`{"body":"Comment %d"}`, i))["id"])
	}

	pinned := f.write(t, "PATCH", path+"/comments/"+ids[0]+"/pin", `{"pinned":true}`, http.StatusOK)
	if string(pinned["pinned_at"]) == "null" {
		t.Fatalf("pinned_at = %s", pinned["pinned_at"])
	}
	var pinner struct{ Type, ID string }
	if err := json.Unmarshal(pinned["pinned_by"], &pinner); err != nil || pinner.Type != "member" || pinner.ID == "" {
		t.Fatalf("pinned_by = %s, %v", pinned["pinned_by"], err)
	}
	for _, body := range []string{`{}`, `{"pinned":null}`, `{"pinned":"yes"}`} {
		resp, response := f.request(t, "PATCH", path+"/comments/"+ids[1]+"/pin", body)
		assertStatusError(t, resp, response, http.StatusBadRequest, "validation", "pinned")
	}
	resp, response := f.request(t, "PATCH", path+"/comments/"+ids[1]+"/pin", `{"pinned":true,"position":1}`)
	assertStatusError(t, resp, response, http.StatusBadRequest, "validation", "position")

	f.write(t, "PATCH", path+"/comments/"+ids[1]+"/pin", `{"pinned":true}`, http.StatusOK)
	f.write(t, "PATCH", path+"/comments/"+ids[2]+"/pin", `{"pinned":true}`, http.StatusOK)
	resp, response = f.request(t, "PATCH", path+"/comments/"+ids[3]+"/pin", `{"pinned":true}`)
	assertStatusError(t, resp, response, http.StatusConflict, "pinned_comment_limit", "")

	unpinned := f.write(t, "PATCH", path+"/comments/"+ids[0]+"/pin", `{"pinned":false}`, http.StatusOK)
	issueField(t, unpinned, "pinned_at", "null")
	issueField(t, unpinned, "pinned_by", "null")
}
