package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
)

var (
	ErrAgentNotFound        = errors.New("agent not found")
	ErrAgentNameConflict    = errors.New("an active agent already uses this name")
	ErrAgentAlreadyArchived = errors.New("agent is already archived")
	ErrAgentNotArchived     = errors.New("agent is not archived")
	agentEnvKey             = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
)

const (
	ChiefOfStaffDefaultName        = "接力官"
	ChiefOfStaffDefaultDescription = "工作区总控：负责理解目标、导入项目、组建多角色智能体团队与协作小队，并协调任务派发与验收。"
	maxFallbackRoutes              = 3
	maxConversationStarters        = 6
)

type ConversationStarter struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

func decodeConversationStarters(raw []byte) []ConversationStarter {
	if len(raw) == 0 {
		return []ConversationStarter{}
	}
	var starters []ConversationStarter
	if err := json.Unmarshal(raw, &starters); err != nil || starters == nil {
		return []ConversationStarter{}
	}
	return starters
}

func validateConversationStarters(starters []ConversationStarter) ([]ConversationStarter, error) {
	if len(starters) > maxConversationStarters {
		return nil, ErrValidation{Field: "conversation_starters", Message: "at most 6 conversation starters are allowed"}
	}
	normalized := make([]ConversationStarter, 0, len(starters))
	for _, s := range starters {
		label := strings.TrimSpace(s.Label)
		if label == "" || utf8.RuneCountInString(label) > 80 || strings.ContainsRune(label, 0) || strings.ContainsFunc(label, unicode.IsControl) {
			return nil, ErrValidation{Field: "conversation_starters", Message: "each starter label must be 1 to 80 characters without control characters"}
		}
		prompt := strings.TrimSpace(s.Prompt)
		if prompt == "" || utf8.RuneCountInString(prompt) > 2000 || strings.ContainsRune(prompt, 0) {
			return nil, ErrValidation{Field: "conversation_starters", Message: "each starter prompt must be 1 to 2000 characters without null characters"}
		}
		normalized = append(normalized, ConversationStarter{Label: label, Prompt: prompt})
	}
	return normalized, nil
}

type FallbackRoute struct {
	RuntimeID     uuid.UUID `json:"runtime_id"`
	Model         string    `json:"model"`
	ThinkingLevel string    `json:"thinking_level"`
	OnErrors      []string  `json:"on_errors"`
}

func isValidFallbackErrorCode(code string) bool {
	switch code {
	case "quota_exceeded", "auth_failed", "transient", "runtime_offline", "heartbeat_expired", "model_unavailable", "thinking_level_unsupported":
		return true
	default:
		return false
	}
}

func decodeFallbackRoutes(raw []byte) []FallbackRoute {
	if len(raw) == 0 {
		return []FallbackRoute{}
	}
	var routes []FallbackRoute
	if err := json.Unmarshal(raw, &routes); err != nil || routes == nil {
		return []FallbackRoute{}
	}
	for i := range routes {
		if routes[i].OnErrors == nil {
			routes[i].OnErrors = []string{}
		}
	}
	return routes
}

func validateFallbackRoutes(routes []FallbackRoute) ([]FallbackRoute, error) {
	if len(routes) > maxFallbackRoutes {
		return nil, ErrValidation{Field: "fallback_routes", Message: "at most 3 fallback routes are allowed"}
	}
	type routeKey struct {
		runtimeID uuid.UUID
		model     string
	}
	seen := make(map[routeKey]struct{}, len(routes))
	normalized := make([]FallbackRoute, 0, len(routes))
	for _, r := range routes {
		if r.RuntimeID == uuid.Nil {
			return nil, ErrValidation{Field: "fallback_routes", Message: "each fallback route must specify a runtime_id"}
		}
		model := strings.TrimSpace(r.Model)
		if utf8.RuneCountInString(model) > 128 || strings.ContainsRune(model, 0) || strings.ContainsFunc(model, unicode.IsControl) {
			return nil, ErrValidation{Field: "fallback_routes", Message: "fallback route model must be at most 128 characters without control characters"}
		}
		thinking := strings.TrimSpace(r.ThinkingLevel)
		switch thinking {
		case "", "off", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, InvalidNamedEnumError("fallback_routes", "fallback_routes.thinking_level", thinking, AllowedThinkingLevels...)
		}
		if len(r.OnErrors) == 0 {
			return nil, ErrValidation{Field: "fallback_routes", Message: "each fallback route must specify at least one on_errors code"}
		}
		dedupErrors := make([]string, 0, len(r.OnErrors))
		errSeen := make(map[string]struct{}, len(r.OnErrors))
		for _, code := range r.OnErrors {
			c := strings.TrimSpace(code)
			if !isValidFallbackErrorCode(c) {
				return nil, InvalidNamedEnumError("fallback_routes", "fallback_routes.on_errors", c, AllowedFallbackErrorCodes...)
			}
			if _, ok := errSeen[c]; !ok {
				errSeen[c] = struct{}{}
				dedupErrors = append(dedupErrors, c)
			}
		}
		key := routeKey{runtimeID: r.RuntimeID, model: model}
		if _, dup := seen[key]; dup {
			return nil, ErrValidation{Field: "fallback_routes", Message: "duplicate fallback route for the same runtime and model"}
		}
		seen[key] = struct{}{}
		normalized = append(normalized, FallbackRoute{
			RuntimeID:     r.RuntimeID,
			Model:         model,
			ThinkingLevel: thinking,
			OnErrors:      dedupErrors,
		})
	}
	return normalized, nil
}

func effectiveFallbackModel(hopModel, primaryModel string) string {
	m := strings.TrimSpace(hopModel)
	if m == "" {
		return strings.TrimSpace(primaryModel)
	}
	return m
}

func validateFallbackRoutesAgainstPrimary(primaryRuntime pgtype.UUID, primaryModel string, routes []FallbackRoute) error {
	model := strings.TrimSpace(primaryModel)
	type routeKey struct {
		runtimeID uuid.UUID
		model     string
	}
	seen := make(map[routeKey]struct{}, len(routes))
	for _, r := range routes {
		effModel := effectiveFallbackModel(r.Model, model)
		if primaryRuntime.Valid && r.RuntimeID == uuid.UUID(primaryRuntime.Bytes) && effModel == model {
			return ErrValidation{Field: "fallback_routes", Message: "fallback route cannot match the primary runtime and model"}
		}
		key := routeKey{runtimeID: r.RuntimeID, model: effModel}
		if _, dup := seen[key]; dup {
			return ErrValidation{Field: "fallback_routes", Message: "duplicate fallback route for the same runtime and model"}
		}
		seen[key] = struct{}{}
	}
	return nil
}

