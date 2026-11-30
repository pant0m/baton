// Package catalog constructs the adapter of each engine in agent.Engines.
// It is the only package that imports every adapter, so pkg/agent stays free
// of adapter dependencies.
package catalog

import (
	"context"
	"fmt"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/amp"
	"baton/server/pkg/agent/antigravity"
	"baton/server/pkg/agent/claude"
	"baton/server/pkg/agent/cline"
	"baton/server/pkg/agent/copilot"
	"baton/server/pkg/agent/cursor"
	"baton/server/pkg/agent/gemini"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/kiro"
	"baton/server/pkg/agent/opencode"
	"baton/server/pkg/agent/qwen"

	"baton/server/pkg/agent/codex"
	"baton/server/pkg/agent/grok"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/agent/praisonai"
)

// Options configures a constructed adapter.
type Options struct {
	// Binary overrides the engine's default executable.
	Binary string
	// LocalUserConfigDir is passed to engines whose capabilities read it.
	LocalUserConfigDir string
}

var constructors = map[string]func(Options) agent.Adapter{
	agent.KindPi: func(o Options) agent.Adapter {
		return pi.Adapter{BinaryPath: o.Binary, LocalUserConfigDir: o.LocalUserConfigDir}
	},
	agent.KindClaude:    func(o Options) agent.Adapter { return claude.Adapter{BinaryPath: o.Binary} },
	agent.KindCodex:     func(o Options) agent.Adapter { return codex.Adapter{BinaryPath: o.Binary} },
	agent.KindGrok:      func(o Options) agent.Adapter { return grok.Adapter{BinaryPath: o.Binary} },
	agent.KindPraisonAI: func(o Options) agent.Adapter { return praisonai.Adapter{BinaryPath: o.Binary} },
	agent.KindOpenCode:  func(o Options) agent.Adapter { return opencode.New(o.Binary) },
	agent.KindGemini:    func(o Options) agent.Adapter { return gemini.New(o.Binary) },
	agent.KindCursor:    func(o Options) agent.Adapter { return cursor.New(o.Binary) },
	agent.KindQwen:      func(o Options) agent.Adapter { return qwen.New(o.Binary) },
	agent.KindCopilot:   func(o Options) agent.Adapter { return copilot.New(o.Binary) },
	agent.KindCline:     func(o Options) agent.Adapter { return cline.New(o.Binary) },
	agent.KindAmp:         func(o Options) agent.Adapter { return amp.New(o.Binary) },
	agent.KindKiro:        func(o Options) agent.Adapter { return kiro.New(o.Binary) },
	agent.KindAntigravity: func(o Options) agent.Adapter { return antigravity.Adapter{BinaryPath: o.Binary} },
}

func init() {
	agent.RegisterCommandRunner(cliproc.Exec)
}

// RunVerificationCommand executes a bounded verification command via cliproc
// on the host or inside spec.Container.
func RunVerificationCommand(ctx context.Context, spec agent.CommandSpec) (agent.CommandResult, error) {
	return cliproc.Exec(ctx, spec)
}

// New returns the adapter of an engine kind. An unknown kind is an error;
// it never falls back to another engine.
func New(kind string, opts Options) (agent.Adapter, error) {
	build, ok := constructors[kind]
	if !ok {
		return nil, fmt.Errorf("unknown agent CLI kind %q", kind)
	}
	return build(opts), nil
}
