package catalog

import (
	"context"
	"maps"
	"slices"

	"baton/server/pkg/agent"
)

type profileAdapter struct {
	agent.Adapter
	fixedArgs    []string
	envOverrides map[string]string
}

var _ agent.Adapter = profileAdapter{}

func wrapProfile(base agent.Adapter, opts Options) agent.Adapter {
	if len(opts.FixedArgs) == 0 && len(opts.EnvOverrides) == 0 {
		return base
	}
	return profileAdapter{
		Adapter:      base,
		fixedArgs:    slices.Clone(opts.FixedArgs),
		envOverrides: maps.Clone(opts.EnvOverrides),
	}
}

func (p profileAdapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if len(p.fixedArgs) > 0 {
		mergedArgs := make([]string, 0, len(p.fixedArgs)+len(opts.CustomArgs))
		mergedArgs = append(mergedArgs, p.fixedArgs...)
		mergedArgs = append(mergedArgs, opts.CustomArgs...)
		opts.CustomArgs = mergedArgs
	}
	if len(p.envOverrides) > 0 {
		mergedEnv := make(map[string]string, len(p.envOverrides)+len(opts.EnvVars))
		maps.Copy(mergedEnv, p.envOverrides)
		maps.Copy(mergedEnv, opts.EnvVars)
		opts.EnvVars = mergedEnv
	}
	return p.Adapter.Start(ctx, opts)
}
