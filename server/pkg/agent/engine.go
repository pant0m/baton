package agent

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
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
	KindOpenCode  = "opencode"
	KindGemini    = "gemini"
	KindCursor    = "cursor_cli"
	KindQwen      = "qwen"
	KindCopilot   = "copilot"
	KindCline     = "cline"
	KindAmp         = "amp"
	KindKiro        = "kiro"
	KindAntigravity = "antigravity"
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
	// ManagedMCP means the adapter configures managed MCP servers for each run.
	ManagedMCP bool
	// NativePlugins means the engine natively loads plugin directories (--plugin-dir).
	NativePlugins bool
	// NativeHooks means the engine natively executes plugin lifecycle hooks.
	NativeHooks bool
}

// RunRequest is one agent turn that may be served by a parked warm process.
// WarmPool is nil for an ordinary single run, which keeps the historical
// one-process-per-turn behavior exactly. ResumeSessionID is the engine session
// whose warm process may be reused; when it is empty the engine starts a new
// process and parks it after the turn.
type RunRequest struct {
	BinaryPath       string
	WorkDir          string
	SessionDir       string
	Prompt           string
	SystemPrompt     string
	Model            string
	ThinkingEffort   string
	ExtraArgs        []string
	Env              map[string]string
	BatonEnv         BatonRunEnv
	WorkspaceMCP     []protocol.MCPServerConfig
	AgentPrivateMCP  []protocol.MCPServerConfig
	Skills           []StagedSkill
	SkillPaths       []string
	Plugins          []StagedPlugin
	Container        *ContainerSpec
	Timeout          time.Duration
	ResumeSessionID  string
	WarmPool         *warmpool.Pool
}

// Options returns the run options for this request, forwarding WarmPool so
// engines that implement warm session reuse can acquire and park processes.
func (r RunRequest) Options() RunOptions {
	return RunOptions{
		WorkDir:         r.WorkDir,
		SessionDir:      r.SessionDir,
		SessionID:       r.ResumeSessionID,
		Prompt:          r.Prompt,
		SystemPrompt:    r.SystemPrompt,
		Model:           r.Model,
		ThinkingLevel:   r.ThinkingEffort,
		SkillPaths:      r.SkillPaths,
		Skills:          r.Skills,
		Plugins:         r.Plugins,
		WorkspaceMCP:    r.WorkspaceMCP,
		AgentPrivateMCP: r.AgentPrivateMCP,
		EnvVars:         r.Env,
		BatonEnv:        r.BatonEnv,
		CustomArgs:      r.ExtraArgs,
		Timeout:         r.Timeout,
		Container:       r.Container,
		WarmPool:        r.WarmPool,
	}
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
		Capabilities: EngineCapabilities{PrivateSessionStore: true, LocalUserConfig: true, Steerable: true, ManagedMCP: true},
	},
	{
		Kind: KindClaude, DisplayName: "Claude Code", DefaultBinary: "claude", BinaryFlag: "claude-binary", BinaryEnv: "BATON_CLAUDE_BINARY",
		Capabilities: EngineCapabilities{Steerable: true, ManagedMCP: true, NativePlugins: true, NativeHooks: true},
	},
	{
		Kind: KindCodex, DisplayName: "Codex", DefaultBinary: "codex", BinaryFlag: "codex-binary", BinaryEnv: "BATON_CODEX_BINARY",
		Capabilities: EngineCapabilities{ManagedMCP: true},
	},
	{
		Kind: KindGrok, DisplayName: "Grok", DefaultBinary: "grok", BinaryFlag: "grok-binary", BinaryEnv: "BATON_GROK_BINARY",
	},
	{
		Kind: KindPraisonAI, DisplayName: "PraisonAI", DefaultBinary: "praisonai-code", BinaryFlag: "praisonai-binary", BinaryEnv: "BATON_PRAISONAI_BINARY",
		Capabilities: EngineCapabilities{ManagedMCP: true},
	},
	{Kind: KindOpenCode, DisplayName: "OpenCode", DefaultBinary: "opencode", BinaryFlag: "opencode-binary", BinaryEnv: "BATON_OPENCODE_BINARY"},
	{Kind: KindGemini, DisplayName: "Gemini CLI", DefaultBinary: "gemini", BinaryFlag: "gemini-binary", BinaryEnv: "BATON_GEMINI_BINARY"},
	{Kind: KindCursor, DisplayName: "Cursor CLI", DefaultBinary: "cursor-agent", BinaryFlag: "cursor-binary", BinaryEnv: "BATON_CURSOR_BINARY"},
	{Kind: KindQwen, DisplayName: "Qwen Code", DefaultBinary: "qwen", BinaryFlag: "qwen-binary", BinaryEnv: "BATON_QWEN_BINARY"},
	{Kind: KindCopilot, DisplayName: "GitHub Copilot", DefaultBinary: "copilot", BinaryFlag: "copilot-binary", BinaryEnv: "BATON_COPILOT_BINARY"},
	{Kind: KindCline, DisplayName: "Cline", DefaultBinary: "cline", BinaryFlag: "cline-binary", BinaryEnv: "BATON_CLINE_BINARY"},
	{Kind: KindAmp, DisplayName: "Amp", DefaultBinary: "amp", BinaryFlag: "amp-binary", BinaryEnv: "BATON_AMP_BINARY"},
	{Kind: KindKiro, DisplayName: "Kiro CLI", DefaultBinary: "kiro-cli", BinaryFlag: "kiro-binary", BinaryEnv: "BATON_KIRO_BINARY"},
	{Kind: KindAntigravity, DisplayName: "Antigravity", DefaultBinary: "agy", BinaryFlag: "antigravity-binary", BinaryEnv: "BATON_ANTIGRAVITY_BINARY"},
}

// DefaultSkillScanDirs returns the default user-level skill directories scanned
// by the daemon across supported agent CLIs.
func DefaultSkillScanDirs(home string) []string {
	return []string{
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".codex", "skills"),
		filepath.Join(home, ".gemini", "antigravity", "skills"),
		filepath.Join(home, ".pi", "agent", "skills"),
		filepath.Join(home, ".cursor", "skills"),
		filepath.Join(home, ".config", "opencode", "skills"),
	}
}

// SkillDirSource classifies a scanned skill directory path by the CLI ecosystem
// it belongs to, falling back to "local" for custom directories.
func SkillDirSource(dir string) string {
	normalized := strings.ReplaceAll(filepath.ToSlash(filepath.Clean(dir)), "\\", "/")
	parts := strings.Split(normalized, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		switch strings.ToLower(parts[i]) {
		case ".claude":
			return KindClaude
		case ".codex":
			return KindCodex
		case "antigravity":
			return KindAntigravity
		case ".pi":
			return KindPi
		case ".cursor":
			return "cursor"
		case "opencode":
			return KindOpenCode
		case ".agents":
			return "agents"
		}
	}
	return "local"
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

// PreferredChiefOrder lists engine kinds in preferred auto-binding order for the
// built-in workspace Chief of Staff when multiple CLIs register together.
func PreferredChiefOrder() []string {
	return []string{KindClaude, KindCodex, KindOpenCode, KindGemini, KindAntigravity, KindCursor, KindPi, KindGrok, KindQwen, KindCopilot, KindCline, KindAmp, KindKiro, KindPraisonAI}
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
