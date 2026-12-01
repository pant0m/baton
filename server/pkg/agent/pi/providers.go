package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/internal/cliproc"
	"baton/server/pkg/protocol"
)

const (
	maxAuthMetadataBytes     = 2 << 20
	maxProviderChecks        = 32
	maxProviderNameBytes     = 128
	providerCheckConcurrency = 4
	maxAuthCheckOutputBytes  = 64 << 10
	defaultProviderTimeout   = 20 * time.Second
	providerModelListTimeout = 15 * time.Second
	// Unix milliseconds for 9999-12-31; anything later is not a real expiry.
	maxExpiresMillis = 253402300799999
)

var safeReason = regexp.MustCompile(`^[a-z0-9_-]+$`)

// authMetadata is the only part of a stored credential this package reads.
// Tokens and keys are never decoded.
type authMetadata struct {
	Type      string
	ExpiresAt *time.Time
}

type authCheckOutput struct {
	Status   string `json:"status"`
	AuthType string `json:"authType"`
	Reason   string `json:"reason"`
}

// ProviderStatus reports per-provider credential readiness without exposing credentials.
func (a Adapter) ProviderStatus(ctx context.Context, opts agent.ProviderStatusOptions) (protocol.ProviderStatusResponse, error) {
	return a.ProviderStatusWithModels(ctx, opts, a.ListModels)
}

// ProviderStatusWithModels reports per-provider credential readiness using listFn for model discovery.
func (a Adapter) ProviderStatusWithModels(
	ctx context.Context,
	opts agent.ProviderStatusOptions,
	listFn func(context.Context, agent.ListModelsOptions) (protocol.ListModelsResponse, error),
) (protocol.ProviderStatusResponse, error) {
	out := protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}
	local, err := a.configDir(opts.LocalUserConfigDir)
	if err != nil {
		return out, err
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultProviderTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	auth := readAuthMetadata(filepath.Join(local, "auth.json"))
	models, listErr := listFn(runCtx, agent.ListModelsOptions{
		LocalUserConfigDir: local, Timeout: min(timeout, providerModelListTimeout),
	})
	if listErr != nil && len(auth) == 0 {
		return out, listErr
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	modelCounts := make(map[string]int)
	if listErr == nil {
		out.DefaultModel = models.DefaultModel
		for _, model := range models.Models {
			modelCounts[model.Provider]++
		}
	}
	names := providerNames(modelCounts, auth)

	workDir, err := os.MkdirTemp("", "baton-pi-providers-*")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(workDir)
	config, cleanup, err := prepareProviderDir(local)
	if err != nil {
		return out, err
	}
	defer cleanup()
	env, _, err := childEnv(nil)
	if err != nil {
		return out, err
	}
	a.setAgentDirEnv(env, config)
	environ := envList(env)

	results := make([]protocol.RuntimeProviderStatus, len(names))
	sem := make(chan struct{}, providerCheckConcurrency)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
				results[i] = a.checkProvider(runCtx, workDir, environ, name)
			case <-runCtx.Done():
				results[i] = protocol.RuntimeProviderStatus{Provider: name, Status: "unknown", Reason: "timeout"}
			}
			meta := auth[name]
			if results[i].AuthType == "" && (meta.Type == "oauth" || meta.Type == "api_key") {
				results[i].AuthType = meta.Type
			}
			results[i].ExpiresAt = meta.ExpiresAt
			results[i].ModelCount = modelCounts[name]
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return protocol.ProviderStatusResponse{Providers: []protocol.RuntimeProviderStatus{}}, err
	}
	slices.SortFunc(results, func(a, b protocol.RuntimeProviderStatus) int { return strings.Compare(a.Provider, b.Provider) })
	out.Providers = results
	out.CheckedAt = time.Now().UTC()
	return out, nil
}

// checkProvider runs a read-only credential check. Stderr is discarded and only
// closed-set fields of the JSON verdict are kept, so no local detail can leak.
func (a Adapter) checkProvider(ctx context.Context, workDir string, environ []string, provider string) protocol.RuntimeProviderStatus {
	result := protocol.RuntimeProviderStatus{Provider: provider, Status: "unknown"}
	stdout, _, runErr := cliproc.Run(ctx, cliproc.Command{
		Binary: a.binary(), Args: []string{"auth", "check", "--provider", provider, "--json", "--no-refresh"},
		Dir: workDir, Env: environ, StdoutLimit: maxAuthCheckOutputBytes,
	})
	// Exit codes 1 (not ready) and 2 (invalid) still print a JSON verdict.
	parsed, ok := parseAuthCheck(stdout)
	if !ok {
		switch {
		case ctx.Err() != nil:
			result.Reason = "timeout"
		case runErr != nil && !cliproc.ExitedNonZero(runErr):
			result.Reason = "check_unavailable"
		default:
			result.Reason = "invalid_output"
		}
		return result
	}
	switch parsed.Status {
	case "ready", "not_ready", "invalid":
		result.Status = parsed.Status
	}
	switch parsed.AuthType {
	case "oauth", "api_key", "env":
		result.AuthType = parsed.AuthType
	}
	result.Reason = sanitizeReason(parsed.Reason)
	return result
}

func parseAuthCheck(raw []byte) (authCheckOutput, bool) {
	var out authCheckOutput
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return out, false
	}
	if json.Unmarshal(trimmed, &out) == nil {
		return out, true
	}
	// Tolerate log lines before the verdict: the last non-empty line wins.
	lines := bytes.Split(trimmed, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		out = authCheckOutput{}
		return out, json.Unmarshal(line, &out) == nil
	}
	return out, false
}

func sanitizeReason(reason string) string {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if len(reason) > 64 || !safeReason.MatchString(reason) {
		return ""
	}
	return reason
}

// readAuthMetadata reads only each provider's type and expiry. Missing, oversized,
// or malformed files yield no metadata rather than an error.
func readAuthMetadata(path string) map[string]authMetadata {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAuthMetadataBytes+1))
	if err != nil || len(data) > maxAuthMetadataBytes {
		return nil
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	out := make(map[string]authMetadata, len(entries))
	for name, raw := range entries {
		if !validProviderName(name) {
			continue
		}
		var fields struct {
			Type    string   `json:"type"`
			Expires *float64 `json:"expires"`
		}
		var meta authMetadata
		if json.Unmarshal(raw, &fields) == nil {
			meta.Type = fields.Type
			meta.ExpiresAt = expiryTime(fields.Expires)
		}
		out[name] = meta
	}
	return out
}

func expiryTime(expires *float64) *time.Time {
	if expires == nil {
		return nil
	}
	v := *expires
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return nil
	}
	var at time.Time
	if v > 1e12 {
		if v > maxExpiresMillis {
			return nil
		}
		at = time.UnixMilli(int64(v)).UTC()
	} else {
		at = time.Unix(int64(v), 0).UTC()
	}
	return &at
}

func validProviderName(name string) bool {
	if name == "" || len(name) > maxProviderNameBytes || !utf8.ValidString(name) || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func providerNames(modelCounts map[string]int, auth map[string]authMetadata) []string {
	seen := make(map[string]struct{}, len(modelCounts)+len(auth))
	var names []string
	add := func(name string) {
		if _, dup := seen[name]; dup || !validProviderName(name) {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range modelCounts {
		add(name)
	}
	for name := range auth {
		add(name)
	}
	slices.Sort(names)
	if len(names) > maxProviderChecks {
		names = names[:maxProviderChecks]
	}
	return names
}
