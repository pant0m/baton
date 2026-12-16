package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"baton/server/internal/daemon"
	"baton/server/pkg/agent"
	"github.com/spf13/cobra"
)

type daemonState struct {
	PID            int       `json:"pid"`
	StartedAt      time.Time `json:"started_at"`
	MachineName    string    `json:"machine_name"`
	BrowseRoot     string    `json:"browse_root,omitempty"`
	MaxConcurrency int       `json:"max_concurrency,omitempty"`
	AutoUpdate     *bool     `json:"auto_update,omitempty"`
	ServerURL      string    `json:"server_url"`
	WorkspaceID    string    `json:"workspace_id"`
	AllWorkspaces  bool      `json:"all_workspaces,omitempty"`
	DataDir        string    `json:"data_dir"`
	LogPath        string    `json:"log_path"`
	CLIs           []string  `json:"clis,omitempty"`
	Executable     string    `json:"executable,omitempty"`
}

// defaultDaemonMaxConcurrency is applied per agent CLI, matching the default agent limit.
const defaultDaemonMaxConcurrency = 6

type daemonFlags struct {
	maxConcurrency int
	dataDir        string
	machineName    string
	browseRoot     string
	clis           []string
	binaries       map[string]*string
	allWorkspaces  bool
}

func bindDaemonFlags(cmd *cobra.Command, engines []agent.EngineSpec) *daemonFlags {
	df := &daemonFlags{
		binaries: make(map[string]*string, len(engines)),
	}
	cmd.Flags().IntVar(&df.maxConcurrency, "max-concurrency", defaultDaemonMaxConcurrency,
		"Maximum concurrent runs for each agent CLI on this machine (1–16)")
	cmd.Flags().StringVar(&df.dataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	cmd.Flags().StringVar(&df.machineName, "machine-name", "", "Machine display name (default: hostname)")
	cmd.Flags().StringVar(&df.browseRoot, "browse-root", "", "Allowed directory root (default: home directory)")
	cmd.Flags().BoolVar(&df.allWorkspaces, "all-workspaces", false, "Run the daemon across all workspaces in your account")
	for _, engine := range engines {
		df.binaries[engine.Kind] = new(string)
		cmd.Flags().StringVar(df.binaries[engine.Kind], engine.BinaryFlag, "",
			fmt.Sprintf("%s executable override (default: %s or %s)", engine.DisplayName, engine.BinaryEnv, engine.DefaultBinary))
	}
	cmd.Flags().StringSliceVar(&df.clis, "clis", nil,
		"Agent CLIs to run, comma-separated: "+strings.Join(agent.EngineKinds(), ", ")+" (default: CLIs with a binary override, else all available)")
	return df
}

func validateDaemonCLIs(rawCLIs []string, changed bool) ([]string, error) {
	if !changed && len(rawCLIs) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(rawCLIs))
	var kinds []string
	for _, raw := range rawCLIs {
		kind := strings.ToLower(strings.TrimSpace(raw))
		if kind == "" {
			continue
		}
		if _, known := agent.LookupEngine(kind); !known {
			return nil, usageErrorf("unknown agent CLI %q; expected %s", raw, strings.Join(agent.EngineKinds(), ", "))
		}
		if !seen[kind] {
			seen[kind] = true
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return nil, usageError("no agent CLI selected")
	}
	return kinds, nil
}

func resolveDaemonDataDir(dataDir string) (string, error) {
	if dataDir == "" {
		cfgPath, err := configPath()
		if err != nil {
			return "", err
		}
		dataDir = filepath.Join(filepath.Dir(cfgPath), "daemon")
	}
	return filepath.Abs(dataDir)
}

func daemonStatePath(dataDir string) string {
	return filepath.Join(dataDir, "daemon.json")
}

func daemonLogPath(dataDir string) string {
	return filepath.Join(dataDir, "daemon.log")
}

func prepareDaemonConfig(cmd *cobra.Command, engines []agent.EngineSpec, df *daemonFlags, login Config) (daemon.Config, error) {
	if df.maxConcurrency < 1 || df.maxConcurrency > 16 {
		return daemon.Config{}, usageError("--max-concurrency must be between 1 and 16")
	}
	clis, err := validateDaemonCLIs(df.clis, cmd.Flags().Changed("clis"))
	if err != nil {
		return daemon.Config{}, err
	}
	if _, err := parseBaseURL(login.ServerURL); err != nil {
		return daemon.Config{}, UsageError{err}
	}
	dataDir, err := resolveDaemonDataDir(df.dataDir)
	if err != nil {
		return daemon.Config{}, err
	}
	machineName := df.machineName
	if machineName == "" {
		machineName, err = os.Hostname()
		if err != nil {
			return daemon.Config{}, err
		}
	}
	browseRoot := df.browseRoot
	if browseRoot == "" {
		browseRoot, err = os.UserHomeDir()
		if err != nil {
			return daemon.Config{}, err
		}
	}
	browseRoot, err = filepath.Abs(browseRoot)
	if err != nil {
		return daemon.Config{}, err
	}
	binaries := make(map[string]string, len(engines))
	for _, engine := range engines {
		binary := *df.binaries[engine.Kind]
		if !cmd.Flags().Changed(engine.BinaryFlag) {
			binary = os.Getenv(engine.BinaryEnv)
		}
		if binary != "" && strings.ContainsRune(binary, os.PathSeparator) {
			abs, err := filepath.Abs(binary)
			if err != nil {
				return daemon.Config{}, err
			}
			binary = abs
		}
		if binary != "" {
			binaries[engine.Kind] = binary
		}
	}
	allWorkspaces := login.AllWorkspaces
	if cmd.Flags().Changed("all-workspaces") {
		allWorkspaces = df.allWorkspaces
	}
	return daemon.Config{
		APIURL:         login.ServerURL,
		PAT:            login.Token,
		WorkspaceID:    login.WorkspaceID,
		AllWorkspaces:  allWorkspaces,
		DataDir:        dataDir,
		MachineName:    machineName,
		BrowseRoot:     browseRoot,
		MaxConcurrency: df.maxConcurrency,
		Binaries:       binaries,
		DockerBinary:   strings.TrimSpace(os.Getenv("BATON_DOCKER_BINARY")),
		CLIs:           clis,
	}, nil
}

func buildDaemonStartArgs(cfg daemon.Config, engines []agent.EngineSpec, autoUpdate *bool) []string {
	args := []string{
		"daemon", "start",
		"--data-dir", cfg.DataDir,
		"--machine-name", cfg.MachineName,
		"--browse-root", cfg.BrowseRoot,
		"--max-concurrency", strconv.Itoa(cfg.MaxConcurrency),
	}
	if cfg.AllWorkspaces {
		args = append(args, "--all-workspaces")
	}
	if autoUpdate != nil {
		args = append(args, "--auto-update="+strconv.FormatBool(*autoUpdate))
	}
	if len(cfg.CLIs) > 0 {
		args = append(args, "--clis", strings.Join(cfg.CLIs, ","))
	}
	for _, engine := range engines {
		if binary := cfg.Binaries[engine.Kind]; binary != "" {
			args = append(args, "--"+engine.BinaryFlag, binary)
		}
	}
	return args
}

func writeDaemonState(path string, state daemonState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create daemon directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".daemon-state-*")
	if err != nil {
		return fmt.Errorf("create daemon state file: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return fmt.Errorf("chmod daemon state file: %w", err)
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(state); err != nil {
		return fmt.Errorf("write daemon state: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync daemon state: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close daemon state: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace daemon state: %w", err)
	}
	return nil
}

func readDaemonState(path string) (daemonState, error) {
	payload, err := os.ReadFile(path)
	if err != nil {
		return daemonState{}, err
	}
	var state daemonState
	if err := json.Unmarshal(payload, &state); err != nil {
		return daemonState{}, fmt.Errorf("parse daemon state: %w", err)
	}
	return state, nil
}

func removeDaemonStateIfPID(path string, pid int) {
	state, err := readDaemonState(path)
	if err == nil && state.PID == pid {
		_ = os.Remove(path)
	}
}

func checkDaemonNotRunning(statePath string, ignoreSelf bool) error {
	state, err := readDaemonState(statePath)
	if err != nil {
		return nil
	}
	if state.PID > 0 && (!ignoreSelf || state.PID != os.Getpid()) && daemonProcessAlive(state.PID) {
		return fmt.Errorf("daemon is already running (pid %d)", state.PID)
	}
	return nil
}

func runDaemonForeground(cmd *cobra.Command, deps Deps, cfg daemon.Config, autoUpdate bool) error {
	statePath := daemonStatePath(cfg.DataDir)
	if err := checkDaemonNotRunning(statePath, true); err != nil {
		return err
	}
	exe, _ := deps.Executable()
	state := daemonState{
		PID:            os.Getpid(),
		StartedAt:      deps.Now().UTC(),
		MachineName:    cfg.MachineName,
		BrowseRoot:     cfg.BrowseRoot,
		MaxConcurrency: cfg.MaxConcurrency,
		AutoUpdate:     &autoUpdate,
		ServerURL:      cfg.APIURL,
		WorkspaceID:    cfg.WorkspaceID,
		AllWorkspaces:  cfg.AllWorkspaces,
		DataDir:        cfg.DataDir,
		LogPath:        daemonLogPath(cfg.DataDir),
		CLIs:           slices.Clone(cfg.CLIs),
		Executable:     exe,
	}
	if err := writeDaemonState(statePath, state); err != nil {
		return err
	}
	cfg.Log = cmd.ErrOrStderr()
	if autoUpdate && exe != "" {
		cfg.UpdateInterval = resolveAutoUpdateInterval()
		cfg.CheckUpdate = newDaemonUpdateChecker(deps, cfg.APIURL, exe)
	}
	runErr := daemon.Run(cmd.Context(), cfg)
	removeDaemonStateIfPID(statePath, os.Getpid())
	if errors.Is(runErr, daemon.ErrRestartForUpdate) && exe != "" {
		return deps.Reexec(exe, os.Args, os.Environ(), cmd.ErrOrStderr())
	}
	return runErr
}

func environWithout(env []string, dropKeys ...string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		drop := false
		for _, k := range dropKeys {
			if strings.EqualFold(name, k) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, entry)
		}
	}
	return out
}

