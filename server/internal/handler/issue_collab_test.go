package handler_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
)

const liveIssueSecret = "test-only-secret-at-least-32-bytes"

// liveIssueSidecar answers control calls like apps/collab: an apply runs the
// pending write through Go's commit callback.
type liveIssueSidecar struct {
	mu       sync.Mutex
	internal string
	applied  []string
}

func (s *liveIssueSidecar) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Baton-Collab", "1")
	if key, ok := strings.CutPrefix(r.URL.Path, "/internal/apply/"); ok {
		s.mu.Lock()
		s.applied = append(s.applied, r.URL.Query().Encode())
		internal := s.internal
		s.mu.Unlock()
		req, _ := http.NewRequest("POST", internal+"/internal/commits/"+key, nil)
		req.Header.Set("X-Collab-Secret", liveIssueSecret)
		if reply, err := http.DefaultClient.Do(req); err == nil {
			reply.Body.Close()
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *liveIssueSidecar) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.applied...)
}

func newLiveIssueFixture(t *testing.T) (runAuthFixture, *liveIssueSidecar) {
	t.Helper()
	sidecar := &liveIssueSidecar{}
	upstream := httptest.NewServer(sidecar)
	t.Cleanup(upstream.Close)
	f := newRunAuthFixture(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CollabURL = upstream.URL
		cfg.CollabSecret = liveIssueSecret
	}))
	sidecar.internal = f.server.Internal
	return f, sidecar
}

type issueTicket struct {
	Enabled   bool   `json:"enabled"`
	Ticket    string `json:"ticket"`
	Epoch     string `json:"epoch"`
	ExpiresAt int64  `json:"expires_at"`
}

func requestIssueTicket(t *testing.T, f projectFixture, id string, status int) issueTicket {
	t.Helper()
	resp, body := collaborationRequest(t, f, "POST", "/api/issues/"+id+"/collab-ticket", "{}")
	var ticket issueTicket
	if resp.StatusCode != status || (status == 200 && json.Unmarshal([]byte(body), &ticket) != nil) {
		t.Fatalf("ticket = %d %s", resp.StatusCode, body)
	}
	return ticket
}

func ticketClaims(t *testing.T, ticket string) map[string]any {
	t.Helper()
	payload, _, _ := strings.Cut(ticket, ".")
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	var claims map[string]any
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		t.Fatalf("ticket claims %q: %v", ticket, err)
	}
	return claims
}

func TestIssueTitleAndDescriptionRevisionsAreIndependent(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	path, issue := f.create(t, `{"title":"Title","description":"Before"}`)
	issueField(t, issue, "title_revision", "1")
	issueField(t, issue, "description_revision", "1")

	row := f.write(t, "PATCH", path, `{"description":"During","description_revision":1}`, 200)
	issueField(t, row, "description_revision", "2")
	issueField(t, row, "title_revision", "1")
	issueField(t, row, "revision", "2")

	// A title save based on the title it showed is not stale after a description save.
	row = f.write(t, "PATCH", path, `{"title":"Renamed","title_revision":1}`, 200)
	issueField(t, row, "title_revision", "2")
	issueField(t, row, "description_revision", "2")

	resp, body := f.request(t, "PATCH", path, `{"description":"Late","description_revision":1}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	var stale struct {
		Error struct {
			Current map[string]json.RawMessage `json:"current"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &stale); err != nil || string(stale.Error.Current["description_revision"]) != "2" || string(stale.Error.Current["title_revision"]) != "2" {
		t.Fatalf("stale body %s", body)
	}
	resp, body = f.request(t, "PATCH", path, `{"title":"Again","title_revision":1}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")

	// The combined revision keeps its meaning for installed clients.
	resp, body = f.request(t, "PATCH", path, `{"title":"Legacy","revision":2}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	f.write(t, "PATCH", path, `{"description":"Legacy","revision":3}`, 200)
	resp, body = f.request(t, "PATCH", path+"/description", `{"old_text":"Legacy","new_text":"Edited","description_revision":2}`)
	assertStatusError(t, resp, body, 409, "stale_revision", "")
	issueField(t, f.write(t, "PATCH", path+"/description", `{"old_text":"Legacy","new_text":"Edited","description_revision":3}`, 200), "description_revision", "4")
}

func TestIssueCollabTicketHonoursVisibilityAndRunTokens(t *testing.T) {
	t.Parallel()
	solo := newIssueFixture(t)
	_, plain := solo.create(t, `{"title":"Solo"}`)
	if requestIssueTicket(t, solo.projectFixture, fieldID(t, plain["id"]), 200).Enabled {
		t.Fatal("ticket enabled without the collaboration service")
	}

	f, _ := newLiveIssueFixture(t)
	owner, ownerID := f.member(t, f.ws, "issue-ticket-owner@example.test", "member")
	outsider, _ := f.member(t, f.ws, "issue-ticket-outsider@example.test", "member")
	project, _ := owner.create(t, `{"name":"Secret","visibility":"private"}`)
	private := collaborationFields(t, owner, "POST", "/api/issues", fmt.Sprintf(`{"title":"Private","project_id":%q}`, project[1:]), 201)
	id := fieldID(t, private["id"])

	ticket := requestIssueTicket(t, owner, id, 200)
	claims := ticketClaims(t, ticket.Ticket)
	if !ticket.Enabled || claims["kind"] != "issue" || claims["doc"] != id || claims["id"] != ownerID.String() || claims["epoch"] != ticket.Epoch {
		t.Fatalf("ticket %+v claims %v", ticket, claims)
	}
	requestIssueTicket(t, outsider, id, 404)

	resp, body := f.runRequest(t, "POST", f.issuePath+"/collab-ticket", "{}")
	if resp.StatusCode != 200 || strings.TrimSpace(body) != `{"enabled":false}` {
		t.Fatalf("run token ticket = %d %s", resp.StatusCode, body)
	}
}

type liveSaveProof struct {
	Token      string `json:"token"`
	AcceptedAt int64  `json:"acceptedAt"`
}

func saveLiveIssue(t *testing.T, f runAuthFixture, id string, ticket issueTicket, member string, revision int, content string, status int) map[string]json.RawMessage {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"epoch": ticket.Epoch, "revision": revision, "content": content, "state": []byte{1, 2, 3},
		"contributors": []map[string]string{{"type": "member", "id": member}},
		"proofs":       []liveSaveProof{{Token: ticket.Ticket, AcceptedAt: f.server.Clock.Now().UnixMilli()}},
	})
	req, _ := http.NewRequest("POST", f.server.Internal+"/internal/issues/"+id+"/save", strings.NewReader(string(body)))
	req.Header.Set("X-Collab-Secret", liveIssueSecret)
	req.Header.Set("X-Workspace-ID", f.ws.String())
	req.Header.Set("X-Member-ID", member)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var fields map[string]json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&fields)
	if resp.StatusCode != status {
		t.Fatalf("live save = %d %v", resp.StatusCode, fields)
	}
	return fields
}

