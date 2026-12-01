package protocol

import (
	"time"

	"github.com/google/uuid"
)

const (
	RPCEnvironmentListSpecs = "environments.list_specs"
	RPCEnvironmentControl   = "environments.control"
	RPCEnvironmentLogs      = "environments.logs"
)

type ResolveDaemonRuntimeProfilesRequest struct {
	MachineID    string `json:"machine_id"`
	DaemonSecret string `json:"daemon_secret"`
}

type DaemonRuntimeProfile struct {
	ID             uuid.UUID         `json:"id"`
	Name           string            `json:"name"`
	Slug           string            `json:"slug"`
	RuntimeKey     string            `json:"runtime_key"`
	ProtocolFamily string            `json:"protocol_family"`
	CommandPath    string            `json:"command_path"`
	FixedArgs      []string          `json:"fixed_args"`
	EnvOverrides   map[string]string `json:"env_overrides"`
}

type ResolveDaemonRuntimeProfilesResponse struct {
	Profiles []DaemonRuntimeProfile `json:"profiles"`
}

type DeclaredEnvironmentSpec struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Cwd     string `json:"cwd,omitempty"`
	Port    int    `json:"port,omitempty"`
	URL     string `json:"url,omitempty"`
}

type EnvironmentListSpecsRequest struct {
	IssueID   uuid.UUID  `json:"issue_id"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	WorkDir   string     `json:"workdir,omitempty"`
}

type EnvironmentListSpecsResponse struct {
	Specs []DeclaredEnvironmentSpec `json:"specs"`
}

type EnvironmentControlRequest struct {
	IssueID   uuid.UUID  `json:"issue_id"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	WorkDir   string     `json:"workdir,omitempty"`
	Action    string     `json:"action"` // "start", "stop", "restart"
	Name      string     `json:"name"`
	LocalKey  string     `json:"local_key,omitempty"`
}

type IssueEnvironmentSnapshot struct {
	IssueID      uuid.UUID  `json:"issue_id"`
	RuntimeID    uuid.UUID  `json:"runtime_id,omitempty,omitzero"`
	LocalKey     string     `json:"local_key"`
	Name         string     `json:"name"`
	Label        string     `json:"label"`
	Kind         string     `json:"kind"`
	URL          string     `json:"url"`
	Port         int        `json:"port"`
	State        string     `json:"state"` // "starting", "running", "stopped", "exited"
	Detail       string     `json:"detail"`
	LogExcerpt   string     `json:"log_excerpt"`
	Controllable bool       `json:"controllable"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
}

type EnvironmentControlResponse struct {
	Environment IssueEnvironmentSnapshot `json:"environment"`
}

type EnvironmentLogsRequest struct {
	IssueID  uuid.UUID `json:"issue_id"`
	LocalKey string    `json:"local_key"`
}

type EnvironmentLogsResponse struct {
	Logs      string `json:"logs"`
	Truncated bool   `json:"truncated"`
}

type ReportIssueEnvironmentRequest struct {
	RuntimeID   uuid.UUID                `json:"runtime_id"`
	Generation  int64                    `json:"generation"`
	Environment IssueEnvironmentSnapshot `json:"environment"`
}
