// Package cliproc runs line-oriented agent CLIs under Baton's process,
// environment, and redaction rules. Adapters supply only the stream parser.
package cliproc

import (
	"errors"
	"os"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

// Env returns the child environment and the literal values the run redactor
// must cover. The host environment is inherited so CLI login state, proxies,
// and certificates keep working, but daemon-level Baton variables never pass
// through. Agent overrides may not touch reserved or loader variables.
func Env(overrides map[string]string, baton *agent.BatonRunEnv) ([]string, []string, error) {
	env := make(map[string]string)
	var secrets []string
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if key == "" || strings.HasPrefix(strings.ToUpper(key), "BATON_") {
			continue
		}
		env[key] = value
		if secretName(key) {
			secrets = append(secrets, value)
		}
	}
	for key, value := range overrides {
		upper := strings.ToUpper(key)
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) ||
			strings.HasPrefix(upper, "BATON_") || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			return nil, nil, errors.New("agent environment contains an invalid or reserved variable")
		}
		env[key] = value
		secrets = append(secrets, value)
	}
	if baton != nil {
		if baton.CLIPath != "" {
			env["BATON_CLI"] = baton.CLIPath
		}
		env["BATON_API_URL"] = baton.APIURL
		env["BATON_RUN_TOKEN"] = baton.RunToken
		env["BATON_ATTACHMENT_DIR"] = baton.AttachmentDir
		env["BATON_RUN_ID"] = baton.RunID
		env["BATON_AGENT_ID"] = baton.AgentID
		env["BATON_WORKSPACE_ID"] = baton.WorkspaceID
		if baton.IssueID != "" {
			env["BATON_ISSUE_ID"] = baton.IssueID
		}
		if baton.ChatID != "" {
			env["BATON_CHAT_ID"] = baton.ChatID
		}
		if baton.WakeupID != "" {
			env["BATON_WAKEUP_ID"] = baton.WakeupID
		}
		if baton.Scope != "" {
			env["BATON_RUN_SCOPE"] = baton.Scope
		}
		if baton.IsChiefOfStaff {
			env["BATON_IS_CHIEF"] = "1"
		}
		if baton.IsSquadLeader {
			env["BATON_IS_SQUAD_LEADER"] = "1"
		}
		secrets = append(secrets, baton.RunToken)
	}
	list := make([]string, 0, len(env))
	for key, value := range env {
		list = append(list, key+"="+value)
	}
	return list, secrets, nil
}

func secretName(key string) bool {
	upper := strings.ToUpper(key)
	for _, marker := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

// MergeMCP overlays agent-private servers on workspace servers by name and
// keeps the first-seen order so generated configuration is deterministic.
func MergeMCP(workspace, private []protocol.MCPServerConfig) []protocol.MCPServerConfig {
	var merged []protocol.MCPServerConfig
	index := make(map[string]int)
	for _, layer := range [][]protocol.MCPServerConfig{workspace, private} {
		for _, server := range layer {
			if i, ok := index[server.Name]; ok {
				merged[i] = server
				continue
			}
			index[server.Name] = len(merged)
			merged = append(merged, server)
		}
	}
	return merged
}

// MergeMCPWithBaton merges workspace and agent-private MCP servers and, when
// running directly on the host with a resolved Baton CLI path, prepends a
// lowest-precedence managed stdio server for `baton mcp serve` (never writing
// credentials to disk; the child inherits BATON_* from the process environment).
func MergeMCPWithBaton(workspace, private []protocol.MCPServerConfig, baton agent.BatonRunEnv, container *agent.ContainerSpec) []protocol.MCPServerConfig {
	var base []protocol.MCPServerConfig
	if container == nil && strings.TrimSpace(baton.CLIPath) != "" {
		base = append(base, protocol.MCPServerConfig{
			Name:      "baton",
			Transport: "stdio",
			Command:   strings.TrimSpace(baton.CLIPath),
			Args:      []string{"mcp", "serve"},
		})
	}
	base = append(base, workspace...)
	return MergeMCP(base, private)
}
