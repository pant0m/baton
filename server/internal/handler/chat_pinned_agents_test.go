package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"baton/server/internal/service"
)

func TestChatPinnedAgentsHTTPAndRealtime(t *testing.T) {
	t.Parallel()
	f := newProjectFixture(t)
	peer, _ := f.member(t, f.ws, "pinned-agent-peer@example.com", "member")

	var agents []string
	for i := range 9 {
		agents = append(agents, createAgent(t, f, fmt.Sprintf(`{"name":"Pin Bot %d"}`, i+1)))
	}
	privateAgent := createAgent(t, f, `{"name":"Owner Secret","visibility":"private"}`)

	ownerSocket, peerSocket := openRealtime(t, f), openRealtime(t, peer)

	// Empty initial list.
	out := collaborationFields(t, f, "GET", "/api/chat/pinned-agents", "", http.StatusOK)
	if rows := attachmentRows(t, out["pinned_agents"]); len(rows) != 0 {
		t.Fatalf("initial pinned_agents = %d, want 0", len(rows))
	}

	// Unknown query parameter & unknown JSON field rejected.
	resp, body := collaborationRequest(t, f, "GET", "/api/chat/pinned-agents?extra=1", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")
	resp, body = collaborationRequest(t, f, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q,"extra":true}`, agents[0]))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")
	resp, body = collaborationRequest(t, f, "POST", "/api/chat/pinned-agents", `{"agent_id":"not-a-uuid"}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "agent_id")

	// Peer cannot pin owner's private agent (404).
	resp, body = collaborationRequest(t, peer, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, privateAgent))
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")

	// Owner pins 8 agents (201), receives user-scoped realtime event; peer does not receive owner's event.
	for i := range 8 {
		pinOut := collaborationFields(t, f, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agents[i]), http.StatusCreated)
		issueField(t, pinOut, "agent_id", jsonString(agents[i]))
		issueField(t, pinOut, "position", fmt.Sprintf("%d", i))
		expectPayload(t, ownerSocket, f.ws, service.EventChatPinnedAgentsChanged, `{}`)
	}

	// Re-pinning an already-pinned agent returns 200 OK (idempotent even at limit).
	dupOut := collaborationFields(t, f, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agents[0]), http.StatusOK)
	issueField(t, dupOut, "agent_id", jsonString(agents[0]))
	issueField(t, dupOut, "position", "0")

	// 9th distinct pin returns 409 chat_pinned_agent_limit.
	resp, body = collaborationRequest(t, f, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agents[8]))
	assertStatusError(t, resp, body, http.StatusConflict, "chat_pinned_agent_limit", "")

	// Reorder rejects unknown fields and invalid arrays; accepts full permutation.
	resp, body = collaborationRequest(t, f, "PUT", "/api/chat/pinned-agents/order", `{"agent_ids":[],"extra":1}`)
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "extra")
	resp, body = collaborationRequest(t, f, "PUT", "/api/chat/pinned-agents/order", fmt.Sprintf(`{"agent_ids":[%q]}`, agents[0]))
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "agent_ids")

	reordered := []string{agents[7], agents[6], agents[5], agents[4], agents[3], agents[2], agents[1], agents[0]}
	rawOrder, _ := json.Marshal(map[string]any{"agent_ids": reordered})
	orderOut := collaborationFields(t, f, "PUT", "/api/chat/pinned-agents/order", string(rawOrder), http.StatusOK)
	rows := attachmentRows(t, orderOut["pinned_agents"])
	if len(rows) != 8 {
		t.Fatalf("reordered len = %d, want 8", len(rows))
	}
	issueField(t, rows[0], "agent_id", jsonString(agents[7]))
	issueField(t, rows[0], "position", "0")
	expectPayload(t, ownerSocket, f.ws, service.EventChatPinnedAgentsChanged, `{}`)

	// Unpin returns 204 and notifies owner; invalid UUID returns 400.
	resp, body = collaborationRequest(t, f, "DELETE", "/api/chat/pinned-agents/not-a-uuid", "")
	assertStatusError(t, resp, body, http.StatusBadRequest, "validation", "agent_id")
	resp, body = collaborationRequest(t, f, "DELETE", "/api/chat/pinned-agents/"+agents[7], "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("unpin = %d %s", resp.StatusCode, body)
	}
	expectPayload(t, ownerSocket, f.ws, service.EventChatPinnedAgentsChanged, `{}`)

	// Peer pins agents[0]; when owner makes agents[0] private, peer receives chat_pinned_agents:changed and loses the pin.
	collaborationFields(t, peer, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agents[0]), http.StatusCreated)
	expectPayload(t, peerSocket, f.ws, service.EventChatPinnedAgentsChanged, `{}`)

	resp, body = collaborationRequest(t, f, "PATCH", "/api/agents/"+agents[0], `{"visibility":"private"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("make agent private = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, peerSocket, f.ws, service.EventAgentChanged, service.EventChatPinnedAgentsChanged)
	expectRealtime(t, ownerSocket, f.ws, service.EventAgentChanged, service.EventAgentChanged)
	peerList := collaborationFields(t, peer, "GET", "/api/chat/pinned-agents", "", http.StatusOK)
	if len(attachmentRows(t, peerList["pinned_agents"])) != 0 {
		t.Fatalf("peer still has privatized agent pinned: %s", peerList["pinned_agents"])
	}

	// Archiving an agent removes owner's pin and notifies owner.
	resp, body = collaborationRequest(t, f, "POST", "/api/agents/"+agents[1]+"/archive", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive agent = %d %s", resp.StatusCode, body)
	}
	expectRealtime(t, ownerSocket, f.ws, service.EventAgentChanged, service.EventChatPinnedAgentsChanged)
	resp, body = collaborationRequest(t, f, "POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agents[1]))
	assertStatusError(t, resp, body, http.StatusNotFound, "not_found", "")
}

func TestChatPinnedAgentsRejectsRunToken(t *testing.T) {
	t.Parallel()
	f := newRunAuthFixture(t)
	agentID := uuid.New().String()
	for _, tc := range []struct {
		method, path, body string
	}{
		{"GET", "/api/chat/pinned-agents", ""},
		{"POST", "/api/chat/pinned-agents", fmt.Sprintf(`{"agent_id":%q}`, agentID)},
		{"DELETE", "/api/chat/pinned-agents/" + agentID, ""},
		{"PUT", "/api/chat/pinned-agents/order", `{"agent_ids":[]}`},
	} {
		resp, body := f.runRequest(t, tc.method, tc.path, tc.body)
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s with run token = %d %s, want 401/403", tc.method, tc.path, resp.StatusCode, body)
		}
	}
}
