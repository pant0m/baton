// Command migrate applies or reverts the database migrations.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/service"
	schema "baton/server/migrations"
)

const usage = "usage: migrate up | migrate down [steps]"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	direction, rest := args[0], args[1:]

	steps := 1
	switch {
	case direction == "up" && len(rest) == 0:
	case direction == "down" && len(rest) == 0:
	case direction == "down" && len(rest) == 1:
		n, err := strconv.Atoi(rest[0])
		if err != nil || n < 1 {
			return fmt.Errorf("steps must be a positive integer, got %q\n%s", rest[0], usage)
		}
		steps = n
	default:
		return errors.New(usage)
	}

	url := os.Getenv("BATON_DATABASE_URL")
	if url == "" {
		return errors.New("BATON_DATABASE_URL is not set")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()

	// The runner reports what it finished even when it fails part-way, so the
	// versions are printed before the error is returned.
	if direction == "up" {
		applied, err := migrations.Up(ctx, pool, schema.FS)
		for _, version := range applied {
			fmt.Println("applied", version)
		}
		if err == nil {
			err = service.BackfillDocHistory(ctx, pool)
		}
		if err == nil && len(applied) == 0 {
			fmt.Println("no pending migrations")
		}
		return err
	}

	reverted, err := migrations.Down(ctx, pool, schema.FS, steps)
	for _, version := range reverted {
		fmt.Println("reverted", version)
	}
	if err == nil && len(reverted) == 0 {
		fmt.Println("no migrations to revert")
	}
	return err
}
