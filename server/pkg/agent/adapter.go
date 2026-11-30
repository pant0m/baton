// Package agent defines the daemon's agent execution contract.
package agent

import (
	"context"
	"encoding/json"
	"time"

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

type RunOptions struct {
	WorkDir            string
	SessionDir         string
	SessionID          string
	Prompt             string
	SystemPrompt       string
	Model              string
	ThinkingLevel      string
	SkillPaths         []string
	WorkspaceMCP       []protocol.MCPServerConfig
	AgentPrivateMCP    []protocol.MCPServerConfig
	LocalUserConfigDir string
	EnvVars            map[string]string
	BatonEnv           BatonRunEnv
	CustomArgs         []string
	Timeout            time.Duration
	Mode               string
	Container          *ContainerSpec
}

type BatonRunEnv struct {
	CLIPath     string
	APIURL      string
	RunToken    string
	RunID       string
	AgentID     string
	WorkspaceID string
	Scope       string
}

type GenerateOptions struct {
	Prompt             string
	ExistingSkills     []protocol.SkillCatalogHint
	CurrentDraft       *protocol.AgentDraft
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
