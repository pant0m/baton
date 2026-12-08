package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

const (
	toolArgsMarker   = "cat deploy/settings.env"
	toolResultMarker = "tool-detail-marker"
)

// toolDetailEvents carries the markers in a tool call's input and output and
// in a turn's untranslated content block, the way Pi reports its tool calls.
func toolDetailEvents(now time.Time) []protocol.RunEventItem {
	return []protocol.RunEventItem{
		{Seq: 1, Kind: "message", Payload: json.RawMessage(`{"type":"delta","delta":"Reading the deploy settings"}`), CreatedAt: now},
		{Seq: 2, Kind: "tool_start", Payload: json.RawMessage(`{"callId":"c1","name":"shell","args":{"command":"` + toolArgsMarker + `"}}`), CreatedAt: now},
		{Seq: 3, Kind: "tool_end", Payload: json.RawMessage(`{"callId":"c1","name":"shell","result":"DEPLOY_HOOK=` + toolResultMarker + `","isError":true,"durationMs":42}`), CreatedAt: now},
		{Seq: 4, Kind: "message", Payload: json.RawMessage(`{"type":"turn_end","texts":["Checked the settings"],"thinkings":[],"unsupported":[{"type":"toolCall","arguments":{"command":"` + toolArgsMarker + `"}}]}`), CreatedAt: now},
	}
}

func driveRun(t *testing.T, f projectFixture, pat string, run protocol.RunDescriptor, events []protocol.RunEventItem, finish *protocol.FinishRunRequest) {
	t.Helper()
	daemon := "/api/daemon/runs/" + run.ID.String()
	resp, body := daemonRequest(t, f, pat, daemon+"/start", protocol.StartRunRequest{RuntimeID: run.RuntimeID, Generation: run.Generation})
	projectFields(t, resp, body, http.StatusOK)
	resp, body = daemonRequest(t, f, pat, daemon+"/events", protocol.EventsBatchRequest{RuntimeID: run.RuntimeID, Generation: run.Generation, Events: events})
	issueField(t, projectFields(t, resp, body, http.StatusOK), "inserted", fmt.Sprint(len(events)))
	if finish == nil {
		return
	}
	finish.RuntimeID, finish.Generation = run.RuntimeID, run.Generation
	resp, body = daemonRequest(t, f, pat, daemon+"/finish", *finish)
	projectFields(t, resp, body, http.StatusOK)
}

func claimRun(t *testing.T, f projectFixture, pat string, rt service.Runtime) protocol.RunExecutionBundle {
	t.Helper()
	resp, body := daemonRequest(t, f, pat, "/api/daemon/runs/claim", protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &bundle) != nil || bundle.RunToken == "" {
		t.Fatalf("claim run = %d %s", resp.StatusCode, body)
	}
	return bundle
}

