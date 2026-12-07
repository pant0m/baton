package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/protocol"
)

var (
	ErrProjectResourceNotFound  = errors.New("project resource not found")
	ErrDuplicateResource        = errors.New("resource already exists in this project")
	ErrWorktreeUnsupported      = errors.New("runtime on this machine does not support local worktree mode")
	ErrDockerSandboxUnsupported = errors.New("runtime on this machine does not support docker worktree sandbox")
)

type ResourceRefInput struct {
	URL         *string `json:"url"`
	GitRef      *string `json:"git_ref"`
	MachineID   *string `json:"machine_id"`
	Path        *string `json:"path"`
	Mode        *string `json:"mode"`
	DockerImage *string `json:"docker_image"`
	AutoPR      *bool   `json:"auto_pr"`
	BaseBranch  *string `json:"base_branch"`
}

type AddProjectResourceInput struct {
	Kind               string                       `json:"kind"`
	Ref                ResourceRefInput             `json:"ref"`
	Label              string                       `json:"label"`
	VerificationPolicy *protocol.VerificationPolicy `json:"verification_policy"`
}

type UpdateProjectResourceInput struct {
	Kind                  *string                      `json:"kind"`
	Ref                   ResourceRefInput             `json:"ref"`
	Label                 *string                      `json:"label"`
	Position              *int32                       `json:"position"`
	VerificationPolicy    *protocol.VerificationPolicy `json:"verification_policy"`
	SetVerificationPolicy bool                         `json:"-"`
}

type resourceRef struct {
	URL         string `json:"url,omitempty"`
	GitRef      string `json:"git_ref,omitempty"`
	MachineID   string `json:"machine_id,omitempty"`
	Path        string `json:"path,omitempty"`
	Mode        string `json:"mode,omitempty"`
	DockerImage string `json:"docker_image,omitempty"`
	AutoPR      bool   `json:"auto_pr,omitempty"`
	BaseBranch  string `json:"base_branch,omitempty"`
}

const projectResourceListLimit = 200
const workspaceRepositoryListLimit = 500

func (s *ProjectService) ListWorkspaceRepositories(ctx context.Context, wsID uuid.UUID) ([]db.ListWorkspaceRepositoriesRow, bool, error) {
	filterViewer, viewerUserID := viewerProjectFilter(ctx)
	rows, err := s.queries.ListWorkspaceRepositories(ctx, db.ListWorkspaceRepositoriesParams{
		WorkspaceID:            wsID,
		FilterViewer:           filterViewer,
		ViewerUserID:           viewerUserID,
		AlwaysVisibleProjectID: runBoundProjectID(ctx, s.queries, wsID),
		PageSize:               workspaceRepositoryListLimit + 1,
	})
	if err != nil {
		return nil, false, fmt.Errorf("list workspace repositories: %w", err)
	}
	truncated := len(rows) > workspaceRepositoryListLimit
	if truncated {
		rows = rows[:workspaceRepositoryListLimit]
	}
	return rows, truncated, nil
}

func (s *ProjectService) ListResources(ctx context.Context, wsID, projectID uuid.UUID) ([]db.ProjectResource, bool, error) {
	var resources []db.ProjectResource
	// Check the parent and read its children from the same snapshot.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		proj, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID})
		if err != nil {
			return projectLookupError("find project for resource list", err)
		}
		if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
			return err
		}
		resources, err = q.ListProjectResources(ctx, db.ListProjectResourcesParams{WorkspaceID: wsID, ProjectID: projectID, PageSize: projectResourceListLimit + 1})
		if err != nil {
			return fmt.Errorf("list project resources: %w", err)
		}
		return nil
	})
	truncated := len(resources) > projectResourceListLimit
	if truncated {
		resources = resources[:projectResourceListLimit]
	}
	return resources, truncated, err
}

