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
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"baton/server/pkg/protocol"
)

var ErrIssueEnvironmentNotFound = errors.New("issue environment not found")

type IssueEnvironment struct {
	ID           uuid.UUID  `json:"id"`
	WorkspaceID  uuid.UUID  `json:"workspace_id"`
	IssueID      uuid.UUID  `json:"issue_id"`
	RunID        *uuid.UUID `json:"run_id"`
	RuntimeID    *uuid.UUID `json:"runtime_id"`
	LocalKey     string     `json:"local_key"`
	Name         string     `json:"name"`
	Label        string     `json:"label"`
	Kind         string     `json:"kind"`
	URL          string     `json:"url"`
	Port         int32      `json:"port"`
	State        string     `json:"state"`
	Detail       string     `json:"detail"`
	LogExcerpt   string     `json:"log_excerpt"`
	Controllable bool       `json:"controllable"`
	StartedAt    *time.Time `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type IssueEnvironmentsResult struct {
	Environments []IssueEnvironment                 `json:"environments"`
	Specs        []protocol.DeclaredEnvironmentSpec `json:"specs"`
}

type ControlIssueEnvironmentInput struct {
	Action        string     `json:"action"`
	Name          string     `json:"name"`
	EnvironmentID *uuid.UUID `json:"environment_id"`
	RuntimeID     *uuid.UUID `json:"runtime_id"`
}

type IssueEnvironmentLogsResult struct {
	EnvironmentID uuid.UUID `json:"environment_id"`
	Name          string    `json:"name"`
	Logs          string    `json:"logs"`
	Truncated     bool      `json:"truncated"`
}

type IssueEnvironmentService struct {
	eventSource
	pool      *pgxpool.Pool
	q         *db.Queries
	daemonRPC *DaemonRPCService
	runtimes  *RuntimeService
	now       func() time.Time
}

func NewIssueEnvironmentService(
	pool *pgxpool.Pool,
	q *db.Queries,
	daemonRPC *DaemonRPCService,
	runtimes *RuntimeService,
	now func() time.Time,
) *IssueEnvironmentService {
	if now == nil {
		now = time.Now
	}
	return &IssueEnvironmentService{
		pool:      pool,
		q:         q,
		daemonRPC: daemonRPC,
		runtimes:  runtimes,
		now:       now,
	}
}

func toIssueEnvironmentView(row db.IssueEnvironment) IssueEnvironment {
	return IssueEnvironment{
		ID:           row.ID,
		WorkspaceID:  row.WorkspaceID,
		IssueID:      row.IssueID,
		RunID:        pgconv.PtrUUID(row.RunID),
		RuntimeID:    pgconv.PtrUUID(row.RuntimeID),
		LocalKey:     row.LocalKey,
		Name:         row.Name,
		Label:        row.Label,
		Kind:         row.Kind,
		URL:          row.Url,
		Port:         row.Port,
		State:        row.State,
		Detail:       row.Detail,
		LogExcerpt:   row.LogExcerpt,
		Controllable: row.Controllable,
		StartedAt:    pgconv.PtrTimestamptz(row.StartedAt),
		EndedAt:      pgconv.PtrTimestamptz(row.EndedAt),
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}
}

func (s *IssueEnvironmentService) List(ctx context.Context, wsID uuid.UUID, issueRef string) (IssueEnvironmentsResult, error) {
	workspace, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return IssueEnvironmentsResult{}, err
	}
	issue, err := LoadIssue(ctx, s.q, workspace, issueRef)
	if err != nil {
		return IssueEnvironmentsResult{}, err
	}
	rows, err := s.q.ListIssueEnvironments(ctx, db.ListIssueEnvironmentsParams{
		WorkspaceID: wsID,
		IssueID:     issue.ID,
	})
	if err != nil {
		return IssueEnvironmentsResult{}, fmt.Errorf("list issue environments: %w", err)
	}
	envs := make([]IssueEnvironment, 0, len(rows))
	var fallbackRuntimeID uuid.UUID
	for _, row := range rows {
		envs = append(envs, toIssueEnvironmentView(row))
		if fallbackRuntimeID == uuid.Nil && row.RuntimeID.Valid {
			fallbackRuntimeID = row.RuntimeID.Bytes
		}
	}

	specs := []protocol.DeclaredEnvironmentSpec{}
	if s.daemonRPC != nil {
		rtID, workDir, rtErr := s.resolveIssueEnvironmentTarget(ctx, wsID, issue, nil, fallbackRuntimeID)
		if rtErr == nil && rtID != uuid.Nil {
			resp, rpcErr := s.daemonRPC.ListEnvironmentSpecs(ctx, wsID, rtID, protocol.EnvironmentListSpecsRequest{
				IssueID:   issue.ID,
				ProjectID: pgconv.PtrUUID(issue.ProjectID),
				WorkDir:   workDir,
			})
			if rpcErr == nil && resp.Specs != nil {
				specs = resp.Specs
			}
		}
	}
	return IssueEnvironmentsResult{
		Environments: envs,
		Specs:        specs,
	}, nil
}

func (s *IssueEnvironmentService) Control(
	ctx context.Context,
	wsID uuid.UUID,
	issueRef string,
	actor Actor,
	in ControlIssueEnvironmentInput,
) (IssueEnvironment, error) {
	if _, isRun := RunPrincipalFrom(ctx); isRun {
		return IssueEnvironment{}, ErrRunForbidden
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "start", "stop", "restart":
	default:
		return IssueEnvironment{}, ErrValidation{Field: "action", Message: "action must be start, stop, or restart"}
	}

	workspace, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return IssueEnvironment{}, err
	}
	issue, err := LoadIssue(ctx, s.q, workspace, issueRef)
	if err != nil {
		return IssueEnvironment{}, err
	}

	name := strings.TrimSpace(in.Name)
	localKey := name
	var existingRuntimeID uuid.UUID
	var existingRunID pgtype.UUID

	if in.EnvironmentID != nil {
		if *in.EnvironmentID == uuid.Nil {
			return IssueEnvironment{}, ErrValidation{Field: "environment_id", Message: "environment_id must be a non-nil UUID"}
		}
		existing, err := s.q.GetIssueEnvironment(ctx, db.GetIssueEnvironmentParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			ID:          *in.EnvironmentID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return IssueEnvironment{}, ErrIssueEnvironmentNotFound
		}
		if err != nil {
			return IssueEnvironment{}, fmt.Errorf("get issue environment: %w", err)
		}
		if name == "" {
			name = existing.Name
		}
		localKey = existing.LocalKey
		if existing.RuntimeID.Valid {
			existingRuntimeID = existing.RuntimeID.Bytes
		}
		existingRunID = existing.RunID
	} else {
		if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsRune(name, 0) {
			return IssueEnvironment{}, ErrValidation{Field: "name", Message: "environment name is required"}
		}
		existing, err := s.q.GetIssueEnvironmentByLocalKey(ctx, db.GetIssueEnvironmentByLocalKeyParams{
			WorkspaceID: wsID,
			IssueID:     issue.ID,
			LocalKey:    localKey,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return IssueEnvironment{}, fmt.Errorf("get issue environment by key: %w", err)
		}
		if err == nil {
			if existing.RuntimeID.Valid {
				existingRuntimeID = existing.RuntimeID.Bytes
			}
			existingRunID = existing.RunID
		}
	}

	if in.RuntimeID != nil && *in.RuntimeID == uuid.Nil {
		return IssueEnvironment{}, ErrValidation{Field: "runtime_id", Message: "runtime_id must be a non-nil UUID"}
	}
	if s.daemonRPC == nil {
		return IssueEnvironment{}, ErrRuntimeOffline
	}

	rtID, workDir, err := s.resolveIssueEnvironmentTarget(ctx, wsID, issue, in.RuntimeID, existingRuntimeID)
	if err != nil {
		return IssueEnvironment{}, err
	}

	rpcOut, err := s.daemonRPC.ControlEnvironment(ctx, wsID, rtID, protocol.EnvironmentControlRequest{
		IssueID:   issue.ID,
		ProjectID: pgconv.PtrUUID(issue.ProjectID),
		WorkDir:   workDir,
		Action:    action,
		Name:      name,
		LocalKey:  localKey,
	})
	if err != nil {
		return IssueEnvironment{}, err
	}

	snap := rpcOut.Environment
	if snap.LocalKey == "" {
		snap.LocalKey = localKey
	}
	if snap.Name == "" {
		snap.Name = name
	}
	row, err := s.upsertSnapshot(ctx, wsID, issue.ID, existingRunID, pgconv.UUID(rtID), snap)
	if err != nil {
		return IssueEnvironment{}, err
	}
	s.publish(wsID, actor, EventIssueEnvironmentChanged, issue.ID)
	return toIssueEnvironmentView(row), nil
}

func (s *IssueEnvironmentService) GetLogs(
	ctx context.Context,
	wsID uuid.UUID,
	issueRef string,
	envID uuid.UUID,
) (IssueEnvironmentLogsResult, error) {
	workspace, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return IssueEnvironmentLogsResult{}, err
	}
	issue, err := LoadIssue(ctx, s.q, workspace, issueRef)
	if err != nil {
		return IssueEnvironmentLogsResult{}, err
	}
	row, err := s.q.GetIssueEnvironment(ctx, db.GetIssueEnvironmentParams{
		WorkspaceID: wsID,
		IssueID:     issue.ID,
		ID:          envID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return IssueEnvironmentLogsResult{}, ErrIssueEnvironmentNotFound
	}
	if err != nil {
		return IssueEnvironmentLogsResult{}, fmt.Errorf("get issue environment for logs: %w", err)
	}

	if s.daemonRPC != nil && row.RuntimeID.Valid {
		live, rpcErr := s.daemonRPC.EnvironmentLogs(ctx, wsID, row.RuntimeID.Bytes, protocol.EnvironmentLogsRequest{
			IssueID:  issue.ID,
			LocalKey: row.LocalKey,
		})
		if rpcErr == nil && (live.Logs != "" || row.LogExcerpt == "") {
			return IssueEnvironmentLogsResult{
				EnvironmentID: row.ID,
				Name:          row.Name,
				Logs:          live.Logs,
				Truncated:     live.Truncated,
			}, nil
		}
	}

	return IssueEnvironmentLogsResult{
		EnvironmentID: row.ID,
		Name:          row.Name,
		Logs:          row.LogExcerpt,
		Truncated:     false,
	}, nil
}

func (s *IssueEnvironmentService) ReportFromDaemon(
	ctx context.Context,
	wsID, ownerUserID uuid.UUID,
	issueRef string,
	in protocol.ReportIssueEnvironmentRequest,
) (IssueEnvironment, error) {
	if in.RuntimeID == uuid.Nil || in.Generation < 1 {
		return IssueEnvironment{}, ErrValidation{Field: "runtime_id", Message: "runtime_id and generation are required"}
	}
	if s.runtimes != nil {
		if err := s.runtimes.VerifyDaemonConnection(ctx, wsID, ownerUserID, in.RuntimeID, in.Generation); err != nil {
			return IssueEnvironment{}, err
		}
	}
	workspace, err := issueWorkspace(ctx, s.q, wsID)
	if err != nil {
		return IssueEnvironment{}, err
	}
	issue, err := LoadIssue(ctx, s.q, workspace, issueRef)
	if err != nil {
		return IssueEnvironment{}, err
	}
	snap := in.Environment
	if strings.TrimSpace(snap.LocalKey) == "" || strings.TrimSpace(snap.Name) == "" {
		return IssueEnvironment{}, ErrValidation{Field: "environment", Message: "local_key and name are required"}
	}
	row, err := s.upsertSnapshot(ctx, wsID, issue.ID, pgtype.UUID{}, pgconv.UUID(in.RuntimeID), snap)
	if err != nil {
		return IssueEnvironment{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: ownerUserID}, EventIssueEnvironmentChanged, issue.ID)
	return toIssueEnvironmentView(row), nil
}

func (s *IssueEnvironmentService) upsertSnapshot(
	ctx context.Context,
	wsID, issueID uuid.UUID,
	runID, runtimeID pgtype.UUID,
	snap protocol.IssueEnvironmentSnapshot,
) (db.IssueEnvironment, error) {
	state := strings.ToLower(strings.TrimSpace(snap.State))
	switch state {
	case "starting", "running", "stopped", "exited":
	default:
		return db.IssueEnvironment{}, ErrInvalidDaemonResponse
	}
	localKey := strings.TrimSpace(snap.LocalKey)
	name := strings.TrimSpace(snap.Name)
	if localKey == "" || name == "" || len(localKey) > 128 || len(name) > 128 {
		return db.IssueEnvironment{}, ErrInvalidDaemonResponse
	}
	kind := strings.ToLower(strings.TrimSpace(snap.Kind))
	if kind == "" {
		kind = "web"
	}
	port := int32(0)
	if snap.Port > 0 && snap.Port <= 65535 {
		port = int32(snap.Port)
	}
	detail := truncateRunesSafe(snap.Detail, 1024)
	excerpt := truncateRunesSafe(snap.LogExcerpt, 8192)
	label := truncateRunesSafe(strings.TrimSpace(snap.Label), 128)
	urlStr := truncateRunesSafe(strings.TrimSpace(snap.URL), 1024)
	now := s.now()

	row, err := s.q.UpsertIssueEnvironment(ctx, db.UpsertIssueEnvironmentParams{
		WorkspaceID:  wsID,
		IssueID:      issueID,
		RunID:        runID,
		RuntimeID:    runtimeID,
		LocalKey:     localKey,
		Name:         name,
		Label:        label,
		Kind:         kind,
		Url:          urlStr,
		Port:         port,
		State:        state,
		Detail:       detail,
		LogExcerpt:   excerpt,
		Controllable: snap.Controllable,
		StartedAt:    pgconv.TimestamptzPtr(snap.StartedAt),
		EndedAt:      pgconv.TimestamptzPtr(snap.EndedAt),
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if err != nil {
		return db.IssueEnvironment{}, fmt.Errorf("upsert issue environment: %w", err)
	}
	return row, nil
}

func truncateRunesSafe(s string, maxRunes int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD")
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func (s *IssueEnvironmentService) resolveIssueEnvironmentTarget(
	ctx context.Context,
	wsID uuid.UUID,
	issue db.Issue,
	explicitRuntimeID *uuid.UUID,
	existingRuntimeID uuid.UUID,
) (uuid.UUID, string, error) {
	var localMachineID, localPath string
	if issue.ProjectID.Valid {
		resources, err := s.q.ListProjectResources(ctx, db.ListProjectResourcesParams{
			WorkspaceID: wsID,
			ProjectID:   issue.ProjectID.Bytes,
			PageSize:    projectResourceListLimit,
		})
		if err != nil {
			return uuid.Nil, "", fmt.Errorf("list project resources for issue environment: %w", err)
		}
		for _, res := range resources {
			if res.Kind == "local_directory" {
				var ref resourceRef
				if json.Unmarshal(res.Ref, &ref) == nil && ref.Path != "" {
					localMachineID = ref.MachineID
					localPath = ref.Path
					break
				}
			}
		}
	}

	runtimes, err := s.q.ListRuntimes(ctx, wsID)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("list runtimes for issue environment: %w", err)
	}
	now := s.now()
	byID := make(map[uuid.UUID]db.Runtime, len(runtimes))
	var firstOnline db.Runtime
	var machineOnline db.Runtime
	for _, rt := range runtimes {
		byID[rt.ID] = rt
		if !IsRuntimeOnline(now, rt.LastHeartbeatAt) {
			continue
		}
		if firstOnline.ID == uuid.Nil {
			firstOnline = rt
		}
		if localMachineID != "" && rt.MachineID == localMachineID && machineOnline.ID == uuid.Nil {
			machineOnline = rt
		}
	}

	workDirFor := func(rt db.Runtime) string {
		if localPath != "" && (localMachineID == "" || rt.MachineID == localMachineID) {
			return localPath
		}
		return ""
	}

	if explicitRuntimeID != nil {
		rt, ok := byID[*explicitRuntimeID]
		if !ok {
			return uuid.Nil, "", ErrRuntimeNotFound
		}
		if !IsRuntimeOnline(now, rt.LastHeartbeatAt) {
			return uuid.Nil, "", ErrRuntimeOffline
		}
		return rt.ID, workDirFor(rt), nil
	}

	if existingRuntimeID != uuid.Nil {
		if rt, ok := byID[existingRuntimeID]; ok && IsRuntimeOnline(now, rt.LastHeartbeatAt) {
			if localMachineID == "" || rt.MachineID == localMachineID {
				return rt.ID, workDirFor(rt), nil
			}
		}
	}

	if localMachineID != "" {
		if machineOnline.ID != uuid.Nil {
			return machineOnline.ID, localPath, nil
		}
		return uuid.Nil, "", ErrRuntimeOffline
	}

	if issue.AssigneeType.Valid && issue.AssigneeType.String == ActorAgent && issue.AssigneeID.Valid {
		if agentRow, aErr := s.q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: wsID, ID: issue.AssigneeID.Bytes}); aErr == nil && agentRow.RuntimeID.Valid {
			if rt, ok := byID[agentRow.RuntimeID.Bytes]; ok && IsRuntimeOnline(now, rt.LastHeartbeatAt) {
				return rt.ID, workDirFor(rt), nil
			}
		}
	}

	if firstOnline.ID != uuid.Nil {
		return firstOnline.ID, workDirFor(firstOnline), nil
	}
	return uuid.Nil, "", ErrRuntimeOffline
}