// eventPayloads returns the payload of each event of a run event page by kind
// and sequence, so a test can look at one event's fields.
func eventPayloads(t *testing.T, body string) map[int64]map[string]json.RawMessage {
	t.Helper()
	var page struct {
		Events []protocol.RunEventItem `json:"events"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("event page = %s (%v)", body, err)
	}
	out := map[int64]map[string]json.RawMessage{}
	for _, event := range page.Events {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(event.Payload, &fields); err != nil {
			t.Fatalf("event %d payload = %s (%v)", event.Seq, event.Payload, err)
		}
		out[event.Seq] = fields
	}
	return out
}

func assertToolDetailsHidden(t *testing.T, who, body string) {
	t.Helper()
	for _, marker := range []string{toolArgsMarker, toolResultMarker} {
		if strings.Contains(body, marker) {
			t.Fatalf("%s read %q: %s", who, marker, body)
		}
	}
	events := eventPayloads(t, body)
	if len(events) != 4 {
		t.Fatalf("%s read %d events, want 4: %s", who, len(events), body)
	}
	issueField(t, events[2], "callId", `"c1"`)
	issueField(t, events[2], "name", `"shell"`)
	issueField(t, events[2], "redacted", "true")
	issueField(t, events[3], "isError", "true")
	issueField(t, events[3], "durationMs", "42")
	issueField(t, events[3], "redacted", "true")
	for _, seq := range []int64{2, 3} {
		for _, key := range []string{"args", "result"} {
			if _, ok := events[seq][key]; ok {
				t.Fatalf("%s read %s of event %d: %s", who, key, seq, body)
			}
		}
	}
	issueField(t, events[4], "texts", `["Checked the settings"]`)
	sameRealtimeJSON(t, events[4]["unsupported"], []byte(`[{"type":"toolCall","redacted":true}]`))
	issueField(t, events[1], "delta", `"Reading the deploy settings"`)
}

func assertToolDetailsShown(t *testing.T, who, body string) {
	t.Helper()
	for _, marker := range []string{toolArgsMarker, toolResultMarker} {
		if !strings.Contains(body, marker) {
			t.Fatalf("%s did not read %q: %s", who, marker, body)
		}
	}
	if strings.Contains(body, `"redacted"`) {
		t.Fatalf("%s read a redacted event: %s", who, body)
	}
}

func TestRunToolDetailsVisibilityHTTP(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	member, _ := f.member(t, f.ws, "tool-reader@example.com", "member")
	admin, _ := f.member(t, f.ws, "tool-admin@example.com", "admin")
	creator, creatorID := f.member(t, f.ws, "tool-creator@example.com", "member")
	agentPath := "/api/agents/" + f.bundle.Agent.ID.String()
	// The agent keeps its creator after that member stops being an admin.
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE agents SET created_by = $1 WHERE id = $2`, creatorID, f.bundle.Agent.ID); err != nil {
		t.Fatal(err)
	}
	driveRun(t, f.projectFixture, f.pat, f.bundle.Run, toolDetailEvents(f.server.Clock.Now()), nil)
	events := "/api/runs/" + f.bundle.Run.ID.String() + "/events"

	issueField(t, collaborationFields(t, admin, "GET", agentPath, "", http.StatusOK), "tool_details_visibility", `"everyone"`)
	_, body := collaborationRequest(t, member, "GET", events, "")
	assertToolDetailsShown(t, "member of an unrestricted agent", body)

	for _, input := range []string{`{"tool_details_visibility":"nobody"}`, `{"tool_details_visibility":null}`, `{"tool_details_visibility":1}`} {
		resp, body := collaborationRequest(t, admin, "PATCH", agentPath, input)
		assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "tool_details_visibility")
	}
	resp, body := collaborationRequest(t, member, "PATCH", agentPath, `{"tool_details_visibility":"everyone"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.runRequest(t, "PATCH", agentPath, `{"tool_details_visibility":"everyone"}`)
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	issueField(t, collaborationFields(t, admin, "PATCH", agentPath, `{"tool_details_visibility":"restricted"}`, http.StatusOK),
		"tool_details_visibility", `"restricted"`)

	_, body = collaborationRequest(t, member, "GET", events, "")
	assertToolDetailsHidden(t, "member", body)
	for name, reader := range map[string]projectFixture{"creator": creator, "admin": admin, "owner": f.projectFixture} {
		_, body := collaborationRequest(t, reader, "GET", events, "")
		assertToolDetailsShown(t, name, body)
	}
	resp, body = f.runRequest(t, "GET", events, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")

	exported := "/api/runs/" + f.bundle.Run.ID.String() + "/export?format="
	for _, format := range []string{"html", "mermaid"} {
		resp, body := collaborationRequest(t, member, "GET", exported+format, "")
		if resp.StatusCode != http.StatusOK || strings.Contains(body, toolArgsMarker) || strings.Contains(body, toolResultMarker) || !strings.Contains(body, "shell") {
			t.Fatalf("member %s export = %d %s", format, resp.StatusCode, body)
		}
	}
	_, body = collaborationRequest(t, member, "GET", exported+"html", "")
	if !strings.Contains(body, "hidden by the agent&#39;s tool details setting") {
		t.Fatalf("member HTML export does not say why tool details are missing: %s", body)
	}
	_, body = collaborationRequest(t, creator, "GET", exported+"html", "")
	if !strings.Contains(body, toolArgsMarker) || !strings.Contains(body, toolResultMarker) {
		t.Fatalf("creator HTML export = %s", body)
	}

	collaborationFields(t, admin, "PATCH", agentPath, `{"tool_details_visibility":"everyone"}`, http.StatusOK)
	_, body = collaborationRequest(t, member, "GET", events, "")
	assertToolDetailsShown(t, "member after the agent was unrestricted", body)
}

func TestRunTranscriptPurgeHTTP(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	member, _ := f.member(t, f.ws, "purge-member@example.com", "member")
	admin, adminID := f.member(t, f.ws, "purge-admin@example.com", "admin")
	run := f.bundle.Run
	runPath := "/api/runs/" + run.ID.String()
	purge := runPath + "/purge-transcript"
	driveRun(t, f.projectFixture, f.pat, run, toolDetailEvents(f.server.Clock.Now()), nil)
	cost := 0.25
	resp, body := daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+run.ID.String()+"/usage", protocol.UsageReportRequest{
		RuntimeID: run.RuntimeID, Generation: run.Generation,
		Usage: []protocol.UsageSnapshot{{Provider: "test", Model: "m", InputTokens: 70, OutputTokens: 30, TotalTokens: 100, CostUSD: &cost, ObservationSeq: 1}},
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("usage report = %d %s", resp.StatusCode, body)
	}

	resp, body = collaborationRequest(t, member, "POST", purge, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = f.runRequest(t, "POST", purge, "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = collaborationRequest(t, admin, "POST", purge, "")
	assertStatusError(t, resp, body, http.StatusConflict, "run_active", "")
	resp, body = collaborationRequest(t, admin, "POST", "/api/runs/"+uuid.NewString()+"/purge-transcript", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	resp, body = collaborationRequest(t, admin, "POST", "/api/runs/not-a-run/purge-transcript", "")
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed run ID = %d %s", resp.StatusCode, body)
	}

	resp, body = daemonRequest(t, f.projectFixture, f.pat, "/api/daemon/runs/"+run.ID.String()+"/finish", protocol.FinishRunRequest{
		RuntimeID: run.RuntimeID, Generation: run.Generation, Outcome: "failed", FailureKind: "permanent", FailureCode: "run_budget_exceeded",
	})
	projectFields(t, resp, body, http.StatusOK)
	before := collaborationFields(t, f.projectFixture, "GET", runPath, "", http.StatusOK)
	issueField(t, before, "transcript_purged_at", "null")
	issueField(t, before, "transcript_purged_by", "null")
	failure := string(before["failure_message"])
	if failure == `""` {
		t.Fatalf("finished run has no failure reason: %s", before["failure_message"])
	}

	socket := openRealtime(t, f.projectFixture)
	f.server.Clock.Advance(time.Minute)
	purgedAt := f.server.Clock.Now().UTC().Format(time.RFC3339Nano)
	purged := collaborationFields(t, admin, "POST", purge, "", http.StatusOK)
	issueField(t, purged, "events_deleted", "4")
	issueField(t, purged, "transcript_purged_by", jsonString(adminID.String()))
	changed := expectRealtime(t, socket, f.ws, service.EventRunChanged)[0]
	issueField(t, nestedFields(t, changed.Payload), "transcript_purged", "true")

	after := collaborationFields(t, f.projectFixture, "GET", runPath, "", http.StatusOK)
	issueField(t, after, "transcript_purged_by", jsonString(adminID.String()))
	for _, key := range []string{"status", "failure_kind", "failure_message", "started_at", "finished_at", "context_receipt", "attempt"} {
		issueField(t, after, key, string(before[key]))
	}
	var stamp time.Time
	if err := json.Unmarshal(after["transcript_purged_at"], &stamp); err != nil || stamp.UTC().Format(time.RFC3339Nano) != purgedAt {
		t.Fatalf("transcript_purged_at = %s, want %s", after["transcript_purged_at"], purgedAt)
	}
	page := collaborationFields(t, f.projectFixture, "GET", runPath+"/events", "", http.StatusOK)
	issueField(t, page, "events", "[]")
	usage := collaborationFields(t, member, "GET", runPath+"/usage", "", http.StatusOK)
	if !strings.Contains(string(usage["usage"]), `"total_tokens":100`) {
		t.Fatalf("usage after purge = %s", usage["usage"])
	}
	listed := collaborationFields(t, member, "GET", "/api/runs?agent_id="+run.AgentID.String(), "", http.StatusOK)
	issueField(t, attachmentRows(t, listed["runs"])[0], "transcript_purged_by", jsonString(adminID.String()))

	for _, format := range []string{"html", "mermaid"} {
		resp, body := collaborationRequest(t, member, "GET", runPath+"/export?format="+format, "")
		if resp.StatusCode != http.StatusOK || strings.Contains(body, toolResultMarker) || !strings.Contains(body, "purged") {
			t.Fatalf("%s export after purge = %d %s", format, resp.StatusCode, body)
		}
	}

	// A second purge changes nothing and keeps the first purge's record.
	f.server.Clock.Advance(time.Minute)
	again := collaborationFields(t, f.projectFixture, "POST", purge, "", http.StatusOK)
	issueField(t, again, "events_deleted", "0")
	issueField(t, again, "transcript_purged_at", string(purged["transcript_purged_at"]))
	issueField(t, again, "transcript_purged_by", jsonString(adminID.String()))
	issueField(t, collaborationFields(t, f.projectFixture, "GET", runPath, "", http.StatusOK), "updated_at", string(after["updated_at"]))
}

func TestChatRunTranscriptPurgeAndToolDetailsHTTP(t *testing.T) {
	t.Parallel()
	f := newIssueFixture(t)
	member, _ := f.member(t, f.ws, "chat-tool-member@example.com", "member")
	admin, _ := f.member(t, f.ws, "chat-tool-admin@example.com", "admin")
	pat := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload).Token
	rt := registerTestDaemon(t, f.projectFixture, pat, testDaemonRegistration())
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Chat tools","runtime_id":%q,"tool_details_visibility":"restricted"}`, rt.ID))
	issueField(t, collaborationFields(t, member, "GET", "/api/agents/"+agent, "", http.StatusOK), "tool_details_visibility", `"restricted"`)

	finished := func(visibility string) (chatPath, runID string) {
		t.Helper()
		chat := nestedFields(t, collaborationFields(t, f.projectFixture, "POST", "/api/chats",
			fmt.Sprintf(`{"agent_id":%q,"visibility":%q}`, agent, visibility), http.StatusCreated)["chat"])
		chatPath = "/api/chats/" + fieldID(t, chat["id"])
		collaborationFields(t, f.projectFixture, "POST", chatPath+"/messages", `{"body":"Check the deploy settings"}`, http.StatusCreated)
		bundle := claimRun(t, f.projectFixture, pat, rt)
		driveRun(t, f.projectFixture, pat, bundle.Run, toolDetailEvents(f.server.Clock.Now()),
			&protocol.FinishRunRequest{Outcome: "completed", FinalText: "Checked the settings"})
		return chatPath, bundle.Run.ID.String()
	}

	privateChat, privateRun := finished("private")
	resp, body := collaborationRequest(t, admin, "POST", "/api/runs/"+privateRun+"/purge-transcript", "")
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
	_, body = collaborationRequest(t, f.projectFixture, "GET", privateChat+"/runs/"+privateRun+"/events", "")
	assertToolDetailsShown(t, "chat owner", body)

	sharedChat, sharedRun := finished("workspace")
	sharedEvents := sharedChat + "/runs/" + sharedRun + "/events"
	_, body = collaborationRequest(t, member, "GET", sharedEvents, "")
	assertToolDetailsHidden(t, "member reading a shared chat", body)
	_, body = collaborationRequest(t, admin, "GET", sharedEvents, "")
	assertToolDetailsShown(t, "admin reading a shared chat", body)

	resp, body = collaborationRequest(t, member, "POST", "/api/runs/"+sharedRun+"/purge-transcript", "")
	assertStatusError(t, resp, body, http.StatusForbidden, "forbidden", "")
	purged := collaborationFields(t, admin, "POST", "/api/runs/"+sharedRun+"/purge-transcript", "", http.StatusOK)
	issueField(t, purged, "events_deleted", "4")
	issueField(t, collaborationFields(t, member, "GET", sharedEvents, "", http.StatusOK), "events", "[]")
	summaries := attachmentRows(t, collaborationFields(t, member, "GET", sharedChat, "", http.StatusOK)["run_summaries"])
	issueField(t, summaries[0], "transcript_purged_at", string(purged["transcript_purged_at"]))
	issueField(t, summaries[0], "tool_count", "0")
	if !strings.Contains(string(collaborationFields(t, member, "GET", sharedChat+"/messages", "", http.StatusOK)["messages"]), "Checked the settings") {
		t.Fatal("the chat reply posted by the purged run is gone")
	}

	// A failure message that is not a reason readers see is cleared with the
	// log; the owner may purge a run of their own private chat.
	if _, err := f.server.Pool.Exec(t.Context(), `UPDATE runs SET status = 'failed', failure_kind = 'permanent',
		failure_message = 'raw engine output with a key' WHERE id = $1`, privateRun); err != nil {
		t.Fatal(err)
	}
	collaborationFields(t, f.projectFixture, "POST", "/api/runs/"+privateRun+"/purge-transcript", "", http.StatusOK)
	issueField(t, collaborationFields(t, f.projectFixture, "GET", privateChat+"/runs/"+privateRun+"/events", "", http.StatusOK), "events", "[]")
	var failure, kind string
	if err := f.server.Pool.QueryRow(t.Context(), `SELECT failure_message, failure_kind FROM runs WHERE id = $1`, privateRun).Scan(&failure, &kind); err != nil ||
		failure != "" || kind != "permanent" {
		t.Fatalf("purged run failure = %q, %q: %v", failure, kind, err)
	}
}
