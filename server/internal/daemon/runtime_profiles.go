package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/catalog"
	"baton/server/pkg/protocol"
)

const runtimeProfilePrefix = "prof_"

var daemonRuntimeKeyPattern = regexp.MustCompile(`^prof_[a-z0-9][a-z0-9_-]{0,25}$`)

type profileMetadataAdapter interface {
	ProtocolFamily() string
	SecretValues() []string
}

// profileAdapter wraps a catalog engine adapter with custom binary, fixed CLI arguments,
// and environment overrides from a workspace RuntimeProfile.
type profileAdapter struct {
	agent.Adapter
	profile protocol.DaemonRuntimeProfile
}

func newProfileAdapter(base agent.Adapter, profile protocol.DaemonRuntimeProfile) *profileAdapter {
	return &profileAdapter{
		Adapter: base,
		profile: profile,
	}
}

func (p *profileAdapter) Kind() string {
	return p.profile.RuntimeKey
}

func (p *profileAdapter) ProtocolFamily() string {
	return p.profile.ProtocolFamily
}

func (p *profileAdapter) SecretValues() []string {
	var secrets []string
	for _, v := range p.profile.EnvOverrides {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			secrets = append(secrets, trimmed)
		}
	}
	return secrets
}

func (p *profileAdapter) Probe(ctx context.Context) (agent.ProbeInfo, error) {
	info, err := p.Adapter.Probe(ctx)
	if err != nil {
		return info, err
	}
	info.CLIKind = p.profile.RuntimeKey
	return info, nil
}

func (p *profileAdapter) Start(ctx context.Context, opts agent.RunOptions) (agent.Session, error) {
	if opts.RuntimeKind == "" {
		opts.RuntimeKind = p.Kind()
	}
	if len(p.profile.FixedArgs) > 0 {
		mergedArgs := make([]string, 0, len(p.profile.FixedArgs)+len(opts.CustomArgs))
		mergedArgs = append(mergedArgs, p.profile.FixedArgs...)
		mergedArgs = append(mergedArgs, opts.CustomArgs...)
		opts.CustomArgs = mergedArgs
	}
	if len(p.profile.EnvOverrides) > 0 {
		mergedEnv := make(map[string]string, len(opts.EnvVars)+len(p.profile.EnvOverrides))
		for k, v := range opts.EnvVars {
			mergedEnv[k] = v
		}
		for k, v := range p.profile.EnvOverrides {
			if isReservedDaemonProfileEnvKey(k) {
				continue
			}
			mergedEnv[k] = v
		}
		opts.EnvVars = mergedEnv
	}
	return p.Adapter.Start(ctx, opts)
}

func adapterEngineKind(a agent.Adapter) string {
	if meta, ok := a.(profileMetadataAdapter); ok {
		return meta.ProtocolFamily()
	}
	return a.Kind()
}

func adapterSecretValues(a agent.Adapter) []string {
	if meta, ok := a.(profileMetadataAdapter); ok {
		return meta.SecretValues()
	}
	return nil
}

func isReservedDaemonProfileEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	switch upper {
	case "", "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "IFS", "BASH_ENV", "ENV":
		return true
	}
	return strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "BATON_")
}

func shouldResolveRuntimeProfiles(cfg Config) bool {
	if cfg.EnableRuntimeProfiles != nil {
		return *cfg.EnableRuntimeProfiles
	}
	if len(cfg.CLIs) > 0 {
		for _, cli := range cfg.CLIs {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cli)), runtimeProfilePrefix) {
				return true
			}
		}
		return false
	}
	return len(cfg.Binaries) == 0
}

func buildProfileSecretsRedactor(base *agent.Redactor, profiles []protocol.DaemonRuntimeProfile) *agent.Redactor {
	var extra []string
	for _, p := range profiles {
		for _, v := range p.EnvOverrides {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				extra = append(extra, trimmed)
			}
		}
	}
	if len(extra) == 0 {
		return base
	}
	return agent.NewRedactor(extra...)
}

