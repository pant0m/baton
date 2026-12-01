package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

const RuntimeProfileKeyPrefix = "prof_"

var (
	ErrRuntimeProfileNotFound     = errors.New("runtime profile not found")
	ErrRuntimeProfileSlugConflict = errors.New("a runtime profile with this slug already exists")
	ErrForbidden                  = errors.New("only workspace owners and admins may manage runtime profiles")

	runtimeProfileSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,25}$`)
	runtimeProfileSlugClean   = regexp.MustCompile(`[^a-z0-9_-]+`)
)

type RuntimeProfile struct {
	ID             uuid.UUID `json:"id"`
	WorkspaceID    uuid.UUID `json:"workspace_id"`
	CreatedBy      uuid.UUID `json:"created_by"`
	MachineID      string    `json:"machine_id"`
	Name           string    `json:"name"`
	Slug           string    `json:"slug"`
	RuntimeKey     string    `json:"runtime_key"`
	ProtocolFamily string    `json:"protocol_family"`
	CommandPath    string    `json:"command_path"`
	FixedArgs      []string  `json:"fixed_args"`
	EnvKeys        []string  `json:"env_keys"`
	Description    string    `json:"description"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type CreateRuntimeProfileInput struct {
	MachineID      string             `json:"machine_id"`
	Name           string             `json:"name"`
	Slug           string             `json:"slug"`
	ProtocolFamily string             `json:"protocol_family"`
	CommandPath    string             `json:"command_path"`
	FixedArgs      []string           `json:"fixed_args"`
	EnvOverrides   map[string]*string `json:"env_overrides"`
	Description    string             `json:"description"`
	Enabled        *bool              `json:"enabled"`
}

type UpdateRuntimeProfileInput struct {
	MachineID      *string            `json:"machine_id"`
	Name           *string            `json:"name"`
	Slug           *string            `json:"slug"`
	ProtocolFamily *string            `json:"protocol_family"`
	CommandPath    *string            `json:"command_path"`
	FixedArgs      *[]string          `json:"fixed_args"`
	EnvOverrides   map[string]*string `json:"env_overrides"`
	Description    *string            `json:"description"`
	Enabled        *bool              `json:"enabled"`
}

type RuntimeProfileService struct {
	eventSource
	pool    *pgxpool.Pool
	queries *db.Queries
	now     func() time.Time
	Runs    *RunService
}

func NewRuntimeProfileService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *RuntimeProfileService {
	if now == nil {
		now = time.Now
	}
	return &RuntimeProfileService{pool: pool, queries: queries, now: now}
}

func RuntimeProfileKey(slug string) string {
	return RuntimeProfileKeyPrefix + slug
}

func runtimeProfileResponse(row db.RuntimeProfile) (RuntimeProfile, error) {
	args := []string{}
	if len(row.FixedArgs) > 0 {
		if err := json.Unmarshal(row.FixedArgs, &args); err != nil {
			return RuntimeProfile{}, errors.New("decode stored runtime profile fixed_args")
		}
		if args == nil {
			args = []string{}
		}
	}
	env := map[string]string{}
	if len(row.EnvOverrides) > 0 {
		if err := json.Unmarshal(row.EnvOverrides, &env); err != nil {
			return RuntimeProfile{}, errors.New("decode stored runtime profile env_overrides")
		}
	}
	envKeys := make([]string, 0, len(env))
	envKeys = append(envKeys, slices.Sorted(maps.Keys(env))...)
	return RuntimeProfile{
		ID:             row.ID,
		WorkspaceID:    row.WorkspaceID,
		CreatedBy:      row.CreatedBy,
		MachineID:      row.MachineID,
		Name:           row.Name,
		Slug:           row.Slug,
		RuntimeKey:     RuntimeProfileKey(row.Slug),
		ProtocolFamily: row.ProtocolFamily,
		CommandPath:    row.CommandPath,
		FixedArgs:      args,
		EnvKeys:        envKeys,
		Description:    row.Description,
		Enabled:        row.Enabled,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}, nil
}

