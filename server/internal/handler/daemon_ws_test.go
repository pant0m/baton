package handler_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"baton/server/internal/config"
	"baton/server/internal/handler"
	"baton/server/internal/service"
	db "baton/server/pkg/db/generated"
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
	frame, err := json.Marshal(protocol.Envelope{Type: kind, RequestID: requestID, Payload: raw})
	if err != nil {
		t.Fatal(err)
	}
	// Match daemonRPCTimeout (30s) and marshal before arming the socket deadline so >16 MiB frames under -race do not time out.
	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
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
	t.Parallel()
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

func TestDaemonHandshakeCancellationWhileHeartbeatWaits(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"revoke candidate PAT", "expire candidate PAT", "expire before promotion", "shut down hub"} {
		t.Run(action, func(t *testing.T) {
			f := newIssueFixture(t)
			first := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
			second := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
			rt := registerTestDaemon(t, f.projectFixture, first.Token, testDaemonRegistration())
			now := f.server.Clock.Now
			if action == "expire candidate PAT" {
				started := time.Now()
				now = func() time.Time { return f.server.Clock.Now().Add(time.Since(started)) }
			}
			h := handler.New(handler.Deps{
				Pool: f.server.Pool, Queries: db.New(f.server.Pool), Now: now, Logger: slog.Default(),
				Config: config.Config{JWTSecret: []byte("0123456789abcdef0123456789abcdef"),
					AppURL: url.URL{Scheme: "http", Host: "127.0.0.1:3000"}},
			})
			routes := h.Routes()
			candidateDone := make(chan struct{})
			httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Test-Candidate") == "true" {
					defer close(candidateDone)
				}
				routes.ServeHTTP(w, r)
			}))
			defer httpServer.Close()
			defer h.DaemonHub.Close()
			server := *f.server
			server.URL = httpServer.URL
			f.server = &server

			var incumbent *websocket.Conn
			var readRPC func() (*http.Response, string)
			var requestID string
			if action != "shut down hub" {
				incumbent = openDaemon(t, f.projectFixture, first.Token, rt)
				readRPC = startDaemonHTTP(t, f.projectFixture, "POST", "/api/runtimes/"+rt.ID.String()+"/browse-dirs", "{}")
				requestID, _ = readDaemonRPC(t, incumbent, protocol.RPCBrowseDirs)
			}

			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			lock, err := f.server.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Rollback(context.Background())
			var pid int
			if err := lock.QueryRow(ctx, "SELECT pg_backend_pid() FROM runtimes WHERE workspace_id = $1 AND id = $2 FOR UPDATE", f.ws, rt.ID).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			var lifetime time.Duration
			switch action {
			case "expire candidate PAT":
				lifetime = time.Second
			case "expire before promotion":
				lifetime = 10 * time.Second
			}
			if lifetime != 0 {
				expires := now().Add(lifetime)
				if _, err := f.server.Pool.Exec(ctx, "UPDATE access_tokens SET expires_at = $1 WHERE id = $2", expires, second.ID); err != nil {
					t.Fatal(err)
				}
			}
			headers := daemonHeaders(f.projectFixture, second.Token)
			headers.Set("X-Test-Candidate", "true")
			candidate, resp, err := websocket.DefaultDialer.DialContext(ctx, daemonURL(f.projectFixture, rt), headers)
			if err != nil {
				t.Fatalf("candidate upgrade = %v (%v)", err, resp)
			}
			defer candidate.Close()
			waitForIssueBlocker(t, ctx, f, pid, "name: LockRuntimeForClaim")

			switch action {
			case "revoke candidate PAT":
				revokeAccessToken(t, f.server, f.client, f.csrf, second.ID)
			case "expire before promotion":
				f.server.Clock.Advance(lifetime)
				if err := lock.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			case "shut down hub":
				h.DaemonHub.Close()
			}
			select {
			case <-candidateDone:
			case <-time.After(2 * time.Second):
				t.Fatal("candidate handler did not return after verification was cancelled or expired")
			}
			expectDaemonClosed(t, candidate)
			if incumbent != nil {
				answerDaemonRPC(t, incumbent, requestID, protocol.BrowseDirsResponse{CurrentPath: "/incumbent"})
				resp, body := readRPC()
				issueField(t, projectFields(t, resp, body, 200), "current_path", `"/incumbent"`)
			}
		})
	}
}
