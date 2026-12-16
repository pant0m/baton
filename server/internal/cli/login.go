package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"baton/server/pkg/agent"
)

// validToken accepts exactly one personal access token.
func validToken(value string) bool {
	return len(value) == len("bat_")+40 && agent.IsBatonToken(value)
}

// outputRedactor removes Baton tokens from everything the CLI prints.
var outputRedactor = agent.NewRedactor()

func redactTokens(value string) string { return outputRedactor.RedactString(value) }

type loginToken struct {
	value     string
	expiresAt *time.Time
}

func loginCommand(deps Deps) *cobra.Command {
	var fromToken bool
	var remote bool
	command := &cobra.Command{
		Use:   "login",
		Short: "Sign in to Baton",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if fromToken && remote {
				return usageError("cannot combine --token and --remote")
			}
			if remote && hasRunTokenContext() {
				return authError("baton login requires a personal access token")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			var me profile
			switch {
			case fromToken:
				value := envToken()
				persist := value == ""
				if persist {
					value, err = readToken(cmd)
					if err != nil {
						return err
					}
				}
				me, err = finishLogin(cmd.Context(), cfg, loginToken{value: value}, persist)
			case remote:
				me, err = remoteLogin(cmd, deps, cfg, "")
			default:
				me, err = browserLogin(cmd, deps, cfg)
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Logged in as %s <%s>\n", terminalText(me.User.Name), terminalText(me.User.Email))
			return err
		},
	}
	command.Flags().BoolVar(&fromToken, "token", false, "Read a token from BATON_TOKEN or standard input")
	command.Flags().BoolVar(&remote, "remote", false, "Authorize login from a browser on another device")
	return command
}

func readToken(cmd *cobra.Command) (string, error) {
	input := cmd.InOrStdin()
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		if _, err := fmt.Fprint(cmd.ErrOrStderr(), "Token: "); err != nil {
			return "", err
		}
		value, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", errors.New("read token from terminal")
		}
		return strings.TrimSpace(string(value)), nil
	}
	line, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("read token from standard input")
	}
	return strings.TrimSpace(line), nil
}

func finishLogin(ctx context.Context, cfg Config, credential loginToken, persist bool) (profile, error) {
	if !validToken(credential.value) {
		return profile{}, authError("invalid token format")
	}
	clientConfig := cfg
	clientConfig.Token = credential.value
	me, err := NewClient(clientConfig).me(ctx)
	if err != nil {
		return profile{}, fmt.Errorf("verify login: %w", err)
	}
	if !persist {
		return me, nil
	}

	latest, err := loadConfig()
	if err != nil {
		return profile{}, err
	}
	if latest.ServerURL != cfg.ServerURL {
		return profile{}, errors.New("server_url changed during login. Retry login")
	}
	latest.Token = credential.value
	latest.TokenExpiresAt = credential.expiresAt
	if len(me.Workspaces) == 1 {
		latest.WorkspaceID = me.Workspaces[0].ID
	} else if !slices.ContainsFunc(me.Workspaces, func(workspace workspace) bool {
		return workspace.ID == latest.WorkspaceID
	}) {
		latest.WorkspaceID = ""
	}
	if err := ctx.Err(); err != nil {
		return profile{}, err
	}
	if err := saveConfig(latest); err != nil {
		return profile{}, err
	}
	return me, nil
}
