package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

var (
	ErrMCPNotFound     = errors.New("MCP server not found")
	ErrMCPNameConflict = errors.New("an MCP server with this name already exists")
)

type WorkspaceMCPServer struct {
	MCPMetadata
	ID                 uuid.UUID `json:"id"`
	AssignedAgentCount int64     `json:"assigned_agent_count"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type AgentMCPAssignment struct {
	MCPMetadata
	MCPServerID uuid.UUID `json:"mcp_server_id"`
	Enabled     bool      `json:"enabled"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type PrivateMCPServer struct {
	MCPMetadata
	ID        uuid.UUID `json:"id"`
	AgentID   uuid.UUID `json:"agent_id"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type MCPService struct {
	eventSource
	pool *pgxpool.Pool
	q    *db.Queries
	now  func() time.Time
}

func NewMCPService(pool *pgxpool.Pool, q *db.Queries, now func() time.Time) *MCPService {
	return &MCPService{pool: pool, q: q, now: now}
}

func (s *MCPService) finishWrite(ctx context.Context, wsID, id uuid.UUID, err error) error {
	if err == nil {
		s.publishByContext(ctx, wsID, EventMCPChanged, id)
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMCPNotFound
	}
	var violation *pgconn.PgError
	if errors.As(err, &violation) && violation.Code == "23505" {
		switch violation.ConstraintName {
		case "mcp_servers_workspace_name_idx", "agent_private_mcp_servers_agent_name_idx":
			return ErrMCPNameConflict
		}
	}
	return fmt.Errorf("write MCP configuration: %w", err)
}

func workspaceMCPView(row db.McpServer, config protocol.MCPServerConfig, count int64) WorkspaceMCPServer {
	return WorkspaceMCPServer{
		MCPMetadata: mcpMetadata(config), ID: row.ID, AssignedAgentCount: count,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func privateMCPView(row db.AgentPrivateMcpServer, config protocol.MCPServerConfig) PrivateMCPServer {
	return PrivateMCPServer{
		MCPMetadata: mcpMetadata(config), ID: row.ID, AgentID: row.AgentID, Enabled: row.Enabled,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func (s *MCPService) List(ctx context.Context, wsID uuid.UUID) ([]WorkspaceMCPServer, error) {
	rows, err := s.q.ListMCPServers(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list workspace MCP servers: %w", err)
	}
	out := make([]WorkspaceMCPServer, 0, len(rows))
	for _, row := range rows {
		config, err := workspaceMCPConfig(row.McpServer)
		if err != nil {
			return nil, err
		}
		out = append(out, workspaceMCPView(row.McpServer, config, row.AssignedAgentCount))
	}
	return out, nil
}

func (s *MCPService) Create(ctx context.Context, wsID, actorID uuid.UUID, in MCPInput) (WorkspaceMCPServer, error) {
	var config protocol.MCPServerConfig
	if err := applyMCPInput(&config, in); err != nil {
		return WorkspaceMCPServer{}, err
	}
	args, env, headers := encodeMCPFields(config)
	row, err := s.q.CreateMCPServer(ctx, db.CreateMCPServerParams{
		WorkspaceID: wsID, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
		Transport: config.Transport, Description: config.Description, Command: config.Command,
		Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers,
		CreatedBy: actorID, CreatedAt: s.now(),
	})
	if err := s.finishWrite(ctx, wsID, row.ID, err); err != nil {
		return WorkspaceMCPServer{}, err
	}
	return workspaceMCPView(row, config, 0), nil
}

func (s *MCPService) writeWorkspaceServer(ctx context.Context, wsID, id uuid.UUID, write func(*db.Queries, db.McpServer) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.LockMCPServerForWrite(ctx, db.LockMCPServerForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return err
		}
		return write(q, row)
	})
	return s.finishWrite(ctx, wsID, id, err)
}

func (s *MCPService) Update(ctx context.Context, wsID, id uuid.UUID, in MCPInput) (WorkspaceMCPServer, error) {
	var view WorkspaceMCPServer
	err := s.writeWorkspaceServer(ctx, wsID, id, func(q *db.Queries, row db.McpServer) error {
		config, err := workspaceMCPConfig(row)
		if err != nil {
			return err
		}
		if err := applyMCPInput(&config, in); err != nil {
			return err
		}
		args, env, headers := encodeMCPFields(config)
		row, err = q.UpdateMCPServer(ctx, db.UpdateMCPServerParams{
			WorkspaceID: wsID, ID: id, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers, UpdatedAt: s.now(),
		})
		if err != nil {
			return err
		}
		count, err := q.CountMCPAssignments(ctx, db.CountMCPAssignmentsParams{WorkspaceID: wsID, McpServerID: id})
		if err != nil {
			return err
		}
		view = workspaceMCPView(row, config, count)
		return nil
	})
	return view, err
}

func (s *MCPService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	return s.writeWorkspaceServer(ctx, wsID, id, func(q *db.Queries, _ db.McpServer) error {
		if err := q.DeleteMCPAssignments(ctx, db.DeleteMCPAssignmentsParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
			return err
		}
		return q.DeleteMCPServer(ctx, db.DeleteMCPServerParams{WorkspaceID: wsID, ID: id})
	})
}

func mcpAgentError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentNotFound
	}
	if err != nil {
		return fmt.Errorf("load MCP agent: %w", err)
	}
	return nil
}

func (s *MCPService) writeAgentConfig(ctx context.Context, wsID, agentID uuid.UUID, write func(*db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockAgentForMCP(ctx, db.LockAgentForMCPParams{WorkspaceID: wsID, ID: agentID}); err != nil {
			return mcpAgentError(err)
		}
		return write(q)
	})
}

func (s *MCPService) ListAssignments(ctx context.Context, wsID, agentID uuid.UUID) ([]AgentMCPAssignment, error) {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		return nil, mcpAgentError(err)
	}
	rows, err := s.q.ListAgentMCPAssignments(ctx, db.ListAgentMCPAssignmentsParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("list agent MCP assignments: %w", err)
	}
	out := make([]AgentMCPAssignment, 0, len(rows))
	for _, row := range rows {
		config, err := workspaceMCPConfig(row.McpServer)
		if err != nil {
			return nil, err
		}
		out = append(out, AgentMCPAssignment{
			MCPMetadata: mcpMetadata(config), MCPServerID: row.McpServer.ID, Enabled: row.Enabled, UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

func (s *MCPService) Assign(ctx context.Context, wsID, agentID, id uuid.UUID, enabled bool) (AgentMCPAssignment, error) {
	var view AgentMCPAssignment
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		row, err := q.LockMCPServerForAssignment(ctx, db.LockMCPServerForAssignmentParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return err
		}
		config, err := workspaceMCPConfig(row)
		if err != nil {
			return err
		}
		assignment, err := q.UpsertAgentMCPAssignment(ctx, db.UpsertAgentMCPAssignmentParams{
			WorkspaceID: wsID, AgentID: agentID, McpServerID: id, Enabled: enabled, CreatedAt: s.now(),
		})
		if err != nil {
			return err
		}
		view = AgentMCPAssignment{
			MCPMetadata: mcpMetadata(config), MCPServerID: id, Enabled: assignment.Enabled, UpdatedAt: assignment.UpdatedAt,
		}
		return nil
	})
	return view, s.finishWrite(ctx, wsID, id, err)
}

func (s *MCPService) Unassign(ctx context.Context, wsID, agentID, id uuid.UUID) error {
	var count int64
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		var err error
		count, err = q.DeleteAgentMCPAssignment(ctx, db.DeleteAgentMCPAssignmentParams{WorkspaceID: wsID, AgentID: agentID, McpServerID: id})
		return err
	})
	if err == nil && count == 0 {
		return nil
	}
	return s.finishWrite(ctx, wsID, id, err)
}

func (s *MCPService) ListPrivate(ctx context.Context, wsID, agentID uuid.UUID) ([]PrivateMCPServer, error) {
	if _, err := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: agentID}); err != nil {
		return nil, mcpAgentError(err)
	}
	rows, err := s.q.ListPrivateMCPServers(ctx, db.ListPrivateMCPServersParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("list private MCP servers: %w", err)
	}
	out := make([]PrivateMCPServer, 0, len(rows))
	for _, row := range rows {
		config, err := privateMCPConfig(row)
		if err != nil {
			return nil, err
		}
		out = append(out, privateMCPView(row, config))
	}
	return out, nil
}

func (s *MCPService) CreatePrivate(ctx context.Context, wsID, agentID uuid.UUID, in PrivateMCPInput) (PrivateMCPServer, error) {
	var config protocol.MCPServerConfig
	if err := applyMCPInput(&config, in.MCPInput); err != nil {
		return PrivateMCPServer{}, err
	}
	args, env, headers := encodeMCPFields(config)
	var row db.AgentPrivateMcpServer
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		var err error
		row, err = q.CreatePrivateMCPServer(ctx, db.CreatePrivateMCPServerParams{
			WorkspaceID: wsID, AgentID: agentID, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers,
			Enabled: in.Enabled == nil || *in.Enabled, CreatedAt: s.now(),
		})
		return err
	})
	if err := s.finishWrite(ctx, wsID, row.ID, err); err != nil {
		return PrivateMCPServer{}, err
	}
	return privateMCPView(row, config), nil
}

func (s *MCPService) UpdatePrivate(ctx context.Context, wsID, agentID, id uuid.UUID, in PrivateMCPInput) (PrivateMCPServer, error) {
	var view PrivateMCPServer
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		row, err := q.LockPrivateMCPServerForWrite(ctx, db.LockPrivateMCPServerForWriteParams{WorkspaceID: wsID, AgentID: agentID, ID: id})
		if err != nil {
			return err
		}
		config, err := privateMCPConfig(row)
		if err != nil {
			return err
		}
		if err := applyMCPInput(&config, in.MCPInput); err != nil {
			return err
		}
		if in.Enabled != nil {
			row.Enabled = *in.Enabled
		}
		args, env, headers := encodeMCPFields(config)
		row, err = q.UpdatePrivateMCPServer(ctx, db.UpdatePrivateMCPServerParams{
			WorkspaceID: wsID, AgentID: agentID, ID: id, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers, Enabled: row.Enabled, UpdatedAt: s.now(),
		})
		if err != nil {
			return err
		}
		view = privateMCPView(row, config)
		return nil
	})
	return view, s.finishWrite(ctx, wsID, id, err)
}

func (s *MCPService) DeletePrivate(ctx context.Context, wsID, agentID, id uuid.UUID) error {
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		count, err := q.DeletePrivateMCPServer(ctx, db.DeletePrivateMCPServerParams{WorkspaceID: wsID, AgentID: agentID, ID: id})
		if err == nil && count == 0 {
			return ErrMCPNotFound
		}
		return err
	})
	return s.finishWrite(ctx, wsID, id, err)
}

// LoadAgentMCPLayers reads enabled configurations from the caller's execution snapshot.
func LoadAgentMCPLayers(ctx context.Context, q *db.Queries, wsID, agentID uuid.UUID) (workspace []protocol.MCPServerConfig, private []protocol.MCPServerConfig, err error) {
	shared, err := q.ListEnabledWorkspaceMCPServers(ctx, db.ListEnabledWorkspaceMCPServersParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, nil, fmt.Errorf("load enabled workspace MCP servers: %w", err)
	}
	privateRows, err := q.ListEnabledPrivateMCPServers(ctx, db.ListEnabledPrivateMCPServersParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, nil, fmt.Errorf("load enabled private MCP servers: %w", err)
	}

	workspace = make([]protocol.MCPServerConfig, 0, len(shared))
	for _, row := range shared {
		config, err := workspaceMCPConfig(row)
		if err != nil {
			return nil, nil, err
		}
		workspace = append(workspace, config)
	}
	private = make([]protocol.MCPServerConfig, 0, len(privateRows))
	for _, row := range privateRows {
		config, err := privateMCPConfig(row)
		if err != nil {
			return nil, nil, err
		}
		private = append(private, config)
	}
	return workspace, private, nil
}
