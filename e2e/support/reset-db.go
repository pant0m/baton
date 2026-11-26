// Command reset-db prepares the isolated Playwright database and its member fixtures.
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

func prepareDatabase(ctx context.Context, membership []string) error {
	cfg, err := pgx.ParseConfig(os.Getenv("BATON_DATABASE_URL"))
	if err != nil {
		return errors.New("invalid BATON_DATABASE_URL for the end-to-end database")
	}
	switch cfg.Host {
	case "127.0.0.1", "::1", "localhost":
	default:
		return errors.New("BATON_DATABASE_URL must use a loopback host")
	}
	switch len(membership) {
	case 0:
		cfg.Database = "postgres"
	case 2:
		cfg.Database = "baton_e2e"
	default:
		return errors.New("expected a workspace ID and user ID")
	}
	cfg.Fallbacks = nil

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if len(membership) == 2 {
		_, err := conn.Exec(ctx, "INSERT INTO members (workspace_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')",
			membership[0], membership[1])
		return err
	}
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS baton_e2e"); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE DATABASE baton_e2e")
	return err
}
