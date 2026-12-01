package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"baton/server/pkg/protocol"
)

type mcpCapDeclaration int

const (
	mcpCapInvalid mcpCapDeclaration = iota
	mcpCapOmitted
	mcpCapDeclared
)

type mcpCapabilities struct {
	decl mcpCapDeclaration
	http bool
	sse  bool
}

func extractMCPCapabilities(initResult json.RawMessage) mcpCapabilities {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(initResult, &top); err != nil || top == nil {
		return mcpCapabilities{decl: mcpCapInvalid}
	}
	rawAgentCaps, ok := top["agentCapabilities"]
	if !ok {
		return mcpCapabilities{decl: mcpCapOmitted}
	}
	var agentCaps map[string]json.RawMessage
	if err := json.Unmarshal(rawAgentCaps, &agentCaps); err != nil || agentCaps == nil {
		return mcpCapabilities{decl: mcpCapInvalid}
	}
	rawMCP, ok := agentCaps["mcpCapabilities"]
	if !ok {
		return mcpCapabilities{decl: mcpCapOmitted}
	}
	rawMCP = bytes.TrimSpace(rawMCP)
	if bytes.Equal(rawMCP, []byte("null")) {
		return mcpCapabilities{decl: mcpCapInvalid}
	}
	var caps struct {
		HTTP bool `json:"http"`
		SSE  bool `json:"sse"`
	}
	if err := json.Unmarshal(rawMCP, &caps); err != nil {
		return mcpCapabilities{decl: mcpCapInvalid}
	}
	return mcpCapabilities{decl: mcpCapDeclared, http: caps.HTTP, sse: caps.SSE}
}

func extractLoadSessionSupported(initResult json.RawMessage) (declared bool, supported bool) {
	var top struct {
		AgentCapabilities struct {
			LoadSession *bool `json:"loadSession"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(initResult, &top); err != nil || top.AgentCapabilities.LoadSession == nil {
		return false, false
	}
	return true, *top.AgentCapabilities.LoadSession
}

// buildMCPServers translates Baton's merged MCPServerConfig slice into ACP's
// deterministic session/new mcpServers array format.
func buildMCPServers(servers []protocol.MCPServerConfig, caps mcpCapabilities, tolerateOmittedRemote bool) ([]map[string]any, error) {
	if len(servers) == 0 {
		return []map[string]any{}, nil
	}
	allowHTTP := caps.http || (caps.decl == mcpCapOmitted && tolerateOmittedRemote)
	allowSSE := caps.sse || (caps.decl == mcpCapOmitted && tolerateOmittedRemote)

	out := make([]map[string]any, 0, len(servers))
	for _, s := range servers {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(s.Transport)) {
		case "stdio":
			cmd := strings.TrimSpace(s.Command)
			if cmd == "" {
				continue
			}
			args := s.Args
			if args == nil {
				args = []string{}
			} else {
				args = slices.Clone(args)
			}
			envPairs := sortedKeyValuePairs(s.Env)
			entry := map[string]any{
				"name":    name,
				"command": cmd,
				"args":    args,
				"env":     envPairs,
			}
			if cwd := strings.TrimSpace(s.Cwd); cwd != "" {
				entry["cwd"] = cwd
			}
			out = append(out, entry)
		case "http", "streamable-http", "http_streamable":
			u := strings.TrimSpace(s.URL)
			if u == "" || !allowHTTP {
				continue
			}
			out = append(out, map[string]any{
				"type":    "http",
				"name":    name,
				"url":     u,
				"headers": sortedKeyValuePairs(s.Headers),
			})
		case "sse":
			u := strings.TrimSpace(s.URL)
			if u == "" || !allowSSE {
				continue
			}
			out = append(out, map[string]any{
				"type":    "sse",
				"name":    name,
				"url":     u,
				"headers": sortedKeyValuePairs(s.Headers),
			})
		default:
			return nil, fmt.Errorf("unsupported managed MCP transport %q for server %q", s.Transport, name)
		}
	}
	return out, nil
}

func sortedKeyValuePairs(m map[string]string) []map[string]string {
	if len(m) == 0 {
		return []map[string]string{}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]string{"name": k, "value": m[k]})
	}
	return out
}
