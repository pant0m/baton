package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"baton/server/internal/daemonws"
	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

const daemonRPCTimeout = 30 * time.Second

var ErrInvalidDaemonResponse = errors.New("invalid daemon response")

type DaemonRPCFailure struct {
	Code string
}

func (e DaemonRPCFailure) Error() string { return "daemon RPC failed" }

type DaemonRPCService struct {
	q      *db.Queries
	hub    *daemonws.Hub
	skills *SkillService
	now    func() time.Time
}

func NewDaemonRPCService(q *db.Queries, hub *daemonws.Hub, skills *SkillService, now func() time.Time) *DaemonRPCService {
	return &DaemonRPCService{q: q, hub: hub, skills: skills, now: now}
}

func callDaemon[T any](ctx context.Context, s *DaemonRPCService, wsID, runtimeID uuid.UUID, method string, params any, timeout time.Duration) (T, error) {
	var out T
	row, err := s.q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, ErrRuntimeNotFound
	case err != nil:
		return out, fmt.Errorf("read RPC runtime: %w", err)
	case !IsRuntimeOnline(s.now(), row.LastHeartbeatAt):
		return out, daemonws.ErrRuntimeOffline
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return out, fmt.Errorf("encode daemon RPC parameters: %w", err)
	}
	response, err := s.hub.CallRPC(ctx, daemonws.Target{
		WorkspaceID: wsID, OwnerUserID: row.OwnerUserID, RuntimeID: runtimeID, Generation: row.Generation,
	}, method, raw, timeout)
	if err != nil {
		return out, err
	}
	// A generation replacement may commit before its post-commit hub hook runs.
	current, err := s.q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, daemonws.ErrRuntimeOffline
	case err != nil:
		return out, fmt.Errorf("recheck RPC runtime: %w", err)
	case current.OwnerUserID != row.OwnerUserID || current.Generation != row.Generation:
		return out, daemonws.ErrRuntimeOffline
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

func (s *DaemonRPCService) RuntimeModels(ctx context.Context, wsID, runtimeID uuid.UUID) (protocol.ListModelsResponse, error) {
	out, err := callDaemon[protocol.ListModelsResponse](ctx, s, wsID, runtimeID, protocol.RPCListModels, nil, daemonRPCTimeout)
	if err != nil {
		return out, err
	}
	for _, model := range out.Models {
		if strings.TrimSpace(model.ID) == "" {
			return protocol.ListModelsResponse{}, ErrInvalidDaemonResponse
		}
	}
	if out.Models == nil {
		out.Models = []protocol.RuntimeModel{}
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

func (s *DaemonRPCService) GenerateAgent(ctx context.Context, wsID, runtimeID uuid.UUID, prompt string) (protocol.GenerateAgentResponse, error) {
	if strings.TrimSpace(prompt) == "" || utf8.RuneCountInString(prompt) > 8000 {
		return protocol.GenerateAgentResponse{}, ErrValidation{Field: "prompt", Message: "expected 1 to 8000 characters"}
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
