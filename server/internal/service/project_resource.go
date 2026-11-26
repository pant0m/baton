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
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "baton/server/pkg/db/generated"
)

var (
	ErrProjectResourceNotFound = errors.New("project resource not found")
	ErrDuplicateResource       = errors.New("resource already exists in this project")
)

type ResourceRefInput struct {
	URL       *string `json:"url"`
	GitRef    *string `json:"git_ref"`
	MachineID *string `json:"machine_id"`
	Path      *string `json:"path"`
	Mode      *string `json:"mode"`
}

type AddProjectResourceInput struct {
	Kind  string           `json:"kind"`
	Ref   ResourceRefInput `json:"ref"`
	Label string           `json:"label"`
}

type UpdateProjectResourceInput struct {
	Kind     *string          `json:"kind"`
	Ref      ResourceRefInput `json:"ref"`
	Label    *string          `json:"label"`
	Position *int32           `json:"position"`
}

type resourceRef struct {
	URL       string `json:"url,omitempty"`
	GitRef    string `json:"git_ref,omitempty"`
	MachineID string `json:"machine_id,omitempty"`
	Path      string `json:"path,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

func (s *ProjectService) ListResources(ctx context.Context, wsID, projectID uuid.UUID) ([]db.ProjectResource, error) {
	var resources []db.ProjectResource
	// Check the parent and read its children from the same snapshot.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.GetProject(ctx, db.GetProjectParams{WorkspaceID: wsID, ID: projectID}); err != nil {
			return projectLookupError("find project for resource list", err)
		}
		var err error
		resources, err = q.ListProjectResources(ctx, db.ListProjectResourcesParams{WorkspaceID: wsID, ProjectID: projectID})
		if err != nil {
			return fmt.Errorf("list project resources: %w", err)
		}
		return nil
	})
	return resources, err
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
	data, err := json.Marshal(ref)
	if err != nil {
		return db.ProjectResource{}, fmt.Errorf("encode project resource reference: %w", err)
	}
	var result db.ProjectResource
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Serialize position assignment and resource writes with deletion of the parent.
		if _, err := lockProject(ctx, q, wsID, projectID); err != nil {
			return err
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
			Label: label, Position: int32(position), CreatedBy: actor, CreatedAt: s.now(),
		})
		if err != nil {
			return projectWriteError("add project resource", err)
		}
		return nil
	})
	if err != nil {
		return db.ProjectResource{}, err
	}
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
	var result db.ProjectResource
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := lockProject(ctx, q, wsID, projectID); err != nil {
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
		if err := patchResourceRef(row.Kind, &ref, in.Ref); err != nil {
			return err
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
			Label: row.Label, Position: row.Position, UpdatedAt: s.now(),
		})
		if err != nil {
			return projectWriteError("update project resource", err)
		}
		return nil
	})
	if err != nil {
		return db.ProjectResource{}, err
	}
	return result, nil
}

func (s *ProjectService) RemoveResource(ctx context.Context, wsID, projectID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := lockProject(ctx, q, wsID, projectID); err != nil {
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
}

func createResourceRef(kind string, in ResourceRefInput) (resourceRef, error) {
	var ref resourceRef
	switch kind {
	case "repository":
		if in.URL != nil {
			ref.URL = strings.TrimSpace(*in.URL)
		}
		if err := validateRepositoryURL(ref.URL); err != nil {
			return ref, err
		}
		in.URL = nil
	case "local_directory":
		if in.MachineID != nil {
			ref.MachineID = strings.TrimSpace(*in.MachineID)
		}
		if len(ref.MachineID) > 128 || !resourceMachineID.MatchString(ref.MachineID) {
			return ref, ErrValidation{Field: "machine_id", Message: "machine ID must be 1 to 128 bytes using letters, digits, dots, underscores, hyphens or colons"}
		}
		if in.Path != nil {
			ref.Path = cleanDirectoryPath(*in.Path)
		}
		if ref.Path == "" {
			return ref, ErrValidation{Field: "path", Message: "path must be an absolute POSIX or Windows drive path of at most 4096 bytes without parent segments"}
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
		if err := validateRepositoryURL(strings.TrimSpace(*in.URL)); err != nil {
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
	if in.Mode != nil && *in.Mode != "in_place" && *in.Mode != "worktree" {
		return ErrValidation{Field: "mode", Message: "local directory mode must be in_place or worktree"}
	}
	return nil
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

const (
	repositoryUserPattern = `[A-Za-z0-9._][A-Za-z0-9._-]*`
	repositoryHostPattern = `[A-Za-z0-9.][A-Za-z0-9.-]*`
)

var (
	scpRepositoryURL  = regexp.MustCompile(`^` + repositoryUserPattern + `@` + repositoryHostPattern + `:.+$`)
	repositoryUser    = regexp.MustCompile(`^` + repositoryUserPattern + `$`)
	repositoryHost    = regexp.MustCompile(`^` + repositoryHostPattern + `(?::[0-9]+)?$`)
	repositoryIPv6    = regexp.MustCompile(`^\[([0-9A-Fa-f:.]+)\](?::[0-9]+)?$`)
	repositoryGitRef  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	resourceMachineID = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
	windowsDrivePath  = regexp.MustCompile(`^[A-Za-z]:[/\\]`)
)

func validateRepositoryURL(raw string) error {
	invalid := ErrValidation{Field: "url", Message: "expected an HTTP, HTTPS, SSH or user@host:path repository URL of at most 2000 bytes"}
	if len(raw) > 2000 || strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, "?#") ||
		strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || controlOrFormat(r) }) {
		return invalid
	}
	if scpRepositoryURL.MatchString(raw) {
		return nil
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || (scheme != "http" && scheme != "https" && scheme != "ssh") {
		return invalid
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return invalid
	}
	if parsed.User != nil {
		_, hasPassword := parsed.User.Password()
		if scheme != "ssh" || hasPassword {
			return ErrValidation{Field: "url", Message: "credentials do not belong in a repository URL"}
		}
		authority, _, _ := strings.Cut(rest, "/")
		user := authority[:strings.LastIndex(authority, "@")]
		if !repositoryUser.MatchString(user) {
			return invalid
		}
	}
	if repositoryHost.MatchString(parsed.Host) {
		return nil
	}
	if match := repositoryIPv6.FindStringSubmatch(parsed.Host); match != nil {
		if addr, err := netip.ParseAddr(match[1]); err == nil && addr.Is6() {
			return nil
		}
	}
	return invalid
}

func validRepositoryGitRef(ref string) bool {
	return ref == "" || len(ref) <= 200 && repositoryGitRef.MatchString(ref) &&
		!strings.Contains(ref, "..") && !strings.Contains(ref, "//") &&
		!strings.HasSuffix(ref, "/") && !strings.HasSuffix(ref, ".lock")
}

func controlOrFormat(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

func cleanDirectoryPath(path string) string {
	path = strings.TrimSpace(path)
	if len(path) > 4096 || strings.ContainsFunc(path, controlOrFormat) {
		return ""
	}
	separator := "/"
	switch {
	case windowsDrivePath.MatchString(path):
		separator = "\\"
		path = strings.ReplaceAll(path, "/", separator)
	case strings.HasPrefix(path, "//"), strings.HasPrefix(path, "/\\"), !strings.HasPrefix(path, "/"):
		return ""
	}
	for part := range strings.SplitSeq(path, separator) {
		if part == ".." {
			return ""
		}
	}
	path = strings.TrimRight(path, separator)
	if separator == "\\" && len(path) == 2 {
		return ""
	}
	return path
}

func projectWriteError(action string, err error) error {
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