func TestLiveIssueSavesCoalesceDescriptionActivity(t *testing.T) {
	t.Parallel()
	f, _ := newLiveIssueFixture(t)
	path, issue := f.create(t, `{"title":"Live","description":"Start"}`)
	id := fieldID(t, issue["id"])
	creator := string(issue["creator"])
	var me struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(nestedFields(t, issue["creator"])["id"], &me.ID)
	ticket := requestIssueTicket(t, f.projectFixture, id, 200)

	f.server.Clock.Advance(time.Second)
	saved := saveLiveIssue(t, f, id, ticket, me.ID, 1, "Typing one", 200)
	if string(saved["revision"]) != "2" || string(saved["content"]) != `"Typing one"` {
		t.Fatalf("first save %v", saved)
	}
	f.server.Clock.Advance(30 * time.Second)
	saveLiveIssue(t, f, id, ticket, me.ID, 2, "Typing two", 200)
	row := f.write(t, "GET", path, "", 200)
	issueField(t, row, "description", `"Typing two"`)
	issueField(t, row, "description_revision", "3")
	issueField(t, row, "title_revision", "1")
	f.assertActivities(t, path, issue, creator, string(row["updated_at"]), expectedActivity{"description_changed", "{}"})

	// A stale base is reported to the sidecar for reconciliation.
	conflict := saveLiveIssue(t, f, id, ticket, me.ID, 2, "Stale", 409)
	if !strings.Contains(string(conflict["error"]), "revision_conflict") {
		t.Fatalf("stale live save %v", conflict)
	}

	// A pause longer than a burst starts a new activity.
	f.server.Clock.Advance(11 * time.Minute)
	saveLiveIssue(t, f, id, requestIssueTicket(t, f.projectFixture, id, 200), me.ID, 3, "Typing three", 200)
	if rows, _ := f.activities(t, path); len(rows) != 3 {
		t.Fatalf("activities after a pause = %v, want created and two description changes", rows)
	}
}

func TestIssueDescriptionWritesGoThroughTheLiveSession(t *testing.T) {
	t.Parallel()
	f, sidecar := newLiveIssueFixture(t)
	path, issue := f.create(t, `{"title":"Shared","description":"one two"}`)
	id := fieldID(t, issue["id"])
	ticket := requestIssueTicket(t, f.projectFixture, id, 200)
	want := "id=" + id + "&kind=issue&workspace=" + f.ws.String()

	issueField(t, f.write(t, "PATCH", path, `{"title":"Renamed"}`, 200), "title", `"Renamed"`)
	if calls := sidecar.calls(); len(calls) != 0 {
		t.Fatalf("title save reached the live session: %v", calls)
	}
	issueField(t, f.write(t, "PATCH", path, `{"description":"one three"}`, 200), "description", `"one three"`)
	resp, body := f.runRequest(t, "PATCH", f.issuePath+"/description", `{"old_text":"","new_text":"x"}`)
	assertStatusError(t, resp, body, 400, "validation", "old_text")
	issueField(t, f.write(t, "PATCH", path+"/description", `{"old_text":"three","new_text":"four"}`, 200), "description", `"one four"`)
	calls := sidecar.calls()
	if len(calls) != 2 {
		t.Fatalf("live applies = %v", calls)
	}
	for _, call := range calls {
		if call != "epoch="+ticket.Epoch+"&"+want {
			t.Fatalf("apply query %q, want epoch and %q", call, want)
		}
	}
}