type AgentResponse struct {
	SharedUserIDs         *[]uuid.UUID          `json:"shared_user_ids,omitempty"`
	BuiltinInstructions   string                `json:"builtin_instructions,omitempty"`
	ID                    uuid.UUID             `json:"id"`
	WorkspaceID           uuid.UUID             `json:"workspace_id"`
	RuntimeID           *uuid.UUID      `json:"runtime_id"`
	RuntimeStatus       string          `json:"runtime_status,omitempty"`
	Name                string          `json:"name"`
	Description         string          `json:"description"`
	Avatar              string          `json:"avatar"`
	Instructions        string          `json:"instructions"`
	Model               string          `json:"model"`
	ThinkingLevel       string          `json:"thinking_level"`
	EnvVarKeys          []string        `json:"env_var_keys"`
	CustomArgs          []string        `json:"custom_args"`
	MaxConcurrency      int32           `json:"max_concurrency"`
	MaxRunTokens        *int64          `json:"max_run_tokens"`
	MaxRunCostUSD       *float64        `json:"max_run_cost_usd"`
	DoomLoopProtection  bool            `json:"doom_loop_protection"`
	IsChiefOfStaff      bool            `json:"is_chief_of_staff"`
	Visibility           string                `json:"visibility"`
	ToolDetailsVisibility string               `json:"tool_details_visibility"`
	FallbackRoutes       []FallbackRoute       `json:"fallback_routes"`
	ConversationStarters []ConversationStarter `json:"conversation_starters"`
	ArchivedAt           *time.Time            `json:"archived_at"`
	CreatedBy           uuid.UUID       `json:"created_by"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type AgentInput struct {
	RequireOwnedMembersAgent bool                `json:"-"`
	SharedUserIDs         *[]uuid.UUID           `json:"shared_user_ids"`
	Name                  *string                `json:"name"`
	Description           *string                `json:"description"`
	Avatar                *string                `json:"avatar"`
	Instructions       *string            `json:"instructions"`
	Model              *string            `json:"model"`
	ThinkingLevel      *string            `json:"thinking_level"`
	MaxConcurrency     *int32             `json:"max_concurrency"`
	MaxRunTokens       *int64             `json:"max_run_tokens"`
	ClearMaxRunTokens  bool               `json:"-"`
	MaxRunCostUSD      *float64           `json:"max_run_cost_usd"`
	ClearMaxRunCostUSD bool               `json:"-"`
	DoomLoopProtection *bool              `json:"doom_loop_protection"`
	AutoBindDefaults   *bool              `json:"auto_bind_defaults"`
	CustomArgs         []string           `json:"custom_args"`
	EnvVars            map[string]*string `json:"env_vars"`
	FallbackRoutes       *[]FallbackRoute       `json:"fallback_routes"`
	ConversationStarters *[]ConversationStarter `json:"conversation_starters"`
	Visibility           *string                `json:"visibility"`
	ToolDetailsVisibility *string               `json:"tool_details_visibility"`
	// A nil pointer leaves the binding alone. An invalid UUID clears it.
	RuntimeID *pgtype.UUID `json:"-"`
}

type AgentArchivedHook func(ctx context.Context, tx pgx.Tx, agent db.Agent) error

type AgentService struct {
	eventSource
	pool            *pgxpool.Pool
	queries         *db.Queries
	now             func() time.Time
	masterKey       []byte
	OnAgentArchived []AgentArchivedHook
	Runs            *RunService
}

func NewAgentService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *AgentService {
	return &AgentService{pool: pool, queries: queries, now: now, Runs: NewRunService(pool, queries, now)}
}

func (s *AgentService) SetMasterKey(secret []byte) {
	s.masterKey = slices.Clone(secret)
	if s.Runs != nil {
		s.Runs.SetMasterKey(secret)
	}
}

func agentResponse(row db.Agent, online bool) (AgentResponse, error) {
	out := AgentResponse{
		ID: row.ID, WorkspaceID: row.WorkspaceID, RuntimeID: pgconv.PtrUUID(row.RuntimeID), Name: row.Name,
		Description: row.Description, Avatar: row.Avatar, Instructions: row.Instructions, Model: row.Model, ThinkingLevel: row.ThinkingLevel,
		EnvVarKeys: []string{}, CustomArgs: []string{}, MaxConcurrency: row.MaxConcurrency,
		MaxRunTokens: pgconv.PtrInt8(row.MaxRunTokens), MaxRunCostUSD: pgconv.PtrFloat8(row.MaxRunCostUsd),
		DoomLoopProtection: row.DoomLoopProtection, IsChiefOfStaff: row.IsChiefOfStaff, Visibility: row.Visibility,
		ToolDetailsVisibility: row.ToolDetailsVisibility,
		FallbackRoutes:       decodeFallbackRoutes(row.FallbackRoutes),
		ConversationStarters: decodeConversationStarters(row.ConversationStarters),
		CreatedBy:            row.CreatedBy, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
	switch {
	case out.RuntimeID == nil:
		out.RuntimeStatus = "unbound"
	case online:
		out.RuntimeStatus = "online"
	default:
		out.RuntimeStatus = "offline"
	}
	if row.IsChiefOfStaff {
		out.BuiltinInstructions = ChiefBuiltinInstructions(row.Name)
	}
	out.ArchivedAt = pgconv.PtrTimestamptz(row.ArchivedAt)
	var env map[string]string
	if err := json.Unmarshal(row.EnvVars, &env); err != nil {
		return AgentResponse{}, errors.New("decode stored agent environment")
	}
	out.EnvVarKeys = append(out.EnvVarKeys, slices.Sorted(maps.Keys(env))...)
	if err := json.Unmarshal(row.CustomArgs, &out.CustomArgs); err != nil {
		return AgentResponse{}, errors.New("decode stored agent arguments")
	}
	return out, nil
}

func (s *AgentService) List(ctx context.Context, wsID uuid.UUID, includeArchived bool) ([]AgentResponse, error) {
	actor, _ := ActorFromContext(ctx)
	if viewer, ok := ViewerFromContext(ctx); ok && viewer.Role == RoleGuest {
		rows, err := s.queries.ListGuestProjectAgents(ctx, db.ListGuestProjectAgentsParams{
			WorkspaceID: wsID, UserID: viewer.UserID, IncludeArchived: includeArchived,
		})
		if err != nil {
			return nil, fmt.Errorf("list project agent identities: %w", err)
		}
		agents := make([]AgentResponse, 0, len(rows))
		for _, row := range rows {
			agents = append(agents, AgentResponse{
				ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, Avatar: row.Avatar, Visibility: AgentVisibilityWorkspace,
				ArchivedAt: pgconv.PtrTimestamptz(row.ArchivedAt), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
				EnvVarKeys: []string{}, CustomArgs: []string{}, FallbackRoutes: []FallbackRoute{}, ConversationStarters: []ConversationStarter{},
				ToolDetailsVisibility: ToolDetailsEveryone,
			})
		}
		return agents, nil
	}
	rows, err := s.queries.ListAgents(ctx, db.ListAgentsParams{
		WorkspaceID: wsID, IncludeArchived: includeArchived, ViewerID: agentRequester(ctx, actor),
	})
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	agents := make([]AgentResponse, 0, len(rows))
	now := s.now()
	for _, row := range rows {
		view, err := agentResponse(row.Agent, row.LastHeartbeatAt.Valid && IsRuntimeOnline(now, row.LastHeartbeatAt.Time))
		if err != nil {
			return nil, err
		}
		agents = append(agents, view)
	}
	return agents, nil
}

func (s *AgentService) Get(ctx context.Context, wsID, id uuid.UUID) (AgentResponse, error) {
	var view AgentResponse
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return agentWriteError("get agent", err)
		}
		actor, _ := ActorFromContext(ctx)
		if err := requireAgentAccess(ctx, q, row, agentRequester(ctx, actor), ErrAgentNotFound); err != nil {
			return err
		}
		view, err = s.agentDetailResponse(ctx, q, row)
		return err
	})
	return view, err
}

func (s *AgentService) EnsureChiefOfStaff(ctx context.Context, wsID, createdBy uuid.UUID) (AgentResponse, error) {
	return s.ensureChiefOfStaff(ctx, wsID, createdBy, false)
}

func (s *AgentService) EnableChiefOfStaff(ctx context.Context, wsID, actorID uuid.UUID) (AgentResponse, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return AgentResponse{}, RunForbidden("run tokens cannot enable the Chief of Staff; sign in as a workspace admin")
	}
	return s.ensureChiefOfStaff(ctx, wsID, actorID, true)
}

func (s *AgentService) ensureChiefOfStaff(ctx context.Context, wsID, actorID uuid.UUID, restore bool) (AgentResponse, error) {
	// Other agents can claim a name without locking the workspace. Retry the
	// entire transaction on that unique constraint, including after a rename.
	for suffix := 0; ; suffix++ {
		var view AgentResponse
		var changed bool
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.queries.WithTx(tx)
			if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
				return fmt.Errorf("lock workspace for chief of staff: %w", err)
			}
			row, err := q.GetWorkspaceChiefOfStaffAny(ctx, wsID)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				var runtimeID pgtype.UUID
				id, err := q.FirstRuntimeForChiefOfStaff(ctx, wsID)
				if err == nil {
					runtimeID = pgconv.UUID(id)
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("select runtime for chief of staff: %w", err)
				}
				now := s.now()
				row, err = q.CreateChiefOfStaffAgent(ctx, db.CreateChiefOfStaffAgentParams{
					WorkspaceID: wsID, RuntimeID: runtimeID, Name: chiefName(ChiefOfStaffDefaultName, suffix),
					Description: ChiefOfStaffDefaultDescription, CreatedBy: actorID, CreatedAt: now,
				})
				if err != nil {
					return agentWriteError("create chief of staff", err)
				}
				if err := recordAgentPromptRevision(ctx, q, row, nil, agentPromptOf(row),
					revisionWrite{source: RevisionSourceCreate, author: revisionAuthor(ctx, actorID), at: now}); err != nil {
					return err
				}
				changed = true
			case err != nil:
				return fmt.Errorf("get workspace chief of staff: %w", err)
			case restore && row.ArchivedAt.Valid:
				row, err = q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: row.ID})
				if err != nil {
					return agentWriteError("lock chief of staff", err)
				}
				if row.ArchivedAt.Valid {
					row, err = q.RestoreChiefOfStaff(ctx, db.RestoreChiefOfStaffParams{
						WorkspaceID: wsID, ID: row.ID, Name: chiefName(row.Name, suffix), UpdatedAt: s.now(),
					})
					if err != nil {
						return agentWriteError("restore chief of staff", err)
					}
					changed = true
				}
			}
			view, err = s.agentDetailResponse(ctx, q, row)
			return err
		})
		if errors.Is(err, ErrAgentNameConflict) {
			continue
		}
		if err == nil && changed {
			s.publishByContext(ctx, wsID, EventAgentChanged, view.ID)
		}
		return view, err
	}
}

func chiefName(preferred string, suffix int) string {
	switch suffix {
	case 0:
		return preferred
	case 1:
		return ChiefOfStaffDefaultName + "（默认）"
	default:
		return fmt.Sprintf("%s（默认%d）", ChiefOfStaffDefaultName, suffix)
	}
}

func (s *AgentService) Create(ctx context.Context, wsID, actor uuid.UUID, in AgentInput) (AgentResponse, error) {
	if _, run := RunPrincipalFrom(ctx); run && (in.EnvVars != nil || in.CustomArgs != nil) {
		if in.EnvVars != nil {
			return AgentResponse{}, RunForbidden("run tokens cannot set field \"env_vars\" on agents; sign in as a workspace admin to configure agent environment variables")
		}
		return AgentResponse{}, RunForbidden("run tokens cannot set field \"custom_args\" on agents; sign in as a workspace admin to configure custom CLI arguments")
	}
	if in.Name == nil {
		return AgentResponse{}, ErrValidation{Field: "name", Message: "name is required"}
	}
	if err := validateAgentInput(&in); err != nil {
		return AgentResponse{}, err
	}
	return s.write(ctx, wsID, func(_ pgx.Tx, q *db.Queries) (db.Agent, error) {
		if in.Visibility != nil && *in.Visibility == AgentVisibilityPrivate {
			if err := lockActiveMember(ctx, q, wsID, actor); err != nil {
				return db.Agent{}, err
			}
		} else if err := lockAgentShareRecipients(ctx, q, wsID, in.SharedUserIDs); err != nil {
			return db.Agent{}, err
		}
		if len(in.EnvVars) > 0 {
			if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
				return db.Agent{}, fmt.Errorf("lock workspace for agent secrets: %w", err)
			}
		}
		runtimes, err := lockAgentRuntimes(ctx, q, wsID, in.RuntimeID, in.FallbackRoutes)
		if err != nil {
			return db.Agent{}, err
		}
		if err := requireRuntimesUsable(ctx, q, runtimes, nil); err != nil {
			return db.Agent{}, err
		}
		row := db.Agent{Visibility: AgentVisibilityWorkspace, ToolDetailsVisibility: ToolDetailsEveryone, MaxConcurrency: 6, DoomLoopProtection: true, EnvVars: []byte("{}"), CustomArgs: []byte("[]"), FallbackRoutes: []byte("[]"), ConversationStarters: []byte("[]")}
		if err := applyAgentInput(&row, in); err != nil {
			return db.Agent{}, err
		}
		if in.FallbackRoutes != nil {
			if err := validateFallbackRoutesAgainstPrimary(row.RuntimeID, row.Model, *in.FallbackRoutes); err != nil {
				return db.Agent{}, err
			}
		}
		now := s.now()
		row, err = q.CreateAgent(ctx, db.CreateAgentParams{
			WorkspaceID: wsID, RuntimeID: row.RuntimeID, Name: row.Name, Description: row.Description,
			Avatar: row.Avatar, Instructions: row.Instructions, Model: row.Model, ThinkingLevel: row.ThinkingLevel,
			EnvVars: row.EnvVars, CustomArgs: row.CustomArgs, MaxConcurrency: row.MaxConcurrency,
			MaxRunTokens: row.MaxRunTokens, MaxRunCostUsd: row.MaxRunCostUsd,
			DoomLoopProtection: row.DoomLoopProtection, CreatedBy: actor, CreatedAt: now, Visibility: row.Visibility,
			ConversationStarters: row.ConversationStarters, ToolDetailsVisibility: row.ToolDetailsVisibility,
		})
		if err != nil {
			return row, agentWriteError("create agent", err)
		}
		if in.SharedUserIDs != nil {
			if err := replaceAgentShares(ctx, q, row, in.SharedUserIDs); err != nil {
				return db.Agent{}, err
			}
		}
		if err := recordAgentPromptRevision(ctx, q, row, nil, agentPromptOf(row),
			revisionWrite{source: RevisionSourceCreate, author: revisionAuthor(ctx, actor), at: now}); err != nil {
			return db.Agent{}, err
		}
		if err := syncAgentSecretsTx(ctx, q, wsID, row.ID, in.EnvVars, s.masterKey, now); err != nil {
			return db.Agent{}, err
		}
		if in.FallbackRoutes != nil {
			encoded, err := json.Marshal(*in.FallbackRoutes)
			if err != nil {
				return db.Agent{}, fmt.Errorf("encode fallback routes: %w", err)
			}
			row, err = q.UpdateAgentFallbackRoutes(ctx, db.UpdateAgentFallbackRoutesParams{
				WorkspaceID: wsID, ID: row.ID, FallbackRoutes: encoded, UpdatedAt: now,
			})
			if err != nil {
				return db.Agent{}, agentWriteError("save agent fallback routes", err)
			}
		}
		if in.AutoBindDefaults == nil || *in.AutoBindDefaults {
			skillIDs, err := q.ListAutoBindSkillIDs(ctx, wsID)
			if err != nil {
				return db.Agent{}, fmt.Errorf("list auto-bind skills: %w", err)
			}
			for _, skillID := range skillIDs {
				if _, err := q.UpsertAgentSkill(ctx, db.UpsertAgentSkillParams{
					WorkspaceID: wsID,
					AgentID:     row.ID,
					SkillID:     skillID,
					Enabled:     true,
					CreatedAt:   row.CreatedAt,
				}); err != nil {
					return db.Agent{}, fmt.Errorf("bind default skill: %w", err)
				}
			}
			pluginIDs, err := q.ListAutoBindPluginIDs(ctx, wsID)
			if err != nil {
				return db.Agent{}, fmt.Errorf("list auto-bind plugins: %w", err)
			}
			for _, pluginID := range pluginIDs {
				if _, err := q.UpsertAgentPlugin(ctx, db.UpsertAgentPluginParams{
					WorkspaceID: wsID,
					AgentID:     row.ID,
					PluginID:    pluginID,
					Enabled:     true,
					CreatedAt:   row.CreatedAt,
				}); err != nil {
					return db.Agent{}, fmt.Errorf("bind default plugin: %w", err)
				}
			}
		}
		return row, nil
	})
}

func (s *AgentService) Update(ctx context.Context, wsID, id uuid.UUID, in AgentInput) (AgentResponse, error) {
	if _, run := RunPrincipalFrom(ctx); run && (in.EnvVars != nil || in.CustomArgs != nil) {
		if in.EnvVars != nil {
			return AgentResponse{}, RunForbidden("run tokens cannot set field \"env_vars\" on agents; sign in as a workspace admin to configure agent environment variables")
		}
		return AgentResponse{}, RunForbidden("run tokens cannot set field \"custom_args\" on agents; sign in as a workspace admin to configure custom CLI arguments")
	}
	if err := validateAgentInput(&in); err != nil {
		return AgentResponse{}, err
	}
	var wasPublic bool
	var revokedViewers []uuid.UUID
	var removedPinUsers []uuid.UUID
	view, err := s.write(ctx, wsID, func(_ pgx.Tx, q *db.Queries) (db.Agent, error) {
		if in.Visibility != nil && *in.Visibility == AgentVisibilityPrivate {
			actor, _ := ActorFromContext(ctx)
			if err := lockActiveMember(ctx, q, wsID, agentRequester(ctx, actor)); err != nil {
				return db.Agent{}, err
			}
		} else if err := lockAgentShareRecipients(ctx, q, wsID, in.SharedUserIDs); err != nil {
			return db.Agent{}, err
		}
		if len(in.EnvVars) > 0 {
			if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
				return db.Agent{}, fmt.Errorf("lock workspace for agent secrets: %w", err)
			}
		}
		runtimes, err := lockAgentRuntimes(ctx, q, wsID, in.RuntimeID, in.FallbackRoutes)
		if err != nil {
			return db.Agent{}, err
		}
		row, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return db.Agent{}, agentWriteError("lock agent for update", err)
		}
		actor, _ := ActorFromContext(ctx)
		userID := agentRequester(ctx, actor)
		if run, ok := RunPrincipalFrom(ctx); ok {
			if !run.IsChiefOfStaff || !CanAdministerWorkspace(run.TriggerUserRole) {
				return db.Agent{}, RunForbidden("only a workspace admin or the Chief of Staff agent triggered by an admin may modify agents")
			}
		}
		if in.RequireOwnedMembersAgent && (row.Visibility != AgentVisibilityMembers || row.CreatedBy != userID) {
			return db.Agent{}, ErrRunForbidden
		}
		if row.Visibility == AgentVisibilityMembers && row.CreatedBy != userID {
			role, err := memberRole(ctx, q, wsID, userID)
			if err != nil {
				return db.Agent{}, err
			}
			if !CanAdministerWorkspace(role) {
				return db.Agent{}, ErrRunForbidden
			}
		}
		if err := requireAgentAccess(ctx, q, row, userID, ErrAgentNotFound); err != nil {
			return db.Agent{}, err
		}
		prompt := agentPromptOf(row)
		if err := requireRuntimesUsable(ctx, q, runtimes, agentRuntimeIDs(row)); err != nil {
			return db.Agent{}, err
		}
		becamePrivate := in.Visibility != nil && *in.Visibility == AgentVisibilityPrivate && row.Visibility != AgentVisibilityPrivate
		visibilityChanged := in.Visibility != nil && *in.Visibility != row.Visibility
		wasPublic = visibilityChanged && row.Visibility == AgentVisibilityWorkspace
		var previousViewers []uuid.UUID
		if row.Visibility == AgentVisibilityMembers && (visibilityChanged || in.SharedUserIDs != nil) {
			previousViewers, err = q.ListAgentViewers(ctx, db.ListAgentViewersParams{WorkspaceID: wsID, AgentID: id})
			if err != nil {
				return db.Agent{}, fmt.Errorf("read previous agent audience: %w", err)
			}
		}
		if becamePrivate || (wasPublic && *in.Visibility == AgentVisibilityMembers) {
			if row.IsChiefOfStaff {
				return db.Agent{}, ErrValidation{Field: "visibility", Message: "the Chief of Staff must be visible to the workspace"}
			}
			if becamePrivate && userID != row.CreatedBy {
				return db.Agent{}, ErrRunForbidden
			}
			bound, err := q.AgentHasSharedBindings(ctx, db.AgentHasSharedBindingsParams{WorkspaceID: wsID, AgentID: id, BlockOtherPrivateActions: becamePrivate && wasPublic})
			if err != nil {
				return db.Agent{}, fmt.Errorf("check shared agent bindings: %w", err)
			}
			if bound {
				return db.Agent{}, ErrValidation{Field: "visibility", Message: "remove shared bindings and finish active runs before restricting agent visibility"}
			}
		}
		if err := applyAgentInput(&row, in); err != nil {
			return db.Agent{}, err
		}
		effectiveRoutes := decodeFallbackRoutes(row.FallbackRoutes)
		if in.FallbackRoutes != nil {
			effectiveRoutes = *in.FallbackRoutes
		}
		if len(effectiveRoutes) > 0 {
			if err := validateFallbackRoutesAgainstPrimary(row.RuntimeID, row.Model, effectiveRoutes); err != nil {
				return db.Agent{}, err
			}
		}
		now := s.now()
		row, err = q.UpdateAgent(ctx, db.UpdateAgentParams{
			WorkspaceID: wsID, ID: id, RuntimeID: row.RuntimeID, Name: row.Name, Description: row.Description,
			Avatar: row.Avatar, Instructions: row.Instructions, Model: row.Model, ThinkingLevel: row.ThinkingLevel,
			EnvVars: row.EnvVars, CustomArgs: row.CustomArgs, MaxConcurrency: row.MaxConcurrency,
			MaxRunTokens: row.MaxRunTokens, MaxRunCostUsd: row.MaxRunCostUsd,
			DoomLoopProtection: row.DoomLoopProtection, UpdatedAt: now, Visibility: row.Visibility,
			ConversationStarters: row.ConversationStarters, ToolDetailsVisibility: row.ToolDetailsVisibility,
		})
		if err != nil {
			return row, agentWriteError("update agent", err)
		}
		if err := recordAgentPromptRevision(ctx, q, row, &prompt, agentPromptOf(row),
			revisionWrite{source: RevisionSourceUpdate, author: revisionAuthor(ctx, row.CreatedBy), at: now}); err != nil {
			return db.Agent{}, err
		}
		if visibilityChanged || in.SharedUserIDs != nil {
			if err := replaceAgentShares(ctx, q, row, in.SharedUserIDs); err != nil {
				return db.Agent{}, err
			}
			if len(previousViewers) > 0 && row.Visibility != AgentVisibilityWorkspace {
				current, err := q.ListAgentViewers(ctx, db.ListAgentViewersParams{WorkspaceID: wsID, AgentID: id})
				if err != nil {
					return db.Agent{}, fmt.Errorf("read updated agent audience: %w", err)
				}
				for _, uid := range previousViewers {
					if _, found := slices.BinarySearchFunc(current, uid, compareUUID); !found {
						revokedViewers = append(revokedViewers, uid)
					}
				}
			}
			removedPinUsers, err = q.DeleteInaccessibleAgentPins(ctx, db.DeleteInaccessibleAgentPinsParams{WorkspaceID: wsID, AgentID: id})
			if err != nil {
				return db.Agent{}, fmt.Errorf("clear inaccessible agent pins: %w", err)
			}
		}
		if err := syncAgentSecretsTx(ctx, q, wsID, id, in.EnvVars, s.masterKey, now); err != nil {
			return db.Agent{}, err
		}
		if in.FallbackRoutes != nil {
			encoded, err := json.Marshal(*in.FallbackRoutes)
			if err != nil {
				return db.Agent{}, fmt.Errorf("encode fallback routes: %w", err)
			}
			row, err = q.UpdateAgentFallbackRoutes(ctx, db.UpdateAgentFallbackRoutesParams{
				WorkspaceID: wsID, ID: id, FallbackRoutes: encoded, UpdatedAt: now,
			})
			if err != nil {
				return row, agentWriteError("update agent fallback routes", err)
			}
		}
		return row, nil
	})
	if err == nil && wasPublic {
		// Existing workspace clients need to discard their formerly public copy.
		s.publishByContext(ctx, wsID, EventAgentChanged, id)
	}
	if err == nil {
		actor, _ := ActorFromContext(ctx)
		for _, uid := range revokedViewers {
			s.publishScoped(wsID, actor, &uid, EventAgentChanged, id)
		}
		for _, uid := range removedPinUsers {
			s.publishScoped(wsID, actor, &uid, EventChatPinnedAgentsChanged, nil)
		}
	}
	return view, err
}

func (s *AgentService) Archive(ctx context.Context, wsID, id uuid.UUID) (AgentResponse, error) {
	return s.setArchived(ctx, wsID, id, true)
}

func (s *AgentService) Restore(ctx context.Context, wsID, id uuid.UUID) (AgentResponse, error) {
	return s.setArchived(ctx, wsID, id, false)
}

type cancelledAgentWakeup struct {
	wakeup   db.Wakeup
	audience *uuid.UUID
}

func (s *AgentService) setArchived(ctx context.Context, wsID, id uuid.UUID, archive bool) (AgentResponse, error) {
	var cancelled []archivedRun
	var cancelledWakeups []cancelledAgentWakeup
	var issueTypes []uuid.UUID
	var removedPinUsers []uuid.UUID
	var failedPeerAsks []db.PeerAsk
	var pausedAutopilotIDs []uuid.UUID
	retryAutopilots := errors.New("retry agent archive for newly created autopilot")
	runAttempt := func() (AgentResponse, error) {
		cancelled = nil
		cancelledWakeups = nil
		issueTypes = nil
		removedPinUsers = nil
		failedPeerAsks = nil
		pausedAutopilotIDs = nil
		return s.write(ctx, wsID, func(tx pgx.Tx, q *db.Queries) (db.Agent, error) {
			actor, _ := ActorFromContext(ctx)
			if requester := agentRequester(ctx, actor); !archive && requester != uuid.Nil {
				if err := lockActiveMember(ctx, q, wsID, requester); err != nil {
					return db.Agent{}, err
				}
			}
			var lockedAutopilots []uuid.UUID
			if archive {
				var err error
				lockedAutopilots, err = q.LockAgentAutopilots(ctx, db.LockAgentAutopilotsParams{
					WorkspaceID: wsID, AgentID: id,
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("lock archived agent's autopilots: %w", err)
				}
			}
			row, err := q.LockAgentForWrite(ctx, db.LockAgentForWriteParams{WorkspaceID: wsID, ID: id})
			if err != nil {
				return db.Agent{}, agentWriteError("lock agent for archive or restore", err)
			}
			if err := requireAgentAccess(ctx, q, row, agentRequester(ctx, actor), ErrAgentNotFound); err != nil {
				return db.Agent{}, err
			}
			if archive && row.ArchivedAt.Valid {
				return db.Agent{}, ErrAgentAlreadyArchived
			}
			if !archive && !row.ArchivedAt.Valid {
				return db.Agent{}, ErrAgentNotArchived
			}
			now := s.now()
			row, err = q.SetAgentArchivedAt(ctx, db.SetAgentArchivedAtParams{
				WorkspaceID: wsID, ID: id, ArchivedAt: pgconv.TimestamptzIf(now, archive), UpdatedAt: now,
			})
			if err != nil {
				return db.Agent{}, agentWriteError("set agent archive state", err)
			}
			if archive {
				if len(lockedAutopilots) > 0 {
					pausedAutopilotIDs, err = q.PauseAutopilotsByIDs(ctx, db.PauseAutopilotsByIDsParams{
						WorkspaceID: wsID,
						Ids:         lockedAutopilots,
						UpdatedAt:   now,
					})
					if err != nil {
						return db.Agent{}, fmt.Errorf("pause archived agent's autopilots: %w", err)
					}
				}
				hasMore, err := q.HasEnabledAgentAutopilot(ctx, db.HasEnabledAgentAutopilotParams{
					WorkspaceID: wsID, AgentID: id,
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("recheck archived agent's autopilots: %w", err)
				}
				if hasMore {
					return db.Agent{}, retryAutopilots
				}
				removedPinUsers, err = q.DeleteChatPinnedAgentsByAgent(ctx, db.DeleteChatPinnedAgentsByAgentParams{
					WorkspaceID: wsID, AgentID: id,
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("clear archived agent's chat pins: %w", err)
				}
				issueTypes, err = q.ClearIssueTypeAssignee(ctx, db.ClearIssueTypeAssigneeParams{
					WorkspaceID: wsID, ActorType: pgconv.Text(ActorAgent), ActorID: pgconv.UUID(id), UpdatedAt: now,
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("clear archived agent's issue type defaults: %w", err)
				}
				cancelled, err = s.Runs.archiveAgentRuns(ctx, tx, row)
				if err != nil {
					return db.Agent{}, err
				}
				wakeups, err := q.CancelPendingWakeupsByAgent(ctx, db.CancelPendingWakeupsByAgentParams{
					WorkspaceID: wsID,
					AgentID:     id,
					UpdatedAt:   now,
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("cancel pending wakeups for archived agent: %w", err)
				}
				for _, w := range wakeups {
					var aud *uuid.UUID
					if w.ChatID.Valid {
						chat, chatErr := q.GetChatInternal(ctx, db.GetChatInternalParams{WorkspaceID: wsID, ID: w.ChatID.Bytes})
						if chatErr == nil {
							aud = chatAudience(chat)
						} else if !errors.Is(chatErr, pgx.ErrNoRows) {
							return db.Agent{}, fmt.Errorf("read wakeup chat audience: %w", chatErr)
						} else {
							continue
						}
					}
					cancelledWakeups = append(cancelledWakeups, cancelledAgentWakeup{wakeup: w, audience: aud})
				}
				for _, hook := range s.OnAgentArchived {
					if err := hook(ctx, tx, row); err != nil {
						return db.Agent{}, fmt.Errorf("run agent archive hook: %w", err)
					}
				}
				failedPeerAsks, err = q.FailPeerAsksForArchivedAgent(ctx, db.FailPeerAsksForArchivedAgentParams{
					WorkspaceID: wsID,
					AgentID:     id,
					Now:         pgconv.Timestamptz(now),
				})
				if err != nil {
					return db.Agent{}, fmt.Errorf("fail peer asks for archived agent: %w", err)
				}
				if err := q.DisconnectAgentMessagingChannels(ctx, db.DisconnectAgentMessagingChannelsParams{
					WorkspaceID: wsID,
					AgentID:     id,
					LastError:   "agent archived",
					UpdatedAt:   now,
				}); err != nil {
					return db.Agent{}, fmt.Errorf("disconnect archived agent's messaging channels: %w", err)
				}
			}
			return row, nil
		})
	}
	view, err := runAttempt()
	for errors.Is(err, retryAutopilots) {
		view, err = runAttempt()
	}
	if err == nil {
		actor, _ := ActorFromContext(ctx)
		for _, id := range issueTypes {
			s.publish(wsID, actor, EventIssueTypeChanged, id)
		}
		for _, autopilotID := range pausedAutopilotIDs {
			s.publish(wsID, actor, EventAutopilotChanged, autopilotID)
		}
		for _, uid := range removedPinUsers {
			s.publishScoped(wsID, actor, &uid, EventChatPinnedAgentsChanged, nil)
		}
		var cancelledIssueIDs []uuid.UUID
		for _, run := range cancelled {
			if run.run.IssueID.Valid {
				cancelledIssueIDs = append(cancelledIssueIDs, run.run.IssueID.Bytes)
			}
			s.Runs.publishCancelled(actor, run.run, run.audience)
			for _, input := range run.inputs {
				s.Runs.publishRunInput(actor, run.run, input, run.audience)
			}
		}
		for _, issueID := range slices.Compact(sortUUIDs(cancelledIssueIDs)) {
			s.Runs.reconcileIssueParent(ctx, wsID, issueID, actor)
		}
		for _, item := range cancelledWakeups {
			s.publishScoped(wsID, actor, item.audience, EventWakeupChanged, WakeupChanged{
				ID:      item.wakeup.ID,
				IssueID: pgconv.PtrUUID(item.wakeup.IssueID),
				ChatID:  pgconv.PtrUUID(item.wakeup.ChatID),
			})
		}
		var wakeIssueIDs []uuid.UUID
		for _, pa := range failedPeerAsks {
			s.publish(wsID, actor, EventPeerAskChanged, PeerAskChanged{ID: pa.ID, IssueID: pa.IssueID})
			if pa.ResumeState == "pending" {
				wakeIssueIDs = append(wakeIssueIDs, pa.IssueID)
			}
		}
		if !archive && s.Runs != nil {
			if parents, pErr := s.queries.ListSynthesisParents(ctx, db.ListSynthesisParentsParams{WorkspaceID: wsID, AgentID: pgconv.UUID(id)}); pErr == nil {
				for _, parent := range parents {
					s.Runs.reconcileParent(ctx, wsID, parent, actor)
				}
			}
		}
		if len(wakeIssueIDs) > 0 && s.Runs != nil {
			sortUUIDs(wakeIssueIDs)
			wakeIssueIDs = slices.Compact(wakeIssueIDs)
			for _, issueID := range wakeIssueIDs {
				_ = s.Runs.WakePeerAskers(ctx, wsID, issueID)
			}
		}
	}
	return view, err
}

func (s *AgentService) write(ctx context.Context, wsID uuid.UUID, change func(pgx.Tx, *db.Queries) (db.Agent, error)) (AgentResponse, error) {
	var view AgentResponse
	var viewers []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := change(tx, q)
		if err != nil {
			return err
		}
		if row.Visibility == AgentVisibilityMembers {
			viewers, err = q.ListAgentViewers(ctx, db.ListAgentViewersParams{WorkspaceID: wsID, AgentID: row.ID})
			if err != nil {
				return fmt.Errorf("read named agent audience: %w", err)
			}
		}
		view, err = s.agentDetailResponse(ctx, q, row)
		return err
	})
	if err != nil {
		return AgentResponse{}, err
	}
	actor, _ := ActorFromContext(ctx)
	switch view.Visibility {
	case AgentVisibilityPrivate:
		s.publishScoped(wsID, actor, &view.CreatedBy, EventAgentChanged, view.ID)
	case AgentVisibilityMembers:
		for _, uid := range viewers {
			s.publishScoped(wsID, actor, &uid, EventAgentChanged, view.ID)
		}
	default:
		s.publish(wsID, actor, EventAgentChanged, view.ID)
	}
	return view, nil
}

// lockAgentRuntimes share-locks the runtimes an agent write references and returns them in id order.
func lockAgentRuntimes(ctx context.Context, q *db.Queries, wsID uuid.UUID, primary *pgtype.UUID, routes *[]FallbackRoute) ([]db.Runtime, error) {
	var ids []uuid.UUID
	seen := make(map[uuid.UUID]struct{})
	var primaryID uuid.UUID
	if primary != nil && primary.Valid {
		primaryID = primary.Bytes
		ids = append(ids, primaryID)
		seen[primaryID] = struct{}{}
	}
	if routes != nil {
		for _, r := range *routes {
			if r.RuntimeID == uuid.Nil {
				continue
			}
			if _, ok := seen[r.RuntimeID]; !ok {
				seen[r.RuntimeID] = struct{}{}
				ids = append(ids, r.RuntimeID)
			}
		}
	}
	locked := make([]db.Runtime, 0, len(ids))
	for _, rtID := range sortUUIDs(ids) {
		row, err := q.LockRuntimeForUse(ctx, db.LockRuntimeForUseParams{WorkspaceID: wsID, ID: rtID})
		if errors.Is(err, pgx.ErrNoRows) {
			if primaryID != uuid.Nil && rtID == primaryID {
				return nil, ErrValidation{Field: "runtime_id", Message: "runtime must belong to this workspace"}
			}
			return nil, ErrValidation{Field: "fallback_routes", Message: "fallback runtime must belong to this workspace"}
		}
		if err != nil {
			return nil, fmt.Errorf("lock agent runtime: %w", err)
		}
		locked = append(locked, row)
	}
	return locked, nil
}

// requireRuntimesUsable rejects binding an agent to a runtime the requester may not use. Runtimes in kept are
// already bound, so the agent's other fields stay editable after its machine stops being shared.
func requireRuntimesUsable(ctx context.Context, q *db.Queries, runtimes []db.Runtime, kept map[uuid.UUID]bool) error {
	viewer, _ := ViewerFromContext(ctx)
	for _, runtime := range runtimes {
		if kept[runtime.ID] {
			continue
		}
		present, err := isIssueMember(ctx, q, runtime.WorkspaceID, runtime.OwnerUserID)
		if err != nil {
			return err
		}
		if !present {
			return ErrRuntimeNotShared
		}
		usable, err := runtimeUsable(ctx, q, runtime, viewer)
		if err != nil {
			return err
		}
		if !usable {
			return ErrRuntimeNotShared
		}
	}
	return nil
}

// agentRuntimeIDs lists the runtimes an agent is bound to, as its primary runtime or in a fallback route.
func agentRuntimeIDs(row db.Agent) map[uuid.UUID]bool {
	ids := make(map[uuid.UUID]bool)
	if row.RuntimeID.Valid {
		ids[uuid.UUID(row.RuntimeID.Bytes)] = true
	}
	for _, route := range decodeFallbackRoutes(row.FallbackRoutes) {
		ids[route.RuntimeID] = true
	}
	return ids
}

func agentWriteError(action string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "agents_workspace_active_name" {
		return ErrAgentNameConflict
	}
	return fmt.Errorf("%s: %w", action, err)
}

func validateAgentInput(in *AgentInput) error {
	if in.Visibility != nil && *in.Visibility != AgentVisibilityWorkspace && *in.Visibility != AgentVisibilityMembers && *in.Visibility != AgentVisibilityPrivate {
		return ErrValidation{Field: "visibility", Message: "visibility must be workspace, members, or private"}
	}
	if in.ToolDetailsVisibility != nil && *in.ToolDetailsVisibility != ToolDetailsEveryone && *in.ToolDetailsVisibility != ToolDetailsRestricted {
		return ErrValidation{Field: "tool_details_visibility", Message: "tool_details_visibility must be everyone or restricted"}
	}
	if in.Name != nil {
		name, err := validateDisplayName(*in.Name)
		if err != nil {
			return err
		}
		in.Name = &name
	}
	if in.Avatar != nil {
		avatar, err := ValidateAvatar(*in.Avatar)
		if err != nil {
			return err
		}
		in.Avatar = &avatar
	}
	for _, field := range []struct {
		name  string
		value *string
		limit int
	}{{"description", in.Description, 500}, {"instructions", in.Instructions, 32000}, {"model", in.Model, 128}} {
		if field.value != nil && (utf8.RuneCountInString(*field.value) > field.limit || strings.ContainsRune(*field.value, 0)) {
			return ErrValidation{Field: field.name, Message: fmt.Sprintf("%s must be at most %d characters and contain no null characters", field.name, field.limit)}
		}
	}
	if in.Model != nil && strings.ContainsFunc(*in.Model, unicode.IsControl) {
		return ErrValidation{Field: "model", Message: "model must not contain control characters"}
	}
	if in.ThinkingLevel != nil {
		switch *in.ThinkingLevel {
		case "", "off", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return InvalidEnumError("thinking_level", *in.ThinkingLevel, AllowedThinkingLevels...)
		}
	}
	if in.MaxConcurrency != nil && (*in.MaxConcurrency < 1 || *in.MaxConcurrency > 50) {
		return ErrValidation{Field: "max_concurrency", Message: "max concurrency must be 1 to 50"}
	}
	if in.MaxRunTokens != nil && *in.MaxRunTokens < 0 {
		return ErrValidation{Field: "max_run_tokens", Message: "max run tokens must be non-negative"}
	}
	if in.MaxRunCostUSD != nil {
		v := *in.MaxRunCostUSD
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return ErrValidation{Field: "max_run_cost_usd", Message: "max run cost must be a finite non-negative number"}
		}
	}
	if len(in.CustomArgs) > 32 {
		return ErrValidation{Field: "custom_args", Message: "at most 32 custom arguments are allowed"}
	}
	for _, arg := range in.CustomArgs {
		if len(arg) < 1 || len(arg) > 256 || strings.ContainsAny(arg, "\x00\r\n") {
			return ErrValidation{Field: "custom_args", Message: "arguments must be 1 to 256 bytes and contain no null characters or line breaks"}
		}
	}
	for key, value := range in.EnvVars {
		if !agentEnvKey.MatchString(key) || strings.HasPrefix(key, "BATON_") || strings.HasPrefix(key, "PI_") ||
			strings.HasPrefix(key, "LD_") || strings.HasPrefix(key, "DYLD_") {
			return ErrValidation{Field: "env_vars", Message: "invalid or reserved environment variable name"}
		}
		if value != nil && (len(*value) > 8192 || strings.ContainsRune(*value, 0)) {
			return ErrValidation{Field: "env_vars", Message: "environment values must be at most 8192 bytes and contain no null characters"}
		}
	}
	if in.FallbackRoutes != nil {
		normalized, err := validateFallbackRoutes(*in.FallbackRoutes)
		if err != nil {
			return err
		}
		in.FallbackRoutes = &normalized
	}
	if in.ConversationStarters != nil {
		normalized, err := validateConversationStarters(*in.ConversationStarters)
		if err != nil {
			return err
		}
		in.ConversationStarters = &normalized
	}
	return nil
}

func applyAgentInput(row *db.Agent, in AgentInput) error {
	if in.Visibility != nil {
		row.Visibility = *in.Visibility
	}
	if in.ToolDetailsVisibility != nil {
		row.ToolDetailsVisibility = *in.ToolDetailsVisibility
	}
	if in.RuntimeID != nil {
		row.RuntimeID = *in.RuntimeID
	}
	for _, field := range []struct{ dst, src *string }{
		{&row.Name, in.Name}, {&row.Description, in.Description}, {&row.Avatar, in.Avatar},
		{&row.Instructions, in.Instructions}, {&row.Model, in.Model}, {&row.ThinkingLevel, in.ThinkingLevel},
	} {
		if field.src != nil {
			*field.dst = *field.src
		}
	}
	if in.MaxConcurrency != nil {
		row.MaxConcurrency = *in.MaxConcurrency
	}
	switch {
	case in.ClearMaxRunTokens || (in.MaxRunTokens != nil && *in.MaxRunTokens == 0):
		row.MaxRunTokens = pgtype.Int8{}
	case in.MaxRunTokens != nil:
		row.MaxRunTokens = pgconv.Int8(*in.MaxRunTokens)
	}
	switch {
	case in.ClearMaxRunCostUSD || (in.MaxRunCostUSD != nil && *in.MaxRunCostUSD == 0):
		row.MaxRunCostUsd = pgtype.Float8{}
	case in.MaxRunCostUSD != nil:
		row.MaxRunCostUsd = pgconv.Float8(*in.MaxRunCostUSD)
	}
	if in.DoomLoopProtection != nil {
		row.DoomLoopProtection = *in.DoomLoopProtection
	}
	if in.CustomArgs != nil {
		row.CustomArgs, _ = json.Marshal(in.CustomArgs)
	}
	if in.ConversationStarters != nil {
		row.ConversationStarters, _ = json.Marshal(*in.ConversationStarters)
	}
	if len(in.EnvVars) > 0 {
		env := make(map[string]string)
		if err := json.Unmarshal(row.EnvVars, &env); err != nil || env == nil {
			return errors.New("decode stored agent environment")
		}
		for key, value := range in.EnvVars {
			if value == nil {
				delete(env, key)
			} else {
				env[key] = SecretPlaceholderV1
			}
		}
		if len(env) > 64 {
			return ErrValidation{Field: "env_vars", Message: "at most 64 environment variables are allowed"}
		}
		row.EnvVars, _ = json.Marshal(env)
	}
	return nil
}