func (s *ProjectService) AddResource(ctx context.Context, wsID, projectID, actor uuid.UUID, in AddProjectResourceInput) (db.ProjectResource, error) {
	ref, err := createResourceRef(in.Kind, in.Ref)
	if err != nil {
		return db.ProjectResource{}, err
	}
	label, err := normalizeResourceLabel(in.Label)
	if err != nil {
		return db.ProjectResource{}, err
	}
	policyBytes, err := validateAndEncodeVerificationPolicy(in.VerificationPolicy)
	if err != nil {
		return db.ProjectResource{}, err
	}
	data, err := json.Marshal(ref)
	if err != nil {
		return db.ProjectResource{}, fmt.Errorf("encode project resource reference: %w", err)
	}
	var result db.ProjectResource
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Serialize position assignment and resource writes with deletion of the parent.
		proj, err := lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
			return err
		}
		if in.Kind == "local_directory" {
			switch ref.Mode {
			case "worktree":
				if err := requireWorktreeCapabilityTx(ctx, q, wsID, ref.MachineID); err != nil {
					return err
				}
			case "docker_worktree":
				if err := requireDockerSandboxCapabilityTx(ctx, q, wsID, ref.MachineID, s.now()); err != nil {
					return err
				}
			}
		}
		position, err := q.NextProjectResourcePosition(ctx, db.NextProjectResourcePositionParams{WorkspaceID: wsID, ProjectID: projectID})
		if err != nil {
			return fmt.Errorf("find next project resource position: %w", err)
		}
		if position > math.MaxInt32 {
			return ErrValidation{Field: "position", Message: "reorder existing resources before adding another"}
		}
		result, err = q.AddProjectResource(ctx, db.AddProjectResourceParams{
			WorkspaceID: wsID, ProjectID: projectID, Kind: in.Kind, Ref: data,
			Label: label, Position: int32(position), VerificationPolicy: policyBytes, CreatedBy: actor, CreatedAt: s.now(),
		})
		if err != nil {
			return projectResourceWriteError("add project resource", err)
		}
		return nil
	})
	if err != nil {
		return db.ProjectResource{}, err
	}
	s.publish(wsID, Actor{Type: ActorMember, ID: actor}, EventProjectResourceChanged, projectID)
	return result, nil
}

func (s *ProjectService) UpdateResource(ctx context.Context, wsID, projectID, id uuid.UUID, in UpdateProjectResourceInput) (db.ProjectResource, error) {
	if in.Kind != nil && *in.Kind != "repository" && *in.Kind != "local_directory" {
		return db.ProjectResource{}, ErrValidation{Field: "kind", Message: "resource kind must be repository or local_directory"}
	}
	if err := validateResourcePatch(in.Ref); err != nil {
		return db.ProjectResource{}, err
	}
	var label string
	if in.Label != nil {
		var err error
		label, err = normalizeResourceLabel(*in.Label)
		if err != nil {
			return db.ProjectResource{}, err
		}
	}
	if in.Position != nil && *in.Position < 0 {
		return db.ProjectResource{}, ErrValidation{Field: "position", Message: "position must be a non-negative integer"}
	}
	setPolicy := in.SetVerificationPolicy || in.VerificationPolicy != nil
	var nextPolicyBytes []byte
	if setPolicy {
		var err error
		nextPolicyBytes, err = validateAndEncodeVerificationPolicy(in.VerificationPolicy)
		if err != nil {
			return db.ProjectResource{}, err
		}
	}
	var result db.ProjectResource
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		proj, err := lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
			return err
		}
		row, err := q.GetProjectResource(ctx, db.GetProjectResourceParams{WorkspaceID: wsID, ProjectID: projectID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProjectResourceNotFound
		}
		if err != nil {
			return fmt.Errorf("get project resource: %w", err)
		}
		if in.Kind != nil && *in.Kind != row.Kind {
			return ErrValidation{Field: "kind", Message: "resource kind cannot be changed"}
		}
		var ref resourceRef
		if err := json.Unmarshal(row.Ref, &ref); err != nil {
			return fmt.Errorf("decode project resource reference: %w", err)
		}
		before := ref
		if err := patchResourceRef(row.Kind, &ref, in.Ref); err != nil {
			return err
		}
		if row.Kind == "local_directory" && in.Ref.Mode != nil {
			switch ref.Mode {
			case "worktree":
				if err := requireWorktreeCapabilityTx(ctx, q, wsID, ref.MachineID); err != nil {
					return err
				}
			case "docker_worktree":
				if err := requireDockerSandboxCapabilityTx(ctx, q, wsID, ref.MachineID, s.now()); err != nil {
					return err
				}
			}
		}
		policyBytes := row.VerificationPolicy
		if len(policyBytes) == 0 {
			policyBytes = []byte("{}")
		}
		policyChanged := setPolicy && string(policyBytes) != string(nextPolicyBytes)
		if policyChanged {
			policyBytes = nextPolicyBytes
		}
		changed = ref != before || (in.Label != nil && row.Label != label) || (in.Position != nil && row.Position != *in.Position) || policyChanged
		if !changed {
			result = row
			return nil
		}
		data, err := json.Marshal(ref)
		if err != nil {
			return fmt.Errorf("encode project resource reference: %w", err)
		}
		if in.Label != nil {
			row.Label = label
		}
		if in.Position != nil {
			row.Position = *in.Position
		}
		result, err = q.UpdateProjectResource(ctx, db.UpdateProjectResourceParams{
			WorkspaceID: wsID, ProjectID: projectID, ID: id, Ref: data,
			Label: row.Label, Position: row.Position, VerificationPolicy: policyBytes, UpdatedAt: s.now(),
		})
		if err != nil {
			return projectResourceWriteError("update project resource", err)
		}
		return nil
	})
	if err != nil {
		return db.ProjectResource{}, err
	}
	if changed {
		s.publishByContext(ctx, wsID, EventProjectResourceChanged, projectID)
	}
	return result, nil
}

