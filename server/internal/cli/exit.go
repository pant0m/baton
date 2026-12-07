package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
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

func emptyUpdateError(flags ...string) error {
	return usageErrorf("provide at least one field to update (%s)", joinWithOr(flags))
}

func joinWithOr(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " or " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + ", or " + items[len(items)-1]
	}
}

func truncateRejected(value string) string {
	clean := terminalText(value)
	const maxRunes = 80
	runes := []rune(clean)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "..."
	}
	return clean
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

type commandUsageError struct {
	err  error
	hint string
}

func (e commandUsageError) Error() string {
	base := e.err.Error()
	if strings.HasSuffix(base, "\n") {
		return base + e.hint
	}
	return base + "; " + e.hint
}

func (e commandUsageError) Unwrap() error { return e.err }

const commandGroupAnnotation = "baton:command_group"

func markCommandGroup(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string, 1)
	}
	cmd.Annotations[commandGroupAnnotation] = "true"
}

func isCommandGroup(cmd *cobra.Command) bool {
	return cmd != nil && cmd.Annotations[commandGroupAnnotation] == "true"
}

func withCommandUsage(cmd *cobra.Command, err error) error {
	if err == nil || cmd == nil {
		return err
	}
	if errors.As(err, new(commandUsageError)) {
		return err
	}
	useLine := cmd.UseLine()
	if !cmd.HasParent() || isCommandGroup(cmd) {
		useLine = cmd.CommandPath() + " <command> [flags]"
	}
	return commandUsageError{
		err:  err,
		hint: fmt.Sprintf("usage: %s (see '%s --help')", useLine, cmd.CommandPath()),
	}
}

func translateFlagError(cmd *cobra.Command, err error) error {
	var invalid interface {
		error
		GetValue() string
	}
	if !errors.As(err, &invalid) {
		return err
	}
	rawVal := invalid.GetValue()
	flagName := extractFlagNameFromParseError(err.Error(), rawVal)
	if flagName == "" {
		return err
	}
	flagType := ""
	if cmd != nil {
		if f := cmd.Flag(flagName); f != nil && f.Value != nil {
			flagType = f.Value.Type()
		}
	}
	outOfRange := errors.Is(err, strconv.ErrRange)
	var expected string
	switch flagType {
	case "int", "int8", "int16", "int32", "int64":
		if outOfRange {
			expected = fmt.Sprintf("integer out of range (for example --%s 10)", flagName)
		} else {
			expected = fmt.Sprintf("expected an integer (for example --%s 10)", flagName)
		}
	case "uint", "uint8", "uint16", "uint32", "uint64":
		if outOfRange {
			expected = fmt.Sprintf("non-negative integer out of range (for example --%s 10)", flagName)
		} else {
			expected = fmt.Sprintf("expected a non-negative integer (for example --%s 10)", flagName)
		}
	case "float32", "float64":
		expected = fmt.Sprintf("expected a number (for example --%s 1.5)", flagName)
	case "bool":
		expected = fmt.Sprintf("expected true or false (for example --%s=true)", flagName)
	case "duration":
		expected = fmt.Sprintf("expected a duration with a unit such as s, m, or h (for example --%s 30s)", flagName)
	case "intSlice", "int32Slice", "int64Slice":
		expected = fmt.Sprintf("expected comma-separated integers (for example --%s 1,2)", flagName)
	case "boolSlice":
		expected = fmt.Sprintf("expected comma-separated booleans (for example --%s true,false)", flagName)
	default:
		if flagType != "" {
			expected = fmt.Sprintf("expected a valid %s value", flagType)
		} else {
			return err
		}
	}
	return fmt.Errorf("invalid argument %q for --%s: %s", truncateRejected(rawVal), flagName, expected)
}

func extractFlagNameFromParseError(msg, rawVal string) string {
	prefix := fmt.Sprintf("invalid argument %q for ", rawVal)
	rest, ok := strings.CutPrefix(msg, prefix)
	if !ok {
		return ""
	}
	quoted, _, ok := strings.Cut(rest, " flag:")
	if !ok {
		return ""
	}
	unquoted, err := strconv.Unquote(quoted)
	if err != nil {
		unquoted = strings.Trim(quoted, `"`)
	}
	if idx := strings.LastIndex(unquoted, "--"); idx >= 0 {
		return strings.TrimSpace(unquoted[idx+2:])
	}
	return strings.TrimLeft(strings.TrimSpace(unquoted), "-")
}

// classifyUsageErrors makes every command-line error Cobra reports for the
// tree under root a UsageError with the command's use line and --help hint,
// translating low-level flag parse failures into plain text.
func classifyUsageErrors(root *cobra.Command) {
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return withCommandUsage(cmd, UsageError{translateFlagError(cmd, err)})
	})
	var visit func(*cobra.Command)
	visit = func(cmd *cobra.Command) {
		for _, child := range cmd.Commands() {
			visit(child)
		}
		if pre := cmd.PersistentPreRunE; pre != nil {
			cmd.PersistentPreRunE = func(active *cobra.Command, positional []string) error {
				err := pre(active, positional)
				if errors.As(err, new(UsageError)) {
					return withCommandUsage(active, err)
				}
				return err
			}
		}
		// Cobra reports an unknown subcommand only on a root without Args, and
		// any non-runnable group answers stray arguments with its help and exit 0.
		// Making every group runnable with its own Args check reports unknown
		// subcommands as UsageError while printing help when invoked with no args.
		if !cmd.Runnable() {
			if cmd == root || cmd.HasSubCommands() {
				markCommandGroup(cmd)
				cmd.Args = func(cmd *cobra.Command, args []string) error {
					if len(args) > 0 {
						return withCommandUsage(cmd, usageErrorf("unknown command %q for %q%s", args[0], cmd.CommandPath(), commandSuggestions(cmd, args[0])))
					}
					return nil
				}
				cmd.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
			}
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
					return withCommandUsage(cmd, UsageError{err})
				}
			}
			return nil
		}
		if runE := cmd.RunE; runE != nil {
			cmd.RunE = func(cmd *cobra.Command, positional []string) error {
				err := runE(cmd, positional)
				if errors.As(err, new(UsageError)) {
					return withCommandUsage(cmd, err)
				}
				return err
			}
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
