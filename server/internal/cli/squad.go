package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/spf13/cobra"
)

const squadsPath = "/api/squads"

var (
	squadColumns       = []string{"ID", "NAME", "MODE", "LEADER", "STATUS"}
	squadMemberColumns = []string{"TYPE", "ID", "NAME", "ROLE", "LEADER"}
)

type squadMemberRow struct {
	MemberType string `json:"member_type"`
	MemberID   string `json:"member_id"`
	Role       string `json:"role"`
	Position   int    `json:"position"`
	IsLeader   bool   `json:"is_leader"`
}

type squadRow struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Instructions  string           `json:"instructions"`
	Mode          string           `json:"mode"`
	LeaderAgentID string           `json:"leader_agent_id"`
	ArchivedAt    *string          `json:"archived_at"`
	Members       []squadMemberRow `json:"members"`
}

func (row squadRow) status() string {
	if row.ArchivedAt != nil && *row.ArchivedAt != "" {
		return "archived"
	}
	return "active"
}

func (row squadRow) cells(names *actorNames) []string {
	return []string{row.ID, row.Name, row.Mode, names.idLabel("agent", row.LeaderAgentID), row.status()}
}

func squadCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "squad", Short: "Inspect workspace squads"}
	addOutputFlag(cmd)
	cmd.AddCommand(squadListCommand(deps), squadGetCommand(deps))
	return cmd
}

func squadListCommand(deps Deps) *cobra.Command {
	var includeArchived bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workspace squads",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			path := squadsPath
			if includeArchived {
				path += "?include_archived=true"
			}
			var result struct {
				Squads json.RawMessage `json:"squads"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, path, nil, &result); err != nil {
				return err
			}
			return printCollection(cmd, client, result.Squads, func(rows []squadRow) error {
				names := client.actorNames(cmd.Context())
				return printTable(cmd, squadColumns, rows, func(row squadRow) []string { return row.cells(names) })
			})
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Include archived squads")
	return cmd
}

func squadGetCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show a squad",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Squad json.RawMessage `json:"squad"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, squadsPath+"/"+url.PathEscape(args[0]), nil, &result); err != nil {
				return err
			}
			return printResource(cmd, client, result.Squad, func(rows []squadRow) error {
				names := client.actorNames(cmd.Context())
				if err := printTable(cmd, squadColumns, rows, func(row squadRow) []string { return row.cells(names) }); err != nil {
					return err
				}
				sq := rows[0]
				if sq.Description != "" {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nDescription: %s\n", tableText(sq.Description)); err != nil {
						return err
					}
				}
				if sq.Instructions != "" {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "\nInstructions: %s\n", tableText(sq.Instructions)); err != nil {
						return err
					}
				}
				if len(sq.Members) > 0 {
					if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
						return err
					}
					return printTable(cmd, squadMemberColumns, sq.Members, func(m squadMemberRow) []string {
						leader := "no"
						if m.IsLeader {
							leader = "yes"
						}
						return []string{m.MemberType, m.MemberID, names.idLabel(m.MemberType, m.MemberID), m.Role, leader}
					})
				}
				return nil
			})
		},
	}
}
