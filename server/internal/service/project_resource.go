package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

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
	var result db.ProjectResource
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Serialize position assignment and resource writes with deletion of the parent.
		if _, err := lockProject(ctx, q, wsID, projectID); err != nil {
			return err
		}
		ref, err := createResourceRef(in.Kind, in.Ref)
		if err != nil {
			return err
		}
		if err := validateResourceLabel(in.Label); err != nil {
			return err
		}
		data, err := json.Marshal(ref)
		if err != nil {
			return fmt.Errorf("encode project resource reference: %w", err)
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
			Label: in.Label, Position: int32(position), CreatedBy: actor, CreatedAt: s.now(),
		})
		if err != nil {
			return resourceWriteError("add project resource", err)
		}
		return nil
	})
	if err != nil {
		return db.ProjectResource{}, err
	}
	return result, nil
}

func (s *ProjectService) UpdateResource(ctx context.Context, wsID, projectID, id uuid.UUID, in UpdateProjectResourceInput) (db.ProjectResource, error) {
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
			if err := validateResourceLabel(*in.Label); err != nil {
				return err
			}
			row.Label = *in.Label
		}
		if in.Position != nil {
			row.Position = *in.Position
		}
		result, err = q.UpdateProjectResource(ctx, db.UpdateProjectResourceParams{
			WorkspaceID: wsID, ProjectID: projectID, ID: id, Ref: data,
			Label: row.Label, Position: row.Position, UpdatedAt: s.now(),
		})
		if err != nil {
			return resourceWriteError("update project resource", err)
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
		if !validRepositoryURL(ref.URL) {
			return ref, ErrValidation{Field: "url", Message: "expected an HTTP, HTTPS, SSH or user@host:path repository URL of at most 2000 characters"}
		}
		in.URL = nil
	case "local_directory":
		if in.MachineID != nil {
			ref.MachineID = *in.MachineID
		}
		if ref.MachineID == "" || utf8.RuneCountInString(ref.MachineID) > 128 || strings.ContainsFunc(ref.MachineID, unicode.IsControl) {
			return ref, ErrValidation{Field: "machine_id", Message: "machine ID must be 1 to 128 characters without control characters"}
		}
		if in.Path != nil {
			ref.Path = cleanDirectoryPath(*in.Path)
		}
		if ref.Path == "" {
			return ref, ErrValidation{Field: "path", Message: "path must be an absolute POSIX or Windows path of at most 4096 characters"}
		}
		in.MachineID, in.Path = nil, nil
		ref.Mode = "in_place"
	default:
		return ref, ErrValidation{Field: "kind", Message: "resource kind must be repository or local_directory"}
	}
	err := patchResourceRef(kind, &ref, in)
	return ref, err
}

func patchResourceRef(kind string, ref *resourceRef, in ResourceRefInput) error {
	for _, field := range []struct {
		name  string
		value *string
	}{{"url", in.URL}, {"machine_id", in.MachineID}, {"path", in.Path}} {
		if field.value != nil {
			return ErrValidation{Field: field.name, Message: "resource identity fields cannot be changed"}
		}
	}
	if in.GitRef != nil {
		if kind != "repository" || utf8.RuneCountInString(*in.GitRef) > 200 || strings.ContainsFunc(*in.GitRef, spaceOrControl) {
			return ErrValidation{Field: "git_ref", Message: "repository git ref must be at most 200 characters without whitespace or control characters"}
		}
		ref.GitRef = *in.GitRef
	}
	if in.Mode != nil {
		if kind != "local_directory" || (*in.Mode != "in_place" && *in.Mode != "worktree") {
			return ErrValidation{Field: "mode", Message: "local directory mode must be in_place or worktree"}
		}
		ref.Mode = *in.Mode
	}
	return nil
}

func validateResourceLabel(label string) error {
	if strings.ContainsRune(label, 0) {
		return ErrValidation{Field: "label", Message: "label must not contain null characters"}
	}
	return nil
}

var scpRepositoryURL = regexp.MustCompile(`^[^@/:]+@(?:\[[0-9A-Fa-f:.]+\]|[^@/:]+):.+$`)

func validRepositoryURL(raw string) bool {
	if raw == "" || utf8.RuneCountInString(raw) > 2000 || strings.ContainsFunc(raw, spaceOrControl) {
		return false
	}
	if scpRepositoryURL.MatchString(raw) {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Hostname() != "" &&
		(parsed.Scheme == "http" || parsed.Scheme == "https" || parsed.Scheme == "ssh")
}

func spaceOrControl(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

func cleanDirectoryPath(path string) string {
	if strings.ContainsRune(path, 0) || utf8.RuneCountInString(path) > 4096 {
		return ""
	}
	if strings.HasPrefix(path, "/") {
		return "/" + strings.TrimRight(path[1:], "/")
	}
	if len(path) >= 3 && ((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) && path[1:3] == ":\\" {
		return path[:3] + strings.TrimRight(path[3:], "/\\")
	}
	return ""
}

func resourceWriteError(action string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "project_resources_repository_url", "project_resources_machine":
			return ErrDuplicateResource
		}
	}
	return fmt.Errorf("%s: %w", action, err)
}
