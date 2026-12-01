package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const daemonRPCTimeout = 30 * time.Second

var ErrInvalidDaemonResponse = errors.New("invalid daemon response")

type DaemonRPCFailure struct {
	Code string
}

func (e DaemonRPCFailure) Error() string { return "daemon RPC failed" }

type daemonRPCQueries interface {
	GetRuntime(context.Context, db.GetRuntimeParams) (db.Runtime, error)
	ListSkillCatalogHints(context.Context, uuid.UUID) ([]db.ListSkillCatalogHintsRow, error)
}

// Daemon RPC transport errors, re-exported so handlers map them from the
// service layer.
var (
	ErrRuntimeOffline = protocol.ErrRuntimeOffline
	ErrRPCTimeout     = protocol.ErrRPCTimeout
)

// DaemonRPCHub is the daemon transport the RPC service calls through; the
// websocket hub implements it. Keeping it an interface keeps the service layer
// independent of internal/daemonws.
type DaemonRPCHub interface {
	IsConnected(protocol.RuntimeTarget) bool
	CallRPC(context.Context, protocol.RuntimeTarget, string, json.RawMessage, time.Duration) (protocol.RPCResponsePayload, error)
}

type DaemonRPCService struct {
	q         daemonRPCQueries
	hub       DaemonRPCHub
	skills    *SkillService
	now       func() time.Time
	models    runtimeModelsCache
	providers runtimeProvidersCache
}

func NewDaemonRPCService(q *db.Queries, hub DaemonRPCHub, skills *SkillService, now func() time.Time) *DaemonRPCService {
	return &DaemonRPCService{q: q, hub: hub, skills: skills, now: now, models: newRuntimeModelsCache(), providers: newRuntimeProvidersCache()}
}

func callDaemon[T any](ctx context.Context, s *DaemonRPCService, wsID, runtimeID uuid.UUID, method string, params any, timeout time.Duration) (T, error) {
	target, err := s.onlineDaemonTarget(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
	if err != nil {
		var zero T
		return zero, err
	}
	out, err := callDaemonTarget[T](ctx, s, target, method, params, timeout)
	if errors.Is(err, ErrRuntimeNotFound) {
		return out, ErrRuntimeOffline
	}
	return out, err
}

func (s *DaemonRPCService) onlineDaemonTarget(ctx context.Context, key db.GetRuntimeParams) (protocol.RuntimeTarget, error) {
	row, err := s.q.GetRuntime(ctx, key)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return protocol.RuntimeTarget{}, ErrRuntimeNotFound
	case err != nil:
		return protocol.RuntimeTarget{}, fmt.Errorf("read RPC runtime: %w", err)
	case !IsRuntimeOnline(s.now(), row.LastHeartbeatAt):
		return protocol.RuntimeTarget{}, ErrRuntimeOffline
	}
	return protocol.RuntimeTarget{
		WorkspaceID: key.WorkspaceID, OwnerUserID: row.OwnerUserID, RuntimeID: key.ID, Generation: row.Generation,
	}, nil
}

func callDaemonTarget[T any](ctx context.Context, s *DaemonRPCService, target protocol.RuntimeTarget, method string, params any, timeout time.Duration) (T, error) {
	var out T
	raw, err := json.Marshal(params)
	if err != nil {
		return out, fmt.Errorf("encode daemon RPC parameters: %w", err)
	}
	response, err := s.hub.CallRPC(ctx, target, method, raw, timeout)
	if err != nil {
		return out, err
	}
	// A generation replacement may commit before its post-commit hub hook runs.
	current, err := s.q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: target.WorkspaceID, ID: target.RuntimeID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, ErrRuntimeNotFound
	case err != nil:
		return out, fmt.Errorf("recheck RPC runtime: %w", err)
	case current.OwnerUserID != target.OwnerUserID || current.Generation != target.Generation:
		return out, ErrRuntimeOffline
	}
	if !response.OK {
		code := ""
		if response.Error != nil {
			code = response.Error.Code
		}
		return out, DaemonRPCFailure{Code: code}
	}
	if raw := response.Result; len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) || json.Unmarshal(raw, &out) != nil {
		return out, ErrInvalidDaemonResponse
	}
	return out, nil
}

