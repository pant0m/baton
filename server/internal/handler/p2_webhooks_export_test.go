package handler_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/config"
	"baton/server/internal/testutil"
	"baton/server/pkg/protocol"
)

func TestWebhooksCRUDSSRFOutboundDispatchAndInboundIMBot(t *testing.T) {
	t.Parallel()
	// 1. Default server (AllowPrivateWebhookURLs = false) blocks loopback/private target_url!
	strictFixture := newIssueFixture(t)
	resp, body := workspaceResourceRequest(t, strictFixture.client, strictFixture.server, strictFixture.ws, strictFixture.csrf,
		http.MethodPost, "/api/webhooks",
		`{"name":"Blocked Local","kind":"generic","target_url":"http://127.0.0.1:9999/hook","events":["issue:created"]}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_url")

	resp, body = workspaceResourceRequest(t, strictFixture.client, strictFixture.server, strictFixture.ws, strictFixture.csrf,
		http.MethodPost, "/api/webhooks",
		`{"name":"Blocked Metadata","kind":"generic","target_url":"http://169.254.169.254/latest/meta-data","events":["issue:created"]}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "target_url")

	// Also verify docker_worktree HTTP validation on strictFixture:
	projPath, _ := strictFixture.projectFixture.create(t, `{"name":"Docker Gate HTTP"}`)
	resp, body = workspaceResourceRequest(t, strictFixture.client, strictFixture.server, strictFixture.ws, strictFixture.csrf,
		http.MethodPost, "/api/projects"+projPath+"/resources",
		`{"kind":"local_directory","label":"Sandbox","ref":{"machine_id":"mac-1","path":"/tmp/repo","mode":"docker_worktree"}}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "mode")

	// 2. Server with AllowPrivateWebhookURLs = true for httptest webhook receivers.
	srv := testutil.NewServer(t, testutil.WithConfig(func(cfg *config.Config) {
		cfg.AllowPrivateWebhookURLs = true
	}))
	client, csrf := loginClient(t, srv)
	ws := createStatusWorkspace(t, srv, client, csrf)

	type capturedWebhook struct {
		kind      string
		event     string
		signature string
		body      []byte
	}
	var mu sync.Mutex
	var deliveries []capturedWebhook
	deliveredCh := make(chan capturedWebhook, 16)

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		item := capturedWebhook{
			kind:      strings.TrimPrefix(r.URL.Path, "/"),
			event:     r.Header.Get("X-Baton-Event"),
			signature: r.Header.Get("X-Baton-Signature-256"),
			body:      raw,
		}
		mu.Lock()
		deliveries = append(deliveries, item)
		mu.Unlock()
		select {
		case deliveredCh <- item:
		default:
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer receiver.Close()

	// Create 4 webhooks (generic, slack, feishu, telegram).
	var genericID, genericSecret, genericInboundToken string
	for _, kind := range []string{"generic", "slack", "feishu", "telegram"} {
		target := receiver.URL + "/" + kind
		if kind == "telegram" {
			target += "?chat_id=998877"
		}
		payload := fmt.Sprintf(`{"name":"Hook %s","kind":%q,"target_url":%q,"events":["issue:created","issue:updated","run:changed"]}`, kind, kind, target)
		cResp, cBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/webhooks", payload)
		if cResp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s webhook = %d %s", kind, cResp.StatusCode, cBody)
		}
		var created struct {
			Webhook struct {
				ID                 string `json:"id"`
				InboundTokenPrefix string `json:"inbound_token_prefix"`
				InboundPath        string `json:"inbound_path"`
			} `json:"webhook"`
			Secret       string `json:"secret"`
			InboundToken string `json:"inbound_token"`
			InboundURL   string `json:"inbound_url"`
		}
		if err := json.Unmarshal([]byte(cBody), &created); err != nil {
			t.Fatal(err)
		}
		if created.Secret == "" || !strings.HasPrefix(created.InboundToken, "bat_whk_") || len(created.InboundToken) != 48 {
			t.Fatalf("unexpected %s creation secrets: %+v", kind, created)
		}
		if kind == "generic" {
			genericID = created.Webhook.ID
			genericSecret = created.Secret
			genericInboundToken = created.InboundToken
		}

		// Test synchronous /test endpoint for each kind.
		tResp, tBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/webhooks/"+created.Webhook.ID+"/test", "")
		if tResp.StatusCode != http.StatusOK || !strings.Contains(tBody, `"last_delivery_status":200`) {
			t.Fatalf("test %s webhook = %d %s", kind, tResp.StatusCode, tBody)
		}
		// Ensure secret and full token never appear in GET / POST test responses!
		if strings.Contains(tBody, created.Secret) || strings.Contains(tBody, created.InboundToken) {
			t.Fatalf("secret or full inbound token leaked in webhook response: %s", tBody)
		}
	}

	// Verify GET /api/webhooks lists all 4 without secrets.
	lResp, lBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodGet, "/api/webhooks", "")
	if lResp.StatusCode != http.StatusOK || strings.Contains(lBody, genericSecret) || strings.Contains(lBody, genericInboundToken) {
		t.Fatalf("GET /api/webhooks leaked secret or failed: %d %s", lResp.StatusCode, lBody)
	}

	// Verify HMAC signature & format of each synchronous test delivery.
	mu.Lock()
	snapshot := append([]capturedWebhook(nil), deliveries...)
	mu.Unlock()
	if len(snapshot) != 4 {
		t.Fatalf("expected 4 synchronous test deliveries, got %d", len(snapshot))
	}
	for _, d := range snapshot {
		if !strings.Contains(string(d.body), "接力测试通知") {
			t.Fatalf("expected test notification in the default interface language: %s", d.body)
		}
		switch d.kind {
		case "generic":
			mac := hmac.New(sha256.New, []byte(genericSecret))
			mac.Write(d.body)
			wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
			if d.signature != wantSig {
				t.Fatalf("generic HMAC signature = %q, want %q", d.signature, wantSig)
			}
		case "slack":
			if !strings.Contains(string(d.body), `"blocks"`) {
				t.Fatalf("slack payload missing Block Kit blocks: %s", d.body)
			}
		case "feishu":
			if !strings.Contains(string(d.body), `"msg_type":"interactive"`) {
				t.Fatalf("feishu payload missing interactive card: %s", d.body)
			}
		case "telegram":
			if !strings.Contains(string(d.body), `"parse_mode":"Markdown"`) || !strings.Contains(string(d.body), `"chat_id":"998877"`) {
				t.Fatalf("telegram payload missing markdown or chat_id: %s", d.body)
			}
		}
	}
	// Drain channel before live inbound bot triggers issue:created.
	for len(deliveredCh) > 0 {
		<-deliveredCh
	}
	langResp, langBody := authRequest(t, client, srv, http.MethodPatch, "/api/me", `{"interface_language":"en"}`, csrf)
	if langResp.StatusCode != http.StatusOK {
		t.Fatalf("set owner's language = %d %s", langResp.StatusCode, langBody)
	}

	// 3. Inbound Bot Endpoint: invalid token -> 401; create_issue -> 201 + triggers outbound issue:created!
	badInResp, badInBody := authRequest(t, http.DefaultClient, srv, http.MethodPost,
		"/api/hooks/inbound/bat_whk_"+strings.Repeat("0", 40), `{"action":"create_issue","title":"x"}`, "")
	if badInResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid inbound token = %d %s, want 401", badInResp.StatusCode, badInBody)
	}

	inResp, inBody := authRequest(t, http.DefaultClient, srv, http.MethodPost,
		"/api/hooks/inbound/"+genericInboundToken,
		`{"action":"create_issue","title":"From Slack Bot","description":"Created via inbound webhook","priority":"high","extra_bot_field":"ignored"}`, "")
	if inResp.StatusCode != http.StatusCreated {
		t.Fatalf("inbound create_issue = %d %s, want 201", inResp.StatusCode, inBody)
	}
	var inCreated struct {
		OK         bool   `json:"ok"`
		Action     string `json:"action"`
		IssueID    string `json:"issue_id"`
		Identifier string `json:"identifier"`
	}
	if err := json.Unmarshal([]byte(inBody), &inCreated); err != nil || !inCreated.OK || inCreated.Identifier == "" {
		t.Fatalf("unexpected inbound create_issue response: %s", inBody)
	}

	// Wait for async outbound issue:created delivery!
	select {
	case ev := <-deliveredCh:
		if ev.event != "issue:created" || !strings.Contains(string(ev.body), "Issue created:") || !strings.Contains(string(ev.body), "From Slack Bot") {
			t.Fatalf("unexpected async outbound event: %+v %s", ev, ev.body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async outbound issue:created webhook")
	}

	// 4. Inbound approve_review & return_review on a project with a human review step!
	var meData struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_, meRaw := authRequest(t, client, srv, http.MethodGet, "/api/me", "", "")
	_ = json.Unmarshal([]byte(meRaw), &meData)

	wfPayload := fmt.Sprintf(`{
		"name":"Bot Review Flow",
		"steps":[
			{"status_key":"todo","handler":{"type":"none"}},
			{"status_key":"in_review","requires_review":true,"handler":{"type":"member","id":%q},"next_status_key":"done","back_status_key":"todo"},
			{"status_key":"done","handler":{"type":"none"}},
			{"status_key":"cancelled","handler":{"type":"none"}}
		]
	}`, meData.User.ID)
	wfResp, wfBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/workflows", wfPayload)
	if wfResp.StatusCode != http.StatusCreated {
		t.Fatalf("create review workflow = %d %s", wfResp.StatusCode, wfBody)
	}
	var wf struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(wfBody), &wf)

	prResp, prBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/projects", `{"name":"Reviewed Proj"}`)
	if prResp.StatusCode != http.StatusCreated {
		t.Fatalf("create project = %d %s", prResp.StatusCode, prBody)
	}
	var proj struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(prBody), &proj)

	swResp, swBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPut, "/api/projects/"+proj.ID+"/workflow",
		fmt.Sprintf(`{"workflow_id":%q}`, wf.ID))
	if swResp.StatusCode != http.StatusOK {
		t.Fatalf("switch project workflow = %d %s", swResp.StatusCode, swBody)
	}

	issResp, issBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":"Needs Bot Approval","project_id":%q,"status_key":"todo"}`, proj.ID))
	if issResp.StatusCode != http.StatusCreated {
		t.Fatalf("create reviewable issue = %d %s", issResp.StatusCode, issBody)
	}
	var revIssue struct {
		ID         string `json:"id"`
		Identifier string `json:"identifier"`
	}
	_ = json.Unmarshal([]byte(issBody), &revIssue)

	// Move to in_review (which requires review) with a delivery summary.
	mvResp, mvBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/issues/"+revIssue.Identifier+"/move",
		`{"status_key":"in_review","review_summary":"Initial implementation ready"}`)
	if mvResp.StatusCode != http.StatusOK {
		t.Fatalf("submit for review = %d %s", mvResp.StatusCode, mvBody)
	}

	// Inbound return_review sends issue back to todo!
	retResp, retBody := authRequest(t, http.DefaultClient, srv, http.MethodPost,
		"/api/hooks/inbound/"+genericInboundToken,
		fmt.Sprintf(`{"action":"return_review","issue":%q,"reason":"Add unit tests please"}`, revIssue.Identifier), "")
	if retResp.StatusCode != http.StatusOK || !strings.Contains(retBody, `"action":"return_review"`) {
		t.Fatalf("inbound return_review = %d %s", retResp.StatusCode, retBody)
	}
	_, checkBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodGet, "/api/issues/"+revIssue.Identifier, "")
	if !strings.Contains(checkBody, `"status_key":"todo"`) {
		t.Fatalf("expected issue returned to todo, got %s", checkBody)
	}

	// Re-submit with updated summary, then approve_review via inbound bot -> moves to done!
	mvResp, mvBody = workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPost, "/api/issues/"+revIssue.Identifier+"/move",
		`{"status_key":"in_review","review_summary":"Added comprehensive unit tests"}`)
	if mvResp.StatusCode != http.StatusOK {
		t.Fatalf("resubmit for review = %d %s", mvResp.StatusCode, mvBody)
	}
	appResp, appBody := authRequest(t, http.DefaultClient, srv, http.MethodPost,
		"/api/hooks/inbound/"+genericInboundToken,
		fmt.Sprintf(`{"action":"approve_review","issue":%q}`, revIssue.Identifier), "")
	if appResp.StatusCode != http.StatusOK || !strings.Contains(appBody, `"action":"approve_review"`) {
		t.Fatalf("inbound approve_review = %d %s", appResp.StatusCode, appBody)
	}
	_, checkBody = workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodGet, "/api/issues/"+revIssue.Identifier, "")
	if !strings.Contains(checkBody, `"status_key":"done"`) {
		t.Fatalf("expected issue approved to done, got %s", checkBody)
	}

	// PATCH disable + DELETE webhook.
	pResp, pBody := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodPatch, "/api/webhooks/"+genericID, `{"enabled":false,"name":"Disabled Generic"}`)
	if pResp.StatusCode != http.StatusOK || !strings.Contains(pBody, `"enabled":false`) {
		t.Fatalf("PATCH webhook = %d %s", pResp.StatusCode, pBody)
	}
	disabledIn, _ := authRequest(t, http.DefaultClient, srv, http.MethodPost,
		"/api/hooks/inbound/"+genericInboundToken, `{"action":"create_issue","title":"Should fail"}`, "")
	if disabledIn.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled webhook inbound = %d, want 401", disabledIn.StatusCode)
	}
	dResp, _ := workspaceResourceRequest(t, client, srv, ws, csrf, http.MethodDelete, "/api/webhooks/"+genericID, "")
	if dResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE webhook = %d, want 204", dResp.StatusCode)
	}
}

