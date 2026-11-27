package pi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

type mcpFields map[string]json.RawMessage

type mcpConfig struct {
	Servers map[string]mcpFields `json:"mcpServers"`
}

type mcpEntry struct {
	name    string
	fields  mcpFields
	managed bool
}

func normalizeName(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "-", "_")
}

// PrepareRunEnv materializes the authoritative MCP config and bundled tool extension.
func (a Adapter) PrepareRunEnv(opts agent.RunOptions) (string, func(), error) {
	local, err := a.configDir(opts.LocalUserConfigDir)
	if err != nil {
		return "", nil, err
	}
	entries := make(map[string]mcpEntry)
	if err := overlayLocal(entries, filepath.Join(local, "mcp.json"), false); err != nil {
		return "", nil, err
	}
	if err := overlayLocal(entries, filepath.Join(opts.WorkDir, ".pi", "mcp.json"), true); err != nil {
		return "", nil, err
	}
	for _, layer := range [][]protocol.MCPServerConfig{opts.WorkspaceMCP, opts.AgentPrivateMCP} {
		for _, server := range layer {
			if err := overlayManaged(entries, server); err != nil {
				return "", nil, err
			}
		}
	}

	dir, cleanup, err := prepareProviderDir(local)
	if err != nil {
		return "", nil, err
	}
	if err := writeRunConfig(dir, local, entries); err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}

func overlayLocal(entries map[string]mcpEntry, path string, project bool) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read MCP config: %w", err)
	}
	var config mcpConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("parse MCP config %s: %w", path, err)
	}
	names := make([]string, 0, len(config.Servers))
	for name := range config.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fields := config.Servers[name]
		if fields == nil {
			continue
		}
		key := normalizeName(name)
		if project && fields["command"] == nil && fields["url"] == nil && fields["type"] == nil {
			if base, exists := entries[key]; exists {
				for _, field := range []string{"enabled", "exposure", "toolExposure"} {
					if value, ok := fields[field]; ok {
						base.fields[field] = value
					}
				}
			}
			continue
		}
		entries[key] = mcpEntry{name: name, fields: fields}
	}
	return nil
}

func overlayManaged(entries map[string]mcpEntry, s protocol.MCPServerConfig) error {
	data := map[string]any{"type": s.Transport}
	if s.Description != "" {
		data["description"] = s.Description
	}
	switch s.Transport {
	case "stdio":
		data["command"] = s.Command
		if len(s.Args) > 0 {
			data["args"] = s.Args
		}
		if len(s.Env) > 0 {
			data["env"] = s.Env
		}
		if s.Cwd != "" {
			data["cwd"] = s.Cwd
		}
	case "http":
		data["url"] = s.URL
		if len(s.Headers) > 0 {
			data["headers"] = s.Headers
		}
	default:
		return errors.New("unsupported managed MCP transport")
	}
	fields := make(mcpFields, len(data))
	for key, value := range data {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		fields[key] = raw
	}
	entries[normalizeName(s.Name)] = mcpEntry{name: s.Name, fields: fields, managed: true}
	return nil
}

func prepareProviderDir(local string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "baton-pi-agent-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	for _, name := range []string{"auth.json", "models.json", "models-store.json"} {
		data, err := os.ReadFile(filepath.Join(local, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), data, 0600)
		}
		if err != nil {
			cleanup()
			return "", nil, fmt.Errorf("copy Pi provider config: %w", err)
		}
	}
	return dir, cleanup, nil
}

func writeRunConfig(dir, local string, entries map[string]mcpEntry) error {
	config := mcpConfig{Servers: make(map[string]mcpFields, len(entries))}
	for _, entry := range entries {
		config.Servers[entry.name] = entry.fields
	}
	if err := writeJSON(filepath.Join(dir, "mcp.json"), config); err != nil {
		return err
	}
	if err := copyMCPAuth(dir, local, entries); err != nil {
		return err
	}
	return writeExtension(dir)
}

func copyMCPAuth(dir, local string, entries map[string]mcpEntry) error {
	data, err := os.ReadFile(filepath.Join(local, "mcp-auth.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var credentials map[string]json.RawMessage
	if err := json.Unmarshal(data, &credentials); err != nil {
		return fmt.Errorf("parse MCP OAuth state: %w", err)
	}
	// URL-only legacy credentials can be picked up by any server at that URL.
	// Copy only state scoped to the name and endpoint of a surviving local server.
	selected := make(map[string]json.RawMessage)
	for _, entry := range entries {
		var endpoint string
		if entry.managed || json.Unmarshal(entry.fields["url"], &endpoint) != nil {
			continue
		}
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" {
			continue
		}
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
			u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
		}
		if u.Path == "" {
			u.Path = "/"
		}
		key := "mcp__" + strings.ReplaceAll(entry.name, "-", "_") + "|" + u.String()
		if state, ok := credentials[key]; ok {
			selected[key] = state
		}
	}
	if len(selected) == 0 {
		return nil
	}
	return writeJSON(filepath.Join(dir, "mcp-auth.json"), selected)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
