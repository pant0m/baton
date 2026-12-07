package cli

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"baton/server/pkg/agent"
	"baton/server/pkg/agent/runenv"
)

// runEnvOverlayKeys are the Baton run-scoped variables consulted by the CLI and
// `baton mcp serve` when executing inside an agent child process.
var runEnvOverlayKeys = []string{
	"BATON_RUN_TOKEN",
	"BATON_ATTACHMENT_DIR",
	"BATON_RUN_ID",
	"BATON_API_URL",
	"BATON_SERVER_URL",
	"BATON_WORKSPACE_ID",
	"BATON_ISSUE_ID",
	"BATON_CHAT_ID",
	"BATON_WAKEUP_ID",
	"BATON_AGENT_ID",
	"BATON_RUN_SCOPE",
	"BATON_IS_CHIEF",
	"BATON_IS_SQUAD_LEADER",
}

// runEnvOverlay holds effective run-scoped variables after overlaying any
// freshly rotated values from BATON_RUN_ENV_FILE onto os.Getenv.
type runEnvOverlay struct {
	active   bool
	fromFile bool
	vars     map[string]string
	err      error
}

// hasRunTokenContext reports whether the process is executing inside an agent
// run context (either via BATON_RUN_ENV_FILE or BATON_RUN_TOKEN). Commands that
// require a personal session must fail closed whenever this reports true.
func hasRunTokenContext() bool {
	return strings.TrimSpace(os.Getenv("BATON_RUN_ENV_FILE")) != "" || os.Getenv("BATON_RUN_TOKEN") != ""
}

// loadRunEnv resolves the current run environment, consulting BATON_RUN_ENV_FILE
// first when set so a warm long-lived agent or MCP process observes newly
// rotated per-turn credentials instead of its stale initial os.Environ.
func loadRunEnv() runEnvOverlay {
	vars := make(map[string]string, len(runEnvOverlayKeys))
	for _, key := range runEnvOverlayKeys {
		if val, ok := os.LookupEnv(key); ok {
			vars[key] = val
		}
	}
	envFile := strings.TrimSpace(os.Getenv("BATON_RUN_ENV_FILE"))
	if envFile != "" {
		fileVars, err := runenv.ReadFile(envFile)
		if err != nil {
			return runEnvOverlay{active: true, fromFile: true, vars: vars, err: err}
		}
		for key, val := range fileVars {
			vars[key] = val
		}
		if srv, hasSrv := fileVars["BATON_SERVER_URL"]; hasSrv {
			if _, hasAPI := fileVars["BATON_API_URL"]; !hasAPI {
				vars["BATON_API_URL"] = srv
			}
		} else if api, hasAPI := fileVars["BATON_API_URL"]; hasAPI {
			vars["BATON_SERVER_URL"] = api
		}
		return runEnvOverlay{active: true, fromFile: true, vars: vars}
	}
	return runEnvOverlay{active: vars["BATON_RUN_TOKEN"] != "", vars: vars}
}

func (r runEnvOverlay) get(key string) string {
	return r.vars[key]
}

// RunToken returns the effective run token after BATON_RUN_ENV_FILE overlay.
func (r runEnvOverlay) RunToken() string {
	return strings.TrimSpace(r.get("BATON_RUN_TOKEN"))
}

// RunID returns the effective run ID, preferring an explicit flag when changed.
func (r runEnvOverlay) RunID(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "run-id"); ok {
		return val
	}
	return strings.TrimSpace(r.get("BATON_RUN_ID"))
}

// ServerURL returns the effective server URL, preferring an explicit CLI flag
// (--server or --server-url) over BATON_API_URL / BATON_SERVER_URL.
func (r runEnvOverlay) ServerURL(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "server", "server-url"); ok {
		return val
	}
	return r.serverURLFromEnv()
}

