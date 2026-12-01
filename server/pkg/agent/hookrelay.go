package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// HookRelayURLEnv carries the loopback hook endpoint URL to child hook processes.
	HookRelayURLEnv = "BATON_HOOK_RELAY_URL"
	// HookRelayTokenEnv carries the per-run 32-byte hex Bearer token to child hook processes.
	HookRelayTokenEnv = "BATON_HOOK_RELAY_TOKEN"

	hookRelayStdinLimit    = 16 << 20
	hookRelayForwardTimout = 3 * time.Second
	hookRelayRespLimit     = 1 << 20
)

type forwardedHookPayload struct {
	Event            string `json:"hook_event_name,omitempty"`
	ConversationID   string `json:"conversation_id,omitempty"`
	ToolUseID        string `json:"tool_use_id,omitempty"`
	ParentToolCallID string `json:"parent_tool_call_id,omitempty"`
}

// ForwardHookRelayFromEnv reads a CLI hook JSON payload from stdin, extracts
// lightweight metadata, and POSTs it to BATON_HOOK_RELAY_URL authenticated by
// BATON_HOOK_RELAY_TOKEN with a 3s timeout. It ALWAYS fails open ("{}\n") so a
// missing env var, malformed payload, or unreachable server never fails a hook.
func ForwardHookRelayFromEnv(stdin io.Reader, stdout io.Writer) error {
	return ForwardHookRelayWithEnv(stdin, stdout, os.Getenv)
}

// ForwardHookRelayWithEnv is ForwardHookRelayFromEnv parameterized by getenv.
func ForwardHookRelayWithEnv(stdin io.Reader, stdout io.Writer, getenv func(string) string) error {
	writeReply := func(s string) error {
		_, _ = io.WriteString(stdout, s+"\n")
		return nil
	}

	endpoint := strings.TrimSpace(getenv(HookRelayURLEnv))
	token := strings.TrimSpace(getenv(HookRelayTokenEnv))
	if endpoint == "" || token == "" || !isLoopbackHookURL(endpoint) {
		return writeReply("{}")
	}

	var req forwardedHookPayload
	if stdin != nil {
		rawIn, err := io.ReadAll(io.LimitReader(stdin, hookRelayStdinLimit))
		if err != nil {
			return writeReply("{}")
		}
		trimmed := bytes.TrimSpace(rawIn)
		if len(trimmed) > 0 {
			var fields map[string]json.RawMessage
			if json.Unmarshal(trimmed, &fields) != nil {
				return writeReply("{}")
			}
			req = extractForwardedHookMetadata(fields)
		}
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return writeReply("{}")
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookRelayForwardTimout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return writeReply("{}")
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{
		Timeout:   hookRelayForwardTimout,
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return writeReply("{}")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return writeReply("{}")
	}
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, hookRelayRespLimit))
	if err != nil {
		return writeReply("{}")
	}
	var parsed map[string]any
	if json.Unmarshal(respBytes, &parsed) != nil || parsed == nil {
		return writeReply("{}")
	}
	return writeReply(string(bytes.TrimSpace(respBytes)))
}

func extractForwardedHookMetadata(fields map[string]json.RawMessage) forwardedHookPayload {
	str := func(keys ...string) string {
		for _, k := range keys {
			raw, ok := fields[k]
			if !ok || len(raw) == 0 {
				continue
			}
			var s string
			if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	return forwardedHookPayload{
		Event:            str("hook_event_name", "hookEventName", "event"),
		ConversationID:   str("conversation_id", "conversationId", "session_id", "sessionId"),
		ToolUseID:        str("tool_use_id", "toolUseId"),
		ParentToolCallID: str("parent_tool_call_id", "parentToolCallId"),
	}
}

func isLoopbackHookURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
