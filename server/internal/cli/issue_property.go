package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const issuePropertiesPath = "/api/issue-properties"

type issuePropertyRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Options    []string `json:"options"`
	ArchivedAt *string  `json:"archived_at"`
}

// issuePropertyValueRow is one definition with the value an issue holds for it.
type issuePropertyValueRow struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`
	Options  []string        `json:"options"`
	Archived bool            `json:"archived"`
	Value    json.RawMessage `json:"value"`
}

type issuePropertyListing struct {
	Issue      string                  `json:"issue"`
	Properties []issuePropertyValueRow `json:"properties"`
}

type issuePropertyChange struct {
	Issue      string          `json:"issue"`
	PropertyID string          `json:"property_id"`
	Property   string          `json:"property"`
	Kind       string          `json:"kind"`
	Value      json.RawMessage `json:"value"`
}

func listIssuePropertyDefinitions(ctx context.Context, client *Client) ([]issuePropertyRow, error) {
	var out struct {
		IssueProperties []issuePropertyRow `json:"issue_properties"`
	}
	if err := client.Do(ctx, http.MethodGet, issuePropertiesPath, nil, &out); err != nil {
		return nil, err
	}
	return out.IssueProperties, nil
}

// resolveIssueProperty finds ref by ID or by case-insensitive name. Archived
// definitions may share an active one's name, so the active one wins.
func resolveIssueProperty(properties []issuePropertyRow, ref string) (issuePropertyRow, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		if i := slices.IndexFunc(properties, func(p issuePropertyRow) bool { return p.ID == id.String() }); i >= 0 {
			return properties[i], nil
		}
		return issuePropertyRow{}, notFoundErrorf("no issue property has ID %s", id)
	}
	var archived *issuePropertyRow
	for i, property := range properties {
		if !strings.EqualFold(property.Name, ref) {
			continue
		}
		if property.ArchivedAt == nil {
			return property, nil
		}
		if archived == nil {
			archived = &properties[i]
		}
	}
	if archived != nil {
		return *archived, nil
	}
	return issuePropertyRow{}, notFoundErrorf("no issue property is named %q; run `baton issue property list` to see them", ref)
}

// issuePropertyValues reads issueRef and pairs its values with the definitions:
// every active one, plus archived ones the issue still holds a value for.
func issuePropertyValues(ctx context.Context, client *Client, issueRef string) (issuePropertyListing, error) {
	properties, err := listIssuePropertyDefinitions(ctx, client)
	if err != nil {
		return issuePropertyListing{}, err
	}
	var issue struct {
		Identifier     string                     `json:"identifier"`
		PropertyValues map[string]json.RawMessage `json:"property_values"`
	}
	if err := client.Do(ctx, http.MethodGet, issuePath(issueRef), nil, &issue); err != nil {
		return issuePropertyListing{}, err
	}
	out := issuePropertyListing{Issue: issue.Identifier, Properties: []issuePropertyValueRow{}}
	for _, property := range properties {
		value, has := issue.PropertyValues[property.ID]
		if property.ArchivedAt != nil && !has {
			continue
		}
		if !has {
			value = json.RawMessage("null")
		}
		out.Properties = append(out.Properties, issuePropertyValueRow{
			ID: property.ID, Name: property.Name, Kind: property.Kind, Options: property.Options,
			Archived: property.ArchivedAt != nil, Value: value,
		})
	}
	return out, nil
}

// setIssuePropertyValue writes value (JSON null clears) and reports what the issue now holds.
func setIssuePropertyValue(ctx context.Context, client *Client, issueRef string, property issuePropertyRow, value json.RawMessage) (issuePropertyChange, error) {
	var issue struct {
		Identifier     string                     `json:"identifier"`
		PropertyValues map[string]json.RawMessage `json:"property_values"`
	}
	path := issuePath(issueRef) + "/properties/" + property.ID
	if err := client.Do(ctx, http.MethodPut, path, map[string]json.RawMessage{"value": value}, &issue); err != nil {
		return issuePropertyChange{}, err
	}
	stored, ok := issue.PropertyValues[property.ID]
	if !ok {
		stored = json.RawMessage("null")
	}
	return issuePropertyChange{Issue: issue.Identifier, PropertyID: property.ID, Property: property.Name, Kind: property.Kind, Value: stored}, nil
}

// cliPropertyValue turns command-line words into the JSON value property.Kind
// takes. Words that do not parse are sent as text so the server explains the
// expected form.
func cliPropertyValue(ctx context.Context, client *Client, property issuePropertyRow, words []string) (json.RawMessage, error) {
	multiple := property.Kind == "multi_select" || property.Kind == "multi_actor"
	if !multiple && len(words) != 1 {
		return nil, usageErrorf("%s is a %s property and takes exactly one value", property.Name, property.Kind)
	}
	var value any = words[0]
	switch property.Kind {
	case "number":
		if number, err := strconv.ParseFloat(words[0], 64); err == nil && !math.IsInf(number, 0) && !math.IsNaN(number) {
			value = number
		}
	case "checkbox":
		if checked, err := strconv.ParseBool(words[0]); err == nil {
			value = checked
		}
	case "multi_select":
		value = words
	case "actor", "multi_actor":
		actors := make([]apiPerson, 0, len(words))
		for _, word := range words {
			actor, err := cliPropertyActor(ctx, client, word)
			if err != nil {
				return nil, err
			}
			actors = append(actors, actor)
		}
		value = actors
		if property.Kind == "actor" {
			value = actors[0]
		}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode property value: %w", err)
	}
	return encoded, nil
}

func cliPropertyActor(ctx context.Context, client *Client, word string) (apiPerson, error) {
	word = strings.TrimSpace(word)
	if word == "me" {
		if client.runAuthenticated() {
			return apiPerson{}, authError("'me' requires a personal login")
		}
		me, err := client.me(ctx)
		if err != nil {
			return apiPerson{}, err
		}
		return apiPerson{Type: "member", ID: me.User.ID}, nil
	}
	kind, raw, _ := strings.Cut(word, ":")
	id, err := uuid.Parse(raw)
	if (kind != "member" && kind != "agent") || err != nil || id == uuid.Nil {
		return apiPerson{}, usageErrorf("actor %q must be member:<uuid>, agent:<uuid> or me", word)
	}
	return apiPerson{Type: kind, ID: id.String()}, nil
}

// displayPropertyValue renders a stored value on one table line.
func displayPropertyValue(names *actorNames, kind string, raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "-"
	}
	switch kind {
	case "actor":
		var actor apiPerson
		if json.Unmarshal(raw, &actor) == nil {
			return names.label(&actor)
		}
	case "multi_actor":
		var actors []apiPerson
		if json.Unmarshal(raw, &actors) == nil {
			labels := make([]string, len(actors))
			for i := range actors {
				labels[i] = names.label(&actors[i])
			}
			return strings.Join(labels, ", ")
		}
	case "multi_select":
		var choices []string
		if json.Unmarshal(raw, &choices) == nil {
			return strings.Join(choices, ", ")
		}
	default:
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	}
	return string(raw)
}

func issuePropertyCommand(deps Deps) *cobra.Command {
	group := &cobra.Command{Use: "property", Short: "List and set workspace issue properties"}
	group.AddCommand(&cobra.Command{
		Use:   "list [issue]",
		Short: "List the workspace's issue properties, or one issue's property values",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				var raw json.RawMessage
				if err := client.Do(cmd.Context(), http.MethodGet, issuePropertiesPath, nil, &raw); err != nil {
					return err
				}
				if jsonOutput(cmd) {
					return printJSON(cmd, client, raw)
				}
				var list struct {
					IssueProperties []issuePropertyRow `json:"issue_properties"`
				}
				if err := json.Unmarshal(raw, &list); err != nil {
					return errors.New("invalid issue properties in the API response")
				}
				return printTable(cmd, []string{"ID", "NAME", "KIND", "STATE", "OPTIONS"}, list.IssueProperties, func(row issuePropertyRow) []string {
					state := "active"
					if row.ArchivedAt != nil {
						state = "archived"
					}
					return []string{row.ID, row.Name, row.Kind, state, strings.Join(row.Options, ", ")}
				})
			}
			listing, err := issuePropertyValues(cmd.Context(), client, args[0])
			if err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, err := json.Marshal(listing)
				if err != nil {
					return err
				}
				return printJSON(cmd, client, raw)
			}
			names := client.actorNames(cmd.Context())
			return printTable(cmd, []string{"ID", "NAME", "KIND", "VALUE"}, listing.Properties, func(row issuePropertyValueRow) []string {
				name := row.Name
				if row.Archived {
					name += " (archived)"
				}
				return []string{row.ID, name, row.Kind, displayPropertyValue(names, row.Kind, row.Value)}
			})
		},
	})
	var clear bool
	set := &cobra.Command{
		Use:   "set <issue> <property-name-or-id> [value...]",
		Short: "Set or clear one property on an issue",
		Long: "Set or clear one property on an issue. Give one value, or several for multi_select and multi_actor.\n" +
			"Numbers, true/false, dates as YYYY-MM-DD and http(s) URLs are written as such; actors are member:<uuid>, agent:<uuid> or me.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clear && len(args) > 2 {
				return usageError("cannot give a value with --clear")
			}
			if !clear && len(args) == 2 {
				return usageError("give a value, or --clear to remove it")
			}
			client, err := workspaceClient(cmd, deps)
			if err != nil {
				return err
			}
			properties, err := listIssuePropertyDefinitions(cmd.Context(), client)
			if err != nil {
				return err
			}
			property, err := resolveIssueProperty(properties, args[1])
			if err != nil {
				return err
			}
			value := json.RawMessage("null")
			if !clear {
				if value, err = cliPropertyValue(cmd.Context(), client, property, args[2:]); err != nil {
					return err
				}
			}
			change, err := setIssuePropertyValue(cmd.Context(), client, args[0], property, value)
			if err != nil {
				return err
			}
			if jsonOutput(cmd) {
				raw, err := json.Marshal(change)
				if err != nil {
					return err
				}
				return printJSON(cmd, client, raw)
			}
			if clear {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Cleared %s on %s\n", tableText(change.Property), tableText(change.Issue))
				return err
			}
			display := displayPropertyValue(client.actorNames(cmd.Context()), change.Kind, change.Value)
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Set %s on %s: %s\n", tableText(change.Property), tableText(change.Issue), tableText(display))
			return err
		},
	}
	set.Flags().BoolVar(&clear, "clear", false, "Remove the property's value from the issue")
	group.AddCommand(set)
	return group
}
