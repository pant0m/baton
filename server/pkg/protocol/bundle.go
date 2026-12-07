package protocol

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type RuntimeCapabilities struct {
	LocalWorktree bool `json:"local_worktree,omitempty"`
	// MidRunInput reports that the runtime's CLI can accept acknowledged input during a run.
	MidRunInput   bool `json:"mid_run_input,omitempty"`
	DockerSandbox bool `json:"docker_sandbox,omitempty"`
}

type RegisterRuntimeSpec struct {
	ProviderStatus string              `json:"provider_status,omitempty"`
	CLIKind        string              `json:"cli_kind"`
	CLIVersion     string              `json:"cli_version"`
	MaxConcurrency int                 `json:"max_concurrency"`
	Capabilities   RuntimeCapabilities `json:"capabilities,omitzero"`
}

type RegisterRequest struct {
	MachineID          string                `json:"machine_id"`
	MachineName        string                `json:"machine_name"`
	BootID             uuid.UUID             `json:"boot_id"`
	DaemonSecret       string                `json:"daemon_secret"`
	ExpectedGeneration *int64                `json:"expected_generation,omitempty"`
	Runtimes           []RegisterRuntimeSpec `json:"runtimes"`
}

type RegisteredRuntime struct {
	ID              uuid.UUID           `json:"id"`
	WorkspaceID     uuid.UUID           `json:"workspace_id"`
	MachineID       string              `json:"machine_id"`
	MachineName     string              `json:"machine_name"`
	CLIKind         string              `json:"cli_kind"`
	CLIVersion      string              `json:"cli_version"`
	MaxConcurrency  int                 `json:"max_concurrency"`
	Capabilities    RuntimeCapabilities `json:"capabilities"`
	BootID          uuid.UUID           `json:"boot_id"`
	Generation      int64               `json:"generation"`
	Online          bool                `json:"online"`
	LastHeartbeatAt time.Time           `json:"last_heartbeat_at"`
}

type RegisterResponse struct {
	MachineID string              `json:"machine_id"`
	Runtimes  []RegisteredRuntime `json:"runtimes"`
}

type ClaimRequest struct {
	RuntimeID    uuid.UUID `json:"runtime_id"`
	Generation   int64     `json:"generation"`
	Capabilities []string  `json:"capabilities,omitempty"`
}

// MaxClaimBundleBytes bounds the encoded JSON body of a successful claim.
const MaxClaimBundleBytes = 64 << 20

const BranchModelTask = "task"

// RunExecutionBundle contains credentials and must be served with Cache-Control: no-store.
type ChildFailure struct {
	Identifier string    `json:"identifier"`
	RunID      uuid.UUID `json:"run_id"`
	Reason     string    `json:"reason"`
}

type RelatedIssue struct {
	DeliveredAt     time.Time `json:"delivered_at,omitzero"`
	DeliveryRunID   uuid.UUID `json:"delivery_run_id,omitzero"`
	HeadSHA         string    `json:"head_sha,omitempty"`
	DeliveredBranch string    `json:"delivered_branch,omitempty"`
	EmptyDelivery   bool      `json:"empty_delivery,omitempty"`
	Uncertain       bool      `json:"uncertain,omitempty"`
	ID              uuid.UUID `json:"id"`
	Identifier      string    `json:"identifier"`
}

type TaskRelationships struct {
	Parent                *RelatedIssue  `json:"parent,omitempty"`
	FinishedChildren      []RelatedIssue `json:"finished_children,omitempty"`
	FinishedPrerequisites []RelatedIssue `json:"finished_prerequisites,omitempty"`
	SquadAssigned         bool           `json:"squad_assigned,omitempty"`
	Responsible           bool           `json:"responsible,omitempty"`
}

