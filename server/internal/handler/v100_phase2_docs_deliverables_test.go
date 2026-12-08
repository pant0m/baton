package handler_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func rawAuthedGetNoRedirect(t *testing.T, client *http.Client, urlStr string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, urlStr, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func bearerJSONRequest(t *testing.T, serverURL, token, wsID, method, path, body string) (*http.Response, string) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, serverURL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if wsID != "" {
		req.Header.Set("X-Workspace-ID", wsID)
	}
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

func TestV100Phase2DocsHTTPWireConflictMoveRollbackAndAgentWakeup(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	socket := openRealtime(t, f.projectFixture)

	// 1. Create parent + child docs and verify realtime EventDocChanged.
	parentDoc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{
		"title": "Engineering Handbook",
		"content": "# Handbook v1\nWelcome.",
		"icon": "book"
	}`, 201)
	parentID := fieldID(t, parentDoc["id"])
	issueField(t, parentDoc, "revision", "1")
	issueField(t, parentDoc, "icon", `"book"`)
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	childDoc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", fmt.Sprintf(`{
		"title": "Onboarding Guide",
		"content": "Step 1: Setup CLI",
		"parent_id": %q
	}`, parentID), 201)
	childID := fieldID(t, childDoc["id"])
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	// 2. List & Get docs.
	listResp := collaborationFields(t, f.projectFixture, "GET", "/api/docs", "", 200)
	docRows := attachmentRows(t, listResp["docs"])
	if len(docRows) != 2 {
		t.Fatalf("GET /api/docs len = %d, want 2", len(docRows))
	}

	gotParent := collaborationFields(t, f.projectFixture, "GET", "/api/docs/"+parentID, "", 200)
	issueField(t, gotParent, "content", `"# Handbook v1\nWelcome."`)

	// 3. Optimistic PATCH -> revision 2, then stale PATCH -> 409 revision_conflict with current_doc!
	updatedParent := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+parentID, `{
		"expected_revision": 1,
		"title": "Engineering Handbook v2",
		"content": "# Handbook v2\nUpdated section.",
		"summary": "Add section"
	}`, 200)
	issueField(t, updatedParent, "revision", "2")
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	conflictResp, conflictBody := collaborationRequest(t, f.projectFixture, "PATCH", "/api/docs/"+parentID, `{
		"expected_revision": 1,
		"content": "Stale overwrite attempt"
	}`)
	if conflictResp.StatusCode != http.StatusConflict {
		t.Fatalf("stale PATCH status = %d, want 409: %s", conflictResp.StatusCode, conflictBody)
	}
	var conflictPayload struct {
		Error struct {
			Code    string `json:"code"`
			Kind    string `json:"kind"`
			Message string `json:"message"`
		} `json:"error"`
		CurrentDoc struct {
			ID       string `json:"id"`
			Revision int32  `json:"revision"`
			Content  string `json:"content"`
		} `json:"current_doc"`
	}
	if err := json.Unmarshal([]byte(conflictBody), &conflictPayload); err != nil {
		t.Fatalf("decode 409 revision_conflict: %v (%s)", err, conflictBody)
	}
	if conflictPayload.Error.Code != "revision_conflict" || conflictPayload.Error.Kind != "doc_merge_conflict" || conflictPayload.CurrentDoc.ID != parentID || conflictPayload.CurrentDoc.Revision != 2 {
		t.Fatalf("unexpected 409 conflict payload: %+v", conflictPayload)
	}

	// 4. Cycle-safe moveDoc: moving parent under its own child -> 400 validation!
	moveResp, moveBody := collaborationRequest(t, f.projectFixture, "POST", "/api/docs/"+parentID+"/move",
		fmt.Sprintf(`{"parent_id":%q}`, childID))
	assertStatusError(t, moveResp, moveBody, 400, "validation", "parent_id")

	// Valid move of child to root (`parent_id: null`).
	movedChild := collaborationFields(t, f.projectFixture, "POST", "/api/docs/"+childID+"/move", `{"parent_id":null,"position":42}`, 200)
	issueField(t, movedChild, "parent_id", "null")
	expectRealtime(t, socket, f.ws, service.EventDocChanged)
	// Move child back under parent to test reparenting on delete later.
	collaborationFields(t, f.projectFixture, "POST", "/api/docs/"+childID+"/move", fmt.Sprintf(`{"parent_id":%q}`, parentID), 200)
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	// 5. Revisions & Rollback: rollback parent from v2 -> v1 produces v3.
	revsResp := collaborationFields(t, f.projectFixture, "GET", "/api/docs/"+parentID+"/revisions", "", 200)
	revs := attachmentRows(t, revsResp["revisions"])
	if len(revs) != 2 {
		t.Fatalf("revisions len = %d, want 2", len(revs))
	}
	rolled := collaborationFields(t, f.projectFixture, "POST", "/api/docs/"+parentID+"/rollback", `{
		"target_revision": 1,
		"expected_revision": 2
	}`, 200)
	issueField(t, rolled, "revision", "3")
	issueField(t, rolled, "title", `"Engineering Handbook"`)
	issueField(t, rolled, "content", `"# Handbook v1\nWelcome."`)
	expectRealtime(t, socket, f.ws, service.EventDocChanged)

	// 6. Inline @Agent wakeup on doc comment + chat-run agent updating doc with run token!
	pat := createAccessToken(t, f.server, f.projectFixture.client, f.projectFixture.csrf, tokenPayload)
	reg := testDaemonRegistration()
	rt := registerTestDaemon(t, f.projectFixture, pat.Token, reg)
	agentID := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"DocReviewer","runtime_id":%q}`, rt.ID))
	commentSocket := openRealtime(t, f.projectFixture)

	comment := collaborationFields(t, f.projectFixture, "POST", "/api/docs/"+parentID+"/comments", `{
		"anchor_quote": "Welcome.",
		"body": "[@DocReviewer](mention://agent/`+agentID+`) please expand the welcome section."
	}`, 201)
	commentID := fieldID(t, comment["id"])
	chatID := fieldID(t, comment["chat_id"])
	runID := fieldID(t, comment["run_id"])
	if chatID == "" || runID == "" {
		t.Fatalf("expected chat_id and run_id on @DocReviewer comment: %v", comment)
	}
	expectRealtime(t, commentSocket, f.ws, service.EventDocCommentChanged)

	// Claim the woken chat run via daemon API and verify the chat-run agent can GET & PATCH /api/docs/{id} using its bat_run_ token!
	claimResp, claimBody := daemonRequest(t, f.projectFixture, pat.Token, "/api/daemon/runs/claim",
		protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	if claimResp.StatusCode != http.StatusOK {
		t.Fatalf("claim woken doc chat run = %d %s", claimResp.StatusCode, claimBody)
	}
	var claimed struct {
		RunToken string `json:"run_token"`
		Run      struct {
			ID uuid.UUID `json:"id"`
		} `json:"run"`
	}
	if err := json.Unmarshal([]byte(claimBody), &claimed); err != nil || claimed.Run.ID.String() != runID || claimed.RunToken == "" {
		t.Fatalf("claimed run = %+v, err=%v, raw=%s", claimed, err, claimBody)
	}

	runGetResp, runGetBody := bearerJSONRequest(t, f.server.URL, claimed.RunToken, f.ws.String(), "GET", "/api/docs/"+parentID, "")
	if runGetResp.StatusCode != http.StatusOK || !strings.Contains(runGetBody, "Engineering Handbook") {
		t.Fatalf("chat-run GET /api/docs/{id} = %d %s", runGetResp.StatusCode, runGetBody)
	}
	runPatchResp, runPatchBody := bearerJSONRequest(t, f.server.URL, claimed.RunToken, f.ws.String(), "PATCH", "/api/docs/"+parentID, `{
		"expected_revision": 3,
		"content": "# Handbook v4\nExpanded welcome by DocReviewer.",
		"summary": "Expanded welcome section"
	}`)
	if runPatchResp.StatusCode != http.StatusOK || !strings.Contains(runPatchBody, `"revision":4`) {
		t.Fatalf("chat-run PATCH /api/docs/{id} = %d %s", runPatchResp.StatusCode, runPatchBody)
	}

	// Patch & Delete doc comment.
	resolvedDocComment := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+parentID+"/comments/"+commentID, `{"resolved":true}`, 200)
	if string(resolvedDocComment["resolved_at"]) == "null" {
		t.Fatalf("expected non-null resolved_at: %v", resolvedDocComment)
	}
	delComment := collaborationFields(t, f.projectFixture, "DELETE", "/api/docs/"+parentID+"/comments/"+commentID, "", 200)
	issueField(t, delComment, "deleted", "true")

	// 7. Delete parentDoc -> childDoc is reparented to root!
	delParent := collaborationFields(t, f.projectFixture, "DELETE", "/api/docs/"+parentID, "", 200)
	issueField(t, delParent, "deleted", "true")
	afterChild := collaborationFields(t, f.projectFixture, "GET", "/api/docs/"+childID, "", 200)
	issueField(t, afterChild, "parent_id", "null")
}