func probeRuntimeProfiles(
	ctx context.Context,
	cfg Config,
	client *Client,
	id identity,
	existingKinds map[string]bool,
) ([]agent.Adapter, []agent.ProbeInfo, error) {
	if client == nil || !shouldResolveRuntimeProfiles(cfg) {
		return nil, nil, nil
	}
	profiles, err := client.ResolveRuntimeProfiles(ctx, protocol.ResolveDaemonRuntimeProfilesRequest{
		MachineID:    id.MachineID,
		DaemonSecret: id.DaemonSecret,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		var apiErr *apiError
		if errors.As(err, &apiErr) && (apiErr.status == http.StatusNotFound || apiErr.status == http.StatusMethodNotAllowed || apiErr.status == http.StatusNotImplemented || apiErr.status == http.StatusForbidden) {
			return nil, nil, nil
		}
		msg := fmt.Sprintf("skipping runtime profile discovery: %v", err)
		if client.redactor != nil {
			msg = client.redactor.RedactString(msg)
		}
		fmt.Fprintln(cfg.Log, msg)
		return nil, nil, nil
	}
	if len(profiles) == 0 {
		return nil, nil, nil
	}

	var wanted map[string]bool
	if len(cfg.CLIs) > 0 {
		wanted = make(map[string]bool, len(cfg.CLIs))
		for _, raw := range cfg.CLIs {
			k := strings.ToLower(strings.TrimSpace(raw))
			if strings.HasPrefix(k, runtimeProfilePrefix) {
				wanted[k] = true
			}
		}
	}

	redactor := buildProfileSecretsRedactor(client.redactor, profiles)
	var adapters []agent.Adapter
	var probes []agent.ProbeInfo
	seen := make(map[string]bool, len(existingKinds)+len(profiles))
	for k, v := range existingKinds {
		seen[k] = v
	}

	for _, p := range profiles {
		key := strings.ToLower(strings.TrimSpace(p.RuntimeKey))
		if key == "" && p.Slug != "" {
			key = runtimeProfilePrefix + strings.ToLower(strings.TrimSpace(p.Slug))
		}
		p.RuntimeKey = key
		if wanted != nil && !wanted[key] {
			continue
		}
		if !daemonRuntimeKeyPattern.MatchString(key) || seen[key] {
			continue
		}
		family := strings.ToLower(strings.TrimSpace(p.ProtocolFamily))
		if _, ok := agent.LookupEngine(family); !ok {
			continue
		}
		p.ProtocolFamily = family
		binary := strings.TrimSpace(p.CommandPath)
		if binary == "" || strings.ContainsAny(binary, "\x00\r\n") {
			continue
		}
		if strings.ContainsRune(binary, os.PathSeparator) {
			if abs, absErr := filepath.Abs(binary); absErr == nil {
				binary = abs
			}
		}
		p.CommandPath = binary

		base, err := catalog.New(family, catalog.Options{
			Binary:             binary,
			LocalUserConfigDir: cfg.LocalUserConfigDir,
		})
		if err != nil {
			logProfileSkip(cfg, client.redactor, redactor, key, err)
			continue
		}
		wrapped := newProfileAdapter(base, p)
		probe, err := wrapped.Probe(ctx)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err == nil && !probe.Available {
			err = fmt.Errorf("%s profile CLI reported it is unavailable", key)
		}
		if err != nil {
			logProfileSkip(cfg, client.redactor, redactor, key, err)
			continue
		}
		probe.CLIKind = key
		seen[key] = true
		adapters = append(adapters, wrapped)
		probes = append(probes, probe)
	}

	var checks sync.WaitGroup
	for i, adapter := range adapters {
		checks.Go(func() {
			probes[i].ProviderStatus = probeProviderReadiness(ctx, adapter, cfg.LocalUserConfigDir)
		})
	}
	checks.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(wanted) > 0 {
		for k := range wanted {
			if !slices.ContainsFunc(probes, func(p agent.ProbeInfo) bool { return p.CLIKind == k }) {
				return nil, nil, fmt.Errorf("selected runtime profile %q is unavailable", k)
			}
		}
	}
	return adapters, probes, nil
}

func logProfileSkip(cfg Config, baseRedactor, extraRedactor *agent.Redactor, key string, err error) {
	if cfg.Log == nil {
		return
	}
	msg := fmt.Sprintf("skipping %s runtime profile: %v", key, err)
	if baseRedactor != nil {
		msg = baseRedactor.RedactString(msg)
	}
	if extraRedactor != nil {
		msg = extraRedactor.RedactString(msg)
	}
	fmt.Fprintln(cfg.Log, msg)
}