func startDaemonBackground(cmd *cobra.Command, deps Deps, cfg daemon.Config, engines []agent.EngineSpec, autoUpdate *bool) error {
	return startDaemonBackgroundWithEnv(cmd, deps, cfg, engines, autoUpdate, os.Environ())
}

func startDaemonBackgroundWithEnv(cmd *cobra.Command, deps Deps, cfg daemon.Config, engines []agent.EngineSpec, autoUpdate *bool, childEnv []string) error {
	statePath := daemonStatePath(cfg.DataDir)
	if err := checkDaemonNotRunning(statePath, false); err != nil {
		return err
	}
	_ = os.Remove(statePath)

	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return fmt.Errorf("create daemon directory: %w", err)
	}
	logPath := daemonLogPath(cfg.DataDir)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("open daemon log: %w", err)
	}
	startOffset, _ := logFile.Seek(0, io.SeekEnd)

	exe, err := deps.Executable()
	if err != nil {
		logFile.Close()
		return fmt.Errorf("resolve executable: %w", err)
	}
	childArgs := buildDaemonStartArgs(cfg, engines, autoUpdate)
	child := exec.Command(exe, childArgs...)
	child.Stdin = nil
	child.Stdout = logFile
	child.Stderr = logFile
	child.Env = childEnv
	configureDetachedProcess(child)

	if err := child.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("start background daemon: %w", err)
	}
	_ = logFile.Close()
	childPID := child.Process.Pid

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- child.Wait()
	}()

	earlyExitErr := func(waitErr error) error {
		removeDaemonStateIfPID(statePath, childPID)
		tail := readLogSinceOrTail(logPath, startOffset, 10)
		if tail != "" {
			return fmt.Errorf("daemon exited early: %s", tail)
		}
		if waitErr != nil {
			return fmt.Errorf("daemon exited early: %w", waitErr)
		}
		return errors.New("daemon exited immediately after start")
	}

	const (
		pollInterval = 50 * time.Millisecond
		settleAfter  = 150 * time.Millisecond
		maxWait      = 1500 * time.Millisecond
	)
	started := time.Now()
	var stateSeenAt time.Time
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case waitErr := <-waitCh:
			return earlyExitErr(waitErr)
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-ticker.C:
		}

		select {
		case waitErr := <-waitCh:
			return earlyExitErr(waitErr)
		default:
		}

		if state, err := readDaemonState(statePath); err == nil && state.PID == childPID {
			if stateSeenAt.IsZero() {
				stateSeenAt = time.Now()
			} else if time.Since(stateSeenAt) >= settleAfter {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "Started daemon (pid %d), logging to %s\n", childPID, tableText(logPath))
				return err
			}
		}
		if time.Since(started) >= maxWait {
			if !daemonProcessAlive(childPID) {
				return earlyExitErr(nil)
			}
			if _, err := readDaemonState(statePath); err != nil {
				_ = writeDaemonState(statePath, daemonState{
					PID:           childPID,
					StartedAt:     deps.Now().UTC(),
					MachineName:   cfg.MachineName,
					ServerURL:     cfg.APIURL,
					WorkspaceID:   cfg.WorkspaceID,
					AllWorkspaces: cfg.AllWorkspaces,
					DataDir:       cfg.DataDir,
					LogPath:       logPath,
					CLIs:          slices.Clone(cfg.CLIs),
					Executable:    exe,
				})
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "Started daemon (pid %d), logging to %s\n", childPID, tableText(logPath))
			return err
		}
	}
}