func (s *ProjectService) RemoveResource(ctx context.Context, wsID, projectID, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		proj, err := lockProject(ctx, q, wsID, projectID)
		if err != nil {
			return err
		}
		if err := ensureProjectVisible(ctx, q, proj, ErrProjectNotFound); err != nil {
			return err
		}
		count, err := q.RemoveProjectResource(ctx, db.RemoveProjectResourceParams{WorkspaceID: wsID, ProjectID: projectID, ID: id})
		if err != nil {
			return fmt.Errorf("remove project resource: %w", err)
		}
		if count == 0 {
			return ErrProjectResourceNotFound
		}
		return nil
	})
	if err == nil {
		s.publishByContext(ctx, wsID, EventProjectResourceChanged, projectID)
	}
	return err
}

func createResourceRef(kind string, in ResourceRefInput) (resourceRef, error) {
	var ref resourceRef
	switch kind {
	case "repository":
		if in.URL != nil {
			ref.URL = strings.TrimSpace(*in.URL)
		}
		if _, err := validateRepositoryURL(ref.URL); err != nil {
			return ref, err
		}
		in.URL = nil
	case "local_directory":
		if in.MachineID != nil {
			ref.MachineID = strings.TrimSpace(*in.MachineID)
		}
		if len(ref.MachineID) > 128 || !resourceMachineID.MatchString(ref.MachineID) {
			return ref, ErrValidation{Field: "machine_id", Message: "machine ID must start with a letter or digit and use at most 128 bytes of letters, digits, dots, underscores, hyphens or colons"}
		}
		if in.Path != nil {
			ref.Path = cleanDirectoryPath(*in.Path)
		}
		if ref.Path == "" {
			return ref, ErrValidation{Field: "path", Message: "path must be an absolute POSIX or Windows drive path of at most 4096 bytes without dot or parent segments"}
		}
		in.MachineID, in.Path = nil, nil
		ref.Mode = "in_place"
	default:
		return ref, ErrValidation{Field: "kind", Message: "resource kind must be repository or local_directory"}
	}
	if err := validateResourcePatch(in); err != nil {
		return ref, err
	}
	err := patchResourceRef(kind, &ref, in)
	return ref, err
}