func TestRunReplayExportHTMLAndMermaidXSSSafety(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	daemonReq := func(path string, input any) (*http.Response, string) {
		t.Helper()
		var bodyStr string
		switch v := input.(type) {
		case string:
			bodyStr = v
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			bodyStr = string(raw)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+path, strings.NewReader(bodyStr))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Token)
		req.Header.Set("X-Workspace-ID", f.ws.String())
		return performAuthRequest(t, http.DefaultClient, req, "")
	}
	regResp, regBody := daemonReq("/api/daemon/register", protocol.RegisterRequest{
		MachineID:    "machine-export-01",
		MachineName:  "Export Test Machine",
		BootID:       uuid.New(),
		DaemonSecret: "daemon-secret-export",
		Runtimes:     []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 2}},
	})
	var registered protocol.RegisterResponse
	if regResp.StatusCode != http.StatusOK || json.Unmarshal([]byte(regBody), &registered) != nil || len(registered.Runtimes) != 1 {
		t.Fatalf("daemon register = %d %s", regResp.StatusCode, regBody)
	}
	runtimeID := registered.Runtimes[0].ID.String()
	gen := registered.Runtimes[0].Generation
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"ReplayAgent","runtime_id":%q}`, runtimeID))

	// Create an issue with an XSS payload in its title.
	xssTitle := `Fix <script>alert("xss")</script> & "mermaid"[inject]`
	issResp, issBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		http.MethodPost, "/api/issues",
		fmt.Sprintf(`{"title":%q,"status_key":"in_progress","assignee":{"type":"agent","id":%q}}`, xssTitle, agentID))
	if issResp.StatusCode != http.StatusCreated {
		t.Fatalf("create XSS issue = %d %s", issResp.StatusCode, issBody)
	}

	// Claim, start, ingest events (including XSS payload in message and tool call), report usage, and finish.
	claimResp, claimBody := daemonReq("/api/daemon/runs/claim",
		fmt.Sprintf(`{"runtime_id":%q,"generation":%d}`, runtimeID, gen))
	if claimResp.StatusCode != http.StatusOK {
		t.Fatalf("claim = %d %s", claimResp.StatusCode, claimBody)
	}
	var bundle protocol.RunExecutionBundle
	if err := json.Unmarshal([]byte(claimBody), &bundle); err != nil {
		t.Fatal(err)
	}
	runID := bundle.Run.ID.String()

	daemonReq("/api/daemon/runs/"+runID+"/start",
		fmt.Sprintf(`{"runtime_id":%q,"generation":%d}`, runtimeID, gen))

	eventsReq := protocol.EventsBatchRequest{
		RuntimeID:  uuid.MustParse(runtimeID),
		Generation: gen,
		Events: []protocol.RunEventItem{
			{
				Seq:       1,
				Kind:      protocol.EventKindMessage,
				Payload:   protocol.RawJSON(protocol.Delta(`Hello <img src=x onerror=alert(1)> world`)),
				CreatedAt: time.Now().UTC(),
			},
			{
				Seq:  2,
				Kind: protocol.EventKindToolStart,
				Payload: protocol.RawJSON(protocol.ToolEventPayload{
					CallID: "call-1",
					Name:   `bash"><script>evil()</script>`,
					Args:   json.RawMessage(`{"cmd":"echo <script>boom</script>"}`),
				}),
				CreatedAt: time.Now().UTC(),
			},
			{
				Seq:  3,
				Kind: protocol.EventKindToolEnd,
				Payload: protocol.RawJSON(protocol.ToolEventPayload{
					CallID: "call-1",
					Name:   `bash"><script>evil()</script>`,
					Result: json.RawMessage(`{"stdout":"ok"}`),
				}),
				CreatedAt: time.Now().UTC(),
			},
		},
	}
	evResp, evBody := daemonReq("/api/daemon/runs/"+runID+"/events", eventsReq)
	if evResp.StatusCode != http.StatusOK {
		t.Fatalf("ingest events = %d %s", evResp.StatusCode, evBody)
	}

	cost := 0.0125
	usageReq := protocol.UsageReportRequest{
		RuntimeID:  uuid.MustParse(runtimeID),
		Generation: gen,
		Usage: []protocol.UsageSnapshot{{
			Provider: "anthropic", Model: "sonnet-4", InputTokens: 1200, OutputTokens: 350, TotalTokens: 1550, CostUSD: &cost, ObservationSeq: 1,
		}},
	}
	daemonReq("/api/daemon/runs/"+runID+"/usage", usageReq)

	daemonReq("/api/daemon/runs/"+runID+"/finish",
		fmt.Sprintf(`{"runtime_id":%q,"generation":%d,"outcome":"completed","branch_name":"baton/agent/bat-1","pr_url":"https://github.com/acme/repo/pull/9"}`, runtimeID, gen))

	// 1. Export HTML (default format).
	htmlResp, htmlBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		http.MethodGet, "/api/runs/"+runID+"/export", "")
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("export html = %d %s", htmlResp.StatusCode, htmlBody)
	}
	if ct := htmlResp.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/html; charset=utf-8", ct)
	}
	if csp := htmlResp.Header.Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'unsafe-inline'" {
		t.Fatalf("CSP = %q", csp)
	}
	wantDisp := fmt.Sprintf(`attachment; filename="baton-run-%s.html"`, runID[:8])
	if disp := htmlResp.Header.Get("Content-Disposition"); disp != wantDisp {
		t.Fatalf("Content-Disposition = %q, want %q", disp, wantDisp)
	}
	if strings.Contains(htmlBody, "<script>") || strings.Contains(htmlBody, "<img src=x") {
		t.Fatalf("XSS payload was not HTML-escaped in exported replay:\n%s", htmlBody)
	}
	if !strings.Contains(htmlBody, "&lt;script&gt;") || !strings.Contains(htmlBody, "prefers-color-scheme: dark") || !strings.Contains(htmlBody, "$0.0125") {
		t.Fatalf("HTML replay missing escaped text, dark mode styles, or usage cost:\n%s", htmlBody)
	}

	t.Run("offline summary", func(t *testing.T) {
		if !strings.Contains(htmlBody, "<ol") || strings.Contains(htmlBody, "flowchart TD") {
			t.Fatal("HTML replay must display the run flow as ordered visual steps")
		}
	})
	t.Run("Chinese replay", func(t *testing.T) {
		resp, body := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
			http.MethodGet, "/api/runs/"+runID+"/export?format=html&language=zh-CN", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Chinese replay = %d", resp.StatusCode)
		}
		for _, label := range []string{`lang="zh-CN"`, "运行回放", "已完成", "模型用量", "运行流程", "工具调用", "事件时间线", "费用"} {
			if !strings.Contains(body, label) {
				t.Errorf("missing %q", label)
			}
		}
	})
	// 2. Export Mermaid.
	mmdResp, mmdBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		http.MethodGet, "/api/runs/"+runID+"/export?format=mermaid", "")
	if mmdResp.StatusCode != http.StatusOK || mmdResp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("export mermaid = %d (%s) %s", mmdResp.StatusCode, mmdResp.Header.Get("Content-Type"), mmdBody)
	}
	if !strings.HasPrefix(mmdBody, "flowchart TD\n") || !strings.Contains(mmdBody, "trigger --> agent") || !strings.Contains(mmdBody, "tool_1 --> outcome") {
		t.Fatalf("unexpected mermaid diagram:\n%s", mmdBody)
	}
	if strings.Contains(mmdBody, "<script>") {
		t.Fatalf("raw HTML script tag appeared in mermaid output:\n%s", mmdBody)
	}

	// 3. Invalid format returns 400 validation.
	badResp, badBody := workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		http.MethodGet, "/api/runs/"+runID+"/export?format=pdf", "")
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "format")
	badResp, badBody = workspaceResourceRequest(t, f.client, f.server, f.ws, f.csrf,
		http.MethodGet, "/api/runs/"+runID+"/export?format=html&language=unknown", "")
	assertStatusError(t, badResp, badBody, http.StatusBadRequest, "validation", "language")
}
