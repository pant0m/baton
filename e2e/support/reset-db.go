// Command reset-db prepares the isolated Playwright database and its fixtures.
//
// With no arguments it recreates baton_e2e. "member <workspace> <user>" adds a workspace member, and
// "expire-runtime <workspace> <runtime>" moves a stopped runtime's last heartbeat outside the online window
// so tests do not have to wait for it to go offline.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := prepareDatabase(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "prepare e2e database:", err)
		os.Exit(1)
	}
}

func prepareDatabase(ctx context.Context, fixture []string) error {
	cfg, err := pgx.ParseConfig(os.Getenv("BATON_DATABASE_URL"))
	if err != nil {
		return errors.New("invalid BATON_DATABASE_URL for the end-to-end database")
	}
	switch cfg.Host {
	case "127.0.0.1", "::1", "localhost":
	default:
		return errors.New("BATON_DATABASE_URL must use a loopback host")
	}
	switch {
	case len(fixture) == 0:
		cfg.Database = "postgres"
	case len(fixture) == 3 && (fixture[0] == "member" || fixture[0] == "expire-runtime" || fixture[0] == "reset-epoch" || fixture[0] == "oversize" || fixture[0] == "oversize-word"):
		cfg.Database = "baton_e2e"
	default:
		return errors.New("expected member or expire-runtime with a workspace ID and a row ID")
	}
	cfg.Fallbacks = nil

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if len(fixture) == 3 {
		return applyFixture(ctx, conn, fixture[0], fixture[1], fixture[2])
	}
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS baton_e2e"); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE DATABASE baton_e2e")
	return err
}

func applyFixture(ctx context.Context, conn *pgx.Conn, kind, workspaceID, id string) error {
	if kind == "oversize-word" {
		_, err := conn.Exec(ctx, "UPDATE docs SET content=repeat('x', 2097153) WHERE workspace_id=$1 AND id=$2", workspaceID, id)
		return err
	}
	if kind == "oversize" {
		_, err := conn.Exec(ctx, "UPDATE docs SET content=repeat('plain document text ', 104858) || 'end' WHERE workspace_id=$1 AND id=$2", workspaceID, id)
		return err
	}
	if kind == "reset-epoch" {
		_, err := conn.Exec(ctx, "UPDATE doc_collab_states SET state=NULL WHERE workspace_id=$1 AND doc_id=$2", workspaceID, id)
		return err
	}
	if kind == "member" {
		_, err := conn.Exec(ctx, "INSERT INTO members (workspace_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')",
			workspaceID, id)
		return err
	}
	tag, err := conn.Exec(ctx, `UPDATE runtimes SET last_heartbeat_at = now() - interval '10 minutes'
		WHERE workspace_id = $1::uuid AND id = $2::uuid`, workspaceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("runtime not found")
	}
	return nil
}
