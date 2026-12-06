package migrations

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	"baton/server/internal/workspacekey"
	db "baton/server/pkg/db/generated"
	"github.com/jackc/pgx/v5"
)

func migrateMCPCredentials(ctx context.Context, tx pgx.Tx, up bool) error {
	q := db.New(tx)
	workspaces, err := q.ListMCPMigrationWorkspaces(ctx)
	if err != nil {
		return fmt.Errorf("list MCP workspaces: %w", err)
	}
	if len(workspaces) == 0 {
		return nil
	}
	master := []byte(os.Getenv("BATON_JWT_SECRET"))
	if len(master) < 32 {
		return errors.New("BATON_JWT_SECRET from the existing deployment is required to migrate MCP credentials")
	}
	legacy := sha256.Sum256(append([]byte("baton-mcp-oauth-v1:"), master...))
	for _, ws := range workspaces {
		var version int32
		var dek workspacekey.Key
		if up {
			version, dek, err = workspacekey.Active(ctx, q, ws, master, time.Now())
			if err != nil {
				return err
			}
		}
		_, err = workspacekey.RewriteMCP(ctx, q, ws, version, func(old int32) (workspacekey.Transform, workspacekey.Transform, error) {
			if up {
				return dek.Encrypt, workspacekey.Reencrypt(legacy[:], dek), nil
			}
			if old == 0 {
				missing := func(string) (string, error) {
					return "", errors.New("missing workspace key version for stored MCP credential")
				}
				return missing, missing, nil
			}
			key, err := workspacekey.Load(ctx, q, ws, old, master)
			return workspacekey.Key(key).Decrypt, workspacekey.Reencrypt(key, legacy[:]), err
		})
		if err != nil {
			return fmt.Errorf("convert MCP credentials: %w", err)
		}
	}
	return nil
}
