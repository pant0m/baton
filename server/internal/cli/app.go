package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func appCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "app", Short: "List workspace apps and manage agent grants"}
	addOutputFlag(cmd)
	list := &cobra.Command{
		Use: "list", Short: "List installed workspace apps", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Apps json.RawMessage `json:"apps"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, "/api/apps", nil, &result); err != nil {
				return err
			}
			type appRow struct {
				ID, Name        string
				AllowedAccounts string `json:"allowed_accounts"`
			}
			return printCollection(cmd, client, result.Apps, func(rows []appRow) error {
				return printTable(cmd, []string{"ID", "NAME", "ACCOUNTS"}, rows, func(r appRow) []string { return []string{r.ID, r.Name, r.AllowedAccounts} })
			})
		},
	}
	var scope string
	var enabled bool
	grant := &cobra.Command{
		Use: "grant <app-id> <agent-id> --scope team|personal", Short: "Set an agent's app account scope", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := validateAppGrant(args[0], args[1], scope)
			if err != nil {
				return err
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result json.RawMessage
			if err := client.Do(cmd.Context(), http.MethodPut, path, map[string]any{"enabled": enabled, "account_scope": scope}, &result); err != nil {
				return err
			}
			type grantRow struct {
				Enabled bool
				Scope   string `json:"account_scope"`
			}
			return printResource(cmd, client, result, func(rows []grantRow) error {
				return printTable(cmd, []string{"SCOPE", "ENABLED"}, rows, func(r grantRow) []string { return []string{r.Scope, strconv.FormatBool(r.Enabled)} })
			})
		},
	}
	grant.Flags().StringVar(&scope, "scope", "", "Required account scope (team or personal)")
	grant.Flags().BoolVar(&enabled, "enabled", true, "Enable the grant")
	cmd.AddCommand(list, grant)
	return cmd
}

func validateAppGrant(app, agent, scope string) (string, error) {
	appID, err := uuid.Parse(app)
	if err != nil {
		return "", usageError("app_id must be a valid UUID")
	}
	agentID, err := uuid.Parse(agent)
	if err != nil {
		return "", usageError("agent_id must be a valid UUID")
	}
	if scope != "team" && scope != "personal" {
		return "", usageError("account scope must be team or personal")
	}
	return agentPath(agentID.String()) + "/mcp-servers/" + appID.String(), nil
}

func (s *mcpStdioServer) callAppGrant(ctx context.Context, raw json.RawMessage) mcpCallToolResult {
	var args struct {
		AppID        string `json:"app_id"`
		AgentID      string `json:"agent_id"`
		AccountScope string `json:"account_scope"`
		Workspace    string `json:"workspace"`
		Enabled      *bool  `json:"enabled"`
	}
	if err := decodeToolArgs(raw, &args); err != nil {
		return toolErrorResult(err)
	}
	path, err := validateAppGrant(args.AppID, args.AgentID, args.AccountScope)
	if err != nil {
		return toolErrorResult(err)
	}
	return s.callWorkspaceJSON(ctx, args.Workspace, http.MethodPut, path, map[string]any{"enabled": args.Enabled == nil || *args.Enabled, "account_scope": args.AccountScope})
}
