package agent

import (
	"fmt"
	"strings"
)

// ManagedFlags lists CLI flags Baton sets itself, which an agent's custom
// arguments may not repeat or override.
type ManagedFlags struct {
	// Flags are matched exactly or, for long flags, with an attached "=value"
	// and, for single-letter flags, with an attached value ("-Cdir").
	Flags []string
	// ConfigFlags take a "key=value" argument whose key may not start with
	// any of ConfigPrefixes, such as Codex "-c mcp_servers.x.command=...".
	ConfigFlags    []string
	ConfigPrefixes []string
}

// Validate rejects custom arguments that would override a managed flag.
func (m ManagedFlags) Validate(args []string) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		for _, flag := range m.Flags {
			if matchesFlag(arg, flag) {
				return fmt.Errorf("invalid args: custom argument at index %d overrides Baton-managed flag %s", i, flag)
			}
		}
		for _, flag := range m.ConfigFlags {
			value, ok := configValue(arg, flag)
			if !ok {
				continue
			}
			if value == "" && i+1 < len(args) {
				value = args[i+1]
			}
			key := strings.TrimSpace(value)
			for _, prefix := range m.ConfigPrefixes {
				if strings.HasPrefix(key, prefix) {
					return fmt.Errorf("invalid args: custom argument at index %d overrides Baton-managed configuration %s", i, strings.TrimSuffix(prefix, "."))
				}
			}
		}
	}
	return nil
}

func matchesFlag(arg, flag string) bool {
	if arg == flag {
		return true
	}
	if strings.HasPrefix(flag, "--") {
		return strings.HasPrefix(arg, flag+"=")
	}
	// A single-letter flag can carry its value: "-Cdir" or "-C=dir".
	return len(flag) == 2 && !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, flag)
}

// configValue returns the inline value of a config flag ("-ckey=v",
// "--config=key=v") or "" when the value is the next argument.
func configValue(arg, flag string) (string, bool) {
	if arg == flag {
		return "", true
	}
	if strings.HasPrefix(flag, "--") {
		value, ok := strings.CutPrefix(arg, flag+"=")
		return value, ok
	}
	if len(flag) == 2 && !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, flag) {
		return strings.TrimPrefix(arg[2:], "="), true
	}
	return "", false
}
