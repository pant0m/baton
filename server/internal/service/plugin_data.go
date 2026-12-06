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
		return nil, ErrValidation{Field: "value", Message: "expected a JSON value"}
	}
	if compact.Len() > 64<<10 {
		return nil, ErrValidation{Field: "value", Message: "value exceeds 64 KiB"}
	}
	raw := compact.Bytes()
	switch raw[0] {
	case '{':
	case '[':
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, ErrValidation{Field: "value", Message: "invalid rows"}
		}
		for i, row := range rows {
			if row[0] != '{' {
				return nil, ErrValidation{Field: fmt.Sprintf("value[%d]", i), Message: "expected a row object"}
			}
		}
	default:
		return nil, ErrValidation{Field: "value", Message: "expected an object or array of rows"}
	}
	return raw, nil
}

func (s *PluginService) PutData(ctx context.Context, ws, plugin uuid.UUID, key string, in PluginDataInput) error {
	principal, isRun := RunPrincipalFrom(ctx)
	viewer, isMember := ViewerFromContext(ctx)
	if isRun && (principal.WorkspaceID != ws || viewerIsGuest(ctx)) || !isRun && (!isMember || !CanAdministerWorkspace(viewer.Role)) {
		return ErrRunForbidden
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
		if in.ProjectID != nil {
			if _, err := q.LockProjectsForShare(ctx, db.LockProjectsForShareParams{WorkspaceID: ws, Ids: []uuid.UUID{*in.ProjectID}}); err != nil {
				return fmt.Errorf("lock plugin data project: %w", err)
			}
			if _, err := visibleProject(ctx, q, ws, *in.ProjectID); err != nil {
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
		if isRun {
			if err := fenceRunTokenWrite(ctx, q, ws, s.now); err != nil {
				return err
			}
			bound, err := q.PluginBoundToAgent(ctx, db.PluginBoundToAgentParams{WorkspaceID: ws, AgentID: principal.AgentID, PluginID: plugin})
			if err != nil {
				return fmt.Errorf("check plugin binding: %w", err)
			}
			if !bound {
				return ErrRunForbidden
			}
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
			return ErrValidation{Field: "key", Message: "plugin exceeds 128 keys"}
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

func (s *PluginService) GetData(ctx context.Context, ws, plugin uuid.UUID, key string, project *uuid.UUID) (json.RawMessage, error) {
	if _, run := RunPrincipalFrom(ctx); run {
		return nil, ErrRunForbidden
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
	return value, err
}
