package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"baton/server/internal/daemon"
	"baton/server/pkg/agent"
	"github.com/spf13/cobra"
)

func daemonCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "daemon", Short: "Manage the local execution daemon"}
	var cfg daemon.Config
	engines := agent.Engines()
	binaries := make(map[string]*string, len(engines))
	start := &cobra.Command{
		Use: "start", Short: "Run the execution daemon in the foreground", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Getenv("BATON_RUN_TOKEN") != "" {
				return authError("baton daemon start requires a personal access token")
			}
			if cfg.MaxConcurrency < 1 || cfg.MaxConcurrency > 16 {
				return usageError("--max-concurrency must be between 1 and 16")
			}
			client, _, err := loggedInClient(cmd, deps, true)
			if err != nil {
				return err
			}
			login := client.cfg
			if _, err := parseBaseURL(login.ServerURL); err != nil {
				return UsageError{err}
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
			cfg.Binaries = make(map[string]string, len(engines))
			for _, engine := range engines {
				binary := *binaries[engine.Kind]
				if !cmd.Flags().Changed(engine.BinaryFlag) {
					binary = os.Getenv(engine.BinaryEnv)
				}
				if binary != "" {
					cfg.Binaries[engine.Kind] = binary
				}
			}
			cfg.Log = cmd.ErrOrStderr()
			return daemon.Run(cmd.Context(), cfg)
		},
	}
	start.Flags().IntVar(&cfg.MaxConcurrency, "max-concurrency", 2, "Maximum concurrent runs (1–16)")
	start.Flags().StringVar(&cfg.DataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	start.Flags().StringVar(&cfg.MachineName, "machine-name", "", "Machine display name (default: hostname)")
	start.Flags().StringVar(&cfg.BrowseRoot, "browse-root", "", "Allowed directory root (default: home directory)")
	for _, engine := range engines {
		binaries[engine.Kind] = new(string)
		start.Flags().StringVar(binaries[engine.Kind], engine.BinaryFlag, "",
			fmt.Sprintf("%s executable override (default: %s or %s)", engine.DisplayName, engine.BinaryEnv, engine.DefaultBinary))
	}
	start.Flags().StringSliceVar(&cfg.CLIs, "clis", nil,
		"Agent CLIs to run, comma-separated: "+strings.Join(agent.EngineKinds(), ", ")+" (default: CLIs with a binary override, else all available)")
	command.AddCommand(start)
	return command
}
