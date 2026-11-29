package cli

import (
	"context"
	"net/http"
)

type actorNames struct {
	ctx    context.Context
	client *Client
	loaded map[string]bool
	byType map[string]map[string]string
}

func (c *Client) actorNames(ctx context.Context) *actorNames {
	return &actorNames{
		ctx:    ctx,
		client: c,
		loaded: make(map[string]bool, 3),
		byType: make(map[string]map[string]string, 3),
	}
}

func (a *actorNames) lookup(kind, id string) string {
	if a == nil || a.client == nil || id == "" {
		return ""
	}
	switch kind {
	case "member", "agent", "squad":
	default:
		return ""
	}
	if !a.loaded[kind] {
		a.loaded[kind] = true
		a.byType[kind] = a.client.loadActorMap(a.ctx, kind)
	}
	return a.byType[kind][id]
}

func (a *actorNames) label(person *apiPerson) string {
	if person == nil {
		return "none"
	}
	if name := a.lookup(person.Type, person.ID); name != "" {
		return name
	}
	return person.label()
}

func (a *actorNames) idLabel(kind, id string) string {
	if name := a.lookup(kind, id); name != "" {
		return name
	}
	return id
}

func (c *Client) loadActorMap(ctx context.Context, kind string) map[string]string {
	switch kind {
	case "member":
		var result struct {
			Members []struct {
				UserID string `json:"user_id"`
				Name   string `json:"name"`
			} `json:"members"`
		}
		if err := c.Do(ctx, http.MethodGet, "/api/members", nil, &result); err != nil {
			return nil
		}
		names := make(map[string]string, len(result.Members))
		for _, member := range result.Members {
			names[member.UserID] = member.Name
		}
		return names
	case "agent":
		var result struct {
			Agents []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"agents"`
		}
		if err := c.Do(ctx, http.MethodGet, "/api/agents?include_archived=true", nil, &result); err != nil {
			return nil
		}
		names := make(map[string]string, len(result.Agents))
		for _, agent := range result.Agents {
			names[agent.ID] = agent.Name
		}
		return names
	case "squad":
		var result struct {
			Squads []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"squads"`
		}
		if err := c.Do(ctx, http.MethodGet, "/api/squads?include_archived=true", nil, &result); err != nil {
			return nil
		}
		names := make(map[string]string, len(result.Squads))
		for _, squad := range result.Squads {
			names[squad.ID] = squad.Name
		}
		return names
	default:
		return nil
	}
}
