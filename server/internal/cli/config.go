package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type Config struct {
	ServerURL      string     `json:"server_url"`
	AppURL         string     `json:"app_url"`
	Token          string     `json:"token"`
	TokenExpiresAt *time.Time `json:"token_expires_at"`
	WorkspaceID    string     `json:"workspace_id"`
	AllWorkspaces  bool       `json:"all_workspaces,omitempty"`
	AutoUpdate     *bool      `json:"auto_update,omitempty"`
}

func (c Config) autoUpdateEnabled() bool {
	return c.AutoUpdate == nil || *c.AutoUpdate
}

func configPath() (string, error) {
	home := os.Getenv("BATON_HOME")
	if home == "" {
		dir, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find home directory: %w", err)
		}
		home = filepath.Join(dir, ".baton")
	}
	return filepath.Join(home, "config.json"), nil
}

func loadConfig() (Config, error) {
	if os.Getenv("BATON_RUN_TOKEN") != "" {
		return Config{}, authError("this command requires a personal login and is unavailable with BATON_RUN_TOKEN")
	}
	cfg := Config{ServerURL: "http://127.0.0.1:8080", AppURL: "http://127.0.0.1:3000"}
	path, err := configPath()
	if err != nil {
		return Config{}, err
	}
	payload, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(payload, &cfg); err != nil {
		return Config{}, usageError("config.json contains invalid configuration")
	}
	if cfg.ServerURL == "" {
		cfg.ServerURL = "http://127.0.0.1:8080"
	}
	if cfg.AppURL == "" {
		cfg.AppURL = "http://127.0.0.1:3000"
	}
	return cfg, nil
}

func saveConfig(cfg Config) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	defer os.Remove(file.Name())

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	defer file.Close()
	if err := encoder.Encode(cfg); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync config: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close config: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func configCommand() *cobra.Command {
	command := &cobra.Command{Use: "config", Short: "Manage CLI settings"}
	command.AddCommand(&cobra.Command{
		Use:   "set <server_url|app_url|workspace_id|all_workspaces|auto_update> <value>",
		Short: "Change a CLI setting",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			serverChanged := args[0] == "server_url" && strings.TrimSuffix(args[1], "/") != strings.TrimSuffix(cfg.ServerURL, "/")
			clearLogin := serverChanged && cfg.Token != ""
			switch args[0] {
			case "server_url", "app_url":
				if _, err := parseBaseURL(args[1]); err != nil {
					return UsageError{err}
				}
				if args[0] == "server_url" {
					cfg.ServerURL = args[1]
				} else {
					cfg.AppURL = args[1]
				}
			case "workspace_id":
				cfg.WorkspaceID = args[1]
			case "all_workspaces":
				enabled, parseErr := strconv.ParseBool(strings.TrimSpace(args[1]))
				if parseErr != nil {
					return usageError("all_workspaces must be true or false")
				}
				cfg.AllWorkspaces = enabled
			case "auto_update":
				enabled, parseErr := strconv.ParseBool(strings.TrimSpace(args[1]))
				if parseErr != nil {
					return usageError("auto_update must be true or false")
				}
				cfg.AutoUpdate = &enabled
			default:
				return usageError("unknown or read-only config key")
			}
			if clearLogin {
				cfg.Token = ""
				cfg.TokenExpiresAt = nil
				cfg.WorkspaceID = ""
				cfg.AllWorkspaces = false
			}
			if err := saveConfig(cfg); err != nil {
				return err
			}
			if clearLogin {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "Saved login cleared because the server changed. Run baton login to sign in to the new server.")
			}
			return err
		},
	}, &cobra.Command{
		Use:   "get <key>",
		Short: "Show a CLI setting",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			var value string
			switch args[0] {
			case "server_url":
				value = cfg.ServerURL
			case "app_url":
				value = cfg.AppURL
			case "workspace_id":
				value = cfg.WorkspaceID
			case "all_workspaces":
				value = strconv.FormatBool(cfg.AllWorkspaces)
			case "auto_update":
				value = strconv.FormatBool(cfg.autoUpdateEnabled())
			case "token_expires_at":
				value = "null"
				if cfg.TokenExpiresAt != nil {
					value = cfg.TokenExpiresAt.Format(time.RFC3339Nano)
				}
			case "token":
				return usageError("the token is private")
			default:
				return usageError("unknown config key")
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), tableText(value))
			return err
		},
	})
	return command
}
