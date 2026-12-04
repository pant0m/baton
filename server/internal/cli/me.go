package cli

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

type meUserRow struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Email    string  `json:"email"`
	Timezone *string `json:"timezone"`
}

func (row meUserRow) cells() []string {
	tz := "-"
	if row.Timezone != nil && strings.TrimSpace(*row.Timezone) != "" {
		tz = *row.Timezone
	}
	return []string{row.ID, row.Name, row.Email, tz}
}

func meCommand(deps Deps) *cobra.Command {
	var (
		timezone      string
		clearTimezone bool
	)
	cmd := &cobra.Command{
		Use:   "me [--timezone <iana> | --clear-timezone]",
		Short: "Show or update your account profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			setTZ := cmd.Flags().Changed("timezone")
			if setTZ && clearTimezone {
				return usageError("specify at most one of --timezone or --clear-timezone")
			}
			if setTZ && strings.TrimSpace(timezone) == "" {
				return usageError("--timezone must be a non-empty IANA timezone (use --clear-timezone to unset)")
			}
			client, _, err := loggedInClient(cmd, deps, false)
			if err != nil {
				return err
			}
			var envelope struct {
				User json.RawMessage `json:"user"`
			}
			switch {
			case setTZ:
				err = client.Do(cmd.Context(), http.MethodPatch, "/api/me", map[string]any{"timezone": strings.TrimSpace(timezone)}, &envelope)
			case clearTimezone:
				err = client.Do(cmd.Context(), http.MethodPatch, "/api/me", map[string]any{"timezone": nil}, &envelope)
			default:
				err = client.Do(cmd.Context(), http.MethodGet, "/api/me", nil, &envelope)
			}
			if err != nil {
				return err
			}
			return printResource(cmd, client, envelope.User, tablePrinter[meUserRow](cmd, []string{"ID", "NAME", "EMAIL", "TIMEZONE"}))
		},
	}
	addOutputFlag(cmd)
	cmd.Flags().StringVar(&timezone, "timezone", "", "Set your IANA timezone (e.g. Asia/Shanghai)")
	cmd.Flags().BoolVar(&clearTimezone, "clear-timezone", false, "Clear your saved timezone")
	return cmd
}