func daemonRuntimeProfileResponse(row db.RuntimeProfile) (protocol.DaemonRuntimeProfile, error) {
	args := []string{}
	if len(row.FixedArgs) > 0 {
		if err := json.Unmarshal(row.FixedArgs, &args); err != nil {
			return protocol.DaemonRuntimeProfile{}, errors.New("decode stored runtime profile fixed_args")
		}
		if args == nil {
			args = []string{}
		}
	}
	env := map[string]string{}
	if len(row.EnvOverrides) > 0 {
		if err := json.Unmarshal(row.EnvOverrides, &env); err != nil {
			return protocol.DaemonRuntimeProfile{}, errors.New("decode stored runtime profile env_overrides")
		}
		if env == nil {
			env = map[string]string{}
		}
	}
	return protocol.DaemonRuntimeProfile{
		ID:             row.ID,
		Name:           row.Name,
		Slug:           row.Slug,
		RuntimeKey:     RuntimeProfileKey(row.Slug),
		ProtocolFamily: row.ProtocolFamily,
		CommandPath:    row.CommandPath,
		FixedArgs:      args,
		EnvOverrides:   env,
	}, nil
}

func (s *RuntimeProfileService) List(ctx context.Context, wsID uuid.UUID) ([]RuntimeProfile, error) {
	rows, err := s.queries.ListRuntimeProfiles(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list runtime profiles: %w", err)
	}
	out := make([]RuntimeProfile, 0, len(rows))
	for _, row := range rows {
		view, err := runtimeProfileResponse(row)
		if err != nil {
			return nil, err
		}
		out = append(out, view)
	}
	return out, nil
}

func (s *RuntimeProfileService) Get(ctx context.Context, wsID, id uuid.UUID) (RuntimeProfile, error) {
	row, err := s.queries.GetRuntimeProfile(ctx, db.GetRuntimeProfileParams{WorkspaceID: wsID, ID: id})
	if err != nil {
		return RuntimeProfile{}, runtimeProfileWriteError("get runtime profile", err)
	}
	return runtimeProfileResponse(row)
}

func (s *RuntimeProfileService) Create(ctx context.Context, wsID, actorID uuid.UUID, in CreateRuntimeProfileInput) (RuntimeProfile, error) {
	if _, isRun := RunPrincipalFrom(ctx); isRun {
		return RuntimeProfile{}, ErrForbidden
	}
	machineID, err := validateProfileMachineID(in.MachineID)
	if err != nil {
		return RuntimeProfile{}, err
	}
	name, err := validateDisplayName(in.Name)
	if err != nil {
		return RuntimeProfile{}, err
	}
	slug, err := normalizeProfileSlug(in.Slug, name)
	if err != nil {
		return RuntimeProfile{}, err
	}
	family := strings.ToLower(strings.TrimSpace(in.ProtocolFamily))
	if family == "" {
		return RuntimeProfile{}, ErrValidation{Field: "protocol_family", Message: "protocol_family is required"}
	}
	if _, ok := agent.LookupEngine(family); !ok {
		return RuntimeProfile{}, ErrValidation{Field: "protocol_family", Message: "unknown protocol family"}
	}
	commandPath, err := validateProfileCommandPath(in.CommandPath)
	if err != nil {
		return RuntimeProfile{}, err
	}
	fixedArgs, err := validateProfileFixedArgs(in.FixedArgs)
	if err != nil {
		return RuntimeProfile{}, err
	}
	if err := validateProfileEnvOverrides(in.EnvOverrides); err != nil {
		return RuntimeProfile{}, err
	}
	description, err := validateProfileDescription(in.Description)
	if err != nil {
		return RuntimeProfile{}, err
	}
	envMap := make(map[string]string, len(in.EnvOverrides))
	for k, v := range in.EnvOverrides {
		if v != nil {
			envMap[k] = *v
		}
	}
	if len(envMap) > 64 {
		return RuntimeProfile{}, ErrValidation{Field: "env_overrides", Message: "at most 64 environment overrides are allowed"}
	}
	argsJSON, err := json.Marshal(fixedArgs)
	if err != nil {
		return RuntimeProfile{}, fmt.Errorf("encode fixed_args: %w", err)
	}
	envJSON, err := json.Marshal(envMap)
	if err != nil {
		return RuntimeProfile{}, fmt.Errorf("encode env_overrides: %w", err)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var out RuntimeProfile
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := requireProfileAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		row, err := q.CreateRuntimeProfile(ctx, db.CreateRuntimeProfileParams{
			WorkspaceID:    wsID,
			CreatedBy:      actorID,
			MachineID:      machineID,
			Name:           name,
			Slug:           slug,
			ProtocolFamily: family,
			CommandPath:    commandPath,
			FixedArgs:      argsJSON,
			EnvOverrides:   envJSON,
			Description:    description,
			Enabled:        enabled,
			CreatedAt:      s.now(),
		})
		if err != nil {
			return runtimeProfileWriteError("create runtime profile", err)
		}
		out, err = runtimeProfileResponse(row)
		return err
	})
	if err != nil {
		return RuntimeProfile{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventRuntimeProfileChanged, out.ID)
	return out, nil
}

