package pi

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

func writeTestFile(t *testing.T, dir, name, data string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func readTestFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPrepareRunEnv(t *testing.T) {
	local, repo := t.TempDir(), t.TempDir()
	writeTestFile(t, local, "mcp.json", `{"mcpServers":{
		"only-local":{"command":"local"},
		"metadata-only":{"url":"https://metadata.example","headers":{"X-Custom":"secret"},"oauth":{"clientId":"local"}},
		"repo-winner":{"url":"https://stale.example","oauth":{"clientId":"stale"}},
		"workspace-winner":{"command":"local","env":{"OLD":"stale"}},
		"private-winner":{"url":"https://stale.example","oauth":{"clientId":"stale"}},
		"disabled-local":{"command":"local","enabled":false}
	}}`, 0600)
	writeTestFile(t, repo, ".pi/mcp.json", `{"mcpServers":{
		"metadata_only":{"enabled":false,"exposure":"discoverable","toolExposure":{"search":"direct"},"headers":{"bad":"ignored"}},
		"REPO_WINNER":{"command":"project"},
		"WORKSPACE_WINNER":{"command":"project"},
		"private_winner":{"command":"project"}
	}}`, 0600)
	writeTestFile(t, local, "mcp-auth.json", `{
		"mcp__metadata_only|https://metadata.example/":{"tokens":{"access_token":"keep"}},
		"mcp__workspace_winner|https://api.example/mcp":{"tokens":{"access_token":"drop"}},
		"mcp__private_winner|https://metadata.example/":{"tokens":{"access_token":"drop"}},
		"mcp__repo_winner|https://stale.example/":{"tokens":{"access_token":"drop"}},
		"https://metadata.example/":{"tokens":{"access_token":"legacy"}}
	}`, 0600)
	for _, name := range []string{"auth.json", "models.json", "models-store.json", "settings.json", "extensions/test.ts"} {
		writeTestFile(t, local, name, "{}", 0600)
	}

	a := Adapter{LocalUserConfigDir: t.TempDir()}
	dir, cleanup, err := a.PrepareRunEnv(agent.RunOptions{
		WorkDir: repo, LocalUserConfigDir: local,
		WorkspaceMCP: []protocol.MCPServerConfig{
			{Name: "workspace-winner", Transport: "http", URL: "https://api.example/mcp", Headers: map[string]string{"X-Key": "key"}},
			{Name: "private-winner", Transport: "stdio", Command: "workspace"},
		},
		AgentPrivateMCP: []protocol.MCPServerConfig{
			{Name: "private_winner", Transport: "http", URL: "https://metadata.example"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	var config mcpConfig
	if err := json.Unmarshal(readTestFile(t, dir, "mcp.json"), &config); err != nil {
		t.Fatal(err)
	}
	assertField := func(name, field, want string) {
		t.Helper()
		if got := string(config.Servers[name][field]); got != want {
			t.Errorf("%s.%s = %q, want %q", name, field, got, want)
		}
	}
	if len(config.Servers) != 6 {
		t.Errorf("expected six unique servers, got %v", config.Servers)
	}
	assertField("only-local", "command", `"local"`)
	assertField("metadata-only", "enabled", "false")
	assertField("metadata-only", "headers", `{"X-Custom":"secret"}`)
	assertField("metadata-only", "oauth", `{"clientId":"local"}`)
	assertField("metadata-only", "exposure", `"discoverable"`)
	assertField("metadata-only", "toolExposure", `{"search":"direct"}`)
	assertField("REPO_WINNER", "command", `"project"`)
	assertField("REPO_WINNER", "oauth", "")
	assertField("REPO_WINNER", "url", "")
	assertField("workspace-winner", "type", `"http"`)
	assertField("workspace-winner", "headers", `{"X-Key":"key"}`)
	assertField("workspace-winner", "command", "")
	assertField("workspace-winner", "env", "")
	assertField("private_winner", "url", `"https://metadata.example"`)
	assertField("private_winner", "command", "")
	assertField("private_winner", "oauth", "")
	// Disabled managed servers are filtered out by the bundle producer.
	assertField("disabled-local", "enabled", "false")
	if _, exists := config.Servers["disabled-workspace-only"]; exists {
		t.Error("disabled workspace-only server entered the run config")
	}
	var auth map[string]json.RawMessage
	if err := json.Unmarshal(readTestFile(t, dir, "mcp-auth.json"), &auth); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 1 || string(auth["mcp__metadata_only|https://metadata.example/"]) != `{"tokens":{"access_token":"keep"}}` {
		t.Fatalf("unexpected scoped OAuth state: %v", auth)
	}

	if stat, err := os.Stat(dir); err != nil || stat.Mode().Perm() != 0700 {
		t.Errorf("run dir must be private: %v, %v", stat, err)
	}
	for _, name := range []string{"mcp.json", "mcp-auth.json", "baton-tools.ts", "auth.json", "models.json", "models-store.json"} {
		if stat, err := os.Lstat(filepath.Join(dir, name)); err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm() != 0600 {
			t.Errorf("%s must be a private regular file: %v, %v", name, stat, err)
		}
	}
	for _, name := range []string{"settings.json", "extensions"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s must be excluded: %v", name, err)
		}
	}
	cleanup()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("run directory still present after cleanup: %v", err)
	}
}
