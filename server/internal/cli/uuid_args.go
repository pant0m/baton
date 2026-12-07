package cli

import (
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

// requireUUIDArg refuses a path argument that is not a UUID before any request
// is sent. Only commands whose server route reads the argument as a UUID use
// it; a command that also takes an identifier or a name sends the value on.
func requireUUIDArg(name, value string) error {
	if id, err := uuid.Parse(value); err != nil || id == uuid.Nil {
		return usageErrorf("%s must be a valid UUID, got %q", name, truncateRejected(value))
	}
	return nil
}

// uuidArgs is cobra.ExactArgs(len(names)) that also requires every argument to
// be a UUID. names label the arguments in the message.
func uuidArgs(names ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(len(names))(cmd, args); err != nil {
			return err
		}
		for i, name := range names {
			if err := requireUUIDArg(name, args[i]); err != nil {
				return err
			}
		}
		return nil
	}
}

// uuidArgsAtLeastOne is cobra.MinimumNArgs(1) that also requires every
// argument to be a UUID, so a batch is refused before its first request.
func uuidArgsAtLeastOne(name string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.MinimumNArgs(1)(cmd, args); err != nil {
			return err
		}
		for _, arg := range args {
			if err := requireUUIDArg(name, arg); err != nil {
				return err
			}
		}
		return nil
	}
}
