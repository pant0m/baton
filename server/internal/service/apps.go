package service

import (
	"context"
	"errors"
	"fmt"

	db "baton/server/pkg/db/generated"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type AppAgent struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	AccountScope string    `json:"account_scope"`
}
type AppView struct {
	WorkspaceMCPServer
	NeedsReconnect      bool       `json:"personal_needs_reconnect"`
	Connected           bool       `json:"personal_connected"`
	AllowSharedMachines bool       `json:"allow_shared_machines"`
	Agents              []AppAgent `json:"agents"`
}

func allowsAppScope(allowed, scope string) bool {
	return (scope == "team" || scope == "personal") && (allowed == "both" || allowed == scope)
}
func validateAppAccounts(allowed string, oauth bool) error {
	if allowed == "team" || oauth && (allowed == "personal" || allowed == "both") {
		return nil
	}
	return ErrValidation{Field: "allowed_accounts", Message: "personal accounts require a remote OAuth app"}
}
func lockAppMember(ctx context.Context, q *db.Queries, ws, user uuid.UUID, scope string) error {
	role, err := q.LockAppMemberRole(ctx, db.LockAppMemberRoleParams{WorkspaceID: ws, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (role == RoleGuest || scope == "team" && !CanAdministerWorkspace(role)) {
		return ErrMCPOAuthForbidden
	}
	if err != nil {
		return fmt.Errorf("lock app member: %w", err)
	}
	return nil
}
func (s *MCPService) ListApps(ctx context.Context, ws, user uuid.UUID) ([]AppView, error) {
	member, err := s.q.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && member.Role == RoleGuest {
		return nil, ErrMCPOAuthForbidden
	}
	if err != nil {
		return nil, err
	}
	apps, err := s.List(ctx, ws)
	if err != nil {
		return nil, err
	}
	connections, err := s.q.ListMemberAppConnections(ctx, db.ListMemberAppConnectionsParams{WorkspaceID: ws, UserID: user, AsOf: s.clock()})
	if err != nil {
		return nil, fmt.Errorf("list member app connections: %w", err)
	}
	byApp := make(map[uuid.UUID]db.ListMemberAppConnectionsRow, len(connections))
	for _, c := range connections {
		byApp[c.McpServerID] = c
	}
	rows, err := s.q.ListVisibleAppAgents(ctx, db.ListVisibleAppAgentsParams{WorkspaceID: ws, UserID: user})
	if err != nil {
		return nil, fmt.Errorf("list app grants: %w", err)
	}
	agents := map[uuid.UUID][]AppAgent{}
	for _, a := range rows {
		agents[a.McpServerID] = append(agents[a.McpServerID], AppAgent{a.ID, a.Name, a.AccountScope})
	}
	out := make([]AppView, 0, len(apps))
	for _, app := range apps {
		if app.Transport == "stdio" {
			continue
		}
		conn, connected := byApp[app.ID]
		list := agents[app.ID]
		if list == nil {
			list = []AppAgent{}
		}
		out = append(out, AppView{WorkspaceMCPServer: app, Connected: connected, NeedsReconnect: conn.NeedsReconnect, AllowSharedMachines: conn.AllowSharedMachines, Agents: list})
	}
	return out, nil
}
func (s *MCPService) personalWrite(ctx context.Context, ws, app, user uuid.UUID, write func(*db.Queries, db.McpServer) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := lockAppMember(ctx, q, ws, user, "personal"); err != nil {
			return err
		}
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{WorkspaceID: ws, ID: app})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMCPNotFound
		}
		if err != nil {
			return err
		}
		return write(q, row)
	})
	if err == nil {
		s.publishScoped(ws, Actor{ActorMember, user}, &user, EventMCPChanged, app)
	}
	return err
}
func (s *MCPService) UpdatePersonalMachine(ctx context.Context, ws, app, user uuid.UUID, allow bool) error {
	return s.personalWrite(ctx, ws, app, user, func(q *db.Queries, row db.McpServer) error {
		if !allowsAppScope(row.AllowedAccounts, "personal") {
			return ErrMCPOAuthForbidden
		}
		n, err := q.SetPersonalAppMachine(ctx, db.SetPersonalAppMachineParams{WorkspaceID: ws, McpServerID: app, UserID: user, AllowSharedMachines: allow})
		if err == nil && n == 0 {
			return ErrMCPNotFound
		}
		return err
	})
}
func (s *MCPService) DisconnectPersonal(ctx context.Context, ws, app, user uuid.UUID) error {
	return s.personalWrite(ctx, ws, app, user, func(q *db.Queries, _ db.McpServer) error {
		if err := q.DeleteAppOAuthStates(ctx, db.DeleteAppOAuthStatesParams{WorkspaceID: ws, McpServerID: app, UserID: user, AccountScope: "personal"}); err != nil {
			return err
		}
		return q.DeletePersonalAppConnection(ctx, db.DeletePersonalAppConnectionParams{WorkspaceID: ws, McpServerID: app, UserID: user})
	})
}
