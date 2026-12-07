package protocol

import (
	"time"

	"github.com/google/uuid"
)

// RunContextReceipt is a secret-free summary of the context a run was handed at claim time.
// It never carries run tokens, environment or header values, CLI argument strings, MCP
// commands/URLs, or project resource locations.
type RunContextReceipt struct {
	SynthesisSequence  int64                     `json:"synthesis_sequence,omitempty"`
	ChildDeliveries    []string                  `json:"child_deliveries,omitempty"`
	RecordedAt         time.Time                 `json:"recorded_at"`
	Execution          RunContextExecution       `json:"execution"`
	Issue              *RunContextIssue          `json:"issue"`
	Project            *RunContextProject        `json:"project"`
	WorkflowStep       *RunContextWorkflowStep   `json:"workflow_step"`
	Squad              *RunContextSquad          `json:"squad"`
	Skills             []RunContextSkill         `json:"skills"`
	MCPServers         []RunContextMCPServer     `json:"mcp_servers"`
	BundledInputsCount int                       `json:"bundled_inputs_count"`
	InputsTruncated    bool                      `json:"inputs_truncated"`
	DaemonAck          *RunContextDaemonAck      `json:"daemon_ack"`
	PreviousFailure    *PreviousRunFailure       `json:"previous_failure,omitempty"`
	Verification       []VerificationCheckResult `json:"verification,omitempty"`
}

type RunContextExecution struct {
	RunMode          string   `json:"run_mode"`
	Model            string   `json:"model"`
	ThinkingLevel    string   `json:"thinking_level"`
	HasInstructions  bool     `json:"has_instructions"`
	SessionRequested bool     `json:"session_requested"`
	CustomArgsCount  int      `json:"custom_args_count"`
	EnvVarKeys       []string `json:"env_var_keys"`
}

type RunContextIssue struct {
	ReviewRoundIDs []string `json:"review_round_ids,omitempty"`
	ReviewRoundID  string   `json:"review_round_id,omitempty"`
	SpecSHA        string   `json:"spec_sha,omitempty"`
	Identifier     string   `json:"identifier"`
	Title          string   `json:"title"`
	StatusKey      string   `json:"status_key"`
	Priority       string   `json:"priority"`
}

type RunContextProject struct {
	ID        uuid.UUID                   `json:"id"`
	Name      string                      `json:"name"`
	Resources []RunContextProjectResource `json:"resources"`
}

type RunContextProjectResource struct {
	ID    uuid.UUID `json:"id"`
	Kind  string    `json:"kind"`
	Label string    `json:"label"`
	Mode  string    `json:"mode"`
}

type RunContextWorkflowStep struct {
	StatusKey       string `json:"status_key"`
	HasInstructions bool   `json:"has_instructions"`
	NextStatusKey   string `json:"next_status_key"`
	BackStatusKey   string `json:"back_status_key"`
}

type RunContextSquad struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Mode            string    `json:"mode"`
	Role            string    `json:"role"`
	IsGuest         bool      `json:"is_guest"`
	HasInstructions bool      `json:"has_instructions"`
	MemberCount     int       `json:"member_count"`
}

type RunContextSkill struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	FileCount int       `json:"file_count"`
}

type RunContextMCPServer struct {
	Name       string   `json:"name"`
	Scope      string   `json:"scope"`     // "workspace" or "agent_private"
	Transport  string   `json:"transport"` // "stdio", "http", or "sse"
	EnvKeys    []string `json:"env_keys"`
	HeaderKeys []string `json:"header_keys"`
}

// RunContextDaemonAck records what the daemon reported when it started the run.
type RunContextDaemonAck struct {
	ReceivedAt        time.Time `json:"received_at"`
	WorkspaceStrategy string    `json:"workspace_strategy"` // "scratch", "repo_worktree", "local_in_place", "local_worktree", "docker_worktree", or "chat"
	WorktreeBranch    string    `json:"worktree_branch"`
	StagedSkillCount  int       `json:"staged_skill_count"`
	SessionResumed    bool      `json:"session_resumed"`
}

// RunContextAck is the daemon's report of how it prepared a run, sent with StartRun.
type RunContextAck struct {
	WorkspaceStrategy string `json:"workspace_strategy"`
	WorktreeBranch    string `json:"worktree_branch,omitempty"`
	StagedSkillCount  int    `json:"staged_skill_count"`
	SessionResumed    bool   `json:"session_resumed"`
}