func (s *RuntimeProfileService) Update(ctx context.Context, wsID, actorID, id uuid.UUID, in UpdateRuntimeProfileInput) (RuntimeProfile, error) {
	if _, isRun := RunPrincipalFrom(ctx); isRun {
		return RuntimeProfile{}, ErrForbidden
	}
	if in.EnvOverrides != nil {
		if err := validateProfileEnvOverrides(in.EnvOverrides); err != nil {
			return RuntimeProfile{}, err
		}
	}
	var out RuntimeProfile
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := requireProfileAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		row, err := q.LockRuntimeProfileForWrite(ctx, db.LockRuntimeProfileForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return runtimeProfileWriteError("lock runtime profile for update", err)
		}
		if in.Slug != nil && strings.TrimSpace(*in.Slug) != row.Slug {
			return ErrValidation{Field: "slug", Message: "slug cannot be changed"}
		}
		if in.ProtocolFamily != nil && strings.ToLower(strings.TrimSpace(*in.ProtocolFamily)) != row.ProtocolFamily {
			return ErrValidation{Field: "protocol_family", Message: "protocol_family cannot be changed"}
		}
		if in.MachineID != nil {
			machineID, err := validateProfileMachineID(*in.MachineID)
			if err != nil {
				return err
			}
			row.MachineID = machineID
		}
		if in.Name != nil {
			name, err := validateDisplayName(*in.Name)
			if err != nil {
				return err
			}
			row.Name = name
		}
		if in.CommandPath != nil {
			cmdPath, err := validateProfileCommandPath(*in.CommandPath)
			if err != nil {
				return err
			}
			row.CommandPath = cmdPath
		}
		if in.FixedArgs != nil {
			args, err := validateProfileFixedArgs(*in.FixedArgs)
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(args)
			if err != nil {
				return fmt.Errorf("encode fixed_args: %w", err)
			}
			row.FixedArgs = encoded
		}
		if len(in.EnvOverrides) > 0 {
			env := make(map[string]string)
			if len(row.EnvOverrides) > 0 {
				if err := json.Unmarshal(row.EnvOverrides, &env); err != nil || env == nil {
					return errors.New("decode stored runtime profile env_overrides")
				}
			}
			for k, v := range in.EnvOverrides {
				if v == nil {
					delete(env, k)
				} else {
					env[k] = *v
				}
			}
			if len(env) > 64 {
				return ErrValidation{Field: "env_overrides", Message: "at most 64 environment overrides are allowed"}
			}
			encoded, err := json.Marshal(env)
			if err != nil {
				return fmt.Errorf("encode env_overrides: %w", err)
			}
			row.EnvOverrides = encoded
		}
		if in.Description != nil {
			desc, err := validateProfileDescription(*in.Description)
			if err != nil {
				return err
			}
			row.Description = desc
		}
		if in.Enabled != nil {
			row.Enabled = *in.Enabled
		}
		updated, err := q.UpdateRuntimeProfile(ctx, db.UpdateRuntimeProfileParams{
			WorkspaceID:  wsID,
			ID:           id,
			MachineID:    row.MachineID,
			Name:         row.Name,
			CommandPath:  row.CommandPath,
			FixedArgs:    row.FixedArgs,
			EnvOverrides: row.EnvOverrides,
			Description:  row.Description,
			Enabled:      row.Enabled,
			UpdatedAt:    s.now(),
		})
		if err != nil {
			return runtimeProfileWriteError("update runtime profile", err)
		}
		out, err = runtimeProfileResponse(updated)
		return err
	})
	if err != nil {
		return RuntimeProfile{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actorID}, EventRuntimeProfileChanged, out.ID)
	return out, nil
}