type RunExecutionBundle struct {
	SynthesisSequence      int64                  `json:"-"`
	ChildDeliveries        []string               `json:"-"`
	TaskRelationships      *TaskRelationships     `json:"task_relationships,omitempty"`
	BranchModel            string                 `json:"branch_model,omitempty"`
	Run                    RunDescriptor          `json:"run"`
	RunToken               string                 `json:"run_token"`
	RunTokenExpiresAt      time.Time              `json:"run_token_expires_at"`
	Issue                  IssueSnapshot          `json:"issue,omitzero"`
	Project                *ProjectSnapshot       `json:"project"`
	Agent                  AgentExecutionConfig   `json:"agent"`
	Skills                 []SkillBundle          `json:"skills"`
	SkillRefs              []SkillRef             `json:"skill_refs,omitempty"`
	PlatformInstructions   *PlatformInstructions  `json:"platform_instructions,omitempty"`
	Plugins                []PluginBundle         `json:"plugins,omitempty"`
	WorkspaceMCPServers    []MCPServerConfig      `json:"workspace_mcp_servers"`
	AgentPrivateMCPServers []MCPServerConfig      `json:"agent_private_mcp_servers"`
	WorkflowStep           *WorkflowStepSnapshot  `json:"workflow_step,omitempty"`
	Squad                  *SquadBriefingSnapshot `json:"squad,omitempty"`
	Inputs                 []RunInputSnapshot     `json:"inputs,omitempty"`
	Chat                   *ChatExecutionSnapshot `json:"chat,omitempty"`
	UserAboutMe            string                 `json:"user_about_me,omitempty"`
	UserTimezone           string                 `json:"user_timezone,omitempty"`
	ChildFailure           *ChildFailure          `json:"child_failure,omitempty"`
	JoinedChildren         []JoinedChildSnapshot  `json:"joined_children,omitempty"`
	Verification           *VerificationPolicy    `json:"verification,omitempty"`
	// DoneChecks are the issue's own checks; they run with Verification and block completion.
	DoneChecks []VerificationCheck `json:"done_checks,omitempty"`
	// DoneCheckBaseline asks the executor to run DoneChecks once before the agent starts.
	DoneCheckBaseline bool                `json:"done_check_baseline,omitempty"`
	AddCoAuthoredBy   bool                `json:"add_co_authored_by,omitempty"`
	PreviousFailure   *PreviousRunFailure `json:"previous_failure,omitempty"`
}

// PreviousRunFailure is the check failure of the issue's previous run, given to
// the next run so it starts from what went wrong.
type PreviousRunFailure struct {
	RunID        uuid.UUID                 `json:"run_id"`
	Repeated     bool                      `json:"repeated,omitempty"`
	Checks       []VerificationCheckResult `json:"checks"`
	ChangedFiles []string                  `json:"changed_files,omitempty"`
}

type VerificationCheck struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	When           string `json:"when,omitempty"`
	// PassedAtBaseline marks an issue done check that already passed before the first run started.
	PassedAtBaseline bool `json:"passed_at_baseline,omitempty"`
}

type VerificationPolicy struct {
	Checks            []VerificationCheck `json:"checks"`
	MaxRepairAttempts int                 `json:"max_repair_attempts,omitempty"`
	BlockOnFailure    bool                `json:"block_on_failure,omitempty"`
}

type VerificationCheckResult struct {
	Name          string `json:"name"`
	Passed        bool   `json:"passed"`
	ExitCode      int    `json:"exit_code"`
	DurationMS    int64  `json:"duration_ms"`
	Attempt       int    `json:"attempt"`
	OutputSnippet string `json:"output_snippet,omitempty"`
	// Source is VerificationSourceIssue for an issue's done checks and empty otherwise.
	Source string `json:"source,omitempty"`
	// Baseline marks a done check run before the agent started.
	Baseline bool `json:"baseline,omitempty"`
}

const VerificationSourceIssue = "issue"

type PluginBundle struct {
	ID           uuid.UUID       `json:"id"`
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	ManifestJSON json.RawMessage `json:"manifest_json,omitempty"`
	HooksJSON    json.RawMessage `json:"hooks_json,omitempty"`
	MCPJSON      json.RawMessage `json:"mcp_json,omitempty"`
	Files        []SkillFile     `json:"files"`
}

type JoinedChildSnapshot struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	StatusKey  string    `json:"status_key"`
	Category   string    `json:"category"`
}

