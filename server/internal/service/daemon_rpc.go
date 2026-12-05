package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	IsRuntimeSharedWith(context.Context, db.IsRuntimeSharedWithParams) (bool, error)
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

// requireRuntimeUse refuses an interactive RPC when the request's viewer may not use the runtime, before the
// request reaches the machine.
func (s *DaemonRPCService) requireRuntimeUse(ctx context.Context, wsID, runtimeID uuid.UUID) error {
	row, err := s.q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: wsID, ID: runtimeID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRuntimeNotFound
	case err != nil:
		return fmt.Errorf("read runtime for use: %w", err)
	}
	viewer, _ := ViewerFromContext(ctx)
	usable, err := runtimeUsable(ctx, s.q, row, viewer)
	if err != nil {
		return err
	}
	if !usable {
		return ErrRuntimeNotShared
	}
	return nil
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
	if err := s.requireRuntimeUse(ctx, wsID, runtimeID); err != nil {
		return protocol.BrowseDirsResponse{Entries: []protocol.DirEntry{}}, err
	}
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
	if err := s.requireRuntimeUse(ctx, wsID, runtimeID); err != nil {
		return protocol.ScanSkillsResponse{}, err
	}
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
	if err := s.requireRuntimeUse(ctx, wsID, runtimeID); err != nil {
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

const (
	maxDraftPromptRunes          = 8000
	maxDraftHistoryTurns         = 12
	maxDraftHistoryRunes         = 4000
	maxDraftConversationStarters = 3
	maxDraftReplyRunes           = 2000
	maxDraftModelChoices         = 200
	// draftModelsWait bounds how long a draft waits for a runtime whose model list is not cached yet.
	draftModelsWait = 10 * time.Second
)

// GenerateAgentInput is one message of a draft conversation.
type GenerateAgentInput struct {
	Prompt string
	// CurrentDraft is the draft as it stands in the editor, including manual edits. It is nil for the first message.
	CurrentDraft *protocol.AgentDraft
	// History holds the earlier messages, oldest first.
	History []protocol.AgentBuilderTurn
}

// GenerateAgent asks the runtime for a new draft, or for a revision of in.CurrentDraft when it is set.
// The daemon's name, description and instructions must be valid. Its other fields are sanitized: a model must
// come from the runtime's model list, and an empty or invalid model, visibility or starter list keeps the current
// draft's value, so neither a model's slip nor an older daemon that omits these fields clears a manual choice.
func (s *DaemonRPCService) GenerateAgent(ctx context.Context, wsID, runtimeID uuid.UUID, in GenerateAgentInput) (protocol.GenerateAgentResponse, error) {
	if strings.TrimSpace(in.Prompt) == "" || utf8.RuneCountInString(in.Prompt) > maxDraftPromptRunes {
		return protocol.GenerateAgentResponse{}, ErrValidation{Field: "prompt", Message: "expected 1 to 8000 characters"}
	}
	history, err := validateDraftHistory(in.History)
	if err != nil {
		return protocol.GenerateAgentResponse{}, err
	}
	if in.CurrentDraft != nil {
		if err := validateCurrentDraft(in.CurrentDraft); err != nil {
			return protocol.GenerateAgentResponse{}, err
		}
	}
	if err := s.requireRuntimeUse(ctx, wsID, runtimeID); err != nil {
		return protocol.GenerateAgentResponse{}, err
	}
	rows, err := s.q.ListSkillCatalogHints(ctx, wsID)
	if err != nil {
		return protocol.GenerateAgentResponse{}, fmt.Errorf("list skills for agent draft: %w", err)
	}
	req := protocol.GenerateAgentRequest{Prompt: strings.TrimSpace(in.Prompt), ExistingSkills: make([]protocol.SkillCatalogHint, 0, len(rows)), History: history}
	allowed := make(map[uuid.UUID]struct{}, len(rows))
	for _, row := range rows {
		req.ExistingSkills = append(req.ExistingSkills, protocol.SkillCatalogHint{ID: row.ID, Name: row.Name, Description: row.Description})
		allowed[row.ID] = struct{}{}
	}
	current := protocol.AgentDraft{Visibility: AgentVisibilityWorkspace}
	if in.CurrentDraft != nil {
		draft := *in.CurrentDraft
		draft.SuggestedSkillIDs = make([]uuid.UUID, 0, min(len(in.CurrentDraft.SuggestedSkillIDs), len(rows)))
		seen := make(map[uuid.UUID]struct{}, len(in.CurrentDraft.SuggestedSkillIDs))
		for _, id := range in.CurrentDraft.SuggestedSkillIDs {
			if _, ok := allowed[id]; !ok {
				continue
			}
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				draft.SuggestedSkillIDs = append(draft.SuggestedSkillIDs, id)
			}
		}
		req.CurrentDraft = &draft
		current = draft
		if current.Visibility == "" {
			current.Visibility = AgentVisibilityWorkspace
		}
	}
	models := s.draftModelIDs(ctx, wsID, runtimeID)
	req.AvailableModels = models[:min(len(models), maxDraftModelChoices)]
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
	out.Model = s.resolveDraftModel(ctx, wsID, runtimeID, out.Model, current.Model, models)
	if out.Visibility != AgentVisibilityWorkspace && out.Visibility != AgentVisibilityMembers && out.Visibility != AgentVisibilityPrivate {
		out.Visibility = current.Visibility
	}
	out.ConversationStarters = resolveDraftStarters(out.ConversationStarters, current.ConversationStarters)
	out.Reply = sanitizeDraftReply(out.Reply)
	return out, nil
}

