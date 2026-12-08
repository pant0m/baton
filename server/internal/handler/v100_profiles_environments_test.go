package handler_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/internal/testutil"
	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func daemonPATRequest(t *testing.T, f projectFixture, pat, method, path, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+pat)
	req.Header.Set("X-Workspace-ID", f.ws.String())
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(raw)
}

func TestV100RuntimeProfilesWireContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "v100-wire-member@example.test", "member")
	token := createAccessToken(t, f.server, f.projectFixture.client, f.projectFixture.csrf, tokenPayload)
	reg := testDaemonRegistration()
	rt := registerTestDaemon(t, f.projectFixture, token.Token, reg)
	if rt.ID == uuid.Nil {
		t.Fatal("expected registered daemon runtime")
	}

	kinds := agent.EngineKinds()
	if len(kinds) < 2 {
		t.Fatalf("expected >= 2 engine kinds, got %v", kinds)
	}
	familyA, familyB := kinds[0], kinds[1]

	secretVal := "sk-wire-secret-do-not-leak-777"
	createBody := fmt.Sprintf(`{
		"machine_id": %q,
		"name": "Enterprise Wrapper",
		"slug": "ent_wrap",
		"protocol_family": %q,
		"command_path": "/usr/local/bin/ent-wrap",
		"fixed_args": ["--flag", "one"],
		"env_overrides": {"Z_TOKEN": %q, "A_ENDPOINT": "https://api.internal"},
		"description": "Custom CLI profile"
	}`, reg.MachineID, familyA, secretVal)

	// Regular member cannot POST /api/runtime-profiles -> 403 forbidden.
	resp, body := collaborationRequest(t, member, "POST", "/api/runtime-profiles", createBody)
	assertStatusError(t, resp, body, 403, "forbidden", "")

	// Validation errors -> 400 "validation".
	for _, tc := range []struct {
		payload string
		field   string
	}{
		{fmt.Sprintf(`{"machine_id":%q,"name":"Bad","slug":"bad1","protocol_family":"unknown_xyz","command_path":"/bin/x"}`, reg.MachineID), "protocol_family"},
		{fmt.Sprintf(`{"machine_id":%q,"name":"Bad","slug":"bad2","protocol_family":%q,"command_path":"/bin/x","env_overrides":{"PATH":"/evil"}}`, reg.MachineID, familyA), "env_overrides"},
		{fmt.Sprintf(`{"machine_id":%q,"name":"Bad","slug":"bad3","protocol_family":%q,"command_path":"/bin/x","env_overrides":{"baton_token":"x"}}`, reg.MachineID, familyA), "env_overrides"},
		{fmt.Sprintf(`{"machine_id":%q,"name":"Bad","slug":"BAD_UPPER_SLUG!","protocol_family":%q,"command_path":"/bin/x"}`, reg.MachineID, familyA), "slug"},
	} {
		resp, body = collaborationRequest(t, f.projectFixture, "POST", "/api/runtime-profiles", tc.payload)
		assertStatusError(t, resp, body, 400, "validation", tc.field)
	}

	socket := openRealtime(t, f.projectFixture)

	// Owner creates profile -> 201 Created, env_keys sorted, raw secret never exposed.
	created := collaborationFields(t, f.projectFixture, "POST", "/api/runtime-profiles", createBody, 201)
	profileID := fieldID(t, created["id"])
	issueField(t, created, "runtime_key", `"prof_ent_wrap"`)
	issueField(t, created, "env_keys", `["A_ENDPOINT","Z_TOKEN"]`)
	if strings.Contains(string(mustMarshalMap(t, created)), secretVal) {
		t.Fatal("POST /api/runtime-profiles leaked raw env_overrides secret")
	}
	expectRealtime(t, socket, f.ws, service.EventRuntimeProfileChanged)

	// Member can GET /api/runtime-profiles -> {"profiles": [...]}.
	list := collaborationFields(t, member, "GET", "/api/runtime-profiles", "", 200)
	rows := attachmentRows(t, list["profiles"])
	if len(rows) != 1 || fieldID(t, rows[0]["id"]) != profileID {
		t.Fatalf("GET /api/runtime-profiles = %s", list["profiles"])
	}
	if strings.Contains(string(list["profiles"]), secretVal) {
		t.Fatal("GET /api/runtime-profiles leaked raw env_overrides secret")
	}

	// Immutable slug & protocol_family on PATCH -> 400 "validation".
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", "/api/runtime-profiles/"+profileID, `{"slug":"changed"}`)
	assertStatusError(t, resp, body, 400, "validation", "slug")
	resp, body = collaborationRequest(t, f.projectFixture, "PATCH", "/api/runtime-profiles/"+profileID, fmt.Sprintf(`{"protocol_family":%q}`, familyB))
	assertStatusError(t, resp, body, 400, "validation", "protocol_family")

	// Daemon resolves profiles with PAT + machine_id + daemon_secret.
	resp, body = daemonPATRequest(t, f.projectFixture, token.Token, "POST", "/api/daemon/runtime-profiles",
		fmt.Sprintf(`{"machine_id":%q,"daemon_secret":"wrong-daemon-secret-value"}`, reg.MachineID))
	assertStatusError(t, resp, body, 403, "forbidden", "")

	resp, body = daemonPATRequest(t, f.projectFixture, token.Token, "POST", "/api/daemon/runtime-profiles",
		fmt.Sprintf(`{"machine_id":%q,"daemon_secret":%q}`, reg.MachineID, reg.DaemonSecret))
	if resp.StatusCode != 200 {
		t.Fatalf("resolve daemon profiles = %d %s", resp.StatusCode, body)
	}
	var resolved protocol.ResolveDaemonRuntimeProfilesResponse
	if err := json.Unmarshal([]byte(body), &resolved); err != nil || len(resolved.Profiles) != 1 ||
		resolved.Profiles[0].RuntimeKey != "prof_ent_wrap" || resolved.Profiles[0].EnvOverrides["Z_TOKEN"] != secretVal {
		t.Fatalf("unexpected daemon resolved profiles: %+v (%v)", resolved, err)
	}

	// Malformed UUID on DELETE -> 404 not_found (via readResourceIDWith).
	resp, body = collaborationRequest(t, f.projectFixture, "DELETE", "/api/runtime-profiles/not-a-uuid", "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	// DELETE /api/runtime-profiles/{id} -> 200 {"deleted": true}.
	deleted := collaborationFields(t, f.projectFixture, "DELETE", "/api/runtime-profiles/"+profileID, "", 200)
	issueField(t, deleted, "deleted", "true")
}

