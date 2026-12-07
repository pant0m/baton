package cli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// An error or help text that tells the reader to run a baton command must name one that exists.
func TestMessagesNameRealCommands(t *testing.T) {
	root := NewRootCmd(Deps{Out: io.Discard, Err: io.Discard})
	groups := map[string]*cobra.Command{}
	for _, c := range root.Commands() {
		groups[c.Name()] = c
	}
	// A quoted or parenthesised "baton <group> <word> [<word>]" inside a Go string literal.
	mention := regexp.MustCompile(`baton ([a-z][a-z-]*)((?: [a-z][a-z-]*){1,2})`)
	exists := func(group *cobra.Command, words []string) bool {
		cmd := group
		for _, word := range words {
			// A sentence about a command group ("baton daemon autostart requires ...") is not a command.
			if slices.Contains([]string{"requires", "shows", "is", "can", "cannot", "and", "or", "with", "from"}, word) {
				return true
			}
			var next *cobra.Command
			for _, c := range cmd.Commands() {
				if c.Name() == word || c.HasAlias(word) {
					next = c
					break
				}
			}
			if next == nil {
				// The words after the last real command are prose or arguments, unless that command only groups others.
				return cmd.Runnable() && !isCommandGroup(cmd)
			}
			cmd = next
		}
		return true
	}
	for _, dir := range []string{".", "../service", "../handler", "../middleware"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for n, line := range strings.Split(string(source), "\n") {
				if !strings.Contains(line, `"`) || strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				for _, m := range mention.FindAllStringSubmatch(line, -1) {
					group, ok := groups[m[1]]
					if !ok || len(group.Commands()) == 0 {
						continue
					}
					if !exists(group, strings.Fields(m[2])) {
						t.Errorf("%s:%d names %q, which is not a baton command", file, n+1, strings.TrimSpace(m[0]))
					}
				}
			}
		}
	}
}