func validateResourcePatch(in ResourceRefInput) error {
	if in.URL != nil {
		if _, err := validateRepositoryURL(strings.TrimSpace(*in.URL)); err != nil {
			return err
		}
	}
	for _, field := range []struct {
		name  string
		value *string
	}{{"url", in.URL}, {"machine_id", in.MachineID}, {"path", in.Path}} {
		if field.value != nil {
			return ErrValidation{Field: field.name, Message: "resource identity fields cannot be changed"}
		}
	}
	if in.GitRef != nil && !validRepositoryGitRef(*in.GitRef) {
		return ErrValidation{Field: "git_ref", Message: "invalid repository git ref"}
	}
	if in.Mode != nil && *in.Mode != "in_place" && *in.Mode != "worktree" && *in.Mode != "docker_worktree" {
		return ErrValidation{Field: "mode", Message: "local directory mode must be in_place, worktree or docker_worktree"}
	}
	if in.DockerImage != nil && !validResourceDockerImage(strings.TrimSpace(*in.DockerImage)) {
		return ErrValidation{Field: "docker_image", Message: "docker image must be at most 256 characters without whitespace, control characters or a leading hyphen"}
	}
	if in.BaseBranch != nil && !validResourceBaseBranch(*in.BaseBranch) {
		return ErrValidation{Field: "base_branch", Message: "base branch must be at most 128 characters without whitespace or control characters"}
	}
	return nil
}

