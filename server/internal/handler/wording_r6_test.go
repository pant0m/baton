package handler_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDocEditFailureMessageMatchesReason(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	created := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Spec","content":"Unique clause.\nDup line.\nDup line."}`, http.StatusCreated)
	docID := fieldID(t, created["id"])

	t.Run("not_found advises copying exact passage without mentioning context", func(t *testing.T) {
		resp, body := collaborationRequest(t, f, "POST", "/api/docs/"+docID+"/edit", `{"old":"Absent text","new":"Replacement"}`)
		assertStatusError(t, resp, body, http.StatusConflict, "doc_edit_failed", "")
		var env struct {
			Error struct {
				Message string `json:"message"`
				Reason  string `json:"reason"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error.Reason != "not_found" {
			t.Fatalf("reason = %q, want not_found", env.Error.Reason)
		}
		for _, want := range []string{"does not occur", "current revision 1", "copy the exact passage", "baton doc get " + docID} {
			if !strings.Contains(env.Error.Message, want) {
				t.Errorf("message = %q, missing %q", env.Error.Message, want)
			}
		}
		for _, bad := range []string{"quote more", "context", ".;"} {
			if strings.Contains(env.Error.Message, bad) {
				t.Errorf("message = %q, must not contain %q", env.Error.Message, bad)
			}
		}
	})

	t.Run("ambiguous advises quoting more context", func(t *testing.T) {
		resp, body := collaborationRequest(t, f, "POST", "/api/docs/"+docID+"/edit", `{"old":"Dup line.","new":"Replacement"}`)
		assertStatusError(t, resp, body, http.StatusConflict, "doc_edit_failed", "")
		var env struct {
			Error struct {
				Message string `json:"message"`
				Reason  string `json:"reason"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error.Reason != "ambiguous" {
			t.Fatalf("reason = %q, want ambiguous", env.Error.Reason)
		}
		for _, want := range []string{"multiple places", "current revision 1", "quote more context", "baton doc get " + docID} {
			if !strings.Contains(env.Error.Message, want) {
				t.Errorf("message = %q, missing %q", env.Error.Message, want)
			}
		}
		if strings.Contains(env.Error.Message, "copy the exact passage") {
			t.Errorf("message = %q, must not contain copy the exact passage", env.Error.Message)
		}
	})
}

func TestNonUUIDPathIDsOnProjectRunAgentAndDocRoutesExplainUUIDRequirement(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)

	cases := []struct {
		name     string
		path     string
		mustHave []string
	}{
		{
			name:     "project non-UUID",
			path:     "/api/projects/not-a-uuid",
			mustHave: []string{`project "not-a-uuid" not found`, "id must be a UUID"},
		},
		{
			name:     "project nil UUID",
			path:     "/api/projects/" + uuid.Nil.String(),
			mustHave: []string{`project "` + uuid.Nil.String() + `" not found`, "id must be a non-nil UUID"},
		},
		{
			name:     "run non-UUID",
			path:     "/api/runs/not-a-uuid",
			mustHave: []string{`run "not-a-uuid" not found`, "id must be a UUID"},
		},
		{
			name:     "agent non-UUID",
			path:     "/api/agents/not-a-uuid",
			mustHave: []string{`agent "not-a-uuid" not found`, "id must be a UUID"},
		},
		{
			name:     "doc non-UUID",
			path:     "/api/docs/not-a-uuid",
			mustHave: []string{`document "not-a-uuid" not found`, "id must be a UUID"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := collaborationRequest(t, f, "GET", tc.path, "")
			assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
			var env struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &env); err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(env.Error.Message, want) {
					t.Errorf("GET %s message = %q, missing %q", tc.path, env.Error.Message, want)
				}
			}
		})
	}

	// Private project UUID and random unknown UUID still get byte-identical 404 responses for an outsider.
	priv := collaborationFields(t, f, "POST", "/api/projects", `{"name":"Classified","visibility":"private"}`, http.StatusCreated)
	privID := fieldID(t, priv["id"])
	outsider, _ := f.member(t, f.ws, "outsider-path-check@x.com", "member")
	_, privBody := collaborationRequest(t, outsider, "GET", "/api/projects/"+privID, "")
	_, missingBody := collaborationRequest(t, outsider, "GET", "/api/projects/"+uuid.NewString(), "")
	if privBody != missingBody {
		t.Fatalf("private vs unknown project UUID responses differ: %s vs %s", privBody, missingBody)
	}
}

func TestUnknownInviteAcceptAndDeclineReturnPlainMessageWithoutInternalPrefix(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	unknownToken := "bati_" + strings.Repeat("a", 40)

	for _, action := range []string{"accept", "decline"} {
		resp, body := authRequest(t, f.client, f.server, "POST", "/api/invites/"+unknownToken+"/"+action, "", f.csrf)
		assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
		var env struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error.Message != "workspace invitation not found" {
			t.Errorf("POST /api/invites/{token}/%s message = %q, want %q", action, env.Error.Message, "workspace invitation not found")
		}
	}
}
