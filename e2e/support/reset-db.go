// Command reset-db prepares the isolated Playwright database.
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
	if err := resetDatabase(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "reset e2e database:", err)
		os.Exit(1)
	}
}

func resetDatabase(ctx context.Context) error {
	cfg, err := pgx.ParseConfig(os.Getenv("BATON_DATABASE_URL"))
	if err != nil {
		return errors.New("invalid BATON_DATABASE_URL for the end-to-end database")
	}
	switch cfg.Host {
	case "127.0.0.1", "::1", "localhost":
	default:
		return errors.New("BATON_DATABASE_URL must use a loopback host")
	}
	cfg.Database = "postgres"
	cfg.Fallbacks = nil

	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS baton_e2e"); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE DATABASE baton_e2e")
	return err
}
