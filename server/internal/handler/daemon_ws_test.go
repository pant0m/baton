package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/internal/service"
	"baton/server/pkg/protocol"
)

func daemonRequest(t *testing.T, f projectFixture, token, path string, payload any) (*http.Response, string) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+path, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	header := daemonHeaders(f, token)
	req.Header.Set("Authorization", header.Get("Authorization"))
	req.Header.Set("X-Workspace-ID", header.Get("X-Workspace-ID"))
	return performAuthRequest(t, http.DefaultClient, req, "")
}

func daemonHeaders(f projectFixture, token string) http.Header {
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+token)
	headers.Set("X-Workspace-ID", f.ws.String())
	return headers
}

func registerTestDaemon(t *testing.T, f projectFixture, token string, input protocol.RegisterRequest) service.Runtime {
	t.Helper()
	resp, body := daemonRequest(t, f, token, "/api/daemon/register", input)
	var result service.RegisterRuntimesResult
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &result) != nil || len(result.Runtimes) != 1 {
		t.Fatalf("registration failed: %d %s", resp.StatusCode, body)
	}
	return result.Runtimes[0]
}

func testDaemonRegistration() protocol.RegisterRequest {
	return protocol.RegisterRequest{
		MachineID: "machine-1", MachineName: "Development machine", BootID: uuid.New(),
		DaemonSecret: "test-daemon-secret",
		Runtimes:     []protocol.RegisterRuntimeSpec{{CLIKind: "test", MaxConcurrency: 2}},
	}
}

func daemonURL(f projectFixture, rt service.Runtime) string {
	return fmt.Sprintf("ws%s/api/daemon/ws?runtime_id=%s&generation=%d",
		strings.TrimPrefix(f.server.URL, "http"), rt.ID, rt.Generation)
}

func openDaemon(t *testing.T, f projectFixture, token string, rt service.Runtime) *websocket.Conn {
	t.Helper()
	dialer := *websocket.DefaultDialer
	dialer.WriteBufferSize = 128 << 10
	conn, resp, err := dialer.DialContext(t.Context(), daemonURL(f, rt), daemonHeaders(f, token))
	if err != nil {
		t.Fatalf("daemon upgrade: %v (%v)", err, resp)
	}
	t.Cleanup(func() { _ = conn.Close() })
	readDaemonMessage(t, conn, protocol.TypeTaskAvailable)
	return conn
}

func readDaemonMessage(t *testing.T, conn *websocket.Conn, kind string) protocol.Envelope {
	t.Helper()
	var frame protocol.Envelope
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&frame); err != nil || frame.Type != kind {
		t.Fatalf("daemon message %q: got %q, %v", kind, frame.Type, err)
	}
	return frame
}

func sendDaemonMessage(t *testing.T, conn *websocket.Conn, kind, requestID string, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if err := conn.WriteJSON(protocol.Envelope{Type: kind, RequestID: requestID, Payload: raw}); err != nil {
		t.Fatal(err)
	}
}

func expectDaemonClosed(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("daemon socket did not receive a policy close: %v", err)
	}
}

func TestDaemonWebSocketFencingNotificationsAndRevocation(t *testing.T) {
	f := newIssueFixture(t)
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	in := testDaemonRegistration()
	rt := registerTestDaemon(t, f.projectFixture, token.Token, in)
	agent := createAgent(t, f.projectFixture, fmt.Sprintf(`{"name":"Runner","runtime_id":%q}`, rt.ID.String()))
	old := openDaemon(t, f.projectFixture, token.Token, rt)
	in.BootID = uuid.New()
	in.ExpectedGeneration = &rt.Generation
	rt = registerTestDaemon(t, f.projectFixture, token.Token, in)
	expectDaemonClosed(t, old)
	conn := openDaemon(t, f.projectFixture, token.Token, rt)
	browser := openRealtime(t, f.projectFixture)
	f.server.Clock.Advance(61 * time.Second)
	beat := protocol.HeartbeatPayload{RuntimeID: rt.ID, Generation: rt.Generation}
	sendDaemonMessage(t, conn, protocol.TypeHeartbeat, "", beat)
	ack := readDaemonMessage(t, conn, protocol.TypeHeartbeatAck)
	var heartbeat protocol.HeartbeatAckPayload
	if err := json.Unmarshal(ack.Payload, &heartbeat); err != nil || !heartbeat.Online || !heartbeat.ServerTime.Equal(f.server.Clock.Now()) {
		t.Fatalf("heartbeat acknowledgement: %s", ack.Payload)
	}
	expectRealtime(t, browser, f.ws, service.EventRuntimeChanged)
	_, issue := f.create(t, fmt.Sprintf(`{"title":"Run","assignee":{"type":"agent","id":%q}}`, agent))
	readDaemonMessage(t, conn, protocol.TypeTaskAvailable)
	resp, body := daemonRequest(t, f.projectFixture, token.Token, "/api/daemon/runs/claim",
		protocol.ClaimRequest{RuntimeID: rt.ID, Generation: rt.Generation})
	var bundle protocol.RunExecutionBundle
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &bundle) != nil || string(issue["id"]) != fmt.Sprintf("%q", bundle.Run.IssueID) {
		t.Fatal("daemon could not claim the queued run")
	}
	resp, body = skillRequest(t, f.projectFixture, "POST", "/api/runs/"+bundle.Run.ID.String()+"/cancel", "")
	projectFields(t, resp, body, 200)
	frame := readDaemonMessage(t, conn, protocol.TypeCancelRun)
	var cancel protocol.CancelRunPayload
	if json.Unmarshal(frame.Payload, &cancel) != nil || cancel.RunID != bundle.Run.ID || cancel.Reason != "cancelled" {
		t.Fatalf("cancellation payload: %s", frame.Payload)
	}

	if _, err := f.server.Pool.Exec(t.Context(), "UPDATE runtimes SET generation=generation+1 WHERE workspace_id=$1 AND id=$2", f.ws, rt.ID); err != nil {
		t.Fatal(err)
	}
	sendDaemonMessage(t, conn, protocol.TypeHeartbeat, "", beat)
	expectDaemonClosed(t, conn)
	if _, rejected, err := websocket.DefaultDialer.DialContext(t.Context(), daemonURL(f.projectFixture, rt), daemonHeaders(f.projectFixture, token.Token)); err == nil || rejected == nil || rejected.StatusCode != 409 {
		t.Fatalf("stale upgrade: %v, %v", rejected, err)
	} else {
		_ = rejected.Body.Close()
	}
	rt.Generation++
	conn = openDaemon(t, f.projectFixture, token.Token, rt)
	resp, _ = authRequest(t, f.client, f.server, "DELETE", "/api/tokens/"+token.ID.String(), "", f.csrf)
	if resp.StatusCode != 204 {
		t.Fatalf("revoke PAT status: %d", resp.StatusCode)
	}
	expectDaemonClosed(t, conn)
}
