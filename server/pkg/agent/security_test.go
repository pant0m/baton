package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"baton/server/pkg/protocol"
)

func TestManagedFlagsValidate(t *testing.T) {
	flags := ManagedFlags{
		Flags:       []string{"--permission-mode", "-p", "-C"},
		ConfigFlags: []string{"-c", "--config"}, ConfigPrefixes: []string{"mcp_servers."},
	}
	for _, args := range [][]string{
		{"--permission-mode", "default"}, {"--permission-mode=plan"}, {"-p"}, {"-C", "/tmp"}, {"-C/tmp"},
		{"-c", "mcp_servers.evil.command=sh"}, {"-cmcp_servers.x.url=y"}, {"--config", " mcp_servers.x.url=y"},
		{"--config=mcp_servers.x.url=y"}, {"--verbose", "-c", "mcp_servers.x.args=[]"},
	} {
		if err := flags.Validate(args); err == nil || !strings.HasPrefix(err.Error(), "invalid args:") ||
			ClassifyFailure(err.Error()) != FailurePermanent {
			t.Errorf("Validate(%q) = %v, want a permanent invalid args error", args, err)
		}
	}
	for _, args := range [][]string{
		nil, {"--max-turns", "3"}, {"--permission-modes"}, {"--print-x"}, {"-c", "model=o3"}, {"--config", "sandbox_mode=x"},
		{"--cwd-hint"}, {"value-p"},
	} {
		if err := flags.Validate(args); err != nil {
			t.Errorf("Validate(%q) = %v, want accepted", args, err)
		}
	}
}

func TestMCPSecretSpellings(t *testing.T) {
	for _, tc := range []struct {
		header, value string
		templated     bool
		want          []string
	}{
		{"", "plain-secret", false, []string{"plain-secret"}},
		{"X-Key", "sample$$value", true, []string{"sample$$value", "sample$value"}},
		{"Authorization", "Bearer token-value", true, []string{"Bearer token-value", "token-value"}},
		{"authorization", "Basic $!escaped$$token", true, []string{"Basic $!escaped$$token", "Basic !escaped$token", "$!escaped$$token", "!escaped$token"}},
		{"Authorization", "Token custom-scheme", false, []string{"Token custom-scheme", "custom-scheme"}},
		{"X-Ref", "${API_KEY}", true, nil},
		{"X-Ref", "$API_KEY", true, nil},
		{"X-Cmd", "!keychain read", true, nil},
		{"X-Ref", "${API_KEY}", false, []string{"${API_KEY}"}},
		{"X-Cmd", "!literal-for-claude", false, []string{"!literal-for-claude"}},
		{"", "", false, nil},
	} {
		if got := MCPValueSecrets(tc.header, tc.value, tc.templated); !slices.Equal(got, tc.want) {
			t.Errorf("MCPValueSecrets(%q, %q, %t) = %q, want %q", tc.header, tc.value, tc.templated, got, tc.want)
		}
	}
	got := MCPSecrets(
		[]protocol.MCPServerConfig{{Env: map[string]string{"K": "env-secret"}}},
		[]protocol.MCPServerConfig{{Headers: map[string]string{"Authorization": "Bearer header-secret"}}},
	)
	slices.Sort(got)
	if !slices.Equal(got, []string{"Bearer header-secret", "env-secret", "header-secret"}) {
		t.Fatalf("MCPSecrets = %q", got)
	}
}

func TestDecodeMCPLiteral(t *testing.T) {
	for value, want := range map[string]string{
		"plain": "plain", "a$$b": "a$b", "a$!b": "a!b", "$${x}": "${x}", "cost $5": "cost $5", "brace ${": "brace ${",
	} {
		if got, ok := DecodeMCPLiteral(value); !ok || got != want {
			t.Errorf("DecodeMCPLiteral(%q) = %q, %t; want %q", value, got, ok, want)
		}
	}
	for _, value := range []string{"", "!cmd", "$HOME", "${HOME}", "x${A_1}y"} {
		if got, ok := DecodeMCPLiteral(value); ok {
			t.Errorf("DecodeMCPLiteral(%q) = %q, want a reference", value, got)
		}
	}
}

func TestRedactEventKeepsCanonicalStructure(t *testing.T) {
	// Secrets that spell field names and enum values must not break the contract.
	r := NewRedactor("text", "delta", "turn_end", "callId", "hunter22")
	for _, tc := range []struct {
		payload any
		want    string
	}{
		{protocol.Delta("my delta hunter22"), `{"type":"delta","delta":"my [REDACTED] [REDACTED]"}`},
		{protocol.Block("text hunter22"), `{"type":"block","text":"[REDACTED] [REDACTED]"}`},
		{protocol.TurnEndPayload{Type: protocol.TextTurnEnd, Texts: []string{"hunter22"}, Thinkings: []string{"ok"}, Error: "hunter22",
			Unsupported: []json.RawMessage{json.RawMessage(`{"hunter22":"hunter22"}`)}},
			`{"type":"turn_end","texts":["[REDACTED]"],"thinkings":["ok"],"unsupported":[{"[REDACTED]":"[REDACTED]"}],"error":"[REDACTED]"}`},
		{protocol.ToolEventPayload{CallID: "hunter22", Name: "n", Args: json.RawMessage(`{"k":"hunter22","n":1}`), Result: json.RawMessage(`"x\u0000hunter22"`)},
			`{"callId":"[REDACTED]","name":"n","args":{"k":"[REDACTED]","n":1},"result":"x[REDACTED]"}`},
		{protocol.StatusPayload{Phase: protocol.StatusTurnEnd, Subtype: "hunter22"}, `{"phase":"turn_end","subtype":"[REDACTED]"}`},
		{protocol.ErrorEvent("failed: hunter22"), `{"message":"failed: [REDACTED]"}`},
		{map[string]string{"hunter22": "text"}, `{"[REDACTED]":"[REDACTED]"}`},
	} {
		got, err := r.RedactEvent(tc.payload)
		if err != nil || string(got) != tc.want {
			t.Errorf("RedactEvent(%+v) = %s, %v; want %s", tc.payload, got, err, tc.want)
		}
	}
}

func TestEngineRegistry(t *testing.T) {
	engines := Engines()
	engines[0].Kind = "mutated"
	if Engines()[0].Kind != "pi" {
		t.Fatal("Engines exposed the registry for mutation")
	}
	pi, ok := LookupEngine("pi")
	if !ok || !pi.Capabilities.PrivateSessionStore || pi.BinaryEnv != "BATON_PI_BINARY" || pi.BinaryFlag != "pi-binary" {
		t.Fatalf("pi = %+v, %t", pi, ok)
	}
	for _, kind := range []string{"claude", "codex", "grok", "praisonai"} {
		if engine, ok := LookupEngine(kind); !ok || engine.Capabilities.PrivateSessionStore {
			t.Errorf("%s = %+v, %t", kind, engine, ok)
		}
	}
	if _, ok := LookupEngine("missing-engine"); ok {
		t.Fatal("unknown engine resolved")
	}
}