func (s *RuntimeProfileService) Delete(ctx context.Context, wsID, actorID, id uuid.UUID) error {
	if _, isRun := RunPrincipalFrom(ctx); isRun {
		return ErrForbidden
	}
	var deletedRuntimeIDs []uuid.UUID
	var unboundAgentIDs []uuid.UUID
	var strandedFailoverRunIDs []uuid.UUID

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if err := requireProfileAdmin(ctx, q, wsID, actorID); err != nil {
			return err
		}
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for runtime profile delete: %w", err)
		}
		profile, err := q.LockRuntimeProfileForWrite(ctx, db.LockRuntimeProfileForWriteParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return runtimeProfileWriteError("lock runtime profile for delete", err)
		}
		runtimeKey := RuntimeProfileKey(profile.Slug)
		runtimes, err := q.LockRuntimesByCLIKind(ctx, db.LockRuntimesByCLIKindParams{
			WorkspaceID: wsID,
			CliKind:     runtimeKey,
		})
		if err != nil {
			return fmt.Errorf("lock runtimes for profile delete: %w", err)
		}
		now := s.now()
		for _, rt := range runtimes {
			active, err := q.HasActiveRuntimeRun(ctx, db.HasActiveRuntimeRunParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
			})
			if err != nil {
				return fmt.Errorf("check active runs for runtime profile: %w", err)
			}
			if active {
				return ErrRuntimeInUse
			}
		}
		for _, rt := range runtimes {
			if rt.MachineID != profile.MachineID || IsRuntimeOnline(now, rt.LastHeartbeatAt) {
				continue
			}
			agents, err := q.LockRuntimeAgents(ctx, db.LockRuntimeAgentsParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
			})
			if err != nil {
				return fmt.Errorf("lock agents for offline profile runtime: %w", err)
			}
			stranded, err := q.ListQueuedRoutedRunsForRuntime(ctx, db.ListQueuedRoutedRunsForRuntimeParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
			})
			if err != nil {
				return fmt.Errorf("list queued failover runs for offline profile runtime: %w", err)
			}
			if err := q.ClearRunsRuntime(ctx, db.ClearRunsRuntimeParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
			}); err != nil {
				return fmt.Errorf("clear run runtime references: %w", err)
			}
			if err := q.ClearIssueEnvironmentsRuntime(ctx, db.ClearIssueEnvironmentsRuntimeParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
				UpdatedAt:   now,
			}); err != nil {
				return fmt.Errorf("clear issue environment runtime references: %w", err)
			}
			if err := q.UnbindRuntimeAgents(ctx, db.UnbindRuntimeAgentsParams{
				WorkspaceID: wsID,
				RuntimeID:   pgconv.UUID(rt.ID),
				UpdatedAt:   now,
			}); err != nil {
				return fmt.Errorf("unbind agents from offline profile runtime: %w", err)
			}
			if _, err := q.DeleteRuntime(ctx, db.DeleteRuntimeParams{WorkspaceID: wsID, ID: rt.ID}); err != nil {
				return fmt.Errorf("delete offline profile runtime: %w", err)
			}
			deletedRuntimeIDs = append(deletedRuntimeIDs, rt.ID)
			unboundAgentIDs = append(unboundAgentIDs, agents...)
			strandedFailoverRunIDs = append(strandedFailoverRunIDs, stranded...)
		}
		deleted, err := q.DeleteRuntimeProfile(ctx, db.DeleteRuntimeProfileParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return fmt.Errorf("delete runtime profile: %w", err)
		}
		if deleted != 1 {
			return ErrRuntimeProfileNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	actor := Actor{Type: ActorMember, ID: actorID}
	s.publish(wsID, actor, EventRuntimeProfileChanged, id)
	for _, rtID := range deletedRuntimeIDs {
		s.publish(wsID, actor, EventRuntimeChanged, rtID)
	}
	for _, agentID := range unboundAgentIDs {
		s.publish(wsID, actor, EventAgentChanged, agentID)
	}
	if len(strandedFailoverRunIDs) > 0 {
		runs := s.Runs
		if runs == nil {
			runs = NewRunService(s.pool, s.queries, s.now)
			runs.eventSource = s.eventSource
		}
		for _, runID := range strandedFailoverRunIDs {
			if _, recErr := runs.RecoverStrandedFailoverRun(ctx, wsID, runID, 0); recErr != nil && !errors.Is(recErr, ErrRunNotFound) {
				if s.logger != nil {
					s.logger.Error("recover stranded failover run after runtime profile delete", "profile_id", id, "run_id", runID, "error", recErr)
				}
			}
		}
	}
	return nil
}

