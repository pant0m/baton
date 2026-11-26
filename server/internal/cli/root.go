package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const version = "0.1.0"

type Deps struct {
	Out          io.Writer
	Err          io.Writer
	OpenBrowser  func(url string) error
	Now          func() time.Time
	LoginTimeout time.Duration
}

func NewRootCmd(deps Deps) *cobra.Command {
	if deps.Out == nil {
		deps.Out = os.Stdout
	}
	if deps.Err == nil {
		deps.Err = os.Stderr
	}
	if deps.OpenBrowser == nil {
		deps.OpenBrowser = openBrowser
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.LoginTimeout <= 0 {
		deps.LoginTimeout = 5 * time.Minute
	}

	root := &cobra.Command{Use: "baton", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(redactingWriter{deps.Out})
	root.SetErr(redactingWriter{deps.Err})
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the CLI version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "baton", version)
			return err
		},
	}, configCommand(), loginCommand(deps), whoamiCommand(deps), workspaceCommand(deps))
	return root
}

type redactingWriter struct{ io.Writer }

func (w redactingWriter) Write(p []byte) (int, error) {
	if _, err := w.Writer.Write(tokenPattern.ReplaceAll(p, []byte("[redacted]"))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func envToken() string {
	return strings.TrimSpace(os.Getenv("BATON_TOKEN"))
}

func authenticatedProfile(cmd *cobra.Command, deps Deps) (profile, Config, error) {
	cfg, err := loadConfig()
	if err != nil {
		return profile{}, Config{}, err
	}
	env := envToken()
	effective := cfg
	if env != "" {
		effective.Token = env
	}
	if effective.Token == "" {
		return profile{}, Config{}, errors.New("you are not logged in. Run baton login")
	}
	if !validToken(effective.Token) {
		return profile{}, Config{}, errors.New("invalid token format. Run baton login")
	}
	client := NewClient(effective)
	if env == "" && cfg.TokenExpiresAt != nil && cfg.TokenExpiresAt.Sub(deps.Now()) < 7*24*time.Hour {
		renewToken(cmd, client, cfg)
	}
	me, err := client.me(cmd.Context())
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			if env != "" {
				return profile{}, Config{}, errors.New("the BATON_TOKEN value was rejected by the server")
			}
			return profile{}, Config{}, errors.New("saved login is no longer valid. Run baton login")
		}
	}
	return me, cfg, err
}

func renewToken(cmd *cobra.Command, client *Client, cfg Config) {
	var response struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := client.Do(cmd.Context(), http.MethodPost, "/api/tokens/renew", nil, &response); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "Could not renew the token:", err)
		return
	}
	latest, err := loadConfig()
	if err == nil && latest.Token == cfg.Token && latest.ServerURL == cfg.ServerURL && latest.TokenExpiresAt != nil && latest.TokenExpiresAt.Equal(*cfg.TokenExpiresAt) {
		latest.TokenExpiresAt = response.ExpiresAt
		err = saveConfig(latest)
	}
	if err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "Could not save the renewed token expiry:", err)
	}
}