type RunDescriptor struct {
	ID              uuid.UUID  `json:"id"`
	WorkspaceID     uuid.UUID  `json:"workspace_id"`
	Scope           string     `json:"scope,omitempty"` // "issue" or "chat"
	IssueID         uuid.UUID  `json:"issue_id,omitempty,omitzero"`
	ChatID          *uuid.UUID `json:"chat_id,omitempty"`
	AgentID         uuid.UUID  `json:"agent_id"`
	RuntimeID       uuid.UUID  `json:"runtime_id"`
	SquadID         *uuid.UUID `json:"squad_id,omitempty"`
	IsGuest         bool       `json:"is_guest,omitempty"`
	WorkflowStep    string     `json:"workflow_step,omitempty"`
	RunMode         string     `json:"run_mode,omitempty"` // "json" or "rpc"
	Attempt         int        `json:"attempt"`
	TriggerKind     string     `json:"trigger_kind"`
	WakeupID        *uuid.UUID `json:"wakeup_id,omitempty"`
	Generation      int64      `json:"generation"`
	SessionID       string     `json:"session_id,omitempty"`
	RouteIndex      int        `json:"route_index,omitempty"`
	RoutedFromRunID *uuid.UUID `json:"routed_from_run_id,omitempty"`
	RouteReason     string     `json:"route_reason,omitempty"`
	EffectiveModel  string     `json:"effective_model,omitempty"`
}

type WorkflowStepSnapshot struct {
	WorkflowID    uuid.UUID `json:"workflow_id"`
	StatusKey     string    `json:"status_key"`
	Instructions  string    `json:"instructions,omitempty"`
	NextStatusKey string    `json:"next_status_key,omitempty"`
	BackStatusKey string    `json:"back_status_key,omitempty"`
}

type SquadBriefingSnapshot struct {
	ID              uuid.UUID             `json:"id"`
	Name            string                `json:"name"`
	Mode            string                `json:"mode"` // "leader_dispatch" or "direct_handoff"
	Role            string                `json:"role"` // "leader" or "member"
	RoleDescription string                `json:"role_description,omitempty"`
	Instructions    string                `json:"instructions,omitempty"`
	IsGuest         bool                  `json:"is_guest,omitempty"`
	LeaderAgentID   uuid.UUID             `json:"leader_agent_id"`
	Members         []SquadMemberSnapshot `json:"members"`
}

type SquadMemberSnapshot struct {
	MemberType string    `json:"member_type"` // "agent" or "member"
	MemberID   uuid.UUID `json:"member_id"`
	Name       string    `json:"name"`
	Role       string    `json:"role,omitempty"`
	IsLeader   bool      `json:"is_leader,omitempty"`
}

type RunInputSnapshot struct {
	ID         uuid.UUID `json:"id"`
	Kind       string    `json:"kind"`
	AuthorType string    `json:"author_type"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

const ChatIssueCreationToolScope = "chat_issue_creation"

type ChatExecutionSnapshot struct {
	ID                 uuid.UUID            `json:"id"`
	Title              string               `json:"title"`
	Visibility         string               `json:"visibility,omitempty"` // "private" or "workspace"
	AutoMode           bool                 `json:"auto_mode,omitempty"`
	IssueCreation      bool                 `json:"issue_creation,omitempty"`
	DocumentDiscussion bool                 `json:"document_discussion,omitempty"`
	SuggestFollowUps   bool                 `json:"suggest_follow_ups,omitempty"`
	OpeningAlreadySent bool                 `json:"opening_already_sent,omitempty"`
	TurnSeq            int64                `json:"turn_seq"`
	TriggerMessageID   uuid.UUID            `json:"trigger_message_id"`
	TriggerBody        string               `json:"trigger_body"`
	TriggerAttachments []AttachmentSnapshot `json:"trigger_attachments,omitempty"`
	History            []ChatHistoryMessage `json:"history,omitempty"`
	Delta              []ChatHistoryMessage `json:"delta,omitempty"`
	SessionSynced      bool                 `json:"session_synced,omitempty"`
	ContextItems       []ChatContextItem    `json:"context_items,omitempty"`
	RequestedSkill     *SkillBundle         `json:"requested_skill,omitempty"`
	RequestedSkillRef  *SkillRef            `json:"requested_skill_ref,omitempty"`
}

// SetupContextResponse describes the workspace onboarding state returned to a
// short-lived daemon setup token (`bat_setup_`) so an AI coding assistant can
// skip steps that are already complete.
type SetupContextResponse struct {
	WorkspaceID        uuid.UUID `json:"workspace_id"`
	WorkspaceSlug      string    `json:"workspace_slug"`
	WorkspaceName      string    `json:"workspace_name"`
	ServerURL          string    `json:"server_url"`
	AppURL             string    `json:"app_url"`
	InstallScriptURL   string    `json:"install_script_url"`
	OnlineRuntimeCount int       `json:"online_runtime_count"`
	SupportedCLIs      []string  `json:"supported_clis"`
	ExpiresAt          time.Time `json:"expires_at"`
}

// SetupExchangeRequest exchanges a single-use daemon setup token for a
// long-lived daemon personal access token.
type SetupExchangeRequest struct {
	MachineName string `json:"machine_name,omitempty"`
}

// SetupExchangeResponse carries the newly minted daemon PAT and workspace target.
type SetupExchangeResponse struct {
	Token         string     `json:"token"`
	TokenPrefix   string     `json:"token_prefix"`
	ExpiresAt     *time.Time `json:"expires_at"`
	WorkspaceID   uuid.UUID  `json:"workspace_id"`
	WorkspaceSlug string     `json:"workspace_slug"`
	WorkspaceName string     `json:"workspace_name"`
	ServerURL     string     `json:"server_url"`
	AppURL        string     `json:"app_url"`
}

type ChatContextItem struct {
	Kind    string `json:"kind"` // agent, squad, member, issue, project, workflow
	ID      string `json:"id"`
	Label   string `json:"label"`
	Summary string `json:"summary,omitempty"`
}

type ChatHistoryMessage struct {
	TurnSeq     int64                `json:"turn_seq"`
	Role        string               `json:"role"` // "user" or "assistant"
	AuthorName  string               `json:"author_name"`
	Body        string               `json:"body"`
	Steered     bool                 `json:"steered,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
	Attachments []AttachmentSnapshot `json:"attachments,omitempty"`
}

