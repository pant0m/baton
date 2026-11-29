package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"
)

// Exit codes of the baton command. Scripts and agents branch on them, so a
// code never changes meaning:
//
//   - ExitOK: the command succeeded.
//   - ExitGeneral: any other failure: network, I/O, a conflict, rate
//     limiting, a server error, or cancellation.
//   - ExitUsage: the command line or local configuration is wrong (unknown
//     command or flag, wrong argument count, an invalid flag or config value,
//     no workspace selected), or the server rejected the request as invalid
//     (HTTP 400 or code "validation").
//   - ExitAuth: the CLI is not logged in, its token is malformed or was
//     rejected, the command needs a personal login, or the server answered
//     HTTP 401 or 403.
//   - ExitNotFound: the server answered HTTP 404 or code "not_found", or the
//     named workspace does not exist.
const (
	ExitOK       = 0
	ExitGeneral  = 1
	ExitUsage    = 2
	ExitAuth     = 3
	ExitNotFound = 4
)

// UsageError marks an invalid command line or local configuration
// (ExitUsage). Its text is the wrapped error's.
type UsageError struct{ Err error }

func (e UsageError) Error() string { return e.Err.Error() }
func (e UsageError) Unwrap() error { return e.Err }

// AuthError marks a missing, malformed, or rejected credential (ExitAuth).
// Its text is the wrapped error's.
type AuthError struct{ Err error }

func (e AuthError) Error() string { return e.Err.Error() }
func (e AuthError) Unwrap() error { return e.Err }

// NotFoundError marks a resource that does not exist (ExitNotFound). Its text
// is the wrapped error's.
type NotFoundError struct{ Err error }

func (e NotFoundError) Error() string { return e.Err.Error() }
func (e NotFoundError) Unwrap() error { return e.Err }

func usageError(text string) error { return UsageError{errors.New(text)} }

func usageErrorf(format string, args ...any) error {
	return UsageError{fmt.Errorf(format, args...)}
}

func authError(text string) error { return AuthError{errors.New(text)} }

func notFoundErrorf(format string, args ...any) error {
	return NotFoundError{fmt.Errorf(format, args...)}
}

// ExitCode returns the process exit status for the error a baton command
// returned. The outermost classified error in the chain decides; an error
// nothing classifies is ExitGeneral.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	if code, ok := classify(err); ok {
		return code
	}
	return ExitGeneral
}

func classify(err error) (int, bool) {
	switch e := err.(type) {
	case nil:
		return 0, false
	case UsageError:
		return ExitUsage, true
	case AuthError:
		return ExitAuth, true
	case NotFoundError:
		return ExitNotFound, true
	case *APIError:
		return e.exitCode(), true
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if code, ok := classify(inner); ok {
				return code, true
			}
		}
		return 0, false
	default:
		return classify(errors.Unwrap(err))
	}
}

func (e *APIError) exitCode() int {
	switch {
	case e.Status == http.StatusBadRequest || e.Code == "validation":
		return ExitUsage
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden || e.Code == "unauthorized" || e.Code == "forbidden":
		return ExitAuth
	case e.Status == http.StatusNotFound || e.Code == "not_found":
		return ExitNotFound
	default:
		return ExitGeneral
	}
}

// withExitClass returns err classified like class, for an error rebuilt from
// class's text (for example to redact it).
func withExitClass(class, err error) error {
	switch ExitCode(class) {
	case ExitUsage:
		return UsageError{err}
	case ExitAuth:
		return AuthError{err}
	case ExitNotFound:
		return NotFoundError{err}
	default:
		return err
	}
}

// classifyUsageErrors makes every command-line error Cobra reports for the
// tree under root a UsageError, keeping Cobra's text: flag parse errors,
// argument count errors, missing required flags, flag group violations, and
// unknown commands.
func classifyUsageErrors(root *cobra.Command) {
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return UsageError{err} })
	// Cobra reports an unknown command only for a root without Args, and a
	// root that is not runnable answers every argument with its help. A
	// runnable root with its own Args check reports it as a UsageError.
	root.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usageErrorf("unknown command %q for %q%s", args[0], cmd.CommandPath(), commandSuggestions(cmd, args[0]))
		}
		return nil
	}
	root.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		for _, child := range cmd.Commands() {
			visit(child)
		}
		if cmd == root || !cmd.Runnable() {
			return
		}
		args := cmd.Args
		if args == nil {
			args = cobra.ArbitraryArgs
		}
		// Cobra validates required flags and flag groups after Args, so
		// checking them here reports them as usage errors first.
		cmd.Args = func(cmd *cobra.Command, positional []string) error {
			for _, check := range []func() error{
				func() error { return args(cmd, positional) },
				cmd.ValidateRequiredFlags,
				cmd.ValidateFlagGroups,
			} {
				if err := check(); err != nil {
					return UsageError{err}
				}
			}
			return nil
		}
	}
	visit(root)
}

// commandSuggestions is the "Did you mean this?" hint Cobra appends to an
// unknown command error.
func commandSuggestions(cmd *cobra.Command, arg string) string {
	if cmd.DisableSuggestions {
		return ""
	}
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2
	}
	suggestions := cmd.SuggestionsFor(arg)
	if len(suggestions) == 0 {
		return ""
	}
	var hint strings.Builder
	hint.WriteString("\n\nDid you mean this?\n")
	for _, suggestion := range suggestions {
		fmt.Fprintf(&hint, "\t%v\n", suggestion)
	}
	return hint.String()
}