func validResourceDockerImage(image string) bool {
	if image == "" {
		return true
	}
	if len(image) > 256 || !utf8.ValidString(image) || strings.HasPrefix(image, "-") {
		return false
	}
	return !strings.ContainsFunc(image, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func validResourceBaseBranch(branch string) bool {
	if branch == "" {
		return true
	}
	if len(branch) > 128 || strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") {
		return false
	}
	return !strings.ContainsFunc(branch, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func patchResourceRef(kind string, ref *resourceRef, in ResourceRefInput) error {
	if in.GitRef != nil {
		if kind != "repository" {
			return ErrValidation{Field: "git_ref", Message: "git ref is only supported for repository resources"}
		}
		ref.GitRef = *in.GitRef
	}
	if in.Mode != nil {
		if kind != "local_directory" {
			return ErrValidation{Field: "mode", Message: "mode is only supported for local directory resources"}
		}
		ref.Mode = *in.Mode
	}
	if in.DockerImage != nil {
		if kind != "local_directory" {
			return ErrValidation{Field: "docker_image", Message: "docker image is only supported for local directory resources"}
		}
		ref.DockerImage = strings.TrimSpace(*in.DockerImage)
	}
	if kind == "local_directory" && ref.Mode == "docker_worktree" && ref.DockerImage == "" {
		ref.DockerImage = "ubuntu:24.04"
	}
	if in.AutoPR != nil {
		ref.AutoPR = *in.AutoPR
	}
	if in.BaseBranch != nil {
		ref.BaseBranch = *in.BaseBranch
	}
	return nil
}

func normalizeResourceLabel(label string) (string, error) {
	if label == "" {
		return "", nil
	}
	normalized, err := validateDisplayName(label)
	if err != nil || strings.ContainsFunc(label, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) {
		return "", ErrValidation{Field: "label", Message: "label must be 1 to 80 characters without control or format characters"}
	}
	return normalized, nil
}

const repositoryHostLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`

var (
	repositoryUser    = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	repositoryHost    = regexp.MustCompile(`^` + repositoryHostLabel + `(?:\.` + repositoryHostLabel + `)*$`)
	repositoryPath    = regexp.MustCompile(`^[A-Za-z0-9._~+/-]*$`)
	repositoryGitRef  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	resourceMachineID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
	windowsDrivePath  = regexp.MustCompile(`^[A-Za-z]:[/\\]`)
)

func validateRepositoryURL(raw string) (string, error) {
	invalid := ErrValidation{Field: "url", Message: "expected an HTTP, HTTPS, SSH or user@host:path repository URL of at most 2000 bytes"}
	if len(raw) > 2000 || strings.Contains(raw, "%") {
		return "", invalid
	}
	scheme, rest, hasScheme := strings.Cut(raw, "://")
	if !hasScheme || (scheme != "http" && scheme != "https" && scheme != "ssh") {
		authority, path, _ := strings.Cut(raw, ":")
		user, host, _ := strings.Cut(authority, "@")
		if !repositoryUser.MatchString(user) || !validRepositoryHostname(host) || path == "" || !validRepositoryPath(path) {
			return "", invalid
		}
		return authority, nil
	}

	authority, path, hasPath := strings.Cut(rest, "/")
	if hasPath {
		path = "/" + path
	}
	user, hostPort, hasUser := strings.Cut(authority, "@")
	if hasUser {
		if scheme != "ssh" || strings.Contains(user, ":") {
			return "", ErrValidation{Field: "url", Message: "credentials do not belong in a repository URL"}
		}
		if !repositoryUser.MatchString(user) {
			return "", invalid
		}
	} else {
		user, hostPort = "", authority
	}
	host, ok := repositoryURLHost(hostPort)
	if !ok || !validRepositoryPath(path) {
		return "", invalid
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host != hostPort || parsed.Hostname() != host ||
		parsed.User.Username() != user || parsed.Path != path {
		return "", invalid
	}
	if hasUser {
		return user + "@" + host, nil
	}
	return host, nil
}

func validRepositoryHostname(host string) bool {
	return len(host) <= 253 && repositoryHost.MatchString(host)
}

func repositoryURLHost(authority string) (string, bool) {
	host, port, hasPort := strings.Cut(authority, ":")
	if strings.HasPrefix(authority, "[") {
		var suffix string
		var closed bool
		host, suffix, closed = strings.Cut(authority[1:], "]")
		addr, err := netip.ParseAddr(host)
		if !closed || err != nil || !addr.Is6() || addr.Zone() != "" {
			return "", false
		}
		port, hasPort = strings.CutPrefix(suffix, ":")
		if suffix != "" && !hasPort {
			return "", false
		}
	} else if !validRepositoryHostname(host) {
		return "", false
	}
	if hasPort {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 || strings.HasPrefix(port, "+") {
			return "", false
		}
	}
	return host, true
}

func validRepositoryPath(path string) bool {
	if !repositoryPath.MatchString(path) {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "." || part == ".." || strings.HasPrefix(part, "-") {
			return false
		}
	}
	return true
}

func validRepositoryGitRef(ref string) bool {
	if ref == "" {
		return true
	}
	if len(ref) > 200 || !repositoryGitRef.MatchString(ref) || strings.Contains(ref, "..") ||
		strings.Contains(ref, "//") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".lock") {
		return false
	}
	for part := range strings.SplitSeq(ref, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func controlOrFormat(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

func cleanDirectoryPath(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 4096 || strings.ContainsFunc(path, controlOrFormat) {
		return ""
	}
	separator, drive := "/", ""
	switch {
	case windowsDrivePath.MatchString(path):
		separator, drive = "\\", path[:2]
		path = strings.ReplaceAll(path[2:], "/", separator)
	case !strings.HasPrefix(path, "/"), strings.HasPrefix(path, "//"), strings.Contains(path, "\\"):
		return ""
	}
	var parts []string
	for part := range strings.SplitSeq(path, separator) {
		switch part {
		case ".", "..":
			return ""
		case "":
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return drive + separator + strings.Join(parts, separator)
}

func requireWorktreeCapabilityTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, machineID string) error {
	runtimes, err := q.ListMachineRuntimes(ctx, db.ListMachineRuntimesParams{WorkspaceID: wsID, MachineID: machineID})
	if err != nil {
		return fmt.Errorf("check machine worktree capability: %w", err)
	}
	if len(runtimes) == 0 || !parseRuntimeCapabilities(runtimes[0].Capabilities).LocalWorktree {
		return ErrWorktreeUnsupported
	}
	return nil
}

func requireDockerSandboxCapabilityTx(ctx context.Context, q *db.Queries, wsID uuid.UUID, machineID string, now time.Time) error {
	runtimes, err := q.ListMachineRuntimes(ctx, db.ListMachineRuntimesParams{WorkspaceID: wsID, MachineID: machineID})
	if err != nil {
		return fmt.Errorf("check machine docker sandbox capability: %w", err)
	}
	for _, rt := range runtimes {
		if !IsRuntimeOnline(now, rt.LastHeartbeatAt) {
			continue
		}
		caps := parseRuntimeCapabilities(rt.Capabilities)
		if caps.LocalWorktree && caps.DockerSandbox {
			return nil
		}
	}
	return ErrDockerSandboxUnsupported
}

func projectResourceWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "54000":
			return ErrValidation{Field: "url", Message: "repository URL exceeds the database index size limit"}
		case "23505":
			switch pgErr.ConstraintName {
			case "project_resources_repository_url", "project_resources_machine":
				return ErrDuplicateResource
			}
		}
	}
	return fmt.Errorf("%s: %w", action, err)
}

// Bounds of a verification check's timeout. A check that leaves it out runs
// with the default.
const (
	DefaultCheckTimeoutSeconds = 120
	MinCheckTimeoutSeconds     = 5
	MaxCheckTimeoutSeconds     = 600
	CheckTimeoutRangeMessage   = "timeout_seconds must be between 5 and 600"
)

func validateAndEncodeVerificationPolicy(policy *protocol.VerificationPolicy) ([]byte, error) {
	if policy == nil {
		return []byte("{}"), nil
	}
	if policy.MaxRepairAttempts < 0 || policy.MaxRepairAttempts > 2 {
		return nil, ErrValidation{Field: "verification_policy.max_repair_attempts", Message: "max_repair_attempts must be between 0 and 2"}
	}
	if len(policy.Checks) > 10 {
		return nil, ErrValidation{Field: "verification_policy.checks", Message: "at most 10 verification checks are allowed"}
	}
	if len(policy.Checks) == 0 && policy.MaxRepairAttempts == 0 && !policy.BlockOnFailure {
		return []byte("{}"), nil
	}
	normalized := protocol.VerificationPolicy{
		Checks:            make([]protocol.VerificationCheck, 0, len(policy.Checks)),
		MaxRepairAttempts: policy.MaxRepairAttempts,
		BlockOnFailure:    policy.BlockOnFailure,
	}
	for _, check := range policy.Checks {
		name := strings.TrimSpace(check.Name)
		if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
			return nil, ErrValidation{Field: "verification_policy.checks", Message: "check name must be 1 to 64 characters without control characters"}
		}
		cmd := strings.TrimSpace(check.Command)
		if cmd == "" || len(cmd) > 1024 || !utf8.ValidString(cmd) || strings.ContainsAny(cmd, "\x00\r\n") {
			return nil, ErrValidation{Field: "verification_policy.checks", Message: "check command must be 1 to 1024 UTF-8 bytes without line breaks or NUL"}
		}
		timeout := check.TimeoutSeconds
		if timeout == 0 {
			timeout = DefaultCheckTimeoutSeconds
		}
		if timeout < MinCheckTimeoutSeconds || timeout > MaxCheckTimeoutSeconds {
			return nil, ErrValidation{Field: "verification_policy.checks", Message: CheckTimeoutRangeMessage}
		}
		when := strings.TrimSpace(check.When)
		if when == "" {
			when = "always"
		}
		if when != "always" && when != "on_code_change" {
			return nil, ErrValidation{Field: "verification_policy.checks", Message: "when must be always or on_code_change"}
		}
		normalized.Checks = append(normalized.Checks, protocol.VerificationCheck{
			Name:           name,
			Command:        cmd,
			TimeoutSeconds: timeout,
			When:           when,
		})
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("encode verification policy: %w", err)
	}
	return encoded, nil
}

func decodeVerificationPolicy(raw []byte) *protocol.VerificationPolicy {
	if len(raw) == 0 {
		return nil
	}
	var policy protocol.VerificationPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return nil
	}
	if len(policy.Checks) == 0 {
		return nil
	}
	return &policy
}
