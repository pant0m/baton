package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"baton/server/pkg/agent"
	"github.com/spf13/cobra"
)

const autostartMarker = "Managed by baton daemon autostart"

type autostartTarget struct {
	goos        string
	label       string
	unitName    string
	servicePath string
	wantsPath   string
	batonHome   string
}

func autostartPaths(goos string) (autostartTarget, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return autostartTarget{}, fmt.Errorf("find home directory: %w", err)
	}
	userHome, err = filepath.Abs(userHome)
	if err != nil {
		return autostartTarget{}, fmt.Errorf("resolve home directory: %w", err)
	}

	var batonHome, suffix string
	if rawHome := strings.TrimSpace(os.Getenv("BATON_HOME")); rawHome != "" {
		batonHome, err = filepath.Abs(rawHome)
		if err != nil {
			return autostartTarget{}, fmt.Errorf("resolve BATON_HOME: %w", err)
		}
		sum := sha256.Sum256([]byte(batonHome))
		suffix = hex.EncodeToString(sum[:4])
	}

	switch goos {
	case "darwin":
		label := "dev.baton.daemon"
		if suffix != "" {
			label += "." + suffix
		}
		return autostartTarget{
			goos:        goos,
			label:       label,
			servicePath: filepath.Join(userHome, "Library", "LaunchAgents", label+".plist"),
			batonHome:   batonHome,
		}, nil
	case "linux":
		unitName := "baton-daemon.service"
		if suffix != "" {
			unitName = "baton-daemon-" + suffix + ".service"
		}
		systemdUserDir := filepath.Join(userHome, ".config", "systemd", "user")
		return autostartTarget{
			goos:        goos,
			unitName:    unitName,
			servicePath: filepath.Join(systemdUserDir, unitName),
			wantsPath:   filepath.Join(systemdUserDir, "default.target.wants", unitName),
			batonHome:   batonHome,
		}, nil
	default:
		return autostartTarget{}, fmt.Errorf("daemon autostart is not supported on %s (supported: darwin, linux)", goos)
	}
}

func xmlEscapeString(value string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(value))
	return buf.String()
}

func renderLaunchdPlist(label string, programArgs []string, pathEnv, batonHome, logPath string) string {
	var out strings.Builder
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	out.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	out.WriteString("<!-- " + autostartMarker + " -->\n")
	out.WriteString(`<plist version="1.0">` + "\n")
	out.WriteString("<dict>\n")
	out.WriteString("  <key>Label</key>\n")
	out.WriteString("  <string>" + xmlEscapeString(label) + "</string>\n")
	out.WriteString("  <key>ProgramArguments</key>\n")
	out.WriteString("  <array>\n")
	for _, arg := range programArgs {
		out.WriteString("    <string>" + xmlEscapeString(arg) + "</string>\n")
	}
	out.WriteString("  </array>\n")
	out.WriteString("  <key>EnvironmentVariables</key>\n")
	out.WriteString("  <dict>\n")
	out.WriteString("    <key>PATH</key>\n")
	out.WriteString("    <string>" + xmlEscapeString(pathEnv) + "</string>\n")
	if batonHome != "" {
		out.WriteString("    <key>BATON_HOME</key>\n")
		out.WriteString("    <string>" + xmlEscapeString(batonHome) + "</string>\n")
	}
	out.WriteString("  </dict>\n")
	out.WriteString("  <key>RunAtLoad</key>\n")
	out.WriteString("  <true/>\n")
	out.WriteString("  <key>KeepAlive</key>\n")
	out.WriteString("  <true/>\n")
	out.WriteString("  <key>StandardOutPath</key>\n")
	out.WriteString("  <string>" + xmlEscapeString(logPath) + "</string>\n")
	out.WriteString("  <key>StandardErrorPath</key>\n")
	out.WriteString("  <string>" + xmlEscapeString(logPath) + "</string>\n")
	out.WriteString("</dict>\n")
	out.WriteString("</plist>\n")
	return out.String()
}

