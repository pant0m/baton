package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/pkg/agent"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var (
	ErrRuntimeNotFound  = errors.New("runtime not found")
	ErrRuntimeForbidden = errors.New("runtime registration does not match the machine credentials")
	ErrStaleGeneration  = errors.New("runtime generation has changed")
	ErrRuntimeOnline    = errors.New("runtime is online; stop its daemon before deleting it")
	ErrRuntimeInUse     = errors.New("runtime has claimed or running runs")
	runtimeKind         = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
)

type Runtime struct {
	ID          uuid.UUID `json:"id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
	OwnerUserID uuid.UUID `json:"owner_user_id"`
	MachineID   string    `json:"machine_id"`
	// MachineName is the name members gave the machine, or the reported name when nobody renamed it.
	MachineName         string                       `json:"machine_name"`
	ReportedMachineName string                       `json:"reported_machine_name"`
	CLIKind             string                       `json:"cli_kind"`
	CLIVersion          string                       `json:"cli_version"`
	MaxConcurrency      int32                        `json:"max_concurrency"`
	Capabilities        protocol.RuntimeCapabilities `json:"capabilities"`
	BootID              uuid.UUID                    `json:"boot_id"`
	Generation          int64                        `json:"generation"`
	LastHeartbeatAt     time.Time                    `json:"last_heartbeat_at"`
	CreatedAt           time.Time                    `json:"created_at"`
	UpdatedAt           time.Time                    `json:"updated_at"`
	Online              bool                         `json:"online"`
	SharingMode         string                       `json:"sharing_mode"`
	// SharedUserIDs is only filled in for viewers who manage the runtime.
	SharedUserIDs []uuid.UUID `json:"shared_user_ids"`
}

type RegisterRuntimeInput struct {
	ProviderStatus string                       `json:"provider_status,omitempty"`
	CLIKind        string                       `json:"cli_kind"`
	CLIVersion     string                       `json:"cli_version"`
	MaxConcurrency *int32                       `json:"max_concurrency"`
	Capabilities   protocol.RuntimeCapabilities `json:"capabilities"`
}

type RegisterRuntimesInput struct {
	MachineID          string                 `json:"machine_id"`
	MachineName        string                 `json:"machine_name"`
	BootID             uuid.UUID              `json:"boot_id"`
	DaemonSecret       string                 `json:"daemon_secret"`
	ExpectedGeneration *int64                 `json:"expected_generation"`
	Runtimes           []RegisterRuntimeInput `json:"runtimes"`
}

type RegisterRuntimesResult struct {
	Runtimes []Runtime `json:"runtimes"`
}

type RuntimeGenerationReplacedHook func(ctx context.Context, wsID, runtimeID uuid.UUID, newGeneration int64)

type RuntimeService struct {
	eventSource
	pool                 *pgxpool.Pool
	queries              *db.Queries
	now                  func() time.Time
	Runs                 *RunService
	OnGenerationReplaced RuntimeGenerationReplacedHook
}

func NewRuntimeService(pool *pgxpool.Pool, queries *db.Queries, now func() time.Time) *RuntimeService {
	return &RuntimeService{pool: pool, queries: queries, now: now}
}

const runtimeOnlineWindow = 60 * time.Second

func IsRuntimeOnline(now, lastHeartbeat time.Time) bool {
	return !now.After(lastHeartbeat.Add(runtimeOnlineWindow))
}

func parseRuntimeCapabilities(raw []byte) protocol.RuntimeCapabilities {
	var caps protocol.RuntimeCapabilities
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &caps)
	}
	return caps
}

func encodeRuntimeCapabilities(caps protocol.RuntimeCapabilities) ([]byte, error) {
	return json.Marshal(caps)
}

func runtimeResponse(row db.Runtime, now time.Time) Runtime {
	return Runtime{
		ID: row.ID, WorkspaceID: row.WorkspaceID, OwnerUserID: row.OwnerUserID,
		MachineID: row.MachineID, MachineName: runtimeMachineName(row), ReportedMachineName: row.MachineName,
		CLIKind: row.CliKind, CLIVersion: row.CliVersion,
		MaxConcurrency: row.MaxConcurrency, Capabilities: parseRuntimeCapabilities(row.Capabilities),
		BootID: row.BootID, Generation: row.Generation,
		LastHeartbeatAt: row.LastHeartbeatAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Online:      IsRuntimeOnline(now, row.LastHeartbeatAt),
		SharingMode: row.SharingMode, SharedUserIDs: []uuid.UUID{},
	}
}

func (s *RuntimeService) List(ctx context.Context, wsID uuid.UUID) ([]Runtime, error) {
	rows, err := s.queries.ListRuntimes(ctx, wsID)
	if err != nil {
		return nil, fmt.Errorf("list runtimes: %w", err)
	}
	now := s.now()
	runtimes := make([]Runtime, 0, len(rows))
	for _, row := range rows {
		runtimes = append(runtimes, runtimeResponse(row, now))
	}
	return runtimes, nil
}

func (s *RuntimeService) IsOnline(ctx context.Context, wsID uuid.UUID, id *uuid.UUID) (bool, error) {
	return runtimeOnline(ctx, s.queries, wsID, id, s.now())
}

func runtimeOnline(ctx context.Context, q *db.Queries, wsID uuid.UUID, id *uuid.UUID, now time.Time) (bool, error) {
	if id == nil {
		return false, nil
	}
	row, err := q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: *id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get runtime heartbeat: %w", err)
	}
	return IsRuntimeOnline(now, row.LastHeartbeatAt), nil
}

func (s *RuntimeService) Register(ctx context.Context, wsID, ownerUserID uuid.UUID, in RegisterRuntimesInput) (RegisterRuntimesResult, error) {
	in.MachineID = strings.TrimSpace(in.MachineID)
	if len(in.MachineID) > 128 || !resourceMachineID.MatchString(in.MachineID) {
		return RegisterRuntimesResult{}, ErrValidation{Field: "machine_id", Message: "invalid machine ID"}
	}
	name, err := validateName(in.MachineName, "machine_name", maxDisplayNameRunes)
	if err != nil {
		return RegisterRuntimesResult{}, err
	}
	if err := validateRuntimeRegistration(in); err != nil {
		return RegisterRuntimesResult{}, err
	}
	digest := sha256.Sum256([]byte(in.DaemonSecret))
	hash := hex.EncodeToString(digest[:])
	result := RegisterRuntimesResult{Runtimes: make([]Runtime, 0, len(in.Runtimes))}
	var replaced, omitted []Runtime
	var boundChiefID uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// The workspace lock also serializes first registrations when no machine rows exist yet.
		if _, err := q.LockWorkspaceForWrite(ctx, wsID); err != nil {
			return fmt.Errorf("lock workspace for runtime registration: %w", err)
		}
		member, err := isIssueMember(ctx, q, wsID, ownerUserID)
		if err != nil {
			return err
		}
		if !member {
			return ErrRuntimeForbidden
		}
		rows, err := q.LockMachineRuntimes(ctx, db.LockMachineRuntimesParams{WorkspaceID: wsID, MachineID: in.MachineID})
		if err != nil {
			return fmt.Errorf("lock machine runtimes: %w", err)
		}
		byKind := make(map[string]db.Runtime, len(rows))
		var maxGen int64
		for _, row := range rows {
			if row.OwnerUserID != ownerUserID || subtle.ConstantTimeCompare([]byte(row.DaemonSecretHash), []byte(hash)) != 1 {
				return ErrRuntimeForbidden
			}
			byKind[row.CliKind] = row
			maxGen = max(maxGen, row.Generation)
		}
		generation := maxGen
		var inheriting []uuid.UUID
		if len(rows) == 0 {
			if in.ExpectedGeneration != nil && *in.ExpectedGeneration != 0 {
				return ErrStaleGeneration
			}
			generation = 1
		} else {
			// Use the latest generation to recognize the current machine boot.
			for _, row := range rows {
				if row.Generation == maxGen && row.BootID != in.BootID {
					if in.ExpectedGeneration == nil || *in.ExpectedGeneration != maxGen {
						return ErrStaleGeneration
					}
					generation++
					break
				}
			}
		}
		now := s.now()
		for _, entry := range in.Runtimes {
			concurrency := int32(20)
			if entry.MaxConcurrency != nil {
				concurrency = *entry.MaxConcurrency
			}
			before, exists := byKind[entry.CLIKind]
			delete(byKind, entry.CLIKind)
			capabilities, err := encodeRuntimeCapabilities(entry.Capabilities)
			if err != nil {
				return fmt.Errorf("encode runtime capabilities: %w", err)
			}
			var row db.Runtime
			if !exists {
				params := db.CreateRuntimeParams{
					WorkspaceID: wsID, OwnerUserID: ownerUserID, MachineID: in.MachineID, MachineName: name,
					CliKind: entry.CLIKind, CliVersion: entry.CLIVersion, MaxConcurrency: concurrency,
					Capabilities: capabilities, DaemonSecretHash: hash, BootID: in.BootID, Generation: generation, LastHeartbeatAt: now,
					SharingMode: RuntimeSharingWorkspace,
				}
				if len(rows) > 0 {
					// A CLI installed later takes the name and sharing members gave the machine.
					params.SharingMode, params.CustomMachineName = rows[0].SharingMode, rows[0].CustomMachineName
				}
				row, err = q.CreateRuntime(ctx, params)
				if err == nil && row.SharingMode == RuntimeSharingMembers {
					inheriting = append(inheriting, row.ID)
				}
			} else {
				row, err = q.UpdateRuntimeRegistration(ctx, db.UpdateRuntimeRegistrationParams{
					WorkspaceID: wsID, ID: before.ID, MachineName: name, CliVersion: entry.CLIVersion,
					MaxConcurrency: concurrency, Capabilities: capabilities, BootID: in.BootID, Generation: generation, LastHeartbeatAt: now, UpdatedAt: now,
				})
			}
			if err != nil {
				return fmt.Errorf("write runtime registration: %w", err)
			}
			runtime := runtimeResponse(row, now)
			result.Runtimes = append(result.Runtimes, runtime)
			if exists && runtime.Generation != before.Generation {
				replaced = append(replaced, runtime)
			}
		}
		if len(inheriting) > 0 {
			users, err := q.ListRuntimeSharedUserIDs(ctx, db.ListRuntimeSharedUserIDsParams{WorkspaceID: wsID, RuntimeID: rows[0].ID})
			if err != nil {
				return fmt.Errorf("list machine runtime shares: %w", err)
			}
			if len(users) > 0 {
				if err := q.InsertRuntimeSharedMembers(ctx, db.InsertRuntimeSharedMembersParams{
					WorkspaceID: wsID, CreatedAt: now, RuntimeIds: inheriting, UserIds: users,
				}); err != nil {
					return fmt.Errorf("share new machine runtime: %w", err)
				}
			}
		}
		if generation > maxGen {
			for _, before := range rows {
				if _, missing := byKind[before.CliKind]; !missing {
					continue
				}
				row, err := q.UpdateRuntimeRegistration(ctx, db.UpdateRuntimeRegistrationParams{
					WorkspaceID: wsID, ID: before.ID, MachineName: name, CliVersion: before.CliVersion,
					MaxConcurrency: before.MaxConcurrency, Capabilities: before.Capabilities, BootID: in.BootID, Generation: generation,
					LastHeartbeatAt: time.Unix(0, 0).UTC(), UpdatedAt: now,
				})
				if err != nil {
					return fmt.Errorf("fence omitted runtime: %w", err)
				}
				runtime := runtimeResponse(row, now)
				omitted = append(omitted, runtime)
				replaced = append(replaced, runtime)
			}
		}
		if len(result.Runtimes) > 0 {
			chief, err := q.GetWorkspaceChiefOfStaff(ctx, wsID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("load workspace chief of staff: %w", err)
			}
			if err == nil && !chief.RuntimeID.Valid {
				statuses := make(map[string]string, len(in.Runtimes))
				for _, entry := range in.Runtimes {
					statuses[entry.CLIKind] = entry.ProviderStatus
				}
				// The Chief of Staff serves every member, so it only lands on machines shared with the workspace.
				candidates := slices.DeleteFunc(slices.Clone(result.Runtimes), func(rt Runtime) bool {
					return rt.SharingMode != RuntimeSharingWorkspace
				})
				if len(candidates) > 0 {
					preferred := selectPreferredChiefRuntime(candidates, statuses)
					bound, err := q.BindAgentRuntimeIfUnbound(ctx, db.BindAgentRuntimeIfUnboundParams{
						WorkspaceID: wsID,
						ID:          chief.ID,
						RuntimeID:   pgconv.UUID(preferred.ID),
						UpdatedAt:   now,
					})
					if err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return fmt.Errorf("auto-bind chief of staff runtime: %w", err)
					}
					if err == nil {
						boundChiefID = bound.ID
					}
				}
			}
		}
		if len(replaced) != 0 {
			runtimeIDs := make([]uuid.UUID, 0, len(replaced))
			for _, row := range replaced {
				runtimeIDs = append(runtimeIDs, row.ID)
			}
			if err := q.ClearSupersededDirectoryWaits(ctx, db.ClearSupersededDirectoryWaitsParams{
				WorkspaceID: wsID, RuntimeIds: runtimeIDs, Generation: generation,
			}); err != nil {
				return fmt.Errorf("clear superseded directory waits: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return RegisterRuntimesResult{}, err
	}
	for _, row := range append(result.Runtimes, omitted...) {
		s.publish(wsID, Actor{Type: ActorMember, ID: ownerUserID}, EventRuntimeChanged, row.ID)
	}
	if boundChiefID != uuid.Nil {
		s.publish(wsID, Actor{Type: ActorMember, ID: ownerUserID}, EventAgentChanged, boundChiefID)
	}
	if s.OnGenerationReplaced != nil {
		for _, row := range replaced {
			s.OnGenerationReplaced(ctx, wsID, row.ID, row.Generation)
		}
	}
	return result, nil
}

func validateRuntimeRegistration(in RegisterRuntimesInput) error {
	if in.BootID == uuid.Nil {
		return ErrValidation{Field: "boot_id", Message: "boot ID must be a non-nil UUID"}
	}
	if size := utf8.RuneCountInString(in.DaemonSecret); size < 16 || size > 256 || strings.TrimSpace(in.DaemonSecret) == "" {
		return ErrValidation{Field: "daemon_secret", Message: "daemon secret must contain text and be 16 to 256 characters"}
	}
	if len(in.Runtimes) < 1 || len(in.Runtimes) > 32 {
		return ErrValidation{Field: "runtimes", Message: "register 1 to 32 runtimes"}
	}
	kinds := make(map[string]bool, len(in.Runtimes))
	for i, entry := range in.Runtimes {
		if !runtimeKind.MatchString(entry.CLIKind) || kinds[entry.CLIKind] {
			return ErrValidation{Field: fmt.Sprintf("runtimes[%d].cli_kind", i), Message: "CLI kind must be valid and unique"}
		}
		kinds[entry.CLIKind] = true
		switch entry.ProviderStatus {
		case "", "ready", "not_ready":
		default:
			return ErrValidation{Field: fmt.Sprintf("runtimes[%d].provider_status", i), Message: "provider status must be ready, not_ready, or empty"}
		}
		if utf8.RuneCountInString(entry.CLIVersion) > 64 || strings.ContainsRune(entry.CLIVersion, 0) {
			return ErrValidation{Field: fmt.Sprintf("runtimes[%d].cli_version", i), Message: "CLI version must be at most 64 characters and contain no null characters"}
		}
		if entry.MaxConcurrency != nil && (*entry.MaxConcurrency < 1 || *entry.MaxConcurrency > 100) {
			return ErrValidation{Field: fmt.Sprintf("runtimes[%d].max_concurrency", i), Message: "max concurrency must be 1 to 100"}
		}
	}
	return nil
}

func (s *RuntimeService) VerifyDaemonConnection(ctx context.Context, wsID, owner, id uuid.UUID, generation int64) error {
	row, err := s.queries.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: id})
	return verifyDaemonRuntime(row, err, owner, generation)
}

func verifyDaemonRuntime(row db.Runtime, err error, owner uuid.UUID, generation int64) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRuntimeNotFound
	}
	return verifyRunRuntime(row, err, owner, generation)
}

func (s *RuntimeService) TouchHeartbeat(ctx context.Context, wsID, owner, id uuid.UUID, generation int64) error {
	var becameOnline bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.LockRuntimeForClaim(ctx, db.LockRuntimeForClaimParams{WorkspaceID: wsID, ID: id})
		if err := verifyDaemonRuntime(row, err, owner, generation); err != nil {
			return err
		}
		now := s.now()
		becameOnline = !IsRuntimeOnline(now, row.LastHeartbeatAt)
		if err := q.TouchRuntimeHeartbeat(ctx, db.TouchRuntimeHeartbeatParams{
			WorkspaceID: wsID, ID: id, OwnerUserID: owner, Generation: generation, LastHeartbeatAt: now,
		}); err != nil {
			return fmt.Errorf("touch runtime heartbeat: %w", err)
		}
		return nil
	})
	if err == nil && becameOnline {
		s.publish(wsID, Actor{Type: ActorMember, ID: owner}, EventRuntimeChanged, id)
	}
	return err
}

type DeleteRuntimeResult struct {
	DeletedRuntimeID uuid.UUID   `json:"deleted_runtime_id"`
	UnboundAgentIDs  []uuid.UUID `json:"unbound_agent_ids"`
}

// Delete removes an offline runtime that has no claimed or running runs. Agents bound to it,
// including archived agents, are unbound; historical runs stay but no longer reference it.
// Locks follow the canonical order runtimes, then agents, then runs.
func (s *RuntimeService) Delete(ctx context.Context, wsID, id uuid.UUID) (DeleteRuntimeResult, error) {
	result := DeleteRuntimeResult{DeletedRuntimeID: id, UnboundAgentIDs: []uuid.UUID{}}
	var strandedFailoverRunIDs []uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		row, err := q.LockRuntimeForClaim(ctx, db.LockRuntimeForClaimParams{WorkspaceID: wsID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRuntimeNotFound
		}
		if err != nil {
			return fmt.Errorf("lock runtime for delete: %w", err)
		}
		now := s.now()
		if IsRuntimeOnline(now, row.LastHeartbeatAt) {
			return ErrRuntimeOnline
		}
		agents, err := q.LockRuntimeAgents(ctx, db.LockRuntimeAgentsParams{WorkspaceID: wsID, RuntimeID: pgconv.UUID(id)})
		if err != nil {
			return fmt.Errorf("lock runtime agents: %w", err)
		}
		active, err := q.HasActiveRuntimeRun(ctx, db.HasActiveRuntimeRunParams{WorkspaceID: wsID, RuntimeID: pgconv.UUID(id)})
		if err != nil {
			return fmt.Errorf("check active runtime runs: %w", err)
		}
		if active {
			return ErrRuntimeInUse
		}
		strandedFailoverRunIDs, err = q.ListQueuedRoutedRunsForRuntime(ctx, db.ListQueuedRoutedRunsForRuntimeParams{
			WorkspaceID: wsID, RuntimeID: pgconv.UUID(id),
		})
		if err != nil {
			return fmt.Errorf("list queued failover runs for runtime: %w", err)
		}
		if err := q.ClearRunsRuntime(ctx, db.ClearRunsRuntimeParams{WorkspaceID: wsID, RuntimeID: pgconv.UUID(id)}); err != nil {
			return fmt.Errorf("clear run runtime references: %w", err)
		}
		if err := q.ClearIssueEnvironmentsRuntime(ctx, db.ClearIssueEnvironmentsRuntimeParams{
			WorkspaceID: wsID, RuntimeID: pgconv.UUID(id), UpdatedAt: now,
		}); err != nil {
			return fmt.Errorf("clear issue environment runtime references: %w", err)
		}
		if err := q.UnbindRuntimeAgents(ctx, db.UnbindRuntimeAgentsParams{WorkspaceID: wsID, RuntimeID: pgconv.UUID(id), UpdatedAt: now}); err != nil {
			return fmt.Errorf("unbind runtime agents: %w", err)
		}
		if err := q.DeleteRuntimeSharedMembers(ctx, db.DeleteRuntimeSharedMembersParams{WorkspaceID: wsID, RuntimeIds: []uuid.UUID{id}}); err != nil {
			return fmt.Errorf("delete runtime shares: %w", err)
		}
		if err := q.DeleteRuntimeRateLimitsByRuntime(ctx, db.DeleteRuntimeRateLimitsByRuntimeParams{WorkspaceID: wsID, RuntimeID: id}); err != nil {
			return fmt.Errorf("delete runtime rate limits: %w", err)
		}
		if err := q.DeleteAgentIssueSessionsByRuntime(ctx, db.DeleteAgentIssueSessionsByRuntimeParams{WorkspaceID: wsID, RuntimeID: id}); err != nil {
			return fmt.Errorf("delete runtime agent issue sessions: %w", err)
		}
		if err := q.DeleteAgentChatSessionsByRuntime(ctx, db.DeleteAgentChatSessionsByRuntimeParams{WorkspaceID: wsID, RuntimeID: id}); err != nil {
			return fmt.Errorf("delete runtime agent chat sessions: %w", err)
		}
		deleted, err := q.DeleteRuntime(ctx, db.DeleteRuntimeParams{WorkspaceID: wsID, ID: id})
		if err != nil {
			return fmt.Errorf("delete runtime: %w", err)
		}
		if deleted != 1 {
			return ErrRuntimeNotFound
		}
		result.UnboundAgentIDs = append(result.UnboundAgentIDs, agents...)
		return nil
	})
	if err != nil {
		return DeleteRuntimeResult{UnboundAgentIDs: []uuid.UUID{}}, err
	}
	s.publishByContext(ctx, wsID, EventRuntimeChanged, id)
	for _, agentID := range result.UnboundAgentIDs {
		s.publishByContext(ctx, wsID, EventAgentChanged, agentID)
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
					s.logger.Error("recover stranded failover run after runtime delete", "runtime_id", id, "run_id", runID, "error", recErr)
				}
			}
		}
	}
	return result, nil
}

// selectPreferredChiefRuntime chooses the highest-priority CLI runtime when auto-binding
// an unbound workspace Chief of Staff during batch daemon registration.
func selectPreferredChiefRuntime(runtimes []Runtime, providerStatusByKind map[string]string) Runtime {
	order := agent.PreferredChiefOrder()
	priority := make(map[string]int, len(order))
	for i, kind := range order {
		priority[kind] = i
	}
	tiers := map[string]int{"ready": 0, "": 1, "not_ready": 2}
	rank := func(rt Runtime) int {
		kind := strings.ToLower(rt.CLIKind)
		orderRank, ok := priority[kind]
		if !ok {
			orderRank = len(order)
		}
		return tiers[providerStatusByKind[kind]]*(len(order)+1) + orderRank
	}
	best := runtimes[0]
	for _, rt := range runtimes[1:] {
		if rank(rt) < rank(best) {
			best = rt
		}
	}
	return best
}
