package cli

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"baton/server/internal/buildinfo"
)

type Deps struct {
	Out                io.Writer
	Err                io.Writer
	OpenBrowser        func(url string) error
	Now                func() time.Time
	Executable         func() (string, error)
	Reexec             func(exe string, args []string, env []string, out io.Writer) error
	HTTPClient         *http.Client
	GitHubAPIBase      string
	Version            string
	LoginTimeout       time.Duration
	RemotePollInterval time.Duration
	goos               string
	goarch             string
}

func (d Deps) targetOS() string {
	if d.goos != "" {
		return d.goos
	}
	return runtime.GOOS
}

func (d Deps) targetArch() string {
	if d.goarch != "" {
		return d.goarch
	}
	return runtime.GOARCH
}

func (d Deps) version() string {
	if d.Version != "" {
		return d.Version
	}
	return buildinfo.Version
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
	if deps.Executable == nil {
		deps.Executable = os.Executable
	}
	if deps.Reexec == nil {
		deps.Reexec = reexecProcess
	}
	if deps.LoginTimeout <= 0 {
		deps.LoginTimeout = 5 * time.Minute
	}
	if deps.RemotePollInterval <= 0 {
		deps.RemotePollInterval = defaultRemotePollInterval
	}
	if exe, err := deps.Executable(); err == nil && exe != "" {
		_ = os.Remove(exe + ".old")
	}

	root := &cobra.Command{Use: "baton", SilenceErrors: true, SilenceUsage: true}
	root.SetOut(redactingWriter{deps.Out})
	root.SetErr(redactingWriter{deps.Err})
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().String("server", "", "Baton API server URL override")
	root.PersistentFlags().String("workspace", "", "Workspace UUID or slug override")
	comments := commentCommand(deps)
	addOutputFlag(comments)
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the CLI version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "baton", deps.version())
			return err
		},
	}, configCommand(), loginCommand(deps), setupCommand(deps), updateCommand(deps), whoamiCommand(deps), meCommand(deps), workspaceCommand(deps), memberCommand(deps), searchCommand(deps), pluginCommand(deps), issueCommand(deps), comments,
		agentCommand(deps), runtimeCommand(deps), squadCommand(deps), projectCommand(deps), docCommand(deps), attachmentCommand(deps), chatCommand(deps), wakeupCommand(deps), runCommand(deps), labelCommand(deps), workflowCommand(deps), viewCommand(deps), inboxCommand(deps), autopilotCommand(deps), quickActionCommand(deps), newPeerCmd(deps), daemonCommand(deps), skillCommand(deps), appCommand(deps), newMCPCmd(deps), hookRelayCommand(),
		collectionCommand[statusRow]("status", "statuses", []string{"KEY", "NAME", "CATEGORY"}, deps),
	)
	classifyUsageErrors(root)
	return root
}

type redactingWriter struct{ io.Writer }

func (w redactingWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.Writer, redactTokens(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func envToken() string {
	return strings.TrimSpace(os.Getenv("BATON_TOKEN"))
}

func authenticatedProfile(cmd *cobra.Command, deps Deps) (profile, Config, error) {
	client, cfg, err := loggedInClient(cmd, deps, false)
	if err != nil {
		return profile{}, Config{}, err
	}
	me, err := client.me(cmd.Context())
	return me, cfg, err
}

func loggedInClient(cmd *cobra.Command, deps Deps, requireWorkspace bool) (*Client, Config, error) {
	srvFlag, srvChanged := changedStringFlag(cmd, "server", "server-url")
	wsFlag, wsChanged := changedStringFlag(cmd, "workspace", "workspace-id")
	if re := loadRunEnv(); re.active {
		return buildRunTokenClient(re, srvFlag, srvChanged, wsFlag, wsChanged)
	}
	cfg, err := loadConfig()
	if err != nil {
		return nil, Config{}, err
	}
	env := envToken()
	clientConfig := cfg
	if env != "" {
		clientConfig.Token = env
	}
	if clientConfig.Token == "" {
		return nil, Config{}, authError("you are not logged in. Run baton login")
	}
	if !validToken(clientConfig.Token) {
		return nil, Config{}, authError("invalid token format. Run baton login")
	}
	if srvChanged {
		if _, err := parseBaseURL(srvFlag); err != nil {
			return nil, Config{}, usageErrorf("invalid server URL: %v", err)
		}
		clientConfig.ServerURL = srvFlag
	}
	if wsChanged {
		clientConfig.WorkspaceID = ""
	}
	client := NewClient(clientConfig)
	if env == "" {
		if !srvChanged && cfg.TokenExpiresAt != nil && cfg.TokenExpiresAt.Sub(deps.Now()) < 7*24*time.Hour {
			renewToken(cmd, client, cfg)
		}
		client.unauthorized = authError("saved login is no longer valid. Run baton login")
	} else {
		client.unauthorized = authError("the BATON_TOKEN value was rejected by the server")
	}
	if wsChanged && wsFlag != "" {
		if parsed, err := uuid.Parse(wsFlag); err == nil {
			if parsed == uuid.Nil {
				return nil, Config{}, usageError("workspace UUID must be non-zero")
			}
			clientConfig.WorkspaceID = parsed.String()
		} else {
			me, err := client.me(cmd.Context())
			if err != nil {
				return nil, Config{}, err
			}
			for _, ws := range me.Workspaces {
				if ws.Slug == wsFlag {
					clientConfig.WorkspaceID = ws.ID
					break
				}
			}
			if clientConfig.WorkspaceID == "" {
				return nil, Config{}, notFoundErrorf("unknown workspace %q", wsFlag)
			}
		}
	}
	if requireWorkspace && clientConfig.WorkspaceID == "" {
		return nil, Config{}, usageError("no workspace selected. Run baton workspace use")
	}
	client.cfg.WorkspaceID = clientConfig.WorkspaceID
	cfg.WorkspaceID, cfg.ServerURL = clientConfig.WorkspaceID, clientConfig.ServerURL
	return client, cfg, nil
}

func workspaceClient(cmd *cobra.Command, deps Deps) (*Client, error) {
	client, _, err := loggedInClient(cmd, deps, true)
	return client, err
}

func renewToken(cmd *cobra.Command, client *Client, cfg Config) {
	var response struct {
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if err := client.Do(cmd.Context(), http.MethodPost, "/api/tokens/renew", nil, &response); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "Could not renew the token:", terminalText(err.Error()))
		return
	}
	latest, err := loadConfig()
	if err == nil && latest.Token == cfg.Token && latest.ServerURL == cfg.ServerURL && latest.TokenExpiresAt != nil && latest.TokenExpiresAt.Equal(*cfg.TokenExpiresAt) {
		latest.TokenExpiresAt = response.ExpiresAt
		err = saveConfig(latest)
	}
	if err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "Could not save the renewed token expiry:", terminalText(err.Error()))
	}
}
