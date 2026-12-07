// Package acpcli provides table-driven ACP JSON-RPC 2.0 adapters for CLI engines
// that speak the Agent Client Protocol over stdio.
package acpcli

import (
	"fmt"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/acp"
)

var defaultManagedFlags = agent.ManagedFlags{
	Flags: []string{
		"--", "--mcp-config", "--strict-mcp-config",
		"--output-format", "--input-format",
		"--resume", "--session-id", "--print",
	},
}

var configs = map[string]acp.Config{
	agent.KindKimi: {
		Kind:            agent.KindKimi,
		Provider:        "moonshot",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"provider", "list", "--json"},
		ParseModels:     parseKimiModels,
		HideModelErrors: true,
	},
	agent.KindTraeCLI: {
		Kind:     agent.KindTraeCLI,
		Provider: "trae",
		BuildArgs: func(opts agent.RunOptions, draft bool) ([]string, error) {
			args := []string{"acp", "serve"}
			if !draft {
				args = append(args, "--yolo")
			}
			args = append(args, opts.CustomArgs...)
			return args, nil
		},
		ManagedFlags:   defaultManagedFlags,
		ResumeMethod:   "session/load",
		ListModelsArgs: []string{"models", "--json"},
	},
	agent.KindQoder: {
		Kind:     agent.KindQoder,
		Provider: "qoder",
		BuildArgs: func(opts agent.RunOptions, draft bool) ([]string, error) {
			var args []string
			if !draft {
				args = append(args, "--yolo")
			}
			args = append(args, "--acp")
			args = append(args, opts.CustomArgs...)
			return args, nil
		},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindQoderCLICN: {
		Kind:     agent.KindQoderCLICN,
		Provider: "qoder",
		BuildArgs: func(opts agent.RunOptions, draft bool) ([]string, error) {
			var args []string
			if !draft {
				args = append(args, "--yolo")
			}
			args = append(args, "--acp")
			args = append(args, opts.CustomArgs...)
			return args, nil
		},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindCodeBuddy: {
		Kind:            agent.KindCodeBuddy,
		Provider:        "codebuddy",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindCodeArts: {
		Kind:            agent.KindCodeArts,
		Provider:        "codearts",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindDevEco: {
		Kind:            agent.KindDevEco,
		Provider:        "deveco",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindZCode: {
		Kind:            agent.KindZCode,
		Provider:        "zcode",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindMCode: {
		Kind:           agent.KindMCode,
		Provider:       "minimax",
		Args:           []string{"acp"},
		ManagedFlags:   defaultManagedFlags,
		ResumeMethod:   "session/load",
		ListModelsArgs: []string{"models", "--json"},
	},
	agent.KindDSH: {
		Kind:            agent.KindDSH,
		Provider:        "deepseek",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindQwenPaw: {
		Kind:         agent.KindQwenPaw,
		Provider:     "qwenpaw",
		Args:         []string{"acp"},
		ManagedFlags: defaultManagedFlags,
		ResumeMethod: "session/load",
		SessionMeta: func(workDir string) map[string]any {
			return map[string]any{"qwenpaw.coding_project_dir": workDir}
		},
		ListModelsArgs: []string{"models", "--json"},
	},
	agent.KindHermes: {
		Kind:                     agent.KindHermes,
		Provider:                 "hermes",
		BuildArgs:                buildHermesArgs,
		ManagedFlags:             defaultManagedFlags,
		TryLoadFallback:          true,
		TolerateOmittedRemoteMCP: true,
		ListModelsArgs:           []string{"models", "--json"},
	},
	agent.KindReasonix: {
		Kind:     agent.KindReasonix,
		Provider: "reasonix",
		Args: []string{
			"acp",
			"--profile", "balanced",
			"--planner", "auto",
			"--sandbox-network", "auto",
			"--sandbox-bash", "auto",
			"--workspace-only",
		},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
	agent.KindDim: {
		Kind:         agent.KindDim,
		Provider:     "dim",
		Args:         []string{"acp"},
		ManagedFlags: defaultManagedFlags,
		ResumeMethod: "session/load",
		InitConfigOptions: []acp.ConfigOption{
			{ID: "permission", Value: "full-access"},
			{ID: "mode", Value: "agent"},
		},
		ThinkingConfigID: "thinking_effort",
		ListModelsArgs:   []string{"models", "--json"},
	},
	agent.KindMuse: {
		Kind:            agent.KindMuse,
		Provider:        "muse",
		Args:            []string{"acp"},
		ManagedFlags:    defaultManagedFlags,
		TryLoadFallback: true,
		ListModelsArgs:  []string{"models", "--json"},
	},
}

// buildHermesArgs places global Hermes flags (-p / --profile) before the "acp"
// subcommand and subcommand flags after "acp".
func buildHermesArgs(opts agent.RunOptions, _ bool) ([]string, error) {
	var globalArgs, subArgs []string
	for i := 0; i < len(opts.CustomArgs); i++ {
		arg := opts.CustomArgs[i]
		if arg == "-p" || arg == "--profile" {
			globalArgs = append(globalArgs, arg)
			if i+1 < len(opts.CustomArgs) {
				i++
				globalArgs = append(globalArgs, opts.CustomArgs[i])
			}
			continue
		}
		if strings.HasPrefix(arg, "--profile=") || (strings.HasPrefix(arg, "-p") && !strings.HasPrefix(arg, "--") && len(arg) > 2) {
			globalArgs = append(globalArgs, arg)
			continue
		}
		subArgs = append(subArgs, arg)
	}
	out := make([]string, 0, len(globalArgs)+1+len(subArgs))
	out = append(out, globalArgs...)
	out = append(out, "acp")
	out = append(out, subArgs...)
	return out, nil
}

// New constructs the ACP adapter for a supported ACP engine kind.
func New(kind, binary string) agent.Adapter {
	cfg, ok := configs[kind]
	if !ok {
		panic(fmt.Sprintf("acpcli: unsupported ACP engine kind %q", kind))
	}
	return acp.New(binary, cfg)
}
