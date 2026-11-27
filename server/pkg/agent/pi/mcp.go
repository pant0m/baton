package pi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
)

const maxMCPFileBytes = 2 << 20

type mcpFields map[string]json.RawMessage

type mcpConfig struct {
	Servers            map[string]mcpFields `json:"mcpServers"`
	AutoEnableCodemode *bool                `json:"autoEnableCodemode,omitempty"`
}

type mcpEntry struct {
	name    string
	fields  mcpFields
	managed bool
}

func normalizeName(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "-", "_")
}

// PrepareRunEnv materializes the effective MCP config and bundled tool extension.
// The returned literal credentials are only for the run redactor.
func (a Adapter) PrepareRunEnv(opts agent.RunOptions) (string, func(), []string, error) {
	local, err := a.configDir(opts.LocalUserConfigDir)
	if err != nil {
		return "", nil, nil, err
	}
	entries := make(map[string]mcpEntry)
	var autoEnableCodemode *bool
	if err := overlayLocal(entries, filepath.Join(local, "mcp.json"), false, &autoEnableCodemode); err != nil {
		return "", nil, nil, err
	}
	if err := overlayLocal(entries, filepath.Join(opts.WorkDir, ".pi", "mcp.json"), true, &autoEnableCodemode); err != nil {
		return "", nil, nil, err
	}
	for _, layer := range [][]protocol.MCPServerConfig{opts.WorkspaceMCP, opts.AgentPrivateMCP} {
		for _, server := range layer {
			if err := overlayManaged(entries, server); err != nil {
				return "", nil, nil, err
			}
		}
	}

	secrets := literalMCPSecrets(entries)
	dir, cleanup, err := prepareProviderDir(local)
	if err != nil {
		return "", nil, secrets, err
	}
	if err := writeRunConfig(dir, local, entries, autoEnableCodemode); err != nil {
		cleanup()
		return "", nil, secrets, err
	}
	return dir, cleanup, secrets, nil
}

func overlayLocal(entries map[string]mcpEntry, path string, project bool, autoEnableCodemode **bool) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read MCP config: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxMCPFileBytes+1))
	if err != nil {
		return fmt.Errorf("read MCP config: %w", err)
	}
	if len(data) > maxMCPFileBytes {
		return errors.New("MCP config exceeds 2 MiB")
	}
	var config mcpConfig
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")), &config); err != nil {
		return fmt.Errorf("parse MCP config %s: %w", path, err)
	}
	if config.AutoEnableCodemode != nil {
		*autoEnableCodemode = config.AutoEnableCodemode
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
		if project && fields["auth"] != nil {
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

func literalMCPSecrets(entries map[string]mcpEntry) []string {
	var secrets []string
	for _, entry := range entries {
		for _, field := range []string{"env", "headers"} {
			var values map[string]json.RawMessage
			if json.Unmarshal(entry.fields[field], &values) != nil {
				continue
			}
			for key, raw := range values {
				var value string
				if json.Unmarshal(raw, &value) != nil {
					continue
				}
				decoded, literal := decodeMCPLiteral(value)
				if !literal {
					continue
				}
				spellings := []string{value}
				if decoded != value {
					spellings = append(spellings, decoded)
				}
				secrets = append(secrets, spellings...)
				if field == "headers" && strings.EqualFold(key, "Authorization") {
					for _, spelling := range spellings {
						scheme, credential, found := strings.Cut(strings.TrimSpace(spelling), " ")
						if found && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
							secrets = append(secrets, strings.TrimSpace(credential))
						}
					}
				}
			}
		}
	}
	return secrets
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// decodeMCPLiteral follows Pi's template escaping and skips environment and command references.
func decodeMCPLiteral(value string) (string, bool) {
	if value == "" || strings.HasPrefix(value, "!") {
		return "", false
	}
	prefix, rest, dollar := strings.Cut(value, "$")
	if !dollar {
		return value, true
	}
	var decoded strings.Builder
	// A failed closing-brace search also rules out any later closing brace.
	hasClosingBrace := true
	for dollar {
		decoded.WriteString(prefix)
		switch {
		case strings.HasPrefix(rest, "$") || strings.HasPrefix(rest, "!"):
			decoded.WriteByte(rest[0])
			rest = rest[1:]
		case hasClosingBrace && strings.HasPrefix(rest, "{"):
			end := strings.IndexByte(rest, '}')
			hasClosingBrace = end >= 0
			if hasClosingBrace {
				if envName.MatchString(rest[1:end]) {
					return "", false
				}
				decoded.WriteByte('$')
				decoded.WriteString(rest[:end+1])
				rest = rest[end+1:]
				break
			}
			decoded.WriteByte('$')
		default:
			if rest != "" && envName.MatchString(rest[:1]) {
				return "", false
			}
			decoded.WriteByte('$')
		}
		prefix, rest, dollar = strings.Cut(rest, "$")
	}
	decoded.WriteString(prefix)
	return decoded.String(), true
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

func writeRunConfig(dir, local string, entries map[string]mcpEntry, autoEnableCodemode *bool) error {
	config := mcpConfig{
		Servers: make(map[string]mcpFields, len(entries)), AutoEnableCodemode: autoEnableCodemode,
	}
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
	normalized := make(map[string]json.RawMessage)
	for key, state := range credentials {
		namespace, endpoint, ok := strings.Cut(key, "|")
		if !ok || !strings.HasPrefix(namespace, "mcp__") {
			continue
		}
		if endpoint = normalizeEndpoint(endpoint); endpoint != "" {
			canonical := namespace + "|" + endpoint
			if _, exists := normalized[canonical]; exists {
				// A canonical key can win below. Ambiguous aliases cannot.
				normalized[canonical] = nil
			} else {
				normalized[canonical] = state
			}
		}
	}
	selected := make(map[string]json.RawMessage)
	for _, entry := range entries {
		var endpoint string
		if entry.managed || json.Unmarshal(entry.fields["url"], &endpoint) != nil {
			continue
		}
		if endpoint = normalizeEndpoint(endpoint); endpoint == "" {
			continue
		}
		key := "mcp__" + strings.ReplaceAll(entry.name, "-", "_") + "|" + endpoint
		if state, ok := credentials[key]; ok {
			selected[key] = state
		} else if state := normalized[key]; state != nil {
			selected[key] = state
		}
	}
	if len(selected) == 0 {
		return nil
	}
	return writeJSON(filepath.Join(dir, "mcp-auth.json"), selected)
}

func normalizeEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	// Resolve dot segments without collapsing repeated slashes or decoding
	// escaped slashes. WHATWG also recognizes percent-encoded dots.
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	clean := make([]string, 0, len(parts))
	for i, part := range parts {
		switch strings.ReplaceAll(strings.ToLower(part), "%2e", ".") {
		case "..":
			if len(clean) != 0 {
				clean = clean[:len(clean)-1]
			}
		case ".":
		default:
			clean = append(clean, part)
			continue
		}
		if i == len(parts)-1 {
			clean = append(clean, "")
		}
	}
	u.RawPath = "/" + strings.Join(clean, "/")
	u.Path, _ = url.PathUnescape(u.RawPath)
	return u.String()
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