type IssueDeltaComment struct {
	IssueSeq   int64     `json:"issue_seq"`
	AuthorType string    `json:"author_type"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

type PeerExecutionContext struct {
	AskID           uuid.UUID `json:"ask_id"`
	Kind            string    `json:"kind"` // "ask" or "reply"
	AskerAgentName  string    `json:"asker_agent_name,omitempty"`
	TargetAgentName string    `json:"target_agent_name,omitempty"`
	QuestionBody    string    `json:"question_body"`
	ReplyBody       string    `json:"reply_body,omitempty"`
	Status          string    `json:"status,omitempty"`
	Resolution      string    `json:"resolution,omitempty"`
}

type IssueSnapshot struct {
	Documents      []ChatContextItem `json:"documents,omitempty"`
	DeliveryStatus string            `json:"delivery_status,omitempty"`
	// NoBlockedStatus is set when the issue's workflow has no `blocked` step. It is the
	// negative so that a bundle from a server that does not send it reads as before.
	NoBlockedStatus      bool                  `json:"no_blocked_status,omitempty"`
	DirectAssignee       bool                  `json:"direct_assignee,omitempty"`
	AcceptanceCriteria   string                `json:"acceptance_criteria,omitempty"`
	ReviewFeedbackSynced bool                  `json:"review_feedback_synced,omitempty"`
	ReviewRoundIDs       []string              `json:"-"`
	ReviewFeedbackDelta  string                `json:"review_feedback_delta,omitempty"`
	ReviewRoundID        uuid.UUID             `json:"-"`
	ReviewFeedback       string                `json:"review_feedback,omitempty"`
	ID                   uuid.UUID             `json:"id"`
	Identifier           string                `json:"identifier"`
	Title                string                `json:"title"`
	Description          string                `json:"description"`
	StatusKey            string                `json:"status_key"`
	Priority             string                `json:"priority"`
	ProjectID            *uuid.UUID            `json:"project_id"`
	ParentID             *uuid.UUID            `json:"parent_id"`
	SessionSynced        bool                  `json:"session_synced,omitempty"`
	DescriptionChanged   bool                  `json:"description_changed,omitempty"`
	PreviousStatusKey    string                `json:"previous_status_key,omitempty"`
	Comments             []IssueDeltaComment   `json:"comments,omitempty"`
	DeltaComments        []IssueDeltaComment   `json:"delta_comments,omitempty"`
	PeerContext          *PeerExecutionContext `json:"peer_context,omitempty"`
	ContinuationSummary  string                `json:"continuation_summary,omitempty"`
	ContinuationHop      int                   `json:"continuation_hop,omitempty"`
}

type ProjectSnapshot struct {
	ID        uuid.UUID                 `json:"id"`
	Name      string                    `json:"name"`
	Resources []ProjectResourceSnapshot `json:"resources"`
}

type ProjectResourceSnapshot struct {
	ID                 uuid.UUID           `json:"id"`
	Kind               string              `json:"kind"` // repository or local_directory
	Label              string              `json:"label"`
	Position           int32               `json:"position"`
	URL                string              `json:"url,omitempty"`
	GitRef             string              `json:"git_ref,omitempty"`
	MachineID          string              `json:"machine_id,omitempty"`
	Path               string              `json:"path,omitempty"`
	Mode               string              `json:"mode,omitempty"`
	DockerImage        string              `json:"docker_image,omitempty"`
	AutoPR             bool                `json:"auto_pr,omitempty"`
	BaseBranch         string              `json:"base_branch,omitempty"`
	VerificationPolicy *VerificationPolicy `json:"verification_policy,omitempty"`
}

type AgentExecutionConfig struct {
	ID                 uuid.UUID         `json:"id"`
	Name               string            `json:"name"`
	Instructions       string            `json:"instructions"`
	Model              string            `json:"model"`
	ThinkingLevel      string            `json:"thinking_level"`
	EnvVars            map[string]string `json:"env_vars"`
	CustomArgs         []string          `json:"custom_args"`
	MaxRunTokens       *int64            `json:"max_run_tokens,omitempty"`
	MaxRunCostUSD      *float64          `json:"max_run_cost_usd,omitempty"`
	DoomLoopProtection bool              `json:"doom_loop_protection"`
	IsChiefOfStaff     bool              `json:"is_chief_of_staff,omitempty"`
}

type SkillBundle struct {
	ID          uuid.UUID         `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Content     string            `json:"content"`
	Files       []SkillFileBundle `json:"files"`
	Source      string            `json:"source,omitempty"`
	ContentHash string            `json:"content_hash,omitempty"`
	SizeBytes   int64             `json:"size_bytes,omitempty"`
}

