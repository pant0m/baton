// Command baton is the Baton command-line client.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"baton/server/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := cli.NewRootCmd(cli.Deps{})
	if err := cmd.ExecuteContext(ctx); err != nil {
		cmd.PrintErrln(err)
		os.Exit(cli.ExitCode(err))
	}
}
