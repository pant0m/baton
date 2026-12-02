// Package catalog constructs the adapter of each engine in agent.Engines.
// It is the only package that imports every adapter, so pkg/agent stays free
// of adapter dependencies.
package catalog

import (
	"context"
	"fmt"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/acpcli"
	"baton/server/pkg/agent/amp"
	"baton/server/pkg/agent/antigravity"
	"baton/server/pkg/agent/claude"
	"baton/server/pkg/agent/cline"
	"baton/server/pkg/agent/codex"
	"baton/server/pkg/agent/copilot"
	"baton/server/pkg/agent/cursor"
	"baton/server/pkg/agent/devin"
	"baton/server/pkg/agent/droid"
	"baton/server/pkg/agent/gemini"
	"baton/server/pkg/agent/grok"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/agent/kiro"
	"baton/server/pkg/agent/omp"
	"baton/server/pkg/agent/openclaw"
	"baton/server/pkg/agent/opencode"
	"baton/server/pkg/agent/pi"
	"baton/server/pkg/agent/praisonai"
	"baton/server/pkg/agent/qwen"
	"baton/server/pkg/agent/zeroclaw"
)

// Options configures a constructed adapter.
type Options struct {
	// Binary overrides the engine's default executable.
	Binary string
	// LocalUserConfigDir is passed to engines whose capabilities read it.
	LocalUserConfigDir string
	// FixedArgs are prepended to RunOptions.CustomArgs for custom runtime profiles.
	FixedArgs []string
	// EnvOverrides are merged underneath RunOptions.EnvVars for custom runtime profiles.
	EnvOverrides map[string]string
}

var constructors = map[string]func(Options) agent.Adapter{
	agent.KindPi: func(o Options) agent.Adapter {
		return pi.Adapter{BinaryPath: o.Binary, LocalUserConfigDir: o.LocalUserConfigDir}
	},
	agent.KindClaude:      func(o Options) agent.Adapter { return claude.Adapter{BinaryPath: o.Binary} },
	agent.KindCodex:       func(o Options) agent.Adapter { return codex.Adapter{BinaryPath: o.Binary} },
	agent.KindGrok:        func(o Options) agent.Adapter { return grok.Adapter{BinaryPath: o.Binary} },
	agent.KindPraisonAI:   func(o Options) agent.Adapter { return praisonai.Adapter{BinaryPath: o.Binary} },
	agent.KindOpenCode:    func(o Options) agent.Adapter { return opencode.New(o.Binary) },
	agent.KindGemini:      func(o Options) agent.Adapter { return gemini.New(o.Binary) },
	agent.KindCursor:      func(o Options) agent.Adapter { return cursor.New(o.Binary) },
	agent.KindQwen:        func(o Options) agent.Adapter { return qwen.New(o.Binary) },
	agent.KindCopilot:     func(o Options) agent.Adapter { return copilot.New(o.Binary) },
	agent.KindCline:       func(o Options) agent.Adapter { return cline.New(o.Binary) },
	agent.KindAmp:         func(o Options) agent.Adapter { return amp.New(o.Binary) },
	agent.KindKiro:        func(o Options) agent.Adapter { return kiro.New(o.Binary) },
	agent.KindAntigravity: func(o Options) agent.Adapter { return antigravity.Adapter{BinaryPath: o.Binary} },
	agent.KindKimi:        func(o Options) agent.Adapter { return acpcli.New(agent.KindKimi, o.Binary) },
	agent.KindTraeCLI:     func(o Options) agent.Adapter { return acpcli.New(agent.KindTraeCLI, o.Binary) },
	agent.KindQoder:       func(o Options) agent.Adapter { return acpcli.New(agent.KindQoder, o.Binary) },
	agent.KindQoderCLICN:  func(o Options) agent.Adapter { return acpcli.New(agent.KindQoderCLICN, o.Binary) },
	agent.KindCodeBuddy:   func(o Options) agent.Adapter { return acpcli.New(agent.KindCodeBuddy, o.Binary) },
	agent.KindCodeArts:    func(o Options) agent.Adapter { return acpcli.New(agent.KindCodeArts, o.Binary) },
	agent.KindDevEco:      func(o Options) agent.Adapter { return acpcli.New(agent.KindDevEco, o.Binary) },
	agent.KindZCode:       func(o Options) agent.Adapter { return acpcli.New(agent.KindZCode, o.Binary) },
	agent.KindMCode:       func(o Options) agent.Adapter { return acpcli.New(agent.KindMCode, o.Binary) },
	agent.KindDSH:         func(o Options) agent.Adapter { return acpcli.New(agent.KindDSH, o.Binary) },
	agent.KindQwenPaw:     func(o Options) agent.Adapter { return acpcli.New(agent.KindQwenPaw, o.Binary) },
	agent.KindOMP: func(o Options) agent.Adapter {
		return omp.Adapter{BinaryPath: o.Binary, LocalUserConfigDir: o.LocalUserConfigDir}
	},
	agent.KindHermes:   func(o Options) agent.Adapter { return acpcli.New(agent.KindHermes, o.Binary) },
	agent.KindOpenClaw: func(o Options) agent.Adapter { return openclaw.New(o.Binary) },
	agent.KindZeroClaw: func(o Options) agent.Adapter { return zeroclaw.New(o.Binary) },
	agent.KindDroid:    func(o Options) agent.Adapter { return droid.New(o.Binary) },
	agent.KindDevin:    func(o Options) agent.Adapter { return devin.New(o.Binary) },
	agent.KindReasonix: func(o Options) agent.Adapter { return acpcli.New(agent.KindReasonix, o.Binary) },
	agent.KindDim:      func(o Options) agent.Adapter { return acpcli.New(agent.KindDim, o.Binary) },
	agent.KindMuse:     func(o Options) agent.Adapter { return acpcli.New(agent.KindMuse, o.Binary) },
}

func RecoverInstallation(ctx context.Context, id, dir, docker string) (context.Context, error) {
	return cliproc.RecoverInstallation(ctx, id, dir, docker)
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
	return wrapProfile(build(opts), opts), nil
}
