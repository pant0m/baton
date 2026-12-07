package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	db "baton/server/pkg/db/generated"
	"baton/server/pkg/db/pgconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type PluginDataInput struct {
	ProjectID *uuid.UUID      `json:"project_id,omitempty"`
	Value     json.RawMessage `json:"value"`
}

// UnmarshalJSON rejects a repeated field; the standard decoder would keep the last copy and store it.
func (in *PluginDataInput) UnmarshalJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err == nil && token == json.Delim('{') {
		seen := map[string]bool{}
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				break
			}
			field, _ := name.(string)
			if seen[field] {
				return ErrValidation{Field: field, Message: fmt.Sprintf("field %q is given more than once", field)}
			}
			seen[field] = true
			if err := dec.Decode(new(json.RawMessage)); err != nil {
				break
			}
		}
	}
	type fields PluginDataInput
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	return strict.Decode((*fields)(in))
}

func validatePluginDataKey(key string, project *uuid.UUID) error {
	if !pluginNamePattern.MatchString(key) {
		return ErrValidation{Field: "key", Message: "expected a key of 1 to 64 letters, digits, dots, underscores or hyphens"}
	}
	if project != nil && *project == uuid.Nil {
		return ErrValidation{Field: "project_id", Message: "expected a project UUID"}
	}
	return nil
}

func pluginDataValue(value json.RawMessage) ([]byte, error) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		return nil, ErrValidation{Field: "value", Message: "expected a JSON value: pass a JSON object (for example {\"count\":1}) or an array of row objects (for example [{\"id\":\"1\",\"label\":\"ok\"}])"}
	}
	if compact.Len() > 64<<10 {
		return nil, ErrValidation{Field: "value", Message: "value exceeds 64 KiB"}
	}
	raw := compact.Bytes()
	if field, key, ok := duplicateJSONKey(raw); ok {
		return nil, ErrValidation{Field: field, Message: fmt.Sprintf("duplicate key %q in an object", key)}
	}
	switch raw[0] {
	case '{':
	case '[':
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, ErrValidation{Field: "value", Message: "invalid rows: expected a JSON array of row objects, for example [{\"id\":\"1\",\"label\":\"ok\"}]"}
		}
		for i, row := range rows {
			if row[0] != '{' {
				return nil, ErrValidation{Field: fmt.Sprintf("value[%d]", i), Message: "invalid rows: expected a row object (for example {\"id\":\"1\"}), not a scalar or nested array"}
			}
		}
	default:
		return nil, ErrValidation{Field: "value", Message: "expected a JSON object (for example {\"count\":1}) or an array of row objects (for example [{\"id\":\"1\"}])"}
	}
	return raw, nil
}

// duplicateJSONKey finds the first object that repeats a key; json columns would keep both copies.
func duplicateJSONKey(raw []byte) (field, key string, found bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func(path string) bool
	walk = func(path string) bool {
		token, err := dec.Token()
		if err != nil {
			return false
		}
		switch token {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				name, err := dec.Token()
				if err != nil {
					return false
				}
				k, _ := name.(string)
				if seen[k] {
					field, key, found = path, k, true
					return true
				}
				seen[k] = true
				if walk(path + "." + k) {
					return true
				}
			}
			_, _ = dec.Token()
		case json.Delim('['):
			for i := 0; dec.More(); i++ {
				if walk(fmt.Sprintf("%s[%d]", path, i)) {
					return true
				}
			}
			_, _ = dec.Token()
		}
		return false
	}
	walk("value")
	return field, key, found
}

// pluginDataWriter checks who may change plugin data: bound agent runs, and workspace administrators.
func pluginDataWriter(ctx context.Context, ws uuid.UUID) (RunPrincipal, bool, error) {
	principal, isRun := RunPrincipalFrom(ctx)
	viewer, isMember := ViewerFromContext(ctx)
	if isRun {
		if principal.WorkspaceID != ws {
			return RunPrincipal{}, false, runWorkspaceForbidden(principal.WorkspaceID)
		}
		if viewerIsGuest(ctx) {
			return RunPrincipal{}, false, RunForbidden("guest-triggered runs cannot write plugin data")
		}
	} else if !isMember || !CanAdministerWorkspace(viewer.Role) {
		return RunPrincipal{}, false, RunForbidden("writing plugin data requires an active run bound to the plugin or a workspace admin")
	}
	return principal, isRun, nil
}