// ResolveForDaemon returns enabled runtime profiles (including fixed_args and env_overrides)
// strictly for the authenticated machine.
func (s *RuntimeProfileService) ResolveForDaemon(
	ctx context.Context,
	wsID, ownerUserID uuid.UUID,
	memberRole string,
	in protocol.ResolveDaemonRuntimeProfilesRequest,
) ([]protocol.DaemonRuntimeProfile, error) {
	machineID, err := validateProfileMachineID(in.MachineID)
	if err != nil {
		return nil, err
	}
	if size := utf8.RuneCountInString(in.DaemonSecret); size < 16 || size > 256 || strings.TrimSpace(in.DaemonSecret) == "" {
		return nil, ErrValidation{Field: "daemon_secret", Message: "daemon secret must contain text and be 16 to 256 characters"}
	}
	digest := sha256.Sum256([]byte(in.DaemonSecret))
	hash := hex.EncodeToString(digest[:])

	var out []protocol.DaemonRuntimeProfile
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for daemon profile resolution: %w", err)
		}
		runtimes, err := q.LockMachineRuntimes(ctx, db.LockMachineRuntimesParams{
			WorkspaceID: wsID,
			MachineID:   machineID,
		})
		if err != nil {
			return fmt.Errorf("lock machine runtimes for daemon profile resolution: %w", err)
		}
		if len(runtimes) == 0 {
			_ = subtle.ConstantTimeCompare([]byte(hash), []byte(hash))
			if !CanAdministerWorkspace(memberRole) {
				return ErrRuntimeForbidden
			}
		} else {
			for _, rt := range runtimes {
				if rt.OwnerUserID != ownerUserID || subtle.ConstantTimeCompare([]byte(rt.DaemonSecretHash), []byte(hash)) != 1 {
					return ErrRuntimeForbidden
				}
			}
		}
		rows, err := q.ListEnabledDaemonRuntimeProfiles(ctx, db.ListEnabledDaemonRuntimeProfilesParams{
			WorkspaceID: wsID,
			MachineID:   machineID,
		})
		if err != nil {
			return fmt.Errorf("list enabled daemon runtime profiles: %w", err)
		}
		out = make([]protocol.DaemonRuntimeProfile, 0, len(rows))
		for _, row := range rows {
			profile, err := daemonRuntimeProfileResponse(row)
			if err != nil {
				return err
			}
			out = append(out, profile)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func requireProfileAdmin(ctx context.Context, q *db.Queries, wsID, actorID uuid.UUID) error {
	if actorID == uuid.Nil {
		return ErrForbidden
	}
	members, err := q.LockWorkspaceMembersForUpdate(ctx, wsID)
	if err != nil {
		return fmt.Errorf("lock workspace members: %w", err)
	}
	if !CanAdministerWorkspace(findWorkspaceMember(members, actorID).Role) {
		return ErrForbidden
	}
	return nil
}

func runtimeProfileWriteError(action string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRuntimeProfileNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "runtime_profiles_workspace_slug_key" {
		return ErrRuntimeProfileSlugConflict
	}
	return fmt.Errorf("%s: %w", action, err)
}

func validateProfileMachineID(raw string) (string, error) {
	machineID := strings.TrimSpace(raw)
	if len(machineID) == 0 || len(machineID) > 128 || !resourceMachineID.MatchString(machineID) {
		return "", ErrValidation{Field: "machine_id", Message: "invalid machine ID"}
	}
	return machineID, nil
}

func normalizeProfileSlug(rawSlug, fallbackName string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(rawSlug))
	if slug == "" {
		derived := runtimeProfileSlugClean.ReplaceAllString(strings.ToLower(fallbackName), "-")
		derived = strings.TrimLeft(derived, "-_")
		derived = strings.TrimRight(derived, "-_")
		if len(derived) > 26 {
			derived = strings.TrimRight(derived[:26], "-_")
		}
		slug = derived
	}
	if !runtimeProfileSlugPattern.MatchString(slug) {
		return "", ErrValidation{
			Field:   "slug",
			Message: "slug must match ^[a-z0-9][a-z0-9_-]{0,25}$",
		}
	}
	return slug, nil
}