func (s *DaemonRPCService) BrowseDirs(ctx context.Context, wsID, runtimeID uuid.UUID, req protocol.BrowseDirsRequest) (protocol.BrowseDirsResponse, error) {
	out, err := callDaemon[protocol.BrowseDirsResponse](ctx, s, wsID, runtimeID, protocol.RPCBrowseDirs, req, daemonRPCTimeout)
	if out.Entries == nil {
		out.Entries = []protocol.DirEntry{}
	}
	return out, err
}

func (s *DaemonRPCService) ListEnvironmentSpecs(ctx context.Context, wsID, runtimeID uuid.UUID, req protocol.EnvironmentListSpecsRequest) (protocol.EnvironmentListSpecsResponse, error) {
	out, err := callDaemon[protocol.EnvironmentListSpecsResponse](ctx, s, wsID, runtimeID, protocol.RPCEnvironmentListSpecs, req, 15*time.Second)
	if out.Specs == nil {
		out.Specs = []protocol.DeclaredEnvironmentSpec{}
	}
	return out, err
}

func (s *DaemonRPCService) ControlEnvironment(ctx context.Context, wsID, runtimeID uuid.UUID, req protocol.EnvironmentControlRequest) (protocol.EnvironmentControlResponse, error) {
	return callDaemon[protocol.EnvironmentControlResponse](ctx, s, wsID, runtimeID, protocol.RPCEnvironmentControl, req, daemonRPCTimeout)
}

func (s *DaemonRPCService) EnvironmentLogs(ctx context.Context, wsID, runtimeID uuid.UUID, req protocol.EnvironmentLogsRequest) (protocol.EnvironmentLogsResponse, error) {
	return callDaemon[protocol.EnvironmentLogsResponse](ctx, s, wsID, runtimeID, protocol.RPCEnvironmentLogs, req, 15*time.Second)
}

func (s *DaemonRPCService) LocalSkills(ctx context.Context, wsID, runtimeID uuid.UUID) (protocol.ScanSkillsResponse, error) {
	out, err := callDaemon[protocol.ScanSkillsResponse](ctx, s, wsID, runtimeID, protocol.RPCScanSkills, nil, daemonRPCTimeout)
	if err != nil {
		return out, err
	}
	for _, skill := range out.Skills {
		if strings.TrimSpace(skill.CandidateID) == "" || strings.TrimSpace(skill.Name) == "" {
			return protocol.ScanSkillsResponse{}, ErrInvalidDaemonResponse
		}
	}
	if out.Skills == nil {
		out.Skills = []protocol.LocalSkillCandidate{}
	}
	return out, nil
}

func (s *DaemonRPCService) ImportRuntimeSkill(ctx context.Context, wsID, actorID, runtimeID uuid.UUID, candidateID, policy string) (ImportSkillResult, error) {
	if strings.TrimSpace(candidateID) == "" {
		return ImportSkillResult{}, ErrValidation{Field: "candidate_id", Message: "candidate ID is required"}
	}
	if err := checkSkillConflictPolicy(policy); err != nil {
		return ImportSkillResult{}, err
	}
	req := protocol.ReadSkillRequest{CandidateID: candidateID}
	out, err := callDaemon[protocol.ReadSkillResponse](ctx, s, wsID, runtimeID, protocol.RPCReadSkill, req, daemonRPCTimeout)
	if err != nil {
		return ImportSkillResult{}, err
	}
	skill := out.Skill
	bundle := SkillImportBundle{
		Name: skill.Name, Description: skill.Description, Content: skill.Content, SourceKind: "runtime",
		Files: make([]SkillFileInput, 0, len(skill.Files)),
	}
	for _, file := range skill.Files {
		bundle.Files = append(bundle.Files, SkillFileInput{RelPath: file.RelPath, Content: file.Content})
	}
	return s.skills.ImportBundle(ctx, wsID, actorID, bundle, policy)
}