func systemdQuote(value string) string {
	sanitized := strings.NewReplacer(
		"\r", " ",
		"\n", " ",
		`\`, `\\`,
		`"`, `\"`,
		`$`, `$$`,
	).Replace(value)
	return `"` + sanitized + `"`
}

func renderSystemdUnit(programArgs []string, pathEnv, batonHome, logPath string) string {
	quotedArgs := make([]string, len(programArgs))
	for i, arg := range programArgs {
		quotedArgs[i] = systemdQuote(arg)
	}
	cleanLogPath := strings.NewReplacer("\r", "", "\n", "").Replace(logPath)

	var out strings.Builder
	out.WriteString("# " + autostartMarker + "\n")
	out.WriteString("[Unit]\n")
	out.WriteString("Description=Baton Execution Daemon\n")
	out.WriteString("After=network-online.target\n")
	out.WriteString("Wants=network-online.target\n\n")
	out.WriteString("[Service]\n")
	out.WriteString("Type=simple\n")
	out.WriteString("ExecStart=" + strings.Join(quotedArgs, " ") + "\n")
	out.WriteString("Environment=" + systemdQuote("PATH="+pathEnv) + "\n")
	if batonHome != "" {
		out.WriteString("Environment=" + systemdQuote("BATON_HOME="+batonHome) + "\n")
	}
	out.WriteString("Restart=on-failure\n")
	out.WriteString("RestartSec=5\n")
	out.WriteString("StandardOutput=append:" + cleanLogPath + "\n")
	out.WriteString("StandardError=append:" + cleanLogPath + "\n\n")
	out.WriteString("[Install]\n")
	out.WriteString("WantedBy=default.target\n")
	return out.String()
}

func verifyManagedServiceFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("refusing to modify unmanaged file %s", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if !strings.Contains(string(content), autostartMarker) {
		return false, fmt.Errorf("refusing to modify unmanaged service file %s", path)
	}
	return true, nil
}

func writeServiceFileAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create service directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".baton-autostart-*")
	if err != nil {
		return fmt.Errorf("create temporary service file: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(0644); err != nil {
		return fmt.Errorf("chmod service file: %w", err)
	}
	if _, err := tmp.Write(content); err != nil {
		return fmt.Errorf("write service file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync service file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close service file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("install service file: %w", err)
	}
	return nil
}

func daemonAutostartCommand(deps Deps) *cobra.Command {
	command := &cobra.Command{
		Use:   "autostart",
		Short: "Configure daemon autostart at login or boot",
	}
	command.AddCommand(
		daemonAutostartEnableCommand(deps),
		daemonAutostartDisableCommand(deps),
		daemonAutostartStatusCommand(deps),
	)
	return command
}

func daemonAutostartEnableCommand(deps Deps) *cobra.Command {
	engines := agent.Engines()
	var df *daemonFlags
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Enable daemon autostart for the current user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Getenv("BATON_RUN_TOKEN") != "" {
				return authError("baton daemon autostart requires a personal access token")
			}
			if df.maxConcurrency < 1 || df.maxConcurrency > 16 {
				return usageError("--max-concurrency must be between 1 and 16")
			}
			if _, err := validateDaemonCLIs(df.clis, cmd.Flags().Changed("clis")); err != nil {
				return err
			}
			client, _, err := loggedInClient(cmd, deps, false)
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
			target, err := autostartPaths(deps.targetOS())
			if err != nil {
				return err
			}
			if _, err := verifyManagedServiceFile(target.servicePath); err != nil {
				return err
			}
			if target.wantsPath != "" {
				if info, err := os.Lstat(target.wantsPath); err == nil && info.Mode()&os.ModeSymlink == 0 {
					return fmt.Errorf("refusing to overwrite unmanaged file %s", target.wantsPath)
				} else if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}

			exe, err := deps.Executable()
			if err != nil {
				return fmt.Errorf("resolve executable: %w", err)
			}
			exe, err = filepath.Abs(exe)
			if err != nil {
				return fmt.Errorf("resolve executable path: %w", err)
			}
			if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
				return fmt.Errorf("create daemon directory: %w", err)
			}

			programArgs := append([]string{exe}, buildDaemonStartArgs(cfg, engines, nil)...)
			pathEnv := os.Getenv("PATH")
			logPath := daemonLogPath(cfg.DataDir)

			var content string
			switch target.goos {
			case "darwin":
				content = renderLaunchdPlist(target.label, programArgs, pathEnv, target.batonHome, logPath)
			case "linux":
				content = renderSystemdUnit(programArgs, pathEnv, target.batonHome, logPath)
			}

			if err := writeServiceFileAtomic(target.servicePath, []byte(content)); err != nil {
				return err
			}
			if target.wantsPath != "" {
				if err := os.MkdirAll(filepath.Dir(target.wantsPath), 0700); err != nil {
					return fmt.Errorf("create systemd wants directory: %w", err)
				}
				_ = os.Remove(target.wantsPath)
				if err := os.Symlink(target.servicePath, target.wantsPath); err != nil {
					return fmt.Errorf("link systemd unit: %w", err)
				}
			}

			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Enabled autostart (%s)\n", tableText(target.servicePath)); err != nil {
				return err
			}
			if target.goos == "linux" {
				_, err = fmt.Fprintf(
					cmd.OutOrStdout(),
					"Run 'systemctl --user daemon-reload' to reload user units, and 'loginctl enable-linger $USER' on headless servers.\n",
				)
				return err
			}
			return nil
		},
	}
	df = bindDaemonFlags(enable, engines)
	return enable
}

func daemonAutostartDisableCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "disable",
		Short: "Disable daemon autostart for the current user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if os.Getenv("BATON_RUN_TOKEN") != "" {
				return authError("baton daemon autostart requires a personal access token")
			}
			target, err := autostartPaths(deps.targetOS())
			if err != nil {
				return err
			}
			exists, err := verifyManagedServiceFile(target.servicePath)
			if err != nil {
				return err
			}
			wantsExists := false
			if target.wantsPath != "" {
				info, err := os.Lstat(target.wantsPath)
				if err == nil {
					if info.Mode()&os.ModeSymlink == 0 {
						return fmt.Errorf("refusing to remove unmanaged file %s", target.wantsPath)
					}
					wantsExists = true
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			if !exists && !wantsExists {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "Autostart is already disabled")
				return err
			}
			if wantsExists {
				if err := os.Remove(target.wantsPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove systemd unit link: %w", err)
				}
			}
			if exists {
				if err := os.Remove(target.servicePath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove service file: %w", err)
				}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Disabled autostart (%s)\n", tableText(target.servicePath))
			return err
		},
	}
}

type autostartStatusJSON struct {
	Status      string `json:"status"`
	Platform    string `json:"platform"`
	ServiceFile string `json:"service_file"`
}

func daemonAutostartStatusCommand(deps Deps) *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show daemon autostart status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if output != "table" && output != "json" {
				return usageError("--output must be table or json")
			}
			target, err := autostartPaths(deps.targetOS())
			if err != nil {
				return err
			}
			status := "disabled"
			if info, err := os.Lstat(target.servicePath); err == nil && info.Mode().IsRegular() {
				if content, readErr := os.ReadFile(target.servicePath); readErr == nil && strings.Contains(string(content), autostartMarker) {
					if target.wantsPath == "" {
						status = "enabled"
					} else if _, linkErr := os.Lstat(target.wantsPath); linkErr == nil {
						status = "enabled"
					}
				}
			}
			payload := autostartStatusJSON{
				Status:      status,
				Platform:    target.goos,
				ServiceFile: target.servicePath,
			}
			if output == "json" {
				encoded, err := json.Marshal(payload)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(encoded))
				return err
			}
			columns := []string{"STATUS", "PLATFORM", "SERVICE FILE"}
			return printTable(cmd, columns, []struct{}{{}}, func(struct{}) []string {
				return []string{payload.Status, payload.Platform, payload.ServiceFile}
			})
		},
	}
	cmd.Flags().StringVar(&output, "output", "table", "Output format: table or json")
	return cmd
}