// draftModelIDs reads the runtime's model IDs through the shared models cache, waiting a bounded time when
// nothing is cached. It returns nil when the list is unavailable.
func (s *DaemonRPCService) draftModelIDs(ctx context.Context, wsID, runtimeID uuid.UUID) []string {
	ctx, cancel := context.WithTimeout(ctx, draftModelsWait)
	defer cancel()
	out, err := s.RuntimeModels(ctx, wsID, runtimeID, false)
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(out.Models))
	for _, model := range out.Models {
		ids = append(ids, model.ID)
	}
	return ids
}

// resolveDraftModel accepts a proposed model only when the runtime lists it. Anything else keeps the current
// draft's model, which the user may have typed by hand.
func (s *DaemonRPCService) resolveDraftModel(ctx context.Context, wsID, runtimeID uuid.UUID, proposed, current string, known []string) string {
	proposed = strings.TrimSpace(proposed)
	if proposed == "" || proposed == current {
		return current
	}
	if err := validateAgentInput(&AgentInput{Model: &proposed}); err != nil {
		return current
	}
	if known == nil {
		// The list was not cached before the call. The probe that lookup started has usually finished by now.
		known = s.draftModelIDs(ctx, wsID, runtimeID)
	}
	if slices.Contains(known, proposed) {
		return proposed
	}
	return current
}

// resolveDraftStarters keeps the first valid starters the daemon returned. When none are valid, the current
// draft's starters stay.
func resolveDraftStarters(proposed, current []protocol.AgentConversationStarter) []protocol.AgentConversationStarter {
	starters := make([]protocol.AgentConversationStarter, 0, maxDraftConversationStarters)
	for _, starter := range proposed {
		if len(starters) == maxDraftConversationStarters {
			break
		}
		normalized, err := validateConversationStarters([]ConversationStarter{ConversationStarter(starter)})
		if err == nil {
			starters = append(starters, protocol.AgentConversationStarter(normalized[0]))
		}
	}
	if len(starters) == 0 {
		return current
	}
	return starters
}

// sanitizeDraftReply removes control characters other than line breaks and tabs and shortens a long reply.
func sanitizeDraftReply(reply string) string {
	reply = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, reply))
	if utf8.RuneCountInString(reply) > maxDraftReplyRunes {
		reply = strings.TrimSpace(string([]rune(reply)[:maxDraftReplyRunes]))
	}
	return reply
}

func validateDraftHistory(history []protocol.AgentBuilderTurn) ([]protocol.AgentBuilderTurn, error) {
	if len(history) > maxDraftHistoryTurns {
		return nil, ErrValidation{Field: "history", Message: fmt.Sprintf("at most %d earlier messages are allowed", maxDraftHistoryTurns)}
	}
	turns := make([]protocol.AgentBuilderTurn, 0, len(history))
	for _, turn := range history {
		if turn.Role != "user" && turn.Role != "assistant" {
			return nil, ErrValidation{Field: "history", Message: "each message role must be user or assistant"}
		}
		text := strings.TrimSpace(turn.Text)
		if text == "" || utf8.RuneCountInString(text) > maxDraftHistoryRunes {
			return nil, ErrValidation{Field: "history", Message: fmt.Sprintf("each message must be 1 to %d characters", maxDraftHistoryRunes)}
		}
		turns = append(turns, protocol.AgentBuilderTurn{Role: turn.Role, Text: text})
	}
	return turns, nil
}

// validateCurrentDraft applies the agent field limits to a draft under revision. Its text fields may be empty
// because the user can clear them before asking for a revision.
func validateCurrentDraft(draft *protocol.AgentDraft) error {
	if strings.ContainsFunc(draft.Name, unicode.IsControl) || utf8.RuneCountInString(strings.TrimSpace(draft.Name)) > maxDisplayNameRunes {
		return ErrValidation{Field: "current_draft.name", Message: fmt.Sprintf("name must be at most %d characters and contain no control characters", maxDisplayNameRunes)}
	}
	draft.Name = strings.TrimSpace(draft.Name)
	draft.Model = strings.TrimSpace(draft.Model)
	in := AgentInput{Description: &draft.Description, Instructions: &draft.Instructions, Model: &draft.Model}
	if err := validateAgentInput(&in); err != nil {
		return currentDraftError(err)
	}
	if draft.Visibility != "" && draft.Visibility != AgentVisibilityWorkspace && draft.Visibility != AgentVisibilityMembers && draft.Visibility != AgentVisibilityPrivate {
		return ErrValidation{Field: "current_draft.visibility", Message: "visibility must be workspace, members, or private"}
	}
	if len(draft.ConversationStarters) > maxDraftConversationStarters {
		return ErrValidation{Field: "current_draft.conversation_starters", Message: fmt.Sprintf("at most %d conversation starters are allowed", maxDraftConversationStarters)}
	}
	starters := make([]ConversationStarter, len(draft.ConversationStarters))
	for i, starter := range draft.ConversationStarters {
		starters[i] = ConversationStarter(starter)
	}
	normalized, err := validateConversationStarters(starters)
	if err != nil {
		return currentDraftError(err)
	}
	draft.ConversationStarters = make([]protocol.AgentConversationStarter, len(normalized))
	for i, starter := range normalized {
		draft.ConversationStarters[i] = protocol.AgentConversationStarter(starter)
	}
	return nil
}

func currentDraftError(err error) error {
	var invalid ErrValidation
	if errors.As(err, &invalid) {
		invalid.Field = "current_draft." + invalid.Field
		return invalid
	}
	return err
}