// GenerateAgent asks the runtime for a new draft, or for a revision of current when it is not nil.
func (s *DaemonRPCService) GenerateAgent(ctx context.Context, wsID, runtimeID uuid.UUID, prompt string, current *protocol.AgentDraft) (protocol.GenerateAgentResponse, error) {
	if strings.TrimSpace(prompt) == "" || utf8.RuneCountInString(prompt) > 8000 {
		return protocol.GenerateAgentResponse{}, ErrValidation{Field: "prompt", Message: "expected 1 to 8000 characters"}
	}
	if current != nil {
		if err := validateCurrentDraft(current); err != nil {
			return protocol.GenerateAgentResponse{}, err
		}
	}
	rows, err := s.q.ListSkillCatalogHints(ctx, wsID)
	if err != nil {
		return protocol.GenerateAgentResponse{}, fmt.Errorf("list skills for agent draft: %w", err)
	}
	req := protocol.GenerateAgentRequest{Prompt: strings.TrimSpace(prompt), ExistingSkills: make([]protocol.SkillCatalogHint, 0, len(rows))}
	allowed := make(map[uuid.UUID]struct{}, len(rows))
	for _, row := range rows {
		req.ExistingSkills = append(req.ExistingSkills, protocol.SkillCatalogHint{ID: row.ID, Name: row.Name, Description: row.Description})
		allowed[row.ID] = struct{}{}
	}
	if current != nil {
		draft := *current
		draft.SuggestedSkillIDs = make([]uuid.UUID, 0, min(len(current.SuggestedSkillIDs), len(rows)))
		seen := make(map[uuid.UUID]struct{}, len(current.SuggestedSkillIDs))
		for _, id := range current.SuggestedSkillIDs {
			if _, ok := allowed[id]; !ok {
				continue
			}
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				draft.SuggestedSkillIDs = append(draft.SuggestedSkillIDs, id)
			}
		}
		req.CurrentDraft = &draft
	}
	out, err := callDaemon[protocol.GenerateAgentResponse](ctx, s, wsID, runtimeID, protocol.RPCGenerateAgent, req, 90*time.Second)
	if err != nil {
		return out, err
	}
	draft := AgentInput{Name: &out.Name, Description: &out.Description, Instructions: &out.Instructions}
	if err := validateAgentInput(&draft); err != nil {
		return protocol.GenerateAgentResponse{}, ErrInvalidDaemonResponse
	}
	out.Name = *draft.Name
	out.Description = strings.TrimSpace(out.Description)
	out.Instructions = strings.TrimSpace(out.Instructions)
	ids := make([]uuid.UUID, 0, min(len(out.SuggestedSkillIDs), len(rows)))
	for _, id := range out.SuggestedSkillIDs {
		if _, ok := allowed[id]; ok {
			ids = append(ids, id)
			delete(allowed, id)
		}
	}
	out.SuggestedSkillIDs = ids
	return out, nil
}

// validateCurrentDraft applies the agent field limits to a draft under revision. Its fields may be empty
// because the user can clear them before asking for a revision.
func validateCurrentDraft(draft *protocol.AgentDraft) error {
	if strings.ContainsFunc(draft.Name, unicode.IsControl) || utf8.RuneCountInString(strings.TrimSpace(draft.Name)) > maxDisplayNameRunes {
		return ErrValidation{Field: "current_draft.name", Message: fmt.Sprintf("name must be at most %d characters and contain no control characters", maxDisplayNameRunes)}
	}
	draft.Name = strings.TrimSpace(draft.Name)
	in := AgentInput{Description: &draft.Description, Instructions: &draft.Instructions}
	if err := validateAgentInput(&in); err != nil {
		var invalid ErrValidation
		if errors.As(err, &invalid) {
			invalid.Field = "current_draft." + invalid.Field
			return invalid
		}
		return err
	}
	return nil
}