func (r runEnvOverlay) serverURLFromEnv() string {
	// When BATON_RUN_ENV_FILE sets BATON_SERVER_URL without BATON_API_URL while
	// os.Getenv still holds a stale BATON_API_URL, prefer whichever was non-empty
	// in BATON_API_URL first unless BATON_SERVER_URL is explicitly set and BATON_API_URL is empty.
	if u := strings.TrimSpace(r.get("BATON_API_URL")); u != "" {
		return u
	}
	return strings.TrimSpace(r.get("BATON_SERVER_URL"))
}

// WorkspaceID returns the effective workspace ID, preferring an explicit CLI flag.
func (r runEnvOverlay) WorkspaceID(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "workspace", "workspace-id"); ok {
		return val
	}
	return strings.TrimSpace(r.get("BATON_WORKSPACE_ID"))
}

// IssueID returns the effective issue ID, preferring an explicit CLI flag.
func (r runEnvOverlay) IssueID(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "issue", "issue-id"); ok {
		return val
	}
	return strings.TrimSpace(r.get("BATON_ISSUE_ID"))
}

// ChatID returns the effective chat ID, preferring an explicit CLI flag.
func (r runEnvOverlay) ChatID(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "chat", "chat-id"); ok {
		return val
	}
	return strings.TrimSpace(r.get("BATON_CHAT_ID"))
}

// WakeupID returns the effective wakeup ID, preferring an explicit CLI flag.
func (r runEnvOverlay) WakeupID(cmd *cobra.Command) string {
	if val, ok := changedStringFlag(cmd, "wakeup", "wakeup-id"); ok {
		return val
	}
	return strings.TrimSpace(r.get("BATON_WAKEUP_ID"))
}

func changedStringFlag(cmd *cobra.Command, names ...string) (string, bool) {
	if cmd == nil {
		return "", false
	}
	flags := cmd.Flags()
	for _, name := range names {
		if f := flags.Lookup(name); f != nil && flags.Changed(name) {
			return strings.TrimSpace(f.Value.String()), true
		}
	}
	return "", false
}

// buildRunTokenClient constructs a run-scoped API client from r and optional
// explicit flag overrides. Whenever r is active (including when
// BATON_RUN_ENV_FILE is set), it fails closed on missing, empty, or malformed
// credentials rather than falling back to personal config.json credentials.
func buildRunTokenClient(
	r runEnvOverlay,
	explicitServer string, serverChanged bool,
	explicitWorkspace string, workspaceChanged bool,
) (*Client, Config, error) {
	if r.err != nil {
		return nil, Config{}, authError("run credentials in BATON_RUN_ENV_FILE are unavailable")
	}
	token := r.RunToken()
	if token == "" {
		return nil, Config{}, authError("BATON_RUN_TOKEN is not active")
	}
	if !strings.HasPrefix(token, "bat_run_") || len(token) != len("bat_run_")+40 || !agent.IsBatonToken(token) {
		return nil, Config{}, authError("invalid BATON_RUN_TOKEN format")
	}
	serverURL := r.serverURLFromEnv()
	if serverChanged {
		serverURL = strings.TrimSpace(explicitServer)
	}
	workspaceID := strings.TrimSpace(r.get("BATON_WORKSPACE_ID"))
	if workspaceChanged {
		workspaceID = strings.TrimSpace(explicitWorkspace)
	}
	cfg := Config{
		Token:       token,
		ServerURL:   serverURL,
		WorkspaceID: workspaceID,
	}
	if _, err := parseBaseURL(cfg.ServerURL); err != nil {
		return nil, Config{}, usageErrorf("invalid BATON_API_URL: %w", err)
	}
	if cfg.WorkspaceID == "" {
		return nil, Config{}, authError("BATON_WORKSPACE_ID is required with BATON_RUN_TOKEN")
	}
	client := NewClient(cfg)
	client.unauthorized = authError("the BATON_RUN_TOKEN value was rejected by the server: this run has likely finished or been cancelled; stop calling Baton from this run")
	return client, cfg, nil
}
