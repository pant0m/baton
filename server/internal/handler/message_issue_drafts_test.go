package handler_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMessageDraftRoutesRejectUnknownFieldsAndHideOtherDrafts(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	base := "/api/message-drafts/" + uuid.NewString()
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", base, "", 404},
		{"POST", base + "/confirm", `{"title":"issue","user_id":"other"}`, 400},
		{"POST", base + "/discard", `{"user_id":"other"}`, 400},
		{"POST", base + "/discard", `{}`, 404},
		{"POST", base + "/discard", `null`, 400},
	} {
		resp, body := collaborationRequest(t, f, tc.method, tc.path, tc.body)
		if resp.StatusCode != tc.status || tc.status == http.StatusBadRequest && (!strings.Contains(body, "validation") || !strings.Contains(body, `"field":`)) {
			t.Errorf("%s %s = %d %s, want %v", tc.method, tc.path, resp.StatusCode, body, tc.status)
		}
	}
}

func TestMessageDraftsRequireMemberSessions(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	draft := "/api/message-drafts/" + uuid.NewString()
	for _, tc := range []struct{ method, path, body string }{
		{"GET", draft, ""},
		{"POST", draft + "/confirm", `{"title":"Issue"}`},
		{"POST", draft + "/discard", `{}`},
	} {
		for _, token := range []string{f.pat, f.bundle.RunToken} {
			resp, body := f.bearer(t, token, tc.method, tc.path, tc.body, f.ws.String())
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s returned %d %s, want forbidden", tc.method, tc.path, resp.StatusCode, body)
			}
		}
	}
}