type SkillFileBundle struct {
	RelPath string `json:"rel_path"`
	Content string `json:"content"`
}

type SkillFile = SkillFileBundle

type MCPServerConfig struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"` // stdio, http, or sse
	Description string            `json:"description,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

type StartRunRequest struct {
	RuntimeID  uuid.UUID      `json:"runtime_id"`
	Generation int64          `json:"generation"`
	Steerable  bool           `json:"steerable,omitempty"`
	ContextAck *RunContextAck `json:"context_ack,omitempty"`
}

type StartRunResponse struct {
	RunID     uuid.UUID `json:"run_id"`
	Status    string    `json:"status"`
	Steerable bool      `json:"steerable,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type RunHeartbeatRequest struct {
	RuntimeID  uuid.UUID `json:"runtime_id"`
	Generation int64     `json:"generation"`
}

type PendingRunInput struct {
	ID   uuid.UUID `json:"id"`
	Text string    `json:"text"`
}

type RunHeartbeatResponse struct {
	RunID           uuid.UUID         `json:"run_id"`
	Status          string            `json:"status"`
	CancelRequested bool              `json:"cancel_requested"`
	LeaseUntil      time.Time         `json:"lease_until"`
	PendingInputs   []PendingRunInput `json:"pending_inputs,omitempty"`
}

type AckRunInputRequest struct {
	RuntimeID     uuid.UUID `json:"runtime_id"`
	Generation    int64     `json:"generation"`
	Status        string    `json:"status"` // "delivered", "failed", or "uncertain"
	FailureReason string    `json:"failure_reason,omitempty"`
}

type AckRunInputResponse struct {
	InputID       uuid.UUID  `json:"input_id"`
	Status        string     `json:"status"`
	FallbackRunID *uuid.UUID `json:"fallback_run_id,omitempty"`
}

