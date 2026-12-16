package cli

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/spf13/cobra"
)

func setupCommand(deps Deps) *cobra.Command {
	engines := agent.Engines()
	var (
		serverURL      string
		appURL         string
		fromToken      bool
		fromSetupToken bool
		remote         bool
		workspaceSlug  string
		foreground     bool
		noStart        bool
		df             *daemonFlags
	)

	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Configure Baton, sign in, select a workspace, and start the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if fromToken && fromSetupToken {
				return usageError("cannot combine --token and --setup-token")
			}
			if fromToken && remote {
				return usageError("cannot combine --token and --remote")
			}
			if fromSetupToken && remote {
				return usageError("cannot combine --setup-token and --remote")
			}
			if hasRunTokenContext() {
				return authError("baton setup requires a personal access token")
			}
			if df.maxConcurrency < 1 || df.maxConcurrency > 16 {
				return usageError("--max-concurrency must be between 1 and 16")
			}
			if foreground && noStart {
				return usageError("cannot combine --foreground and --no-start")
			}
			if _, err := validateDaemonCLIs(df.clis, cmd.Flags().Changed("clis")); err != nil {
				return err
			}
			if cmd.Flags().Changed("server-url") {
				if _, err := parseBaseURL(serverURL); err != nil {
					return UsageError{err}
				}
			}
			if cmd.Flags().Changed("app-url") {
				if _, err := parseBaseURL(appURL); err != nil {
					return UsageError{err}
				}
			}

			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			configChanged := false
			if cmd.Flags().Changed("server-url") {
				serverChanged := strings.TrimSuffix(serverURL, "/") != strings.TrimSuffix(cfg.ServerURL, "/")
				cfg.ServerURL = serverURL
				if serverChanged {
					cfg.Token = ""
					cfg.TokenExpiresAt = nil
					cfg.WorkspaceID = ""
					cfg.AllWorkspaces = false
				}
				configChanged = true
			}
			if cmd.Flags().Changed("app-url") {
				cfg.AppURL = appURL
				configChanged = true
			}
			if configChanged {
				if err := saveConfig(cfg); err != nil {
					return err
				}
			}

			var me profile
			if remote {
				me, err = remoteLogin(cmd, deps, cfg, df.machineName)
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s <%s>\n", terminalText(me.User.Name), terminalText(me.User.Email)); err != nil {
					return err
				}
			} else if fromSetupToken || (!fromToken && os.Getenv("BATON_SETUP_TOKEN") != "") {
				value := strings.TrimSpace(os.Getenv("BATON_SETUP_TOKEN"))
				if value == "" {
					value, err = readToken(cmd)
					if err != nil {
						return err
					}
				}
				if !validSetupToken(value) {
					return usageError("invalid setup token format")
				}
				machineName := df.machineName
				if machineName == "" {
					machineName, err = os.Hostname()
					if err != nil {
						return fmt.Errorf("resolve machine name: %w", err)
					}
				}
				exchangeConfig := cfg
				exchangeConfig.Token = value
				exchangeConfig.WorkspaceID = ""
				var exchanged protocol.SetupExchangeResponse
				if err := NewClient(exchangeConfig).Do(cmd.Context(), http.MethodPost, "/api/daemon/setup/exchange", protocol.SetupExchangeRequest{MachineName: machineName}, &exchanged); err != nil {
					return withExitClass(err, fmt.Errorf("exchange setup token: %w", err))
				}
				if !validToken(exchanged.Token) {
					return authError("invalid token format in setup exchange response")
				}
				if exchanged.ServerURL != "" {
					if _, err := parseBaseURL(exchanged.ServerURL); err != nil {
						return UsageError{err}
					}
					if exchanged.ServerURL != cfg.ServerURL {
						cfg.Token = ""
						cfg.TokenExpiresAt = nil
						cfg.WorkspaceID = ""
						cfg.AllWorkspaces = false
					}
					cfg.ServerURL = exchanged.ServerURL
				}
				if exchanged.AppURL != "" {
					if _, err := parseBaseURL(exchanged.AppURL); err != nil {
						return UsageError{err}
					}
					cfg.AppURL = exchanged.AppURL
				}
				// finishLogin checks that the persisted server still matches its target.
				if err := saveConfig(cfg); err != nil {
					return err
				}
				me, err = finishLogin(cmd.Context(), cfg, loginToken{value: exchanged.Token, expiresAt: exchanged.ExpiresAt}, true)
				if err != nil {
					return err
				}
				if !cmd.Flags().Changed("workspace") {
					workspaceSlug = exchanged.WorkspaceSlug
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s <%s>\n", terminalText(me.User.Name), terminalText(me.User.Email)); err != nil {
					return err
				}
			} else if fromToken || envToken() != "" {
				value := envToken()
				if value == "" {
					value, err = readToken(cmd)
					if err != nil {
						return err
					}
				}
				me, err = finishLogin(cmd.Context(), cfg, loginToken{value: value}, true)
				if err != nil {
					return err
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s <%s>\n", terminalText(me.User.Name), terminalText(me.User.Email)); err != nil {
					return err
				}
			} else {
				reused := false
				if cfg.Token != "" && validToken(cfg.Token) {
					verified, verifyErr := NewClient(cfg).me(cmd.Context())
					if verifyErr == nil {
						me = verified
						reused = true
					} else {
						var apiErr *APIError
						if !errors.As(verifyErr, &apiErr) || apiErr.Status != http.StatusUnauthorized {
							return verifyErr
						}
					}
				}
				if !reused {
					me, err = browserLogin(cmd, deps, cfg)
					if err != nil {
						return err
					}
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s <%s>\n", terminalText(me.User.Name), terminalText(me.User.Email)); err != nil {
						return err
					}
				}
			}

			latest, err := loadConfig()
			if err != nil {
				return err
			}

			var selected workspace
			configuredAll := false
			switch {
			case cmd.Flags().Changed("workspace") || workspaceSlug != "":
				allWorkspaces := df.allWorkspaces || !cmd.Flags().Changed("workspace")
				if len(me.Workspaces) == 0 {
					return notFoundErrorf("no workspaces available")
				}
				slugs := make([]string, 0, len(me.Workspaces))
				matched := false
				for _, ws := range me.Workspaces {
					if ws.Slug == workspaceSlug {
						selected = ws
						matched = true
						break
					}
					slugs = append(slugs, terminalText(ws.Slug))
				}
				if !matched {
					return notFoundErrorf("unknown workspace. Available slugs: %s", redactTokens(strings.Join(slugs, ", ")))
				}
				if latest.WorkspaceID != selected.ID || latest.AllWorkspaces != allWorkspaces {
					latest.WorkspaceID = selected.ID
					latest.AllWorkspaces = allWorkspaces
					if err := saveConfig(latest); err != nil {
						return err
					}
				}
				configuredAll = allWorkspaces
			case df.allWorkspaces:
				if len(me.Workspaces) == 0 {
					return notFoundErrorf("no workspaces available")
				}
				idx := slices.IndexFunc(me.Workspaces, func(ws workspace) bool { return ws.ID == latest.WorkspaceID })
				if idx >= 0 {
					selected = me.Workspaces[idx]
				} else {
					selected = me.Workspaces[0]
				}
				if latest.WorkspaceID != selected.ID || !latest.AllWorkspaces {
					latest.WorkspaceID = selected.ID
					latest.AllWorkspaces = true
					if err := saveConfig(latest); err != nil {
						return err
					}
				}
				configuredAll = true
			default:
				idx := -1
				if latest.WorkspaceID != "" {
					idx = slices.IndexFunc(me.Workspaces, func(ws workspace) bool { return ws.ID == latest.WorkspaceID })
				}
				switch {
				case idx >= 0:
					selected = me.Workspaces[idx]
					if !latest.AllWorkspaces {
						latest.AllWorkspaces = true
						if err := saveConfig(latest); err != nil {
							return err
						}
					}
				case len(me.Workspaces) == 1:
					selected = me.Workspaces[0]
					latest.WorkspaceID = selected.ID
					latest.AllWorkspaces = true
					if err := saveConfig(latest); err != nil {
						return err
					}
				case len(me.Workspaces) == 0:
					return notFoundErrorf("no workspaces available")
				default:
					slugs := make([]string, 0, len(me.Workspaces))
					for _, ws := range me.Workspaces {
						slugs = append(slugs, terminalText(ws.Slug))
					}
					return usageErrorf("multiple workspaces available (%s); pass --workspace <slug> or --all-workspaces", redactTokens(strings.Join(slugs, ", ")))
				}
			}

			if configuredAll {
				if _, err := fmt.Fprintf(
					cmd.OutOrStdout(),
					"Configured all workspaces on %s (default workspace: %s (%s))\n",
					tableText(latest.ServerURL),
					tableText(selected.Name),
					tableText(selected.Slug),
				); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(
					cmd.OutOrStdout(),
					"Configured workspace %s (%s) on %s\n",
					tableText(selected.Name),
					tableText(selected.Slug),
					tableText(latest.ServerURL),
				); err != nil {
					return err
				}
			}
			if noStart {
				return nil
			}

			dcfg, err := prepareDaemonConfig(cmd, engines, df, latest)
			if err != nil {
				return err
			}
			if foreground {
				return runDaemonForeground(cmd, deps, dcfg, latest.autoUpdateEnabled())
			}
			if stopErr := stopDaemonByDataDir(cmd.Context(), cmd.OutOrStdout(), dcfg.DataDir, true); stopErr != nil {
				return stopErr
			}
			childEnv := os.Environ()
			if remote || fromSetupToken || (!fromToken && os.Getenv("BATON_SETUP_TOKEN") != "") || latest.Token != envToken() {
				childEnv = environWithout(childEnv, "BATON_TOKEN", "BATON_SETUP_TOKEN")
			}
			return startDaemonBackgroundWithEnv(cmd, deps, dcfg, engines, nil, childEnv)
		},
	}

	cmd.Flags().StringVar(&serverURL, "server-url", "", "Baton API server URL")
	cmd.Flags().StringVar(&appURL, "app-url", "", "Baton web application URL")
	cmd.Flags().BoolVar(&fromToken, "token", false, "Sign in with a personal access token from BATON_TOKEN or stdin")
	cmd.Flags().BoolVar(&fromSetupToken, "setup-token", false, "Sign in using a short-lived setup token from BATON_SETUP_TOKEN or stdin")
	cmd.Flags().BoolVar(&remote, "remote", false, "Authorize login from a browser on another device")
	cmd.Flags().StringVar(&workspaceSlug, "workspace", "", "Workspace slug to select")
	cmd.Flags().BoolVar(&foreground, "foreground", false, "Run the daemon in the foreground")
	cmd.Flags().BoolVar(&noStart, "no-start", false, "Configure and authenticate without starting the daemon")
	df = bindDaemonFlags(cmd, engines)

	return cmd
}

func validSetupToken(value string) bool {
	const prefix = "bat_setup_"
	if !strings.HasPrefix(value, prefix) || len(value) != len(prefix)+40 {
		return false
	}
	for _, ch := range value[len(prefix):] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}
