package cli

import (
	"errors"
	"os"
	"path/filepath"

	"baton/server/internal/daemon"
	"github.com/spf13/cobra"
)

func daemonCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "daemon", Short: "Manage the local execution daemon"}
	var cfg daemon.Config
	start := &cobra.Command{
		Use: "start", Short: "Run the execution daemon in the foreground", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Getenv("BATON_RUN_TOKEN") != "" {
				return errors.New("baton daemon start requires a personal access token")
			}
			if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 16 {
				return errors.New("--max-concurrency must be between 1 and 16")
			}
			client, _, err := loggedInClient(cmd, deps, true)
			if err != nil {
				return err
			}
			login := client.cfg
			if _, err := parseBaseURL(login.ServerURL); err != nil {
				return err
			}
			cfg.APIURL, cfg.PAT, cfg.WorkspaceID = login.ServerURL, login.Token, login.WorkspaceID
			if cfg.DataDir == "" {
				config, err := configPath()
				if err != nil {
					return err
				}
				cfg.DataDir = filepath.Join(filepath.Dir(config), "daemon")
			}
			if cfg.MachineName == "" {
				cfg.MachineName, err = os.Hostname()
				if err != nil {
					return err
				}
			}
			if cfg.BrowseRoot == "" {
				cfg.BrowseRoot, err = os.UserHomeDir()
				if err != nil {
					return err
				}
			}
			if !cmd.Flags().Changed("pi-binary") {
				cfg.PiBinary = os.Getenv("BATON_PI_BINARY")
			}
			if !cmd.Flags().Changed("claude-binary") {
				cfg.ClaudeBinary = os.Getenv("BATON_CLAUDE_BINARY")
			}
			if !cmd.Flags().Changed("codex-binary") {
				cfg.CodexBinary = os.Getenv("BATON_CODEX_BINARY")
			}
			if !cmd.Flags().Changed("grok-binary") {
				cfg.GrokBinary = os.Getenv("BATON_GROK_BINARY")
			}
			cfg.Log = cmd.ErrOrStderr()
			return daemon.Run(cmd.Context(), cfg)
		},
	}
	start.Flags().IntVar(&cfg.MaxConcurrency, "max-concurrency", 2, "Maximum concurrent runs (1–16)")
	start.Flags().StringVar(&cfg.DataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	start.Flags().StringVar(&cfg.MachineName, "machine-name", "", "Machine display name (default: hostname)")
	start.Flags().StringVar(&cfg.BrowseRoot, "browse-root", "", "Allowed directory root (default: home directory)")
	start.Flags().StringVar(&cfg.PiBinary, "pi-binary", "", "Pi executable override (default: BATON_PI_BINARY or pi)")
	start.Flags().StringVar(&cfg.ClaudeBinary, "claude-binary", "", "Claude Code executable override (default: BATON_CLAUDE_BINARY or claude)")
	start.Flags().StringVar(&cfg.CodexBinary, "codex-binary", "", "Codex executable override (default: BATON_CODEX_BINARY or codex)")
	start.Flags().StringVar(&cfg.GrokBinary, "grok-binary", "", "Grok executable override (default: BATON_GROK_BINARY or grok)")
	start.Flags().StringSliceVar(&cfg.CLIs, "clis", nil,
		"Agent CLIs to run, comma-separated: pi, claude, codex, grok (default: CLIs with a binary override, else all available)")
	command.AddCommand(start)
	return command
}
