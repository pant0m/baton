package protocol

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	RPCBrowseDirs     = "fs.list_dirs"
	RPCScanSkills     = "skills.scan"
	RPCReadSkill      = "skills.read"
	RPCGenerateAgent  = "agent.generate"
	RPCListModels     = "models.list"
	RPCProviderStatus = "providers.status"
)

// RuntimeTarget identifies one connected daemon generation. The server routes
// RPC calls by it and drops replies from a replaced generation.
type RuntimeTarget struct {
	WorkspaceID uuid.UUID
	OwnerUserID uuid.UUID
	RuntimeID   uuid.UUID
	Generation  int64
}

// Daemon RPC transport errors. They live here so the websocket hub that
// raises them and the services that interpret them share one sentinel without
// the service layer importing the transport.
var (
	ErrRuntimeOffline = errors.New("runtime is offline")
	ErrRPCTimeout     = errors.New("daemon RPC timed out")
)

type RPCRequestPayload struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type RPCResponsePayload struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type BrowseDirsRequest struct {
	Path string `json:"path,omitempty"` // Empty selects the default root.
}

type DirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type BrowseDirsResponse struct {
	CurrentPath string     `json:"current_path"`
	ParentPath  string     `json:"parent_path"`
	HomePath    string     `json:"home_path"`
	Entries     []DirEntry `json:"entries"`
	Truncated   bool       `json:"truncated"`
	IsGitRepo   bool       `json:"is_git_repo,omitempty"`
}

type LocalSkillCandidate struct {
	CandidateID string `json:"candidate_id"` // Opaque and bound to the runtime generation.
	Name        string `json:"name"`
	Description string `json:"description"`
	FileCount   int    `json:"file_count"`
	TotalBytes  int64  `json:"total_bytes"`
	Source      string `json:"source,omitempty"`
}

type ScanSkillsResponse struct {
	Skills []LocalSkillCandidate `json:"skills"`
}

type ReadSkillRequest struct {
	CandidateID string `json:"candidate_id"`
}

type ReadSkillResponse struct {
	Skill SkillBundle `json:"skill"`
}

type SkillCatalogHint struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
}

// AgentBuilderTurn is one earlier message of a draft conversation. Role is "user" or "assistant".
type AgentBuilderTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type AgentConversationStarter struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

// The fields added after the first release are optional on the wire: older daemons ignore them in
// requests and leave them out of responses.
type GenerateAgentRequest struct {
	Prompt         string             `json:"prompt"`
	ExistingSkills []SkillCatalogHint `json:"existing_skills"`
	// CurrentDraft is set when the prompt asks to revise an earlier draft, including the user's manual edits.
	CurrentDraft *AgentDraft `json:"current_draft,omitempty"`
	// History holds the conversation before Prompt, oldest first.
	History []AgentBuilderTurn `json:"history,omitempty"`
	// AvailableModels lists the runtime's model IDs a draft may choose from. When the server sends none,
	// the daemon lists its own.
	AvailableModels []string `json:"available_models,omitempty"`
}

type AgentDraft struct {
	Name                 string                     `json:"name"`
	Description          string                     `json:"description"`
	Instructions         string                     `json:"instructions"`
	SuggestedSkillIDs    []uuid.UUID                `json:"suggested_skill_ids"`
	Model                string                     `json:"model,omitempty"`
	Visibility           string                     `json:"visibility,omitempty"`
	ConversationStarters []AgentConversationStarter `json:"conversation_starters,omitempty"`
}

type GenerateAgentResponse struct {
	Name                 string                     `json:"name"`
	Description          string                     `json:"description"`
	Instructions         string                     `json:"instructions"`
	SuggestedSkillIDs    []uuid.UUID                `json:"suggested_skill_ids"`
	Model                string                     `json:"model,omitempty"`
	Visibility           string                     `json:"visibility,omitempty"`
	ConversationStarters []AgentConversationStarter `json:"conversation_starters,omitempty"`
	// Reply tells the user what changed in the draft, or asks a clarifying question.
	Reply string `json:"reply,omitempty"`
}

type RuntimeModel struct {
	ID            string `json:"id"`
	Provider      string `json:"provider"`
	ModelID       string `json:"model_id"`
	Name          string `json:"name"`
	Reasoning     bool   `json:"reasoning"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	// ThinkingLevels lists the Baton thinking levels the model accepts. Empty
	// means the CLI did not say, so every level stays selectable.
	ThinkingLevels []string `json:"thinking_levels,omitempty"`
}

// ListModelsRequest asks the executor for a runtime's models. Refresh skips its cached answer.
type ListModelsRequest struct {
	Refresh bool `json:"refresh,omitempty"`
}

type ListModelsResponse struct {
	DefaultModel string         `json:"default_model,omitempty"`
	Models       []RuntimeModel `json:"models"`
	// Unavailable lists models the CLI names but cannot run on this machine, with the CLI's
	// reason. They never appear in Models, so a client that reads only Models never offers them.
	Unavailable []UnavailableModel `json:"unavailable,omitempty"`
}

type UnavailableModel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

// RuntimeProviderStatus reports whether a runtime can authenticate to one provider.
// It never carries credentials; Reason is a short machine code.
type RuntimeProviderStatus struct {
	Provider   string     `json:"provider"`
	Status     string     `json:"status"`              // "ready", "not_ready", "invalid", "unknown"
	AuthType   string     `json:"auth_type,omitempty"` // "oauth", "api_key", "env"
	Reason     string     `json:"reason,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	ModelCount int        `json:"model_count"`
}

type ProviderStatusResponse struct {
	CheckedAt    time.Time               `json:"checked_at"`
	DefaultModel string                  `json:"default_model,omitempty"`
	Providers    []RuntimeProviderStatus `json:"providers"`
}

const RPCReadyPullRequest = "git.ready_pull_request"

type ReadyPullRequestRequest struct {
	URL      string            `json:"url,omitempty"`
	Provider string            `json:"provider"`
	Repo     string            `json:"repo"`
	Number   int32             `json:"number"`
	Env      map[string]string `json:"env,omitempty"`
}
type ReadyPullRequestResponse struct {
	Ready bool `json:"ready"`
}