func readLogSinceOrTail(logPath string, offset int64, maxLines int) string {
	file, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer file.Close()
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err == nil {
			if data, err := io.ReadAll(io.LimitReader(file, 64<<10)); err == nil && len(bytes.TrimSpace(data)) > 0 {
				return summarizeLogLines(data, maxLines)
			}
		}
		_, _ = file.Seek(0, io.SeekStart)
	}
	data, err := io.ReadAll(file)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return ""
	}
	return summarizeLogLines(data, maxLines)
}

func summarizeLogLines(data []byte, maxLines int) string {
	tail := lastLinesBytes(data, maxLines)
	lines := strings.Split(strings.TrimSpace(string(tail)), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(tableText(line))
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return strings.Join(cleaned, "; ")
}

func lastLinesBytes(data []byte, n int) []byte {
	if len(data) == 0 || n <= 0 {
		return nil
	}
	end := len(data)
	if data[end-1] == '\n' {
		end--
	}
	count := 0
	for i := end - 1; i >= 0; i-- {
		if data[i] == '\n' {
			count++
			if count == n {
				return data[i+1:]
			}
		}
	}
	return data
}

func formatDaemonUptime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSeconds := int64(d.Seconds())
	days := totalSeconds / 86400
	hours := (totalSeconds % 86400) / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm%ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

func stopDaemonByDataDir(ctx context.Context, out io.Writer, dataDir string, quietWhenStopped bool) error {
	statePath := daemonStatePath(dataDir)
	state, err := readDaemonState(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if !quietWhenStopped {
				_, err = fmt.Fprintln(out, "Daemon is not running")
				return err
			}
			return nil
		}
		return err
	}
	if state.PID <= 0 || !daemonProcessAlive(state.PID) {
		_ = os.Remove(statePath)
		if !quietWhenStopped {
			_, err = fmt.Fprintln(out, "Daemon is not running")
			return err
		}
		return nil
	}
	if err := terminateDaemonProcess(state.PID); err != nil {
		return fmt.Errorf("stop daemon (pid %d): %w", state.PID, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for daemonProcessAlive(state.PID) {
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for daemon (pid %d) to stop", state.PID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	_ = os.Remove(statePath)
	_, err = fmt.Fprintf(out, "Stopped daemon (pid %d)\n", state.PID)
	return err
}

func daemonCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{Use: "daemon", Short: "Manage the local execution daemon"}
	command.AddCommand(
		daemonStartCommand(deps),
		daemonStatusCommand(deps),
		daemonStopCommand(deps),
		daemonLogsCommand(deps),
		daemonAutostartCommand(deps),
	)
	return command
}

func daemonStartCommand(deps Deps) *cobra.Command {
	engines := agent.Engines()
	var (
		background bool
		autoUpdate bool
		df         *daemonFlags
	)
	start := &cobra.Command{
		Use:   "start",
		Short: "Run the execution daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if hasRunTokenContext() {
				return authError("baton daemon start requires a personal access token")
			}
			if df.maxConcurrency < 1 || df.maxConcurrency > 16 {
				return usageError("--max-concurrency must be between 1 and 16")
			}
			if _, err := validateDaemonCLIs(df.clis, cmd.Flags().Changed("clis")); err != nil {
				return err
			}
			client, savedCfg, err := loggedInClient(cmd, deps, false)
			if err != nil {
				return err
			}
			cfg, err := prepareDaemonConfig(cmd, engines, df, client.cfg)
			if err != nil {
				return err
			}
			if !cfg.AllWorkspaces && cfg.WorkspaceID == "" {
				return usageError("no workspace selected. Run baton workspace use")
			}
			effectiveAutoUpdate := savedCfg.autoUpdateEnabled()
			var explicitAutoUpdate *bool
			if cmd.Flags().Changed("auto-update") {
				effectiveAutoUpdate = autoUpdate
				explicitAutoUpdate = &autoUpdate
			} else if rawEnv := strings.TrimSpace(os.Getenv("BATON_AUTO_UPDATE")); rawEnv != "" {
				parsed, parseErr := strconv.ParseBool(rawEnv)
				if parseErr != nil {
					return usageError("BATON_AUTO_UPDATE must be a boolean")
				}
				effectiveAutoUpdate = parsed
			}
			if background {
				return startDaemonBackground(cmd, deps, cfg, engines, explicitAutoUpdate)
			}
			return runDaemonForeground(cmd, deps, cfg, effectiveAutoUpdate)
		},
	}
	df = bindDaemonFlags(start, engines)
	start.Flags().BoolVarP(&background, "background", "d", false, "Run the daemon in the background")
	start.Flags().BoolVar(&autoUpdate, "auto-update", true, "Automatically install verified CLI updates when idle")
	return start
}

