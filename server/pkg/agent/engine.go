package agent

import (
	"fmt"
	"slices"
)

// Engine kinds. Each adapter, the catalog, the daemon flags and the web
// client's CLI kind list (packages/core/runtimes/cli-kinds.ts) derive from
// these and from engines below; archtest keeps the web list in step.
const (
	KindPi        = "pi"
	KindClaude    = "claude"
	KindCodex     = "codex"
	KindGrok      = "grok"
	KindPraisonAI = "praisonai"
)

// EngineCapabilities is static metadata about an engine that the daemon needs
// before it has probed the CLI.
type EngineCapabilities struct {
	// PrivateSessionStore means sessions live in Baton's private session
	// directory, so a resume needs the session file on this machine. Other
	// engines keep their own session store and resume by ID.
	PrivateSessionStore bool
	// LocalUserConfig means the adapter reads the daemon's local user
	// configuration directory.
	LocalUserConfig bool
	// Steerable means the engine can accept input during an RPC-mode run.
	Steerable bool
}

// EngineSpec describes one agent CLI that Baton can drive.
type EngineSpec struct {
	Kind          string
	DisplayName   string
	DefaultBinary string
	// BinaryFlag is the "baton daemon start" flag that overrides the binary.
	BinaryFlag string
	// BinaryEnv is the environment variable that overrides the binary when the flag is unset.
	BinaryEnv    string
	Capabilities EngineCapabilities
}

var engines = []EngineSpec{
	{
		Kind: KindPi, DisplayName: "Pi", DefaultBinary: "pi", BinaryFlag: "pi-binary", BinaryEnv: "BATON_PI_BINARY",
		Capabilities: EngineCapabilities{PrivateSessionStore: true, LocalUserConfig: true, Steerable: true},
	},
	{
		Kind: KindClaude, DisplayName: "Claude Code", DefaultBinary: "claude", BinaryFlag: "claude-binary", BinaryEnv: "BATON_CLAUDE_BINARY",
		Capabilities: EngineCapabilities{Steerable: true},
	},
	{
		Kind: KindCodex, DisplayName: "Codex", DefaultBinary: "codex", BinaryFlag: "codex-binary", BinaryEnv: "BATON_CODEX_BINARY",
	},
	{
		Kind: KindGrok, DisplayName: "Grok", DefaultBinary: "grok", BinaryFlag: "grok-binary", BinaryEnv: "BATON_GROK_BINARY",
	},
	{
		Kind: KindPraisonAI, DisplayName: "PraisonAI", DefaultBinary: "praisonai-code", BinaryFlag: "praisonai-binary", BinaryEnv: "BATON_PRAISONAI_BINARY",
	},
}

// Engines lists every supported engine in the daemon's preferred order.
func Engines() []EngineSpec { return slices.Clone(engines) }

// EngineKinds lists the kinds of Engines in order.
func EngineKinds() []string {
	kinds := make([]string, len(engines))
	for i, engine := range engines {
		kinds[i] = engine.Kind
	}
	return kinds
}

// MustEngine returns the engine of a kind and panics on an unknown kind. Use
// it with the Kind constants, where an unknown kind is a programming error.
func MustEngine(kind string) EngineSpec {
	engine, ok := LookupEngine(kind)
	if !ok {
		panic(fmt.Sprintf("agent: unknown engine kind %q", kind))
	}
	return engine
}

// LookupEngine returns the engine of a kind.
func LookupEngine(kind string) (EngineSpec, bool) {
	index := slices.IndexFunc(engines, func(engine EngineSpec) bool { return engine.Kind == kind })
	if index < 0 {
		return EngineSpec{}, false
	}
	return engines[index], true
}
