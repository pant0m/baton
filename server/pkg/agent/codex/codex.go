// Package codex adapts the Codex CLI non-interactive exec mode and its JSONL
// event stream to the agent contract.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

var engine = agent.MustEngine(agent.KindCodex)

type Adapter struct {
	BinaryPath string
}

var _ agent.Adapter = Adapter{}

func (a Adapter) Kind() string { return engine.Kind }

func (a Adapter) binary() string {
	if a.BinaryPath == "" {
		return engine.DefaultBinary
	}
	return a.BinaryPath
}

func (a Adapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	return cliproc.Probe(ctx, engine.Kind, engine.DisplayName, a.binary())
}

// managedFlags are the flags Baton sets for approvals, sandboxing, framing,
// the working directory, and managed MCP servers; custom arguments may not
// override them.
var managedFlags = agent.ManagedFlags{
	Flags: []string{
		"--dangerously-bypass-approvals-and-sandbox", "--json", "--cd", "-C",
		"--permission-mode", "--dangerously-skip-permissions", "--mcp-config", "--strict-mcp-config",
		"--output-format", "--input-format", "--resume", "--session-id", "-p", "--print", "--prompt-file", "--cwd",
	},
	ConfigFlags:    []string{"-c", "--config"},
	ConfigPrefixes: []string{"mcp_servers."},
}

// effort maps Baton thinking levels onto Codex reasoning effort values.
var effort = map[string]string{
	"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "xhigh",
}

func cliModel(model string) string {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"openai/", "codex/"} {
		if rest, ok := strings.CutPrefix(model, prefix); ok {
			return rest
		}
	}
	return model
}

func (a Adapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	return cliproc.StartWithResumeFallback(ctx, opts, a.startOnce)
}