type FinishRunRequest struct {
	UndeterminedSources []string                  `json:"undetermined_sources,omitempty"`
	PromptAccepted      bool                      `json:"prompt_accepted,omitempty"`
	UnmergedSources     []string                  `json:"unmerged_sources,omitempty"`
	RuntimeID           uuid.UUID                 `json:"runtime_id"`
	Generation          int64                     `json:"generation"`
	Outcome             string                    `json:"outcome"`                // completed, failed, or cancelled
	FailureKind         string                    `json:"failure_kind,omitempty"` // transient or permanent
	FailureCode         string                    `json:"failure_code,omitempty"` // optional safe machine-readable code
	FailureMessage      string                    `json:"failure_message,omitempty"`
	SessionID           string                    `json:"session_id,omitempty"`
	FinalText           string                    `json:"final_text,omitempty"`
	BranchName          string                    `json:"branch_name,omitempty"`
	LeftoverRef         string                    `json:"leftover_ref,omitempty"`
	PRURL               string                    `json:"pr_url,omitempty"`
	Verification        []VerificationCheckResult `json:"verification,omitempty"`
	// ChangedFiles lists the files a run changed when it failed a check, so the
	// next run on the issue can be told where the previous attempt stopped.
	ChangedFiles []string `json:"changed_files,omitempty"`
}

type FinishRunResponse struct {
	FinishedAt  time.Time  `json:"finished_at,omitzero"`
	RunID       uuid.UUID  `json:"run_id"`
	Status      string     `json:"status"`
	RetryRunID  *uuid.UUID `json:"retry_run_id"`
	KeepSession bool       `json:"keep_session,omitempty"`
}

type RunEventItem struct {
	Seq       int64           `json:"seq"`
	Kind      string          `json:"kind"` // message, thinking, tool_start, tool_update, tool_end, status, or error
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

type EventsBatchRequest struct {
	RuntimeID  uuid.UUID      `json:"runtime_id"`
	Generation int64          `json:"generation"`
	Events     []RunEventItem `json:"events"`
}

type EventsBatchResponse struct {
	Inserted int   `json:"inserted"`
	AckedSeq int64 `json:"acked_seq"` // Highest contiguous persisted sequence.
}

type UsageSnapshot struct {
	Provider         string   `json:"provider"`
	Model            string   `json:"model"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	CacheReadTokens  int64    `json:"cache_read_tokens"`
	CacheWriteTokens int64    `json:"cache_write_tokens"`
	TotalTokens      int64    `json:"total_tokens"`
	CostUSD          *float64 `json:"cost_usd"` // A nil cost is unknown.
	ObservationSeq   int64    `json:"observation_seq"`
}

type UsageReportRequest struct {
	RuntimeID  uuid.UUID       `json:"runtime_id"`
	Generation int64           `json:"generation"`
	Usage      []UsageSnapshot `json:"usage"`
}

type SessionUpdateRequest struct {
	MainTurn   *bool     `json:"main_turn,omitempty"`
	RuntimeID  uuid.UUID `json:"runtime_id"`
	Generation int64     `json:"generation"`
	SessionID  string    `json:"session_id"`
}

// MaxRunDiffPatchBytes caps inline unified diffs stored per run (256 KiB).
const MaxRunDiffPatchBytes = 256 << 10

type RunDiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // A, M, D, R
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary,omitempty"`
}

type UploadRunDiffRequest struct {
	Cumulative     bool          `json:"cumulative,omitempty"`
	MachineID      string        `json:"machine_id,omitempty"`
	Directory      string        `json:"directory,omitempty"`
	TargetBranch   string        `json:"target_branch,omitempty"`
	RuntimeID      uuid.UUID     `json:"runtime_id"`
	Generation     int64         `json:"generation"`
	BaseSHA        string        `json:"base_sha,omitempty"`
	HeadSHA        string        `json:"head_sha,omitempty"`
	BranchName     string        `json:"branch_name,omitempty"`
	Files          []RunDiffFile `json:"files"`
	PatchText      string        `json:"patch_text,omitempty"`
	Truncated      bool          `json:"truncated,omitempty"`
	SecretRedacted bool          `json:"secret_redacted,omitempty"`
	TotalAdditions int           `json:"total_additions"`
	TotalDeletions int           `json:"total_deletions"`
}

type UploadRunDiffResponse struct {
	RunID          uuid.UUID `json:"run_id"`
	FileCount      int       `json:"file_count"`
	TotalAdditions int       `json:"total_additions"`
	TotalDeletions int       `json:"total_deletions"`
	Truncated      bool      `json:"truncated"`
	SecretRedacted bool      `json:"secret_redacted"`
}
