package handler_test

import (
	"baton/server/internal/config"
	"baton/server/internal/testutil"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestDocTicketDisabledAfterAccessCheck(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	owner, _ := f.member(t, f.ws, "ticket-owner@example.test", "member")
	outsider, _ := f.member(t, f.ws, "ticket-outsider@example.test", "member")
	project, _ := owner.create(t, `{"name":"Secret","visibility":"private"}`)
	doc := collaborationFields(t, owner, "POST", "/api/docs", fmt.Sprintf(`{"title":"Ticket","project_id":%q}`, project[1:]), 201)
	path := "/api/docs/" + fieldID(t, doc["id"]) + "/collab-ticket"
	reply := collaborationFields(t, owner, "POST", path, "{}", 200)
	if string(reply["enabled"]) != "false" {
		t.Fatalf("disabled ticket: %v", reply)
	}
	collaborationFields(t, outsider, "POST", path, "{}", 404)
}

func TestWeakCollabSecretLeavesSoloEditingAvailable(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("solo editing contacted the sidecar")
		http.NotFound(w, r)
	}))
	defer upstream.Close()
	s := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) { cfg.CollabURL = upstream.URL; cfg.CollabSecret = "short" }))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	d := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Solo","content":"first"}`, 201)
	path := "/api/docs/" + fieldID(t, d["id"])
	ticket := collaborationFields(t, f, "POST", path+"/collab-ticket", "{}", 200)
	if string(ticket["enabled"]) != "false" {
		t.Fatal("weak secret enabled ticket")
	}
	updated := collaborationFields(t, f, "PATCH", path, `{"expected_revision":1,"content":"second"}`, 200)
	if string(updated["content"]) != `"second"` {
		t.Fatalf("solo content: %s", updated["content"])
	}
}

func TestRecoveredDraftRedactsMentionsAndAuthenticatesBeforeSidecar(t *testing.T) {
	t.Parallel()
	draftEpoch := uuid.NewString()
	missingEpoch := uuid.NewString()
	var privDocID atomic.Value
	var sidecarCalls atomic.Int32

	secret := "0123456789abcdef0123456789abcdef"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Baton-Collab", "1")
		if r.URL.Path == "/internal/draft" {
			sidecarCalls.Add(1)
			epoch := r.URL.Query().Get("epoch")
			if epoch == missingEpoch {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if epoch == draftEpoch {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = fmt.Fprintf(w, "Draft with [Private title](mention://doc/%s) inside", privDocID.Load().(string))
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = fmt.Fprintf(w, `[{"id":%q,"epoch":%q}]`, draftEpoch, draftEpoch)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	s := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.CollabURL = upstream.URL
		cfg.CollabSecret = secret
	}))
	client, csrf := loginClient(t, s)
	f := projectFixture{s, client, csrf, createStatusWorkspace(t, s, client, csrf)}
	rf := runAuthFixture{issueFixture: issueFixture{projectFixture: f}}
	rf.pat = createAccessToken(t, s, client, csrf, tokenPayload).Token

	privProj, _ := f.create(t, `{"name":"Private","visibility":"private"}`)
	privDoc := collaborationFields(t, f, "POST", "/api/docs", fmt.Sprintf(`{"title":"Private title","project_id":%q}`, privProj[1:]), 201)
	privDocID.Store(fieldID(t, privDoc["id"]))

	sharedDoc := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Shared","content":"hello"}`, 201)
	sharedID := fieldID(t, sharedDoc["id"])

	outsider, _ := rf.member(t, f.ws, "draft-reader@example.test", "member")

	// Mint an active run token to verify human authentication happens before calling Node.
	regBytes, _ := json.Marshal(protocol.RegisterRequest{
		MachineID: "m-draft", MachineName: "Draft host", BootID: uuid.New(), DaemonSecret: "daemon-secret-value",
		Runtimes: []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 1}},
	})
	regResp, regBody := rf.bearer(t, rf.pat, "POST", "/api/daemon/register", string(regBytes), f.ws.String())
	var registered protocol.RegisterResponse
	if regResp.StatusCode != 200 || json.Unmarshal([]byte(regBody), &registered) != nil {
		t.Fatalf("register = %d %s", regResp.StatusCode, regBody)
	}
	rt := registered.Runtimes[0]
	agentID := createAgent(t, f, fmt.Sprintf(`{"name":"DraftRunner","runtime_id":%q}`, rt.ID))
	_, _ = rf.create(t, fmt.Sprintf(`{"title":"RunTask","assignee":{"type":"agent","id":%q}}`, agentID))
	claimBytes, _ := json.Marshal(protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	claimResp, claimBody := rf.bearer(t, rf.pat, "POST", "/api/daemon/runs/claim", string(claimBytes), f.ws.String())
	if claimResp.StatusCode != 200 || json.Unmarshal([]byte(claimBody), &rf.bundle) != nil {
		t.Fatalf("claim = %d %s", claimResp.StatusCode, claimBody)
	}
	_ = db.New

	assertStandardJSON404 := func(name string, resp *http.Response, body string) {
		t.Helper()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404 (body=%q)", name, resp.StatusCode, body)
			return
		}
		var parsed struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed.Error.Code != "not_found" {
			t.Errorf("%s: expected JSON not_found error, got Content-Type=%q body=%q", name, resp.Header.Get("Content-Type"), body)
		}
	}

	// 1. Run token must be rejected before calling Node, with JSON 404.
	sidecarCalls.Store(0)
	runResp, runBody := rf.runRequest(t, "GET", "/api/docs/"+sharedID+"/recovered-drafts/"+draftEpoch, "")
	if got := sidecarCalls.Load(); got != 0 {
		t.Errorf("run token triggered %d Node draft requests before human user check, want 0", got)
	}
	assertStandardJSON404("run_token", runResp, runBody)

	// 2. Absent draft must return standard JSON 404 instead of plain text.
	missResp, missBody := collaborationRequest(t, outsider, "GET", "/api/docs/"+sharedID+"/recovered-drafts/"+missingEpoch, "")
	assertStandardJSON404("missing_draft", missResp, missBody)

	// 3. Recovered draft body must neutralize document mention labels.
	draftResp, draftBody := collaborationRequest(t, outsider, "GET", "/api/docs/"+sharedID+"/recovered-drafts/"+draftEpoch, "")
	if draftResp.StatusCode != http.StatusOK {
		t.Fatalf("recovered draft status = %d, body = %q", draftResp.StatusCode, draftBody)
	}
	if strings.Contains(draftBody, "Private title") {
		t.Errorf("recovered draft leaked private doc mention label: %q", draftBody)
	}
	wantDraft := fmt.Sprintf("Draft with [doc](mention://doc/%s) inside", privDocID.Load().(string))
	if draftBody != wantDraft {
		t.Errorf("recovered draft = %q, want %q", draftBody, wantDraft)
	}

	// 4. Collab-disabled server also returns standard JSON 404 on recovered-drafts.
	disabledDoc := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Plain"}`, 201)
	sDisabled := testutil.NewServer(t)
	c2, csrf2 := loginClient(t, sDisabled)
	fDisabled := projectFixture{sDisabled, c2, csrf2, createStatusWorkspace(t, sDisabled, c2, csrf2)}
	d2 := collaborationFields(t, fDisabled, "POST", "/api/docs", `{"title":"NoCollab"}`, 201)
	_ = disabledDoc
	disResp, disBody := collaborationRequest(t, fDisabled, "GET", "/api/docs/"+fieldID(t, d2["id"])+"/recovered-drafts/"+missingEpoch, "")
	assertStandardJSON404("collab_disabled", disResp, disBody)
}