func TestV100IssueEnvironmentsWireContract(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	token := createAccessToken(t, f.server, f.projectFixture.client, f.projectFixture.csrf, tokenPayload)
	reg := testDaemonRegistration()
	rt := registerTestDaemon(t, f.projectFixture, token.Token, reg)
	conn := openDaemon(t, f.projectFixture, token.Token, rt)

	_, createdIssue := f.create(t, `{"title":"Preview server task"}`)
	issueID := fieldID(t, createdIssue["id"])
	var identifier string
	if err := json.Unmarshal(createdIssue["identifier"], &identifier); err != nil {
		t.Fatal(err)
	}
	basePath := "/api/issues/" + identifier + "/environments"

	// 1. GET /api/issues/{issue}/environments queries daemon RPC for specs + DB for environments.
	waitList := startDaemonHTTP(t, f.projectFixture, "GET", basePath, "")
	reqID, _ := readDaemonRPC(t, conn, protocol.RPCEnvironmentListSpecs)
	answerDaemonRPC(t, conn, reqID, protocol.EnvironmentListSpecsResponse{
		Specs: []protocol.DeclaredEnvironmentSpec{
			{Name: "preview", Label: "Frontend Preview", Kind: "web", Command: "pnpm dev", Port: 5173},
		},
	})
	resp, body := waitList()
	listFields := projectFields(t, resp, body, 200)
	issueField(t, listFields, "environments", "[]")
	specs := attachmentRows(t, listFields["specs"])
	if len(specs) != 1 || string(specs[0]["name"]) != `"preview"` {
		t.Fatalf("GET environments specs = %s", listFields["specs"])
	}

	// 2. POST /api/issues/{issue}/environments/control dispatches RPC, upserts DB, emits realtime event.
	socket := openRealtime(t, f.projectFixture)
	waitCtrl := startDaemonHTTP(t, f.projectFixture, "POST", basePath+"/control", `{"action":"start","name":"preview"}`)
	reqID, params := readDaemonRPC(t, conn, protocol.RPCEnvironmentControl)
	var ctrlReq protocol.EnvironmentControlRequest
	if err := json.Unmarshal(params, &ctrlReq); err != nil || ctrlReq.Action != "start" || ctrlReq.Name != "preview" {
		t.Fatalf("unexpected RPC control params: %s (%v)", params, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	answerDaemonRPC(t, conn, reqID, protocol.EnvironmentControlResponse{
		Environment: protocol.IssueEnvironmentSnapshot{
			IssueID:      uuid.MustParse(issueID),
			RuntimeID:    rt.ID,
			LocalKey:     "preview",
			Name:         "preview",
			Label:        "Frontend Preview",
			Kind:         "web",
			URL:          "http://127.0.0.1:5173",
			Port:         5173,
			State:        "starting",
			LogExcerpt:   "starting vite...",
			Controllable: true,
			StartedAt:    &now,
		},
	})
	resp, body = waitCtrl()
	ctrlFields := projectFields(t, resp, body, 200)
	issueField(t, ctrlFields, "status", `"ok"`)
	envObj := nestedFields(t, ctrlFields["environment"])
	envID := fieldID(t, envObj["id"])
	issueField(t, envObj, "state", `"starting"`)
	issueField(t, envObj, "port", "5173")

	events := expectRealtime(t, socket, f.ws, service.EventIssueEnvironmentChanged)
	sameRealtimeJSON(t, events[0].Payload, []byte(fmt.Sprintf(`{"issue_id":%q}`, issueID)))

	// 3. Daemon pushes live transition starting -> running via POST /api/daemon/issues/{issue}/environments/report.
	reportBody, _ := json.Marshal(protocol.ReportIssueEnvironmentRequest{
		RuntimeID:  rt.ID,
		Generation: rt.Generation,
		Environment: protocol.IssueEnvironmentSnapshot{
			IssueID:      uuid.MustParse(issueID),
			RuntimeID:    rt.ID,
			LocalKey:     "preview",
			Name:         "preview",
			Label:        "Frontend Preview",
			Kind:         "web",
			URL:          "http://127.0.0.1:5173",
			Port:         5173,
			State:        "running",
			LogExcerpt:   "VITE ready in 120ms",
			Controllable: true,
			StartedAt:    &now,
		},
	})
	resp, body = daemonPATRequest(t, f.projectFixture, token.Token, "POST", "/api/daemon/issues/"+issueID+"/environments/report", string(reportBody))
	if resp.StatusCode != 200 {
		t.Fatalf("daemon report = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, socket, f.ws, service.EventIssueEnvironmentChanged)

	// 4. GET /api/issues/{issue}/environments/{envId}/logs fetches live logs via RPC, and malformed envId -> 404.
	resp, body = collaborationRequest(t, f.projectFixture, "GET", basePath+"/not-a-uuid/logs", "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	waitLogs := startDaemonHTTP(t, f.projectFixture, "GET", basePath+"/"+envID+"/logs", "")
	reqID, _ = readDaemonRPC(t, conn, protocol.RPCEnvironmentLogs)
	answerDaemonRPC(t, conn, reqID, protocol.EnvironmentLogsResponse{
		Logs:      "VITE v6.0 ready on http://127.0.0.1:5173\n",
		Truncated: false,
	})
	resp, body = waitLogs()
	logFields := projectFields(t, resp, body, 200)
	issueField(t, logFields, "environment_id", jsonString(envID))
	issueField(t, logFields, "name", `"preview"`)
	issueField(t, logFields, "logs", `"VITE v6.0 ready on http://127.0.0.1:5173\n"`)
	issueField(t, logFields, "truncated", "false")

	// 5. Close daemon WebSocket & advance server clock -> GET logs falls back to stored log_excerpt!
	_ = conn.Close()
	f.server.Clock.Advance(2 * time.Minute)
	fallback := collaborationFields(t, f.projectFixture, "GET", basePath+"/"+envID+"/logs", "", 200)
	issueField(t, fallback, "logs", `"VITE ready in 120ms"`)
	issueField(t, fallback, "truncated", "false")
	_ = testutil.InsertRuntime
}

func mustMarshalMap(t *testing.T, m map[string]json.RawMessage) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