func TestArchivedDocRefusesEditsUntilRestored(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)

	created := collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{
		"title": "Archivable Spec",
		"content": "# Initial\nBody v1"
	}`, 201)
	docID := fieldID(t, created["id"])

	updated := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+docID, `{
		"expected_revision": 1,
		"content": "# Initial\nBody v2"
	}`, 200)
	issueField(t, updated, "revision", "2")

	archived := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+docID, `{
		"expected_revision": 2,
		"archived": true
	}`, 200)
	issueField(t, archived, "revision", "3")
	if string(archived["archived_at"]) == "null" {
		t.Fatalf("expected non-null archived_at: %v", archived)
	}

	// Content, title, edit, rollback, move, and combined restore+edit must all be refused while archived.
	for name, req := range map[string]struct {
		method string
		path   string
		body   string
	}{
		"patch content":      {"PATCH", "/api/docs/" + docID, `{"expected_revision":3,"content":"Overwritten"}`},
		"patch title":        {"PATCH", "/api/docs/" + docID, `{"expected_revision":3,"title":"Renamed"}`},
		"restore with edit":  {"PATCH", "/api/docs/" + docID, `{"expected_revision":3,"archived":false,"content":"Sneaky"}`},
		"quote edit":         {"POST", "/api/docs/" + docID, `{"old":"Body v2","new":"Body v3"}`},
		"rollback":           {"POST", "/api/docs/" + docID + "/rollback", `{"target_revision":1,"expected_revision":3}`},
		"move":               {"POST", "/api/docs/" + docID + "/move", `{"parent_id":null,"position":10}`},
	} {
		path := req.path
		if name == "quote edit" {
			path = "/api/docs/" + docID + "/edit"
		}
		resp, body := collaborationRequest(t, f.projectFixture, req.method, path, req.body)
		assertStatusError(t, resp, body, http.StatusConflict, "doc_archived", "")
	}

	// Restoring succeeds and makes the document editable again.
	restored := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+docID, `{
		"expected_revision": 3,
		"archived": false
	}`, 200)
	issueField(t, restored, "revision", "4")
	issueField(t, restored, "archived_at", "null")

	afterRestore := collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+docID, `{
		"expected_revision": 4,
		"content": "# Restored\nEditable again"
	}`, 200)
	issueField(t, afterRestore, "revision", "5")
	issueField(t, afterRestore, "content", `"# Restored\nEditable again"`)
}

func TestV100Phase2DeliverablesHTTPDownloadVersionsAndReviewFreeze(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	reviewer, reviewerID := f.member(t, f.ws, "phase2-http-reviewer@example.test", "member")
	outsider, _ := f.member(t, f.otherWorkspace(t), "phase2-outsider@example.test", "member")

	gatedWf := collaborationFields(t, f.projectFixture, "POST", "/api/workflows", fmt.Sprintf(`{
		"name": "Phase 2 Deliverable Gate",
		"steps": [
			{"status_key":"todo","handler":{"type":"none"}},
			{"status_key":"in_progress","handler":{"type":"none"}},
			{"status_key":"in_review","requires_review":true,"handler":{"type":"member","id":%q},"back_status_key":"in_progress"},
			{"status_key":"done","handler":{"type":"none"}},
			{"status_key":"cancelled","handler":{"type":"none"}}
		]
	}`, reviewerID), 201)
	gatedWfID := fieldID(t, gatedWf["id"])

	projectPath, _ := f.projectFixture.create(t, fmt.Sprintf(`{"name":"Deliverable Gate Project","workflow_id":%q}`, gatedWfID))
	projectID := projectPath[1:]

	issuePath, issueMap := f.create(t, fmt.Sprintf(`{"title":"Deliverable HTTP E2E","project_id":%q,"status_key":"in_progress"}`, projectID))
	var issueIdent string
	if err := json.Unmarshal(issueMap["identifier"], &issueIdent); err != nil {
		t.Fatal(err)
	}

	// 1. Upload v1 and v2 binary blobs with distinct exact byte sequences.
	v1Bytes := []byte("V1-EXACT-BINARY-\x00\x01\x02-PAYLOAD")
	v2Bytes := []byte("V2-UPDATED-BINARY-\xfe\xff-PAYLOAD-LONGER")
	v3Bytes := []byte("V3-EXPLICIT-VERSION-ENDPOINT-BYTES")
	attV1 := uploadAttachment(t, f.projectFixture, "audit-report.bin", v1Bytes)
	attV2 := uploadAttachment(t, f.projectFixture, "audit-report-v2.bin", v2Bytes)
	attV3 := uploadAttachment(t, f.projectFixture, "audit-report-v3.bin", v3Bytes)

	// Reject dangerous slot_key and non-http(s) external_url.
	badResp, badBody := collaborationRequest(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables",
		fmt.Sprintf(`{"slot_key":"../escape","title":"Bad","attachment_id":%q}`, attV1))
	assertStatusError(t, badResp, badBody, 400, "validation", "slot_key")

	badResp, badBody = collaborationRequest(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables",
		`{"title":"XSS Link","external_url":"javascript:alert(1)"}`)
	assertStatusError(t, badResp, badBody, 400, "validation", "external_url")

	// Create deliverable v1.
	d1 := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables", fmt.Sprintf(`{
		"title": "Security Audit Report",
		"kind": "report",
		"attachment_id": %q,
		"change_note": "Initial audit draft"
	}`, attV1), 201)
	delivID := fieldID(t, d1["id"])
	issueField(t, d1, "slot_key", `"security-audit-report"`)
	issueField(t, d1, "current_version", "1")

	// Re-POST same slot_key -> atomically increments current_version to 2 while preserving id!
	d2 := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables", fmt.Sprintf(`{
		"slot_key": "security-audit-report",
		"title": "Security Audit Report",
		"kind": "report",
		"attachment_id": %q,
		"change_note": "Addressed findings"
	}`, attV2), 201)
	if fieldID(t, d2["id"]) != delivID {
		t.Fatalf("slot upsert changed deliverable ID: got %s, want %s", fieldID(t, d2["id"]), delivID)
	}
	issueField(t, d2, "current_version", "2")

	// Explicit POST /versions -> increments current_version to 3!
	d3 := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables/"+delivID+"/versions", fmt.Sprintf(`{
		"attachment_id": %q,
		"change_note": "Final polish"
	}`, attV3), 201)
	issueField(t, d3, "current_version", "3")

	// Verify byte-exact downloads for ?version=1, ?version=2, and default (v3) WITHOUT X-Workspace-ID header (browser download flow).
	dlURL := f.server.URL + "/api/deliverables/" + delivID + "/download"
	respV1, gotV1 := rawAuthedGetNoRedirect(t, f.projectFixture.client, dlURL+"?version=1", nil)
	if respV1.StatusCode != http.StatusOK || !bytes.Equal(gotV1, v1Bytes) {
		t.Fatalf("download ?version=1 = %d %x, want %x", respV1.StatusCode, gotV1, v1Bytes)
	}
	if respV1.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(respV1.Header.Get("Content-Disposition"), `attachment; filename="audit-report.bin"`) {
		t.Fatalf("unexpected v1 download headers: %v", respV1.Header)
	}

	respV2, gotV2 := rawAuthedGetNoRedirect(t, f.projectFixture.client, dlURL+"?version=2", nil)
	if respV2.StatusCode != http.StatusOK || !bytes.Equal(gotV2, v2Bytes) {
		t.Fatalf("download ?version=2 = %d %x, want %x", respV2.StatusCode, gotV2, v2Bytes)
	}

	respLatest, gotLatest := rawAuthedGetNoRedirect(t, f.projectFixture.client, dlURL, map[string]string{"X-Workspace-ID": f.ws.String()})
	if respLatest.StatusCode != http.StatusOK || !bytes.Equal(gotLatest, v3Bytes) {
		t.Fatalf("download latest = %d %x, want %x", respLatest.StatusCode, gotLatest, v3Bytes)
	}

	// Anonymous -> 401; Cross-workspace outsider -> 404; DELETE /api/attachments/{attV1} -> 403 forbidden!
	anonResp, _ := rawAuthedGetNoRedirect(t, http.DefaultClient, dlURL, nil)
	if anonResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous download = %d, want 401", anonResp.StatusCode)
	}
	outResp, _ := rawAuthedGetNoRedirect(t, outsider.client, dlURL, nil)
	if outResp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider download = %d, want 404", outResp.StatusCode)
	}
	delAttResp, delAttBody := collaborationRequest(t, f.projectFixture, "DELETE", "/api/attachments/"+attV1, "")
	assertStatusError(t, delAttResp, delAttBody, 403, "forbidden", "")

	// 2. Doc-backed deliverable snapshots exact doc_revision, and Link deliverable redirects with 302.
	doc := collaborationFields(t, f.projectFixture, "POST", "/api/docs", `{
		"title": "Runbook",
		"content": "# Runbook v1\nExact historical markdown."
	}`, 201)
	docID := fieldID(t, doc["id"])

	docDeliv := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables", fmt.Sprintf(`{
		"slot_key": "runbook",
		"title": "Operations Runbook",
		"doc_id": %q
	}`, docID), 201)
	docDelivID := fieldID(t, docDeliv["id"])

	// Advance doc to v2 and confirm DELETE /api/docs/{docID} returns 409 doc_in_use.
	collaborationFields(t, f.projectFixture, "PATCH", "/api/docs/"+docID, `{
		"expected_revision": 1,
		"content": "# Runbook v2\nMutated after deliverable snapshot."
	}`, 200)
	docDelResp, docDelBody := collaborationRequest(t, f.projectFixture, "DELETE", "/api/docs/"+docID, "")
	assertStatusError(t, docDelResp, docDelBody, 409, "doc_in_use", "")

	docDLResp, docDLBytes := rawAuthedGetNoRedirect(t, f.projectFixture.client, f.server.URL+"/api/deliverables/"+docDelivID+"/download", nil)
	if docDLResp.StatusCode != http.StatusOK || string(docDLBytes) != "# Runbook v1\nExact historical markdown." {
		t.Fatalf("doc deliverable download = %d %q", docDLResp.StatusCode, string(docDLBytes))
	}
	if docDLResp.Header.Get("Content-Type") != "text/markdown; charset=utf-8" || !strings.Contains(docDLResp.Header.Get("Content-Disposition"), `filename="Runbook.md"`) {
		t.Fatalf("unexpected doc download headers: %v", docDLResp.Header)
	}

	linkDeliv := collaborationFields(t, f.projectFixture, "POST", "/api/issues/"+issueIdent+"/deliverables", `{
		"slot_key": "staging-dashboard",
		"title": "Staging Dashboard",
		"external_url": "https://staging.example.test/dashboard"
	}`, 201)
	linkDelivID := fieldID(t, linkDeliv["id"])
	linkDLResp, _ := rawAuthedGetNoRedirect(t, f.projectFixture.client, f.server.URL+"/api/deliverables/"+linkDelivID+"/download", nil)
	if linkDLResp.StatusCode != http.StatusFound || linkDLResp.Header.Get("Location") != "https://staging.example.test/dashboard" {
		t.Fatalf("link deliverable redirect = %d Location=%q", linkDLResp.StatusCode, linkDLResp.Header.Get("Location"))
	}

	// 3. Submit issue for review and approve -> freezes deliverables on review response and blocks deletion!
	f.write(t, "POST", issuePath+"/move", `{"status_key":"in_review","review_summary":"Ready for sign-off"}`, 200)
	reviewsBefore := attachmentRows(t, f.write(t, "GET", issuePath+"/reviews", "", 200)["reviews"])
	reviewID := fieldID(t, reviewsBefore[0]["id"])
	if string(reviewsBefore[0]["frozen_deliverables"]) != "[]" {
		t.Fatalf("pending review frozen_deliverables = %s, want []", reviewsBefore[0]["frozen_deliverables"])
	}

	collaborationFields(t, reviewer, "POST", "/api/issues"+issuePath+"/reviews/"+reviewID+"/decision", `{"state":"approved","reason":"Signed off"}`, 200)

	reviewsAfter := attachmentRows(t, f.write(t, "GET", issuePath+"/reviews", "", 200)["reviews"])
	var frozen []service.FrozenDeliverableSnapshot
	if err := json.Unmarshal(reviewsAfter[0]["frozen_deliverables"], &frozen); err != nil {
		t.Fatalf("decode frozen_deliverables on wire: %v (%s)", err, reviewsAfter[0]["frozen_deliverables"])
	}
	if len(frozen) != 3 {
		t.Fatalf("frozen_deliverables len = %d, want 3: %+v", len(frozen), frozen)
	}
	frozenBySlot := make(map[string]service.FrozenDeliverableSnapshot, len(frozen))
	for _, item := range frozen {
		frozenBySlot[item.SlotKey] = item
	}
	auditFrozen, ok := frozenBySlot["security-audit-report"]
	if !ok || auditFrozen.DeliverableID.String() != delivID || auditFrozen.Version != 3 {
		t.Fatalf("unexpected frozen security-audit-report: %+v", auditFrozen)
	}
	runbookFrozen, ok := frozenBySlot["runbook"]
	if !ok || runbookFrozen.DocRevision == nil || *runbookFrozen.DocRevision != 1 {
		t.Fatalf("unexpected frozen runbook: %+v", runbookFrozen)
	}

	// Verify GET /api/issues/{issue}/deliverables reflects accepted_version & accepted_review_id, and DELETE returns 409 deliverable_frozen!
	listedAfter := attachmentRows(t, collaborationFields(t, f.projectFixture, "GET", "/api/issues/"+issueIdent+"/deliverables", "", 200)["deliverables"])
	var foundAccepted bool
	for _, row := range listedAfter {
		if fieldID(t, row["id"]) == delivID {
			issueField(t, row, "accepted_version", "3")
			issueField(t, row, "accepted_review_id", fmt.Sprintf("%q", reviewID))
			foundAccepted = true
		}
	}
	if !foundAccepted {
		t.Fatalf("deliverable %s missing in list after approval", delivID)
	}

	delFrozenResp, delFrozenBody := collaborationRequest(t, f.projectFixture, "DELETE", "/api/issues/"+issueIdent+"/deliverables/"+delivID, "")
	assertStatusError(t, delFrozenResp, delFrozenBody, 409, "deliverable_frozen", "")
}

func TestReleasedClientRefetchesAfterDocumentAccessLoss(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	project, _ := f.create(t, `{"name":"Private","visibility":"private"}`)
	d := collaborationFields(t, f, "POST", "/api/docs", `{"title":"Shared"}`, 201)
	reader, _ := f.member(t, f.ws, "released@example.test", "member")
	socket := openRealtime(t, reader)
	collaborationFields(t, f, "PATCH", "/api/docs/"+fieldID(t, d["id"]), fmt.Sprintf(`{"expected_revision":1,"project_id":%q}`, project[1:]), 200)
	events := expectRealtime(t, socket, f.ws, service.EventDocChanged)
	if string(events[0].Payload) != "{}" {
		t.Fatalf("access event exposed payload %s", events[0].Payload)
	}
}
