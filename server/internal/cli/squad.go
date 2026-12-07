package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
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

type squadMemberInput struct {
	MemberType string `json:"member_type"`
	MemberID   string `json:"member_id"`
	Role       string `json:"role"`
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

func squadPath(id string) string {
	return squadsPath + "/" + url.PathEscape(id)
}

func squadCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "squad", Short: "Manage workspace squads"}
	addOutputFlag(cmd)
	cmd.AddCommand(
		squadListCommand(deps),
		squadGetCommand(deps),
		squadCreateCommand(deps),
		squadUpdateCommand(deps),
		squadArchiveCommand(deps),
		squadMemberCommand(deps),
	)
	return cmd
}

func printSquadResource(cmd *cobra.Command, client *Client, payload json.RawMessage, showDetails bool) error {
	return printResource(cmd, client, payload, func(rows []squadRow) error {
		names := client.actorNames(cmd.Context())
		if err := printTable(cmd, squadColumns, rows, func(row squadRow) []string { return row.cells(names) }); err != nil {
			return err
		}
		if !showDetails {
			return nil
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
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Squad json.RawMessage `json:"squad"`
			}
			if err := client.Do(cmd.Context(), http.MethodGet, squadPath(args[0]), nil, &result); err != nil {
				return err
			}
			return printSquadResource(cmd, client, result.Squad, true)
		},
	}
}

func validateSquadMode(mode string) error {
	switch mode {
	case "leader_dispatch", "direct_handoff", "parallel_review", "maker_checker":
		return nil
	default:
		return usageError("--mode must be leader_dispatch, direct_handoff, parallel_review, or maker_checker")
	}
}

func parseSquadMembers(rawMembers []string) ([]squadMemberInput, error) {
	members := make([]squadMemberInput, 0, len(rawMembers))
	for _, raw := range rawMembers {
		parts := strings.SplitN(raw, ":", 3)
		if len(parts) < 2 {
			return nil, usageErrorf("invalid --member %q: expected agent:<uuid>[:<role>] or member:<uuid>[:<role>]", raw)
		}
		kind := strings.TrimSpace(parts[0])
		if kind != "agent" && kind != "member" {
			return nil, usageErrorf("invalid --member %q: member type must be agent or member", raw)
		}
		id, err := uuid.Parse(strings.TrimSpace(parts[1]))
		if err != nil {
			return nil, usageErrorf("invalid --member %q: invalid member UUID", raw)
		}
		role := ""
		if len(parts) == 3 {
			role = strings.TrimSpace(parts[2])
		}
		members = append(members, squadMemberInput{
			MemberType: kind,
			MemberID:   id.String(),
			Role:       role,
		})
	}
	return members, nil
}

func parseLeaderAgentID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "agent:")
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", usageError("--leader must be an agent UUID")
	}
	return id.String(), nil
}

