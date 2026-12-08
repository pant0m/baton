package handler_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"baton/server/pkg/protocol"
)

func TestRuntimeProvidersEndpoint(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	member, _ := f.member(t, f.ws, "providers-member@example.test", "member")
	token := createAccessToken(t, f.server, f.client, f.csrf, tokenPayload)
	rt := registerTestDaemon(t, f, token.Token, testDaemonRegistration())
	path := "/api/runtimes/" + rt.ID.String() + "/providers"

	resp, body := skillRequest(t, member, "GET", path, "")
	assertStatusError(t, resp, body, 409, "runtime_offline", "")
	resp, body = skillRequest(t, member, "GET", "/api/runtimes/not-a-uuid/providers", "")
	assertStatusError(t, resp, body, 400, "validation", "id")
	other := f
	other.ws = f.otherWorkspace(t)
	resp, body = skillRequest(t, other, "GET", path, "")
	assertStatusError(t, resp, body, 404, "not_found", "")

	conn := openDaemon(t, f, token.Token, rt)
	expires := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// A regular member may read provider readiness.
	get := startDaemonHTTP(t, member, "GET", path, "")
	id, _ := readDaemonRPC(t, conn, protocol.RPCProviderStatus)
	answerDaemonRPC(t, conn, id, protocol.ProviderStatusResponse{
		CheckedAt:    time.Date(2026, 11, 28, 1, 2, 3, 0, time.UTC),
		DefaultModel: "anthropic/opus",
		Providers: []protocol.RuntimeProviderStatus{
			{Provider: "anthropic", Status: "ready", AuthType: "oauth", ExpiresAt: &expires, ModelCount: 2},
			{Provider: "openai", Status: "not_ready", Reason: "credentials_not_configured"},
		},
	})
	resp, body = get()
	var out struct {
		CheckedAt    string                       `json:"checked_at"`
		DefaultModel string                       `json:"default_model"`
		Providers    []map[string]json.RawMessage `json:"providers"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &out) != nil || len(out.Providers) != 2 ||
		out.CheckedAt != "2026-11-28T01:02:03Z" || out.DefaultModel != "anthropic/opus" {
		t.Fatalf("providers returned %d %s", resp.StatusCode, body)
	}
	assertWorkflowKeys(t, out.Providers[0], "provider", "status", "auth_type", "expires_at", "model_count")
	assertWorkflowKeys(t, out.Providers[1], "provider", "status", "reason", "model_count")

	// Served from cache within a minute: no RPC reaches the daemon.
	resp, body = skillRequest(t, member, "GET", path+"?refresh=false", "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"status":"ready"`) {
		t.Fatalf("cached providers returned %d %s", resp.StatusCode, body)
	}
	resp, body = skillRequest(t, f, "GET", path, "")
	if resp.StatusCode != 200 || !strings.Contains(body, `"provider":"anthropic"`) {
		t.Fatalf("cached providers returned %d %s", resp.StatusCode, body)
	}

	for _, value := range []string{"maybe", "1", "TRUE", "", "%zz", "true&refresh=false"} {
		resp, body = skillRequest(t, member, "GET", path+"?refresh="+value, "")
		assertStatusError(t, resp, body, 400, "validation", "refresh")
	}

	get = startDaemonHTTP(t, member, "GET", path+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCProviderStatus)
	answerDaemonRPC(t, conn, id, protocol.ProviderStatusResponse{
		Providers: []protocol.RuntimeProviderStatus{{Provider: "anthropic", Status: "invalid", Reason: "token_expired"}},
	})
	resp, body = get()
	if resp.StatusCode != 200 || !strings.Contains(body, `"status":"invalid"`) || strings.Contains(body, "openai") {
		t.Fatalf("refreshed providers returned %d %s", resp.StatusCode, body)
	}

	get = startDaemonHTTP(t, f, "GET", path+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCProviderStatus)
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{OK: true, Result: json.RawMessage(`{"providers":null}`)})
	resp, body = get()
	if resp.StatusCode != 200 || !strings.Contains(body, `"providers":[]`) {
		t.Fatalf("null providers returned %d %s", resp.StatusCode, body)
	}

	get = startDaemonHTTP(t, f, "GET", path+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCProviderStatus)
	answerDaemonRPC(t, conn, id, protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{{Provider: "x", Status: "great"}}})
	resp, body = get()
	assertStatusError(t, resp, body, 502, "invalid_daemon_response", "")

	get = startDaemonHTTP(t, f, "GET", path+"?refresh=true", "")
	id, _ = readDaemonRPC(t, conn, protocol.RPCProviderStatus)
	sendDaemonMessage(t, conn, protocol.TypeRPCResponse, id, protocol.RPCResponsePayload{
		Error: &protocol.RPCError{Code: "provider_status_failed", Message: "private-daemon-detail"},
	})
	resp, body = get()
	assertStatusError(t, resp, body, 502, "daemon_rpc_failed", "")
	if strings.Contains(body, "private-daemon-detail") {
		t.Fatal("daemon error text was exposed")
	}

	_ = conn.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, body = skillRequest(t, member, "GET", path+"?refresh=true", "")
		if resp.StatusCode == 409 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertStatusError(t, resp, body, 409, "runtime_offline", "")
}
