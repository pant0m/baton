package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/workspacekey"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrMCPNotFound     = errors.New("MCP server not found")
	ErrMCPNameConflict = errors.New("an MCP server with this name already exists")
)

type WorkspaceMCPServer struct {
	MCPMetadata
	ID                 uuid.UUID  `json:"id"`
	AllowedAccounts    string     `json:"allowed_accounts"`
	CatalogID          string     `json:"catalog_id,omitempty"`
	AssignedAgentCount int64      `json:"assigned_agent_count"`
	OAuthEnabled       bool       `json:"oauth_enabled"`
	OAuthClientID      string     `json:"oauth_client_id"`
	OAuthAuthURL       string     `json:"oauth_auth_url"`
	OAuthTokenURL      string     `json:"oauth_token_url"`
	OAuthScopes        string     `json:"oauth_scopes"`
	OAuthStatus        string     `json:"oauth_status"`
	OAuthExpiresAt     *time.Time `json:"oauth_expires_at"`
	OAuthLastError     string     `json:"oauth_last_error"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type AgentMCPAssignment struct {
	MCPMetadata
	MCPServerID  uuid.UUID `json:"mcp_server_id"`
	AccountScope string    `json:"account_scope"`
	Enabled      bool      `json:"enabled"`
	UpdatedAt    time.Time `json:"updated_at"`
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
	pool             *pgxpool.Pool
	q                *db.Queries
	now              func() time.Time
	JWTSecret        []byte
	Env              string
	AllowPrivateURLs bool
	OAuthHTTPClient  *http.Client
	safeClient       *http.Client
	// OnAppAccessChanged receives the agents granted an app after its
	// credentials or a connection change.
	OnAppAccessChanged func(ws uuid.UUID, agents []uuid.UUID)
}

func NewMCPService(pool *pgxpool.Pool, q *db.Queries, now func() time.Time) *MCPService {
	return &MCPService{
		pool:       pool,
		q:          q,
		now:        now,
		safeClient: newWebhookHTTPClient(false),
	}
}

func (s *MCPService) SetOAuthConfig(jwtSecret []byte, env string, allowPrivate bool, client *http.Client) {
	s.JWTSecret = append([]byte(nil), jwtSecret...)
	s.Env = env
	s.AllowPrivateURLs = allowPrivate
	s.OAuthHTTPClient = client
	s.safeClient = newWebhookHTTPClient(allowPrivate)
}

func (s *MCPService) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *MCPService) oauthOpts() mcpOAuthRuntimeOpts {
	return mcpOAuthRuntimeOpts{
		jwtSecret:        s.JWTSecret,
		env:              s.Env,
		allowPrivateURLs: s.AllowPrivateURLs,
		httpClient:       s.OAuthHTTPClient,
		safeClient:       s.safeClient,
		now:              s.clock,
	}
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
		case "mcp_servers_catalog_idx", "mcp_servers_workspace_name_idx", "agent_private_mcp_servers_agent_name_idx":
			return ErrMCPNameConflict
		}
	}
	return fmt.Errorf("write MCP configuration: %w", err)
}

func workspaceMCPView(row db.McpServer, config protocol.MCPServerConfig, count int64) WorkspaceMCPServer {
	status := row.OauthStatus
	if status == "" {
		status = "none"
	}
	return WorkspaceMCPServer{
		MCPMetadata:        mcpMetadata(config),
		ID:                 row.ID,
		AssignedAgentCount: count, AllowedAccounts: row.AllowedAccounts, CatalogID: row.CatalogID,
		OAuthEnabled:   row.OauthEnabled,
		OAuthClientID:  row.OauthClientID,
		OAuthAuthURL:   row.OauthAuthUrl,
		OAuthTokenURL:  row.OauthTokenUrl,
		OAuthScopes:    row.OauthScopes,
		OAuthStatus:    status,
		OAuthExpiresAt: pgconv.PtrTimestamptz(row.OauthExpiresAt),
		OAuthLastError: row.OauthLastError,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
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
	return s.create(ctx, wsID, actorID, in, "")
}
func (s *MCPService) create(ctx context.Context, wsID, actorID uuid.UUID, in MCPInput, catalog string) (WorkspaceMCPServer, error) {
	var config protocol.MCPServerConfig
	if err := applyMCPInput(&config, in); err != nil {
		return WorkspaceMCPServer{}, err
	}
	var row db.McpServer
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return err
		}
		version, key, err := s.activeMCPKey(ctx, q, wsID)
		if err != nil {
			return err
		}
		oauthFields, err := applyMCPOAuthInput(config.Transport, mcpOAuthFields{Status: "none"}, in, s.oauthOpts(), key)
		if err != nil {
			return err
		}
		allowed := "team"
		if in.AllowedAccounts != nil {
			allowed = *in.AllowedAccounts
		}
		if err := validateAppAccounts(allowed, oauthFields.Enabled); err != nil {
			return err
		}
		args, env, headers, err := encodeMCPFields(config, key)
		if err != nil {
			return err
		}
		row, err = q.CreateMCPServer(ctx, db.CreateMCPServerParams{AllowedAccounts: allowed, CatalogID: catalog,
			SecretKeyVersion: version, WorkspaceID: wsID, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers,
			OauthEnabled: oauthFields.Enabled, OauthClientID: oauthFields.ClientID,
			OauthClientSecretEnc: oauthFields.ClientSecretEnc, OauthAuthUrl: oauthFields.AuthURL,
			OauthTokenUrl: oauthFields.TokenURL, OauthScopes: oauthFields.Scopes,
			OauthStatus: oauthFields.Status,
			CreatedBy:   actorID, CreatedAt: s.clock(),
		})
		return err
	})
	if err := s.finishWrite(ctx, wsID, row.ID, err); err != nil {
		return WorkspaceMCPServer{}, err
	}
	return workspaceMCPView(row, config, 0), nil
}

func (s *MCPService) activeMCPKey(ctx context.Context, q *db.Queries, ws uuid.UUID) (int32, workspacekey.Key, error) {
	return workspacekey.Active(ctx, q, ws, s.JWTSecret, s.clock())
}

func (s *MCPService) writeWorkspaceServer(ctx context.Context, wsID, id uuid.UUID, write func(*db.Queries, db.McpServer) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return err
		}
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
	var agents []uuid.UUID
	err := s.writeWorkspaceServer(ctx, wsID, id, func(q *db.Queries, row db.McpServer) error {
		config, err := workspaceMCPConfig(row)
		if err != nil {
			return err
		}
		oldKey, err := storedMCPKey(ctx, q, wsID, row.SecretKeyVersion, s.JWTSecret)
		if err != nil {
			return err
		}
		if err := transformMCPConfig(&config, oldKey.Decrypt); err != nil {
			return err
		}
		version, key, err := s.activeMCPKey(ctx, q, wsID)
		if err != nil {
			return err
		}
		if err := applyMCPInput(&config, in); err != nil {
			return err
		}
		curOAuth := mcpOAuthFields{
			Enabled:         row.OauthEnabled,
			ClientID:        row.OauthClientID,
			ClientSecretEnc: row.OauthClientSecretEnc,
			AuthURL:         row.OauthAuthUrl,
			TokenURL:        row.OauthTokenUrl,
			Scopes:          row.OauthScopes,
			Status:          row.OauthStatus,
			AccessTokenEnc:  row.OauthAccessTokenEnc,
			RefreshTokenEnc: row.OauthRefreshTokenEnc,
			ExpiresAt:       row.OauthExpiresAt,
			LastError:       row.OauthLastError,
		}
		nextOAuth, err := applyMCPOAuthInput(config.Transport, curOAuth, in, s.oauthOpts(), key)
		if err != nil {
			return err
		}
		allowed := row.AllowedAccounts
		if in.AllowedAccounts != nil {
			allowed = *in.AllowedAccounts
		} else if !nextOAuth.Enabled {
			allowed = "team"
		}
		if err := validateAppAccounts(allowed, nextOAuth.Enabled); err != nil {
			return err
		}
		if row.Url != config.URL || row.Transport != config.Transport || row.OauthEnabled != nextOAuth.Enabled || row.OauthClientID != nextOAuth.ClientID || row.OauthTokenUrl != nextOAuth.TokenURL || row.OauthAuthUrl != nextOAuth.AuthURL || row.OauthScopes != nextOAuth.Scopes {
			if err := q.DeleteMCPOAuthStatesByServer(ctx, db.DeleteMCPOAuthStatesByServerParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
				return err
			}
			if err := q.DeleteAppConnections(ctx, db.DeleteAppConnectionsParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
				return err
			}
			nextOAuth.Status = "none"
			nextOAuth.AccessTokenEnc = ""
			nextOAuth.RefreshTokenEnc = ""
			nextOAuth.ExpiresAt.Valid = false
			nextOAuth.LastError = ""
		}
		args, env, headers, err := encodeMCPFields(config, key)
		if err != nil {
			return err
		}
		row, err = q.UpdateMCPServer(ctx, db.UpdateMCPServerParams{AllowedAccounts: allowed,
			SecretKeyVersion: version, WorkspaceID: wsID, ID: id, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers,
			OauthEnabled: nextOAuth.Enabled, OauthClientID: nextOAuth.ClientID,
			OauthClientSecretEnc: nextOAuth.ClientSecretEnc, OauthAuthUrl: nextOAuth.AuthURL,
			OauthTokenUrl: nextOAuth.TokenURL, OauthScopes: nextOAuth.Scopes,
			OauthStatus: nextOAuth.Status, OauthAccessTokenEnc: nextOAuth.AccessTokenEnc,
			OauthRefreshTokenEnc: nextOAuth.RefreshTokenEnc, OauthExpiresAt: nextOAuth.ExpiresAt,
			OauthLastError: nextOAuth.LastError,
			UpdatedAt:      s.clock(),
		})
		if err != nil {
			return err
		}
		count, err := q.CountMCPAssignments(ctx, db.CountMCPAssignmentsParams{WorkspaceID: wsID, McpServerID: id})
		if err != nil {
			return err
		}
		view = workspaceMCPView(row, config, count)
		agents, err = grantedAgents(ctx, q, wsID, id, "")
		return err
	})
	if err == nil {
		s.reportAccessChange(wsID, agents)
	}
	return view, err
}

func (s *MCPService) Delete(ctx context.Context, wsID, id uuid.UUID) error {
	var agents []uuid.UUID
	err := s.writeWorkspaceServer(ctx, wsID, id, func(q *db.Queries, _ db.McpServer) error {
		var err error
		if agents, err = grantedAgents(ctx, q, wsID, id, ""); err != nil {
			return err
		}
		if err := q.DeleteMCPOAuthStatesByServer(ctx, db.DeleteMCPOAuthStatesByServerParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
			return err
		}
		if err := q.DeleteAppConnections(ctx, db.DeleteAppConnectionsParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
			return err
		}
		if err := q.DeleteMCPAssignments(ctx, db.DeleteMCPAssignmentsParams{WorkspaceID: wsID, McpServerID: id}); err != nil {
			return err
		}
		return q.DeleteMCPServer(ctx, db.DeleteMCPServerParams{WorkspaceID: wsID, ID: id})
	})
	if err == nil {
		s.reportAccessChange(wsID, agents)
	}
	return err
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
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return err
		}
		agent, err := q.LockAgentForMCP(ctx, db.LockAgentForMCPParams{WorkspaceID: wsID, ID: agentID})
		if err != nil {
			return mcpAgentError(err)
		}
		if viewer, ok := ViewerFromContext(ctx); ok {
			if err := requireAgentAccess(ctx, q, agent, viewer.UserID, ErrAgentNotFound); err != nil {
				return err
			}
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
			MCPMetadata: mcpMetadata(config), MCPServerID: row.McpServer.ID, Enabled: row.Enabled, AccountScope: row.AccountScope, UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

func (s *MCPService) Assign(ctx context.Context, wsID, agentID, id uuid.UUID, enabled bool) (AgentMCPAssignment, error) {
	return s.assignScope(ctx, wsID, agentID, id, enabled, nil)
}
func (s *MCPService) AssignScope(ctx context.Context, wsID, agentID, id uuid.UUID, enabled bool, scope string) (AgentMCPAssignment, error) {
	return s.assignScope(ctx, wsID, agentID, id, enabled, &scope)
}
func (s *MCPService) assignScope(ctx context.Context, wsID, agentID, id uuid.UUID, enabled bool, requested *string) (AgentMCPAssignment, error) {
	var view AgentMCPAssignment
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		row, err := q.LockMCPServerForAssignment(ctx, db.LockMCPServerForAssignmentParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return err
		}
		scope := "team"
		if requested != nil {
			scope = *requested
		} else {
			prior, err := q.GetAgentAppScope(ctx, db.GetAgentAppScopeParams{WorkspaceID: wsID, AgentID: agentID, McpServerID: id})
			if err == nil {
				scope = prior
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if run, ok := RunPrincipalFrom(ctx); ok {
			if !run.IsChiefOfStaff || !CanAdministerWorkspace(run.ActiveOriginUserRole()) || row.Transport == "stdio" {
				return ErrMCPOAuthForbidden
			}
			if err := fenceRunTokenWrite(ctx, q, wsID, s.clock); err != nil {
				return err
			}
		}
		if !allowsAppScope(row.AllowedAccounts, scope) {
			return ErrValidation{Field: "account_scope", Message: "account scope is not allowed for this app"}
		}
		config, err := workspaceMCPConfig(row)
		if err != nil {
			return err
		}
		assignment, err := q.UpsertAgentMCPAssignment(ctx, db.UpsertAgentMCPAssignmentParams{AccountScope: scope,
			WorkspaceID: wsID, AgentID: agentID, McpServerID: id, Enabled: enabled, CreatedAt: s.clock(),
		})
		if err != nil {
			return err
		}
		view = AgentMCPAssignment{
			MCPMetadata: mcpMetadata(config), MCPServerID: id, Enabled: assignment.Enabled, AccountScope: assignment.AccountScope, UpdatedAt: assignment.UpdatedAt,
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
	if in.AllowedAccounts != nil {
		return PrivateMCPServer{}, ErrValidation{Field: "allowed_accounts", Message: "account policy is only supported for workspace apps"}
	}
	if in.OAuthEnabled != nil && *in.OAuthEnabled {
		return PrivateMCPServer{}, ErrValidation{Field: "oauth_enabled", Message: "OAuth is only supported for workspace MCP servers"}
	}
	var config protocol.MCPServerConfig
	if err := applyMCPInput(&config, in.MCPInput); err != nil {
		return PrivateMCPServer{}, err
	}
	var row db.AgentPrivateMcpServer
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		version, key, err := s.activeMCPKey(ctx, q, wsID)
		if err != nil {
			return err
		}
		args, env, headers, err := encodeMCPFields(config, key)
		if err != nil {
			return err
		}
		row, err = q.CreatePrivateMCPServer(ctx, db.CreatePrivateMCPServerParams{SecretKeyVersion: version,
			WorkspaceID: wsID, AgentID: agentID, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers,
			Enabled: in.Enabled == nil || *in.Enabled, CreatedAt: s.clock(),
		})
		return err
	})
	if err := s.finishWrite(ctx, wsID, row.ID, err); err != nil {
		return PrivateMCPServer{}, err
	}
	return privateMCPView(row, config), nil
}

func (s *MCPService) UpdatePrivate(ctx context.Context, wsID, agentID, id uuid.UUID, in PrivateMCPInput) (PrivateMCPServer, error) {
	if in.AllowedAccounts != nil {
		return PrivateMCPServer{}, ErrValidation{Field: "allowed_accounts", Message: "account policy is only supported for workspace apps"}
	}
	if in.OAuthEnabled != nil && *in.OAuthEnabled {
		return PrivateMCPServer{}, ErrValidation{Field: "oauth_enabled", Message: "OAuth is only supported for workspace MCP servers"}
	}
	var view PrivateMCPServer
	err := s.writeAgentConfig(ctx, wsID, agentID, func(q *db.Queries) error {
		row, err := q.LockPrivateMCPServerForWrite(ctx, db.LockPrivateMCPServerForWriteParams{WorkspaceID: wsID, AgentID: agentID, ID: id})
		if err != nil {
			return err
		}
		config, err := privateMCPConfigForRun(ctx, q, row, s.JWTSecret)
		if err != nil {
			return err
		}
		if err := applyMCPInput(&config, in.MCPInput); err != nil {
			return err
		}
		if in.Enabled != nil {
			row.Enabled = *in.Enabled
		}
		version, key, err := s.activeMCPKey(ctx, q, wsID)
		if err != nil {
			return err
		}
		args, env, headers, err := encodeMCPFields(config, key)
		if err != nil {
			return err
		}
		row, err = q.UpdatePrivateMCPServer(ctx, db.UpdatePrivateMCPServerParams{SecretKeyVersion: version,
			WorkspaceID: wsID, AgentID: agentID, ID: id, Name: config.Name, NormalizedName: normalizedMCPName(config.Name),
			Transport: config.Transport, Description: config.Description, Command: config.Command,
			Args: args, Env: env, Cwd: config.Cwd, Url: config.URL, Headers: headers, Enabled: row.Enabled, UpdatedAt: s.clock(),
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

// LoadAgentMCPLayersForRun resolves workspace and private MCP layers for a run,
// decrypting OAuth access tokens (refreshing under row lock when expired) and
// injecting Authorization Bearer headers.
func (s *MCPService) LoadAgentMCPLayersForRun(ctx context.Context, wsID, agentID uuid.UUID) (workspace []protocol.MCPServerConfig, private []protocol.MCPServerConfig, err error) {
	shared, err := s.q.ListEnabledWorkspaceMCPServers(ctx, db.ListEnabledWorkspaceMCPServersParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, nil, fmt.Errorf("load enabled workspace MCP servers: %w", err)
	}
	privateRows, err := s.q.ListEnabledPrivateMCPServers(ctx, db.ListEnabledPrivateMCPServersParams{WorkspaceID: wsID, AgentID: agentID})
	if err != nil {
		return nil, nil, fmt.Errorf("load enabled private MCP servers: %w", err)
	}
	opts := s.oauthOpts()
	workspace = make([]protocol.MCPServerConfig, 0, len(shared))
	for _, row := range shared {
		if row.AccountScope != "team" || !allowsAppScope(row.McpServer.AllowedAccounts, "team") {
			continue
		}
		config, err := workspaceMCPConfigForRun(ctx, s.pool, s.q, row.McpServer, opts)
		if err != nil {
			return nil, nil, err
		}
		workspace = append(workspace, config)
	}
	private = make([]protocol.MCPServerConfig, 0, len(privateRows))
	for _, row := range privateRows {
		config, err := privateMCPConfigForRun(ctx, s.q, row, s.JWTSecret)
		if err != nil {
			return nil, nil, err
		}
		private = append(private, config)
	}
	return workspace, private, nil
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

	opts := defaultMCPOAuthRuntimeOpts()
	workspace = make([]protocol.MCPServerConfig, 0, len(shared))
	for _, row := range shared {
		if row.AccountScope != "team" || !allowsAppScope(row.McpServer.AllowedAccounts, "team") {
			continue
		}
		config, err := workspaceMCPConfigForRun(ctx, nil, q, row.McpServer, opts)
		if err != nil {
			return nil, nil, err
		}
		workspace = append(workspace, config)
	}
	private = make([]protocol.MCPServerConfig, 0, len(privateRows))
	for _, row := range privateRows {
		config, err := privateMCPConfigForRun(ctx, q, row, opts.jwtSecret)
		if err != nil {
			return nil, nil, err
		}
		private = append(private, config)
	}
	return workspace, private, nil
}