func squadCreateCommand(deps Deps) *cobra.Command {
	var (
		name        string
		description string
		mode        string
		leader      string
		rawMembers  []string
	)
	cmd := &cobra.Command{
		Use:   "create --name <name> --leader <agent-id>",
		Short: "Create a squad",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			instructions, err := readTextSource(cmd, "instructions", args, false)
			if err != nil {
				return err
			}
			leaderID, err := parseLeaderAgentID(leader)
			if err != nil {
				return err
			}
			input := map[string]any{
				"name":            name,
				"leader_agent_id": leaderID,
			}
			if cmd.Flags().Changed("description") {
				input["description"] = description
			}
			if instructions != nil {
				input["instructions"] = *instructions
			}
			if cmd.Flags().Changed("mode") {
				if err := validateSquadMode(mode); err != nil {
					return err
				}
				input["mode"] = mode
			}
			if cmd.Flags().Changed("member") {
				members, err := parseSquadMembers(rawMembers)
				if err != nil {
					return err
				}
				input["members"] = members
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Squad json.RawMessage `json:"squad"`
			}
			if err := client.Do(cmd.Context(), http.MethodPost, squadsPath, input, &result); err != nil {
				return err
			}
			return printSquadResource(cmd, client, result.Squad, false)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Squad name")
	_ = cmd.MarkFlagRequired("name")
	cmd.Flags().StringVar(&description, "description", "", "Squad description")
	cmd.Flags().String("instructions", "", "Squad instructions")
	cmd.Flags().String("instructions-file", "", "Read squad instructions from a file")
	cmd.Flags().StringVar(&mode, "mode", "leader_dispatch", "Squad mode: leader_dispatch, direct_handoff, parallel_review, or maker_checker")
	cmd.Flags().StringVar(&leader, "leader", "", "Leader agent UUID")
	_ = cmd.MarkFlagRequired("leader")
	cmd.Flags().StringArrayVar(&rawMembers, "member", nil, "Squad member as agent:<uuid>[:<role>] or member:<uuid>[:<role>] (repeatable)")
	return cmd
}

func squadUpdateCommand(deps Deps) *cobra.Command {
	var (
		name        string
		description string
		mode        string
		leader      string
		rawMembers  []string
	)
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a squad",
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			instructions, err := readTextSource(cmd, "instructions", nil, false)
			if err != nil {
				return err
			}
			input := map[string]any{}
			if cmd.Flags().Changed("name") {
				input["name"] = name
			}
			if cmd.Flags().Changed("description") {
				input["description"] = description
			}
			if instructions != nil {
				input["instructions"] = *instructions
			}
			if cmd.Flags().Changed("mode") {
				if err := validateSquadMode(mode); err != nil {
					return err
				}
				input["mode"] = mode
			}
			if cmd.Flags().Changed("leader") {
				leaderID, err := parseLeaderAgentID(leader)
				if err != nil {
					return err
				}
				input["leader_agent_id"] = leaderID
			}
			if cmd.Flags().Changed("member") {
				members, err := parseSquadMembers(rawMembers)
				if err != nil {
					return err
				}
				input["members"] = members
			}
			if len(input) == 0 {
				return emptyUpdateError("--name", "--description", "--instructions", "--instructions-file", "--mode", "--leader", "--member")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Squad json.RawMessage `json:"squad"`
			}
			if err := client.Do(cmd.Context(), http.MethodPatch, squadPath(args[0]), input, &result); err != nil {
				return err
			}
			return printSquadResource(cmd, client, result.Squad, false)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Squad name")
	cmd.Flags().StringVar(&description, "description", "", "Squad description")
	cmd.Flags().String("instructions", "", "Squad instructions")
	cmd.Flags().String("instructions-file", "", "Read squad instructions from a file")
	cmd.Flags().StringVar(&mode, "mode", "", "Squad mode: leader_dispatch, direct_handoff, parallel_review, or maker_checker")
	cmd.Flags().StringVar(&leader, "leader", "", "Leader agent UUID")
	cmd.Flags().StringArrayVar(&rawMembers, "member", nil, "Squad member as agent:<uuid>[:<role>] or member:<uuid>[:<role>] (repeatable)")
	return cmd
}

func squadArchiveCommand(deps Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "archive <id>",
		Short: "Archive a squad",
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			var result struct {
				Squad json.RawMessage `json:"squad"`
			}
			if err := client.Do(cmd.Context(), http.MethodPost, squadPath(args[0])+"/archive", nil, &result); err != nil {
				return err
			}
			return printSquadResource(cmd, client, result.Squad, false)
		},
	}
}