// lockPluginDataOwner takes the plugin data write locks in rank order and checks the run's binding.
func (s *PluginService) lockPluginDataOwner(ctx context.Context, q *db.Queries, ws, plugin uuid.UUID, project *uuid.UUID, principal RunPrincipal, isRun bool) error {
	if project != nil {
		if _, err := q.LockProjectsForShare(ctx, db.LockProjectsForShareParams{WorkspaceID: ws, Ids: []uuid.UUID{*project}}); err != nil {
			return fmt.Errorf("lock plugin data project: %w", err)
		}
		if _, err := visibleProject(ctx, q, ws, *project); err != nil {
			return err
		}
	}
	row, err := q.LockPluginForWrite(ctx, db.LockPluginForWriteParams{WorkspaceID: ws, ID: plugin})
	if err != nil {
		return pluginWriteError("lock plugin data owner", err)
	}
	if !row.Enabled {
		return ErrPluginNotFound
	}
	if !isRun {
		return nil
	}
	if err := fenceRunTokenWrite(ctx, q, ws, s.now); err != nil {
		return err
	}
	bound, err := q.PluginBoundToAgent(ctx, db.PluginBoundToAgentParams{WorkspaceID: ws, AgentID: principal.AgentID, PluginID: plugin})
	if err != nil {
		return fmt.Errorf("check plugin binding: %w", err)
	}
	if !bound {
		return ErrPluginNotBound
	}
	return nil
}

func (s *PluginService) PutData(ctx context.Context, ws, plugin uuid.UUID, key string, in PluginDataInput) error {
	principal, isRun, err := pluginDataWriter(ctx, ws)
	if err != nil {
		return err
	}
	if err := validatePluginDataKey(key, in.ProjectID); err != nil {
		return err
	}
	value, err := pluginDataValue(in.Value)
	if err != nil {
		return err
	}
	scope := pgconv.UUIDPtr(in.ProjectID)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.lockPluginDataOwner(ctx, q, ws, plugin, in.ProjectID, principal, isRun); err != nil {
			return err
		}
		usage, err := q.PluginDataUsageExceptKey(ctx, db.PluginDataUsageExceptKeyParams{WorkspaceID: ws, PluginID: plugin, ProjectID: scope, Key: key, Value: value})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
			return ErrValidation{Field: "value", Message: "value cannot be stored as JSON"}
		}
		if err != nil {
			return fmt.Errorf("read plugin data usage: %w", err)
		}
		if usage.Keys >= 128 {
			return ErrValidation{Field: "key", Message: "plugin exceeds 128 keys; delete unused keys first"}
		}
		if usage.ValueBytes > 64<<10 {
			return ErrValidation{Field: "value", Message: "value exceeds 64 KiB"}
		}
		if usage.Bytes+int64(usage.ValueBytes) > 1<<20 {
			return ErrValidation{Field: "value", Message: "plugin data exceeds 1 MiB"}
		}
		err = q.PutPluginData(ctx, db.PutPluginDataParams{WorkspaceID: ws, PluginID: plugin, ProjectID: scope, Key: key, Value: value, SizeBytes: usage.ValueBytes})
		if err != nil {
			return fmt.Errorf("store plugin data: %w", err)
		}
		return nil
	})
}

// DeleteData removes one key and returns how many rows it removed; deleting a
// key that was never written succeeds and removes none.
func (s *PluginService) DeleteData(ctx context.Context, ws, plugin uuid.UUID, key string, project *uuid.UUID) (int64, error) {
	principal, isRun, err := pluginDataWriter(ctx, ws)
	if err != nil {
		return 0, err
	}
	if err := validatePluginDataKey(key, project); err != nil {
		return 0, err
	}
	var removed int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.lockPluginDataOwner(ctx, q, ws, plugin, project, principal, isRun); err != nil {
			return err
		}
		var err error
		removed, err = q.DeletePluginDataKey(ctx, db.DeletePluginDataKeyParams{WorkspaceID: ws, PluginID: plugin, Key: key, ProjectID: pgconv.UUIDPtr(project)})
		if err != nil {
			return fmt.Errorf("delete plugin data key: %w", err)
		}
		return nil
	})
	return removed, err
}

// GetData returns nil for a key the plugin has not written.
func (s *PluginService) GetData(ctx context.Context, ws, plugin uuid.UUID, key string, project *uuid.UUID) (json.RawMessage, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return nil, RunForbidden("run tokens cannot read plugin data via this endpoint; sign in as a workspace member")
	}
	if viewer, ok := ViewerFromContext(ctx); !ok || viewer.Role == RoleGuest {
		return nil, ErrRunForbidden
	}
	if err := validatePluginDataKey(key, project); err != nil {
		return nil, err
	}
	var value []byte
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if project != nil {
			if _, err := visibleProject(ctx, q, ws, *project); err != nil {
				return err
			}
		}
		var err error
		value, err = q.GetPluginData(ctx, db.GetPluginDataParams{WorkspaceID: ws, PluginID: plugin, Key: key, ProjectID: pgconv.UUIDPtr(project)})
		return pluginWriteError("read plugin data", err)
	})
	if err != nil || value == nil {
		return nil, err
	}
	return value, nil
}
