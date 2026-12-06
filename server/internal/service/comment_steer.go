package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
)

func resolveSteeringAgent(ctx context.Context, q *db.Queries, wsID uuid.UUID, actor Actor, ref string) (db.Agent, error) {
	ref = strings.TrimSpace(ref)
	viewer := agentRequester(ctx, actor)
	unavailable := ErrValidation{Field: "steer_agent_id", Message: "no visible active agent matches this name or UUID"}
	if id, err := uuid.Parse(ref); err == nil {
		agent, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && agent.ArchivedAt.Valid {
			return db.Agent{}, unavailable
		}
		if err != nil {
			return db.Agent{}, fmt.Errorf("read steering agent: %w", err)
		}
		if err := requireAgentAccess(ctx, q, agent, viewer, unavailable); err != nil {
			return db.Agent{}, err
		}
		return agent, nil
	}
	agents, err := q.ListAgents(ctx, db.ListAgentsParams{WorkspaceID: wsID, ViewerID: viewer})
	if err != nil {
		return db.Agent{}, fmt.Errorf("list steering agents: %w", err)
	}
	prefix := strings.ToLower(ref)
	var matches []db.Agent
	for _, row := range agents {
		agent := row.Agent
		name := strings.ToLower(agent.Name)
		if name == prefix {
			return agent, nil
		}
		if strings.HasPrefix(name, prefix) {
			matches = append(matches, agent)
		}
	}
	switch len(matches) {
	case 0:
		return db.Agent{}, unavailable
	case 1:
		return matches[0], nil
	}
	candidates := make([]string, 0, len(matches))
	for _, agent := range matches {
		candidates = append(candidates, fmt.Sprintf("%q (%s)", agent.Name, agent.ID))
	}
	return db.Agent{}, ErrValidation{Field: "steer_agent_id", Message: "ambiguous agent name; use one of " + strings.Join(candidates, ", ")}
}

func addSteeringMention(body string, mentions []Mention, agent db.Agent) string {
	if slices.Contains(mentions, Mention{Type: ActorAgent, ID: agent.ID}) {
		return body
	}
	label := strings.ReplaceAll(safeMentionLabel(agent.Name), "\\", "\\\\")
	link := fmt.Sprintf("[@%s](mention://agent/%s)", label, agent.ID)
	if tail, ok := strings.CutPrefix(body, "@"+agent.Name); ok {
		next, _ := utf8.DecodeRuneInString(tail)
		if tail == "" || unicode.IsSpace(next) || unicode.IsPunct(next) {
			return link + tail
		}
	}
	return link + "\n\n" + body
}
