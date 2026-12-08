package handler_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func TestV100Phase5DashboardRuntimeMetricsAndModelPricingHTTP(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	memberFixture, _ := f.member(t, f.ws, "phase5-http-member@example.com", "member")
	adminFixture, _ := f.member(t, f.ws, "phase5-http-admin@example.com", "admin")

	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	kinds := agent.EngineKinds()
	regBody, err := json.Marshal(service.RegisterRuntimesInput{
		MachineID:    "http-phase5-machine",
		MachineName:  "Phase 5 HTTP Host",
		BootID:       uuid.New(),
		DaemonSecret: "phase5-http-daemon-secret-9999",
		Runtimes: []service.RegisterRuntimeInput{
			{CLIKind: kinds[0]},
			{CLIKind: kinds[1]},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	regReq, _ := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+"/api/daemon/register", strings.NewReader(string(regBody)))
	regReq.Header.Set("Content-Type", "application/json")
	regReq.Header.Set("Authorization", "Bearer "+pat)
	regReq.Header.Set("X-Workspace-ID", f.ws.String())
	regHTTPResp, regRaw := performAuthRequest(t, http.DefaultClient, regReq, "")
	if regHTTPResp.StatusCode != http.StatusOK {
		t.Fatalf("register runtimes = %d %s", regHTTPResp.StatusCode, regRaw)
	}
	var regOut service.RegisterRuntimesResult
	_ = json.Unmarshal([]byte(regRaw), &regOut)
	rtA, rtB := regOut.Runtimes[0], regOut.Runtimes[1]

	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Analytics Agent","runtime_id":%q}`, rtA.ID))
	agentBetaID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Quota Agent","runtime_id":%q}`, rtB.ID))

	daemonJSON := func(method, path string, payload any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+pat)
		req.Header.Set("X-Workspace-ID", f.ws.String())
		resp, body := performAuthRequest(t, http.DefaultClient, req, "")
		return resp.StatusCode, body
	}

	// Run 1: completed on rtA
	f.create(t, fmt.Sprintf(`{"title":"Analytics Completed","assignee":{"type":"agent","id":%q}}`, agentID))
	code, claimBody := daemonJSON("POST", "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rtA.ID, Generation: rtA.Generation})
	if code != http.StatusOK {
		t.Fatalf("claim rtA = %d %s", code, claimBody)
	}
	var bundleA protocol.RunExecutionBundle
	_ = json.Unmarshal([]byte(claimBody), &bundleA)
	daemonJSON("POST", "/api/daemon/runs/"+bundleA.Run.ID.String()+"/start", protocol.StartRunRequest{RuntimeID: rtA.ID, Generation: rtA.Generation})
	rawCost := 0.20
	daemonJSON("POST", "/api/daemon/runs/"+bundleA.Run.ID.String()+"/usage", protocol.UsageReportRequest{
		RuntimeID:  rtA.ID,
		Generation: rtA.Generation,
		Usage: []protocol.UsageSnapshot{{
			Provider: "vendor-alpha", Model: "llm-sonnet-pro",
			InputTokens: 500_000, OutputTokens: 200_000, TotalTokens: 700_000, CostUSD: &rawCost,
		}},
	})
	f.server.Clock.Advance(3 * time.Second)
	daemonJSON("POST", "/api/daemon/runs/"+bundleA.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rtA.ID, Generation: rtA.Generation, Outcome: "completed",
	})

	// Run 2: failed with quota_exceeded on rtB (auto-records 5h rate-limit window!)
	f.create(t, fmt.Sprintf(`{"title":"Analytics Quota Fail","assignee":{"type":"agent","id":%q}}`, agentBetaID))
	code, claimBodyB := daemonJSON("POST", "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rtB.ID, Generation: rtB.Generation})
	if code != http.StatusOK {
		t.Fatalf("claim rtB = %d %s", code, claimBodyB)
	}
	var bundleB protocol.RunExecutionBundle
	_ = json.Unmarshal([]byte(claimBodyB), &bundleB)
	daemonJSON("POST", "/api/daemon/runs/"+bundleB.Run.ID.String()+"/start", protocol.StartRunRequest{RuntimeID: rtB.ID, Generation: rtB.Generation})
	daemonJSON("POST", "/api/daemon/runs/"+bundleB.Run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: rtB.ID, Generation: rtB.Generation, Outcome: "failed", FailureKind: "permanent", FailureCode: "quota_exceeded",
	})

	// Custom model pricing: member forbidden on PUT, admin allowed on PUT & DELETE!
	resp, body := collaborationRequest(t, memberFixture, "PUT", "/api/usage/model-pricing",
		`{"provider":"vendor-alpha","model":"llm-sonnet-pro","input_per_1m":4,"output_per_1m":10,"cache_read_per_1m":0,"cache_write_per_1m":0}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	pricingFields := collaborationFields(t, adminFixture, "PUT", "/api/usage/model-pricing",
		`{"provider":"vendor-alpha","model":"llm-sonnet-pro","input_per_1m":4,"output_per_1m":10,"cache_read_per_1m":0,"cache_write_per_1m":0}`, http.StatusOK)
	pricingID := fieldID(t, nestedFields(t, pricingFields["pricing"])["id"])

	listPricings := collaborationFields(t, memberFixture, "GET", "/api/usage/model-pricing", "", http.StatusOK)
	if len(attachmentRows(t, listPricings["pricings"])) != 1 {
		t.Fatalf("expected 1 model pricing row, got %s", listPricings["pricings"])
	}

	// Dashboard summary: 500k * $4/1M ($2.00) + 200k * $10/1M ($2.00) = $4.00!
	resp, dashBody := collaborationRequest(t, f.projectFixture, "GET", "/api/dashboard/summary?range=7d", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/dashboard/summary = %d %s", resp.StatusCode, dashBody)
	}
	var dash service.DashboardSummary
	if err := json.Unmarshal([]byte(dashBody), &dash); err != nil {
		t.Fatal(err)
	}
	if dash.Range != "7d" || len(dash.Daily) != 7 || dash.Totals.RunCount != 2 ||
		dash.Totals.CompletedRuns != 1 || dash.Totals.FailedRuns != 1 ||
		math.Abs(dash.Totals.CostUSD-4.0) > 1e-6 || len(dash.ErrorsByCategory) != 1 || dash.ErrorsByCategory[0].Category != "quota_exceeded" {
		t.Fatalf("unexpected dashboard summary: %+v", dash)
	}

	badResp, badBody := collaborationRequest(t, f.projectFixture, "GET", "/api/dashboard/summary?range=invalid", "")
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "range")

	// Runtime metrics (scope=runtime vs scope=machine) & PUT rate-limits permissions.
	resp, metricsBody := collaborationRequest(t, f.projectFixture, "GET", "/api/runtimes/"+rtB.ID.String()+"/metrics?days=14&scope=runtime", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET runtime metrics = %d %s", resp.StatusCode, metricsBody)
	}
	var metricsB service.RuntimeMetricsResult
	_ = json.Unmarshal([]byte(metricsBody), &metricsB)
	if metricsB.Days != 14 || len(metricsB.Daily) != 14 || len(metricsB.RateLimits) != 1 || metricsB.RateLimits[0].WindowKind != "5h" {
		t.Fatalf("unexpected runtime B metrics: %+v", metricsB)
	}

	resp, machineBody := collaborationRequest(t, f.projectFixture, "GET", "/api/runtimes/"+rtA.ID.String()+"/metrics?days=14&scope=machine", "")
	var metricsMach service.RuntimeMetricsResult
	_ = json.Unmarshal([]byte(machineBody), &metricsMach)
	var machCost float64
	for _, d := range metricsMach.Daily {
		machCost += d.CostUSD
	}
	if resp.StatusCode != http.StatusOK || math.Abs(machCost-4.0) > 1e-6 {
		t.Fatalf("expected machine metrics override cost $4.00, got %f (%s)", machCost, machineBody)
	}

	// Unrelated member cannot PUT rate-limits on owner's runtime; admin and owner can!
	resp, body = collaborationRequest(t, memberFixture, "PUT", "/api/runtimes/"+rtA.ID.String()+"/rate-limits",
		`{"windows":[{"window_kind":"7d","utilization_pct":45.5,"detail":"weekly cap"}]}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	collaborationFields(t, adminFixture, "PUT", "/api/runtimes/"+rtA.ID.String()+"/rate-limits",
		`{"windows":[{"window_kind":"7d","utilization_pct":45.5,"detail":"weekly cap"}]}`, http.StatusOK)

	delResp, delBody := collaborationRequest(t, adminFixture, "DELETE", "/api/usage/model-pricing/"+pricingID, "")
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE model-pricing = %d %s", delResp.StatusCode, delBody)
	}
}

func TestV100Phase5SecurityEncryptionPrivateProjectsAndInvitesHTTP(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	creatorFixture, _ := f.member(t, f.ws, "http-creator@example.com", "member")
	teammateFixture, teammateID := f.member(t, f.ws, "http-teammate@example.com", "member")
	outsiderFixture, outsiderID := f.member(t, f.ws, "http-outsider@example.com", "member")
	adminFixture, _ := f.member(t, f.ws, "http-admin@example.com", "admin")

	// --- 1. Envelope Encryption, Online Rotation & Non-Owner Run Event Redaction ---
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())

	secretVal := "vault-http-secret-token-778899"
	agentID := createAgent(t, adminFixture, fmt.Sprintf(`{"name":"Secure Runner","runtime_id":%q,"env_vars":{"APP_VAULT_SECRET":%q}}`, rt.ID, secretVal))

	var rawEnv string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT env_vars::text FROM agents WHERE id = $1`, agentID).Scan(&rawEnv); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawEnv, secretVal) {
		t.Fatalf("agents.env_vars stored plaintext secret: %s", rawEnv)
	}

	// GET /api/security/encryption: member 403, admin 200, owner 200
	resp, body := collaborationRequest(t, creatorFixture, "GET", "/api/security/encryption", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	encFields := collaborationFields(t, adminFixture, "GET", "/api/security/encryption", "", http.StatusOK)
	issueField(t, encFields, "active_key_version", "1")
	issueField(t, encFields, "encrypted_secret_count", "1")

	// POST /api/security/rotate-dek: admin 403 (Owner-only!), owner 200!
	resp, body = collaborationRequest(t, adminFixture, "POST", "/api/security/rotate-dek", `{}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	rotFields := collaborationFields(t, f.projectFixture, "POST", "/api/security/rotate-dek", `{}`, http.StatusOK)
	issueField(t, rotFields, "active_key_version", "2")
	issueField(t, rotFields, "retired_key_count", "1")
	issueField(t, rotFields, "reencrypted_count", "1")

	// Claim run after rotation and verify daemon still receives decrypted plaintext secret!
	f.create(t, fmt.Sprintf(`{"title":"Encrypted Run","assignee":{"type":"agent","id":%q}}`, agentID))
	daemonCall := func(path string, payload any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequestWithContext(t.Context(), "POST", f.server.URL+path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+pat)
		req.Header.Set("X-Workspace-ID", f.ws.String())
		r, b := performAuthRequest(t, http.DefaultClient, req, "")
		return r.StatusCode, b
	}
	code, claimRaw := daemonCall("/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	if code != http.StatusOK {
		t.Fatalf("claim = %d %s", code, claimRaw)
	}
	var bundle protocol.RunExecutionBundle
	_ = json.Unmarshal([]byte(claimRaw), &bundle)
	if bundle.Agent.EnvVars["APP_VAULT_SECRET"] != secretVal {
		t.Fatalf("expected decrypted secret %q after DEK rotation, got %+v", secretVal, bundle.Agent.EnvVars)
	}

	daemonCall("/api/daemon/runs/"+bundle.Run.ID.String()+"/start", protocol.StartRunRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	daemonCall("/api/daemon/runs/"+bundle.Run.ID.String()+"/events", protocol.EventsBatchRequest{
		RuntimeID:  rt.ID,
		Generation: rt.Generation,
		Events: []protocol.RunEventItem{
			{Seq: 1, Kind: "message", Payload: json.RawMessage(fmt.Sprintf(`{"type":"delta","delta":"Authenticating with %s"}`, secretVal))},
			{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"tc1","name":"http","args":{"password":"raw-db-password-42","headers":"Bearer jwt_secret_abc","llm_key":"sk-proj1234567890"}}`)},
		},
	})

	// Owner sees unredacted events; non-owner member & admin see [REDACTED_SECRET] and [REDACTED]!
	_, ownerEvBody := collaborationRequest(t, f.projectFixture, "GET", "/api/runs/"+bundle.Run.ID.String()+"/events", "")
	if !strings.Contains(ownerEvBody, secretVal) || !strings.Contains(ownerEvBody, "raw-db-password-42") {
		t.Fatalf("owner expected unredacted run events, got %s", ownerEvBody)
	}
	for _, viewer := range []projectFixture{creatorFixture, adminFixture} {
		_, redactedBody := collaborationRequest(t, viewer, "GET", "/api/runs/"+bundle.Run.ID.String()+"/events", "")
		for _, leaked := range []string{secretVal, "raw-db-password-42", "jwt_secret_abc", "sk-proj1234567890"} {
			if strings.Contains(redactedBody, leaked) {
				t.Fatalf("non-owner run events leaked %q: %s", leaked, redactedBody)
			}
		}
		if !strings.Contains(redactedBody, "[REDACTED_SECRET]") || !strings.Contains(redactedBody, "[REDACTED]") {
			t.Fatalf("expected redaction markers in non-owner run events: %s", redactedBody)
		}
	}

	// --- 2. Private Projects Member Isolation across /api/projects, /api/issues, /api/docs, /api/search ---
	privProjFields := collaborationFields(t, creatorFixture, "POST", "/api/projects",
		`{"name":"Classified Initiative","description":"ProjectCodenameOmega","visibility":"private"}`, http.StatusCreated)
	privProjID := fieldID(t, privProjFields["id"])
	issueField(t, privProjFields, "visibility", `"private"`)
	issueField(t, privProjFields, "member_count", "1")

	creatorIssues := issueFixture{creatorFixture}
	privIssuePath, privIssueFields := creatorIssues.create(t, fmt.Sprintf(`{"title":"ProjectCodenameOmega Issue","project_id":%q}`, privProjID))
	privIssueIdent := teamModeString(t, privIssueFields["identifier"])
	creatorIssues.createComment(t, privIssuePath+"/comments", `{"body":"ProjectCodenameOmega secret comment"}`)
	privDocFields := collaborationFields(t, creatorFixture, "POST", "/api/docs",
		fmt.Sprintf(`{"title":"ProjectCodenameOmega Doc","content":"Confidential doc","project_id":%q}`, privProjID), http.StatusCreated)
	privDocID := fieldID(t, privDocFields["id"])

	// Outsider is isolated from all 4 read surfaces and forbidden from managing members.
	outProjs := collaborationFields(t, outsiderFixture, "GET", "/api/projects", "", http.StatusOK)
	if strings.Contains(string(outProjs["projects"]), privProjID) {
		t.Fatalf("outsider saw private project in list: %s", outProjs["projects"])
	}
	for _, getPath := range []string{
		"/api/projects/" + privProjID,
		"/api/projects/" + privProjID + "/members",
		"/api/issues/" + privIssueIdent,
		"/api/docs/" + privDocID,
	} {
		r, b := collaborationRequest(t, outsiderFixture, "GET", getPath, "")
		assertStatusError(t, r, b, http.StatusNotFound, "not_found", "")
	}
	outIssues := collaborationFields(t, outsiderFixture, "GET", "/api/issues", "", http.StatusOK)
	if strings.Contains(string(outIssues["issues"]), privIssueIdent) {
		t.Fatalf("outsider saw private issue in list: %s", outIssues["issues"])
	}
	outDocs := collaborationFields(t, outsiderFixture, "GET", "/api/docs", "", http.StatusOK)
	if strings.Contains(string(outDocs["docs"]), privDocID) {
		t.Fatalf("outsider saw private doc in list: %s", outDocs["docs"])
	}
	outSearch := collaborationFields(t, outsiderFixture, "GET", "/api/search?q=ProjectCodenameOmega", "", http.StatusOK)
	if len(attachmentRows(t, outSearch["results"])) != 0 {
		t.Fatalf("outsider saw private search results: %s", outSearch["results"])
	}
	// Outsider receives 404 (not 403) so private project existence is not leaked.
	rNotFound, bNotFound := collaborationRequest(t, outsiderFixture, "POST", "/api/projects/"+privProjID+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, teammateID))
	assertStatusError(t, rNotFound, bNotFound, http.StatusNotFound, "not_found", "")

	// Creator adds teammate -> teammate sees all 4 surfaces!
	collaborationFields(t, creatorFixture, "POST", "/api/projects/"+privProjID+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, teammateID), http.StatusCreated)
	// A non-lead member inside the private project can see it, so trying to manage membership gets 403.
	rForbid, bForbid := collaborationRequest(t, teammateFixture, "POST", "/api/projects/"+privProjID+"/members",
		fmt.Sprintf(`{"user_id":%q,"role":"member"}`, outsiderID))
	assertStatusError(t, rForbid, bForbid, http.StatusForbidden, "forbidden", "")
	teamSearch := collaborationFields(t, teammateFixture, "GET", "/api/search?q=ProjectCodenameOmega", "", http.StatusOK)
	if len(attachmentRows(t, teamSearch["results"])) != 4 {
		t.Fatalf("teammate expected 4 search results, got %s", teamSearch["results"])
	}
	membersResp := collaborationFields(t, teammateFixture, "GET", "/api/projects/"+privProjID+"/members", "", http.StatusOK)
	if len(attachmentRows(t, membersResp["members"])) != 2 {
		t.Fatalf("expected 2 project members, got %s", membersResp["members"])
	}

	// The workspace owner can see the private project, issue and issue comment.
	ownerSearch := collaborationFields(t, f.projectFixture, "GET", "/api/search?q=ProjectCodenameOmega", "", http.StatusOK)
	if len(attachmentRows(t, ownerSearch["results"])) != 3 || strings.Contains(string(ownerSearch["results"]), privDocID) {
		t.Fatalf("owner expected only 3 non-document search results, got %s", ownerSearch["results"])
	}

	// Remove teammate -> 204 No Content, access revoked!
	delMemResp, delMemBody := collaborationRequest(t, creatorFixture, "DELETE", "/api/projects/"+privProjID+"/members/"+teammateID.String(), "")
	if delMemResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE project member = %d %s", delMemResp.StatusCode, delMemBody)
	}
	rAfter, bAfter := collaborationRequest(t, teammateFixture, "GET", "/api/projects/"+privProjID, "")
	assertStatusError(t, rAfter, bAfter, http.StatusNotFound, "not_found", "")

	// --- 3. Multi-use & Unlimited Workspace Invite Shortlinks ---
	badInvResp, badInvBody := collaborationRequest(t, f.projectFixture, "POST", "/api/workspace/invites", `{"role":"member","max_uses":-1}`)
	assertStatusError(t, badInvResp, badInvBody, http.StatusBadRequest, "validation", "max_uses")

	multiCreated := collaborationFields(t, f.projectFixture, "POST", "/api/workspace/invites", `{"role":"member","max_uses":5}`, http.StatusCreated)
	multiInvite := nestedFields(t, multiCreated["invite"])
	issueField(t, multiInvite, "max_uses", "5")
	issueField(t, multiInvite, "use_count", "0")
	multiToken := strings.TrimPrefix(teamModeString(t, multiCreated["invite_url"]), realtimeOrigin+"/invite/")

	for i := 1; i <= 5; i++ {
		uClient, uCSRF := loginClientForEmail(t, f.server, fmt.Sprintf("http-multi-%d@example.com", i))
		accResp, accBody := authRequest(t, uClient, f.server, "POST", "/api/invites/"+multiToken+"/accept", "", uCSRF)
		if accResp.StatusCode != http.StatusOK {
			t.Fatalf("multi invite accept #%d = %d %s", i, accResp.StatusCode, accBody)
		}
	}
	pubResp, pubBody := authRequest(t, http.DefaultClient, f.server, "GET", "/api/invites/"+multiToken, "", "")
	pubFields := nestedFields(t, projectFields(t, pubResp, pubBody, http.StatusOK)["invite"])
	issueField(t, pubFields, "status", `"accepted"`)
	issueField(t, pubFields, "use_count", "5")

	sixthClient, sixthCSRF := loginClientForEmail(t, f.server, "http-multi-6@example.com")
	sixthResp, sixthBody := authRequest(t, sixthClient, f.server, "POST", "/api/invites/"+multiToken+"/accept", "", sixthCSRF)
	assertStatusError(t, sixthResp, sixthBody, http.StatusConflict, "invite_unavailable", "")

	unlimCreated := collaborationFields(t, f.projectFixture, "POST", "/api/workspace/invites", `{"role":"member","max_uses":0}`, http.StatusCreated)
	unlimInvite := nestedFields(t, unlimCreated["invite"])
	issueField(t, unlimInvite, "max_uses", "null")
	unlimToken := strings.TrimPrefix(teamModeString(t, unlimCreated["invite_url"]), realtimeOrigin+"/invite/")
	for i := 1; i <= 2; i++ {
		uClient, uCSRF := loginClientForEmail(t, f.server, fmt.Sprintf("http-unlim-%d@example.com", i))
		accResp, accBody := authRequest(t, uClient, f.server, "POST", "/api/invites/"+unlimToken+"/accept", "", uCSRF)
		if accResp.StatusCode != http.StatusOK {
			t.Fatalf("unlimited invite accept #%d = %d %s", i, accResp.StatusCode, accBody)
		}
	}
	pubUnlimResp, pubUnlimBody := authRequest(t, http.DefaultClient, f.server, "GET", "/api/invites/"+unlimToken, "", "")
	pubUnlimFields := nestedFields(t, projectFields(t, pubUnlimResp, pubUnlimBody, http.StatusOK)["invite"])
	issueField(t, pubUnlimFields, "status", `"pending"`)
	issueField(t, pubUnlimFields, "max_uses", "null")
	issueField(t, pubUnlimFields, "use_count", "2")
}