type daemonStatusJSON struct {
	Status        string     `json:"status"`
	PID           int        `json:"pid"`
	StartedAt     *time.Time `json:"started_at"`
	UptimeSeconds int64      `json:"uptime_seconds"`
	MachineName   string     `json:"machine_name"`
	ServerURL     string     `json:"server_url"`
	WorkspaceID   string     `json:"workspace_id"`
	AllWorkspaces bool       `json:"all_workspaces,omitempty"`
	DataDir       string     `json:"data_dir"`
	LogPath       string     `json:"log_path"`
}

func daemonStatusCommand(deps Deps) *cobra.Command {
	var dataDir, output string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show local execution daemon status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "table" && output != "json" {
				return usageError("--output must be table or json")
			}
			resolvedDir, err := resolveDaemonDataDir(dataDir)
			if err != nil {
				return err
			}
			statePath := daemonStatePath(resolvedDir)
			logPath := daemonLogPath(resolvedDir)
			state, err := readDaemonState(statePath)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if state.LogPath != "" {
				logPath = state.LogPath
			}
			alive := err == nil && state.PID > 0 && daemonProcessAlive(state.PID)

			payload := daemonStatusJSON{
				Status:        "stopped",
				MachineName:   state.MachineName,
				ServerURL:     state.ServerURL,
				WorkspaceID:   state.WorkspaceID,
				AllWorkspaces: state.AllWorkspaces,
				DataDir:       resolvedDir,
				LogPath:       logPath,
			}
			pidLabel := "-"
			uptimeLabel := "-"
			if alive {
				payload.Status = "running"
				payload.PID = state.PID
				startedAt := state.StartedAt
				if !startedAt.IsZero() {
					payload.StartedAt = &startedAt
					uptime := max(deps.Now().Sub(startedAt), time.Duration(0))
					payload.UptimeSeconds = int64(uptime.Seconds())
					uptimeLabel = formatDaemonUptime(uptime)
				}
				pidLabel = strconv.Itoa(state.PID)
			}
			if output == "json" {
				encoded, err := json.Marshal(payload)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(encoded))
				return err
			}
			machineLabel := state.MachineName
			if machineLabel == "" {
				machineLabel = "-"
			}
			workspaceLabel := state.WorkspaceID
			if state.AllWorkspaces {
				workspaceLabel = "all"
			} else if workspaceLabel == "" {
				workspaceLabel = "-"
			}
			columns := []string{"STATUS", "PID", "UPTIME", "MACHINE", "WORKSPACE", "LOG"}
			return printTable(cmd, columns, []struct{}{{}}, func(struct{}) []string {
				return []string{payload.Status, pidLabel, uptimeLabel, machineLabel, workspaceLabel, logPath}
			})
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	cmd.Flags().StringVar(&output, "output", "table", "Output format: table or json")
	return cmd
}