func (a Adapter) startOnce(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if opts.Mode != "" && opts.Mode != "json" && opts.Mode != "rpc" && opts.Mode != "draft" {
		return nil, errors.New("unsupported Codex run mode")
	}
	if err := managedFlags.Validate(opts.CustomArgs); err != nil {
		return nil, err
	}
	env, secrets, err := cliproc.Env(opts.EnvVars, &opts.BatonEnv)
	if err != nil {
		return nil, err
	}
	servers := cliproc.MergeMCPWithBaton(opts.WorkspaceMCP, opts.AgentPrivateMCP, opts.BatonEnv, opts.Container)
	redactor := agent.NewRedactor(append(secrets, agent.MCPSecrets(servers)...)...)
	prompt := buildPrompt(opts)
	if len(prompt) > cliproc.MaxPromptBytes {
		return nil, errors.New("Codex prompt exceeds 1 MiB")
	}
	model := cliModel(opts.Model)
	mappedEffort := ""
	if level := strings.TrimSpace(opts.ThinkingLevel); level != "" && level != "off" {
		ok := false
		mappedEffort, ok = effort[level]
		if !ok {
			return nil, errors.New("invalid argument: unsupported thinking level")
		}
	}
	overrides, mcpEnv, err := mcpOverrides(servers, env)
	if err != nil {
		return nil, errors.New(redactor.RedactString(err.Error()))
	}

	if opts.WarmPool != nil && opts.Container == nil && !opts.EphemeralWorkDir && opts.Mode != "draft" &&
		probeAppServerSupport(ctx, a.binary()) {
		return a.startWarm(ctx, opts, cliproc.StripBatonEnv(env), secrets, servers, model, mappedEffort, overrides, mcpEnv, prompt, redactor)
	}

	allSkillPaths := cliproc.AllSkillPaths(opts.Skills, opts.SkillPaths)
	container, effectiveWorkDir := opts.Container.ForRun(opts.WorkDir, opts.SessionDir, allSkillPaths)
	var args []string
	if opts.SessionID != "" {
		args = []string{"exec", "resume", opts.SessionID, "--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "-c", "project_doc_max_bytes=131072"}
	} else {
		args = []string{"exec", "--json", "--dangerously-bypass-approvals-and-sandbox", "--skip-git-repo-check", "-C", effectiveWorkDir, "-c", "project_doc_max_bytes=131072"}
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	if mappedEffort != "" {
		args = append(args, "-c", "model_reasoning_effort="+tomlString(mappedEffort))
	}
	args = append(args, overrides...)
	env = append(env, mcpEnv...)
	args = append(args, opts.CustomArgs...)
	args = append(args, "-")
	return cliproc.Start(ctx, cliproc.Spec{
		Name: engine.DisplayName, Binary: a.binary(), Args: args, Env: env, Dir: opts.WorkDir, Stdin: prompt,
		Timeout: opts.Timeout, Redactor: redactor, Parser: &parser{model: model}, Container: container,
	})
}

// buildPrompt carries agent instructions and a deterministic Level-1 XML skill
// catalog in the prompt because exec mode has no separate system prompt option.
func buildPrompt(opts agent.RunOptions) string {
	return cliproc.RunPrompt(opts)
}

var safeServerName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// envName matches variable names Codex can forward to a stdio server.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// mcpOverrides renders managed servers as -c overrides. Secret values never
// enter argv: stdio variables are forwarded by name from the Codex process
// environment and HTTP headers are read from private environment variables.
func mcpOverrides(servers []protocol.MCPServerConfig, base []string) ([]string, []string, error) {
	inherited := make(map[string]string, len(base))
	for _, entry := range base {
		key, value, _ := strings.Cut(entry, "=")
		inherited[key] = value
	}
	var args, env []string
	set := func(key, value string) {
		args = append(args, "-c", key+"="+value)
	}
	for i, server := range servers {
		if !safeServerName.MatchString(server.Name) {
			continue
		}
		prefix := "mcp_servers." + server.Name
		switch server.Transport {
		case "stdio":
			if server.Command == "" {
				continue
			}
			set(prefix+".command", tomlString(server.Command))
			if len(server.Args) > 0 {
				set(prefix+".args", tomlArray(server.Args))
			}
			if server.Cwd != "" {
				set(prefix+".cwd", tomlString(server.Cwd))
			}
			if len(server.Env) > 0 {
				names := make([]string, 0, len(server.Env))
				for key, value := range server.Env {
					if !envName.MatchString(key) || strings.HasPrefix(strings.ToUpper(key), "BATON_") {
						return nil, nil, fmt.Errorf("invalid argument: MCP server %q has an unsupported environment variable name", server.Name)
					}
					if current, exists := inherited[key]; exists && current != value {
						return nil, nil, fmt.Errorf("invalid argument: MCP server %q environment variable %s conflicts with the agent environment", server.Name, key)
					}
					inherited[key] = value
					env = append(env, key+"="+value)
					names = append(names, key)
				}
				slices.Sort(names)
				set(prefix+".env_vars", tomlArray(names))
			}
		case "http", "sse":
			if server.URL == "" {
				continue
			}
			set(prefix+".url", tomlString(server.URL))
			if len(server.Headers) > 0 {
				keys := make([]string, 0, len(server.Headers))
				for key := range server.Headers {
					keys = append(keys, key)
				}
				slices.Sort(keys)
				refs := make(map[string]string, len(keys))
				for j, key := range keys {
					name := fmt.Sprintf("BATON_MCP_HEADER_%d_%d", i, j)
					env = append(env, name+"="+server.Headers[key])
					refs[key] = name
				}
				set(prefix+".env_http_headers", tomlTable(keys, refs))
			}
		default:
			return nil, nil, fmt.Errorf("unsupported managed MCP transport for server %q", server.Name)
		}
	}
	return args, env, nil
}

// JSON string escapes are a subset of TOML basic string escapes.
func tomlString(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func tomlArray(values []string) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = tomlString(value)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func tomlTable(keys []string, values map[string]string) string {
	parts := make([]string, len(keys))
	for i, key := range keys {
		parts[i] = tomlString(key) + "=" + tomlString(values[key])
	}
	return "{" + strings.Join(parts, ",") + "}"
}
