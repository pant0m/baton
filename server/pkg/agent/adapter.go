// Package agent defines the daemon's agent execution contract.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"baton/server/pkg/agent/warmpool"
	"baton/server/pkg/protocol"
)

type Adapter interface {
	Kind() string
	Probe(context.Context) (ProbeInfo, error)
	Start(context.Context, RunOptions) (Session, error)
	GenerateDraft(context.Context, GenerateOptions) (protocol.GenerateAgentResponse, error)
	ListModels(context.Context, ListModelsOptions) (protocol.ListModelsResponse, error)
	ProviderStatus(context.Context, ProviderStatusOptions) (protocol.ProviderStatusResponse, error)
}

type ProviderStatusOptions struct {
	LocalUserConfigDir string
	Timeout            time.Duration
}

type ListModelsOptions struct {
	LocalUserConfigDir string
	Timeout            time.Duration
}

type ProbeInfo struct {
	ProviderStatus string
	CLIKind        string
	Version        string
	Available      bool
	// MidRunInput reports that this CLI can accept acknowledged input during a run.
	MidRunInput bool
}

type StagedSkill struct {
	Name        string
	Description string
	DirPath     string
	Source      string
}

type StagedPlugin struct {
	ID        string
	Name      string
	Version   string
	DirPath   string
	HooksJSON json.RawMessage
	MCPJSON   json.RawMessage
}

type RunOptions struct {
	RuntimeKind        string
	WorkDir            string
	SessionDir         string
	SessionID          string
	Prompt             string
	FreshPrompt        func() string // Full context when the CLI opens a replacement native session.
	SystemPrompt       string
	Model              string
	ThinkingLevel      string
	SkillPaths         []string
	Skills             []StagedSkill
	Plugins            []StagedPlugin
	WorkspaceMCP       []protocol.MCPServerConfig
	AgentPrivateMCP    []protocol.MCPServerConfig
	LocalUserConfigDir string
	EnvVars            map[string]string
	BatonEnv           BatonRunEnv
	CustomArgs         []string
	Timeout            time.Duration
	Mode               string
	Container          *ContainerSpec
	WarmPool           *warmpool.Pool
	WarmHold           *warmpool.Hold
	EphemeralWorkDir   bool
}

type BatonRunEnv struct {
	AttachmentDir  string
	CLIPath        string
	APIURL         string
	RunToken       string
	RunID          string
	AgentID        string
	WorkspaceID    string
	IssueID        string
	ChatID         string
	WakeupID       string
	Scope          string
	IsChiefOfStaff bool
	IsSquadLeader  bool
}

// CommandSpec describes a bounded shell command executed via cliproc on the
// host or inside a run's Docker container (never inheriting BATON_RUN_TOKEN).
type CommandSpec struct {
	Command     string
	Dir         string
	EnvVars     map[string]string
	Timeout     time.Duration
	OutputLimit int
	Redactor    *Redactor
	Container   *ContainerSpec
}

type CommandResult struct {
	ExitCode   int
	Output     string
	TimedOut   bool
	DurationMS int64
}

var (
	verificationRunnerMu sync.RWMutex
	verificationRunner   func(context.Context, CommandSpec) (CommandResult, error)
)

// RegisterCommandRunner registers the cliproc-backed verification command
// runner. pkg/agent/catalog wires this at init time so pkg/agent stays free
// of os/exec imports.
func RegisterCommandRunner(fn func(context.Context, CommandSpec) (CommandResult, error)) {
	verificationRunnerMu.Lock()
	verificationRunner = fn
	verificationRunnerMu.Unlock()
}

// RunVerificationCommand executes a bounded shell verification command through
// cliproc on the host or inside spec.Container, strictly stripping BATON_*
// environment variables (including BATON_RUN_TOKEN).
func RunVerificationCommand(ctx context.Context, spec CommandSpec) (CommandResult, error) {
	verificationRunnerMu.RLock()
	fn := verificationRunner
	verificationRunnerMu.RUnlock()
	if fn == nil {
		return CommandResult{ExitCode: 1}, errors.New("agent verification command runner is not registered")
	}
	return fn(ctx, spec)
}

type GenerateOptions struct {
	Prompt             string
	ExistingSkills     []protocol.SkillCatalogHint
	CurrentDraft       *protocol.AgentDraft
	History            []protocol.AgentBuilderTurn
	AvailableModels    []string
	LocalUserConfigDir string
	Model              string
	Timeout            time.Duration
}

// Session consumers drain all three streams concurrently until they close.
// Wait may be called more than once and returns after process cleanup.
type Session interface {
	Events() <-chan Event
	Usage() <-chan protocol.UsageSnapshot
	SessionID() <-chan string
	Wait() (Result, error)
	Cancel()
}

type SteerOutcome string

const (
	SteerDelivered SteerOutcome = "delivered"
	SteerFailed    SteerOutcome = "failed"
	SteerUncertain SteerOutcome = "uncertain"
)

type SteerableSession interface {
	Session
	Ready() <-chan struct{}   // closed once initial RPC prompt is accepted & steerable (or closed on failure/exit)
	Settled() <-chan struct{} // closed when the agent reports settling, before publishing the event
	IsSteerable() bool
	Steer(ctx context.Context, inputID, message string) (SteerOutcome, error)
}

// DeferredSteerAck is implemented by steerable sessions whose engine confirms an input only
// when it takes the input up, which can be a whole tool call or reply after it was written.
type DeferredSteerAck interface {
	AcksSteerOnTakeUp() bool
}

type Event struct {
	Kind      string
	Payload   json.RawMessage
	CreatedAt time.Time
}

type Result struct {
	Outcome        string
	FailureKind    string
	FailureMessage string
	SessionID      string
	FinalText      string
}