func validateProfileCommandPath(raw string) (string, error) {
	cmd := strings.TrimSpace(raw)
	if cmd == "" || len(cmd) > 1024 || strings.ContainsAny(cmd, "\x00\r\n") || strings.ContainsFunc(cmd, unicode.IsControl) {
		return "", ErrValidation{
			Field:   "command_path",
			Message: "command_path must be 1 to 1024 bytes without control characters or line breaks",
		}
	}
	return cmd, nil
}

func validateProfileFixedArgs(args []string) ([]string, error) {
	if len(args) == 0 {
		return []string{}, nil
	}
	if len(args) > 32 {
		return nil, ErrValidation{Field: "fixed_args", Message: "at most 32 fixed arguments are allowed"}
	}
	out := make([]string, len(args))
	for i, arg := range args {
		if len(arg) < 1 || len(arg) > 256 || strings.ContainsAny(arg, "\x00\r\n") {
			return nil, ErrValidation{
				Field:   "fixed_args",
				Message: "arguments must be 1 to 256 bytes and contain no null characters or line breaks",
			}
		}
		out[i] = arg
	}
	return out, nil
}

func IsDangerousProfileEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	switch upper {
	case "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "IFS", "BASH_ENV", "ENV":
		return true
	}
	return strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "BATON_")
}

func validateProfileEnvOverrides(overrides map[string]*string) error {
	for key, value := range overrides {
		if !agentEnvKey.MatchString(key) || IsDangerousProfileEnvKey(key) {
			return ErrValidation{Field: "env_overrides", Message: "invalid or reserved environment variable name"}
		}
		if value != nil && (len(*value) > 8192 || strings.ContainsRune(*value, 0)) {
			return ErrValidation{Field: "env_overrides", Message: "environment values must be at most 8192 bytes and contain no null characters"}
		}
	}
	return nil
}

func validateProfileDescription(raw string) (string, error) {
	if utf8.RuneCountInString(raw) > 500 || strings.ContainsRune(raw, 0) {
		return "", ErrValidation{Field: "description", Message: "description must be at most 500 characters without null characters"}
	}
	return strings.TrimSpace(raw), nil
}