func daemonStopCommand(_ Deps) *cobra.Command {
	var dataDir string
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the background execution daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolvedDir, err := resolveDaemonDataDir(dataDir)
			if err != nil {
				return err
			}
			return stopDaemonByDataDir(cmd.Context(), cmd.OutOrStdout(), resolvedDir, false)
		},
	}
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	return cmd
}

func daemonLogsCommand(_ Deps) *cobra.Command {
	var (
		dataDir string
		follow  bool
		lines   int
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show execution daemon logs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if lines < 1 {
				return usageError("--lines must be at least 1")
			}
			resolvedDir, err := resolveDaemonDataDir(dataDir)
			if err != nil {
				return err
			}
			logPath := daemonLogPath(resolvedDir)
			file, err := os.Open(logPath)
			if errors.Is(err, os.ErrNotExist) {
				return notFoundErrorf("daemon log not found at %s", logPath)
			}
			if err != nil {
				return fmt.Errorf("open daemon log: %w", err)
			}
			defer file.Close()

			if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Reading %s\n", tableText(logPath)); err != nil {
				return err
			}

			initial, err := io.ReadAll(file)
			if err != nil {
				return fmt.Errorf("read daemon log: %w", err)
			}
			offset := int64(len(initial))
			if tail := lastLinesBytes(initial, lines); len(tail) > 0 {
				if _, err := cmd.OutOrStdout().Write(tail); err != nil {
					return err
				}
			}
			if !follow {
				return nil
			}

			ticker := time.NewTicker(200 * time.Millisecond)
			defer ticker.Stop()
			buf := make([]byte, 32<<10)
			for {
				select {
				case <-cmd.Context().Done():
					if errors.Is(cmd.Context().Err(), context.Canceled) {
						return nil
					}
					return cmd.Context().Err()
				case <-ticker.C:
					info, statErr := os.Stat(logPath)
					if statErr != nil {
						continue
					}
					if info.Size() < offset {
						_ = file.Close()
						reopened, openErr := os.Open(logPath)
						if openErr != nil {
							continue
						}
						file = reopened
						offset = 0
					}
					if info.Size() == offset {
						continue
					}
					if _, seekErr := file.Seek(offset, io.SeekStart); seekErr != nil {
						continue
					}
					for {
						n, readErr := file.Read(buf)
						if n > 0 {
							offset += int64(n)
							if _, writeErr := cmd.OutOrStdout().Write(buf[:n]); writeErr != nil {
								return writeErr
							}
						}
						if readErr != nil {
							break
						}
					}
				}
			}
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Follow appended log output")
	cmd.Flags().IntVarP(&lines, "lines", "n", 50, "Number of trailing lines to print")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "Daemon storage (default: <BATON_HOME or ~/.baton>/daemon)")
	return cmd
}