func mutateSquadMembers(ctx context.Context, client *Client, squadID, action, memberType, memberID, role string) (json.RawMessage, error) {
	if memberType != "agent" && memberType != "member" {
		return nil, usageError("member_type must be agent or member")
	}
	parsedID, err := uuid.Parse(strings.TrimSpace(memberID))
	if err != nil || parsedID == uuid.Nil {
		return nil, usageError("member_id must be a valid UUID")
	}
	var current struct {
		Squad squadRow `json:"squad"`
	}
	if err := client.Do(ctx, http.MethodGet, squadPath(squadID), nil, &current); err != nil {
		return nil, err
	}
	members := make([]squadMemberInput, 0, len(current.Squad.Members)+1)
	found := false
	for _, m := range current.Squad.Members {
		match := m.MemberType == memberType && m.MemberID == parsedID.String()
		switch action {
		case "add":
			if match {
				found = true
				members = append(members, squadMemberInput{MemberType: m.MemberType, MemberID: m.MemberID, Role: role})
			} else {
				members = append(members, squadMemberInput{MemberType: m.MemberType, MemberID: m.MemberID, Role: m.Role})
			}
		case "remove":
			if match {
				found = true
				continue
			}
			members = append(members, squadMemberInput{MemberType: m.MemberType, MemberID: m.MemberID, Role: m.Role})
		case "set-role":
			if match {
				found = true
				members = append(members, squadMemberInput{MemberType: m.MemberType, MemberID: m.MemberID, Role: role})
			} else {
				members = append(members, squadMemberInput{MemberType: m.MemberType, MemberID: m.MemberID, Role: m.Role})
			}
		}
	}
	if action == "add" && !found {
		members = append(members, squadMemberInput{MemberType: memberType, MemberID: parsedID.String(), Role: role})
	}
	if (action == "remove" || action == "set-role") && !found {
		return nil, usageError("member is not in this squad")
	}
	var updated struct {
		Squad json.RawMessage `json:"squad"`
	}
	if err := client.Do(ctx, http.MethodPatch, squadPath(squadID), map[string]any{"members": members}, &updated); err != nil {
		return nil, err
	}
	return updated.Squad, nil
}

func squadMemberCommand(deps Deps) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Add, remove, or update squad members"}
	var memberType, memberID, role string
	addCmd := &cobra.Command{
		Use:   "add <squad-id>",
		Short: "Add a member to a squad",
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			raw, err := mutateSquadMembers(cmd.Context(), client, args[0], "add", memberType, memberID, role)
			if err != nil {
				return err
			}
			return printSquadResource(cmd, client, raw, true)
		},
	}
	addCmd.Flags().StringVar(&memberType, "type", "agent", "Member type: agent or member")
	addCmd.Flags().StringVar(&memberID, "id", "", "Agent or member UUID")
	addCmd.Flags().StringVar(&role, "role", "", "Member role description")

	var rmType, rmID string
	rmCmd := &cobra.Command{
		Use:   "remove <squad-id>",
		Short: "Remove a member from a squad",
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			raw, err := mutateSquadMembers(cmd.Context(), client, args[0], "remove", rmType, rmID, "")
			if err != nil {
				return err
			}
			return printSquadResource(cmd, client, raw, true)
		},
	}
	rmCmd.Flags().StringVar(&rmType, "type", "agent", "Member type: agent or member")
	rmCmd.Flags().StringVar(&rmID, "id", "", "Agent or member UUID")

	var roleType, roleID, newRole string
	roleCmd := &cobra.Command{
		Use:   "set-role <squad-id>",
		Short: "Update a squad member's role description",
		Args:  uuidArgs("squad-id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("role") {
				return usageError("--role is required")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			raw, err := mutateSquadMembers(cmd.Context(), client, args[0], "set-role", roleType, roleID, newRole)
			if err != nil {
				return err
			}
			return printSquadResource(cmd, client, raw, true)
		},
	}
	roleCmd.Flags().StringVar(&roleType, "type", "agent", "Member type: agent or member")
	roleCmd.Flags().StringVar(&roleID, "id", "", "Agent or member UUID")
	roleCmd.Flags().StringVar(&newRole, "role", "", "Updated role description")

	cmd.AddCommand(addCmd, rmCmd, roleCmd)
	return cmd
}
