package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestPBTParseEnvironmentSpecsOrderAndValidation(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		count := rapid.IntRange(1, 6).Draw(t, "count")
		seen := make(map[string]bool, count)
		wantOrder := make([]string, 0, count)
		var b strings.Builder
		if rapid.Bool().Draw(t, "bom") {
			b.WriteString("\uFEFF")
		}
		b.WriteString("# generated environments.toml\n")

		for len(wantOrder) < count {
			name := rapid.StringMatching(`[a-z][a-z0-9_-]{1,12}`).Draw(t, fmt.Sprintf("name_%d", len(wantOrder)))
			if seen[name] {
				continue
			}
			seen[name] = true
			wantOrder = append(wantOrder, name)

			kind := rapid.SampledFrom([]string{"", "web", "api", "worker"}).Draw(t, fmt.Sprintf("kind_%s", name))
			port := rapid.IntRange(0, 65535).Draw(t, fmt.Sprintf("port_%s", name))
			cmd := rapid.SampledFrom([]string{"npm run dev", "go run ./cmd/app", "python3 -m http.server $PORT"}).Draw(t, fmt.Sprintf("cmd_%s", name))
			cwd := rapid.SampledFrom([]string{"", ".", "apps/web", "server"}).Draw(t, fmt.Sprintf("cwd_%s", name))

			fmt.Fprintf(&b, "\n[environments.%s]\n", name)
			if kind != "" {
				fmt.Fprintf(&b, "kind = %q\n", kind)
			}
			fmt.Fprintf(&b, "command = %q\n", cmd)
			if port > 0 {
				fmt.Fprintf(&b, "port = %d\n", port)
			}
			if cwd != "" {
				fmt.Fprintf(&b, "cwd = %q\n", cwd)
			}
		}

		specs, err := ParseEnvironmentSpecs([]byte(b.String()))
		if err != nil {
			t.Fatalf("ParseEnvironmentSpecs failed on valid TOML:\n%s\nerr: %v", b.String(), err)
		}
		gotOrder := make([]string, len(specs))
		for i, s := range specs {
			gotOrder[i] = s.Name
			if s.Kind == "" {
				t.Fatalf("spec %q has empty kind", s.Name)
			}
			if s.Port < 0 || s.Port > 65535 {
				t.Fatalf("spec %q has out-of-range port %d", s.Name, s.Port)
			}
		}
		if !reflect.DeepEqual(gotOrder, wantOrder) {
			t.Fatalf("declaration order lost: got %v, want %v", gotOrder, wantOrder)
		}
	})

	// Arbitrary/malformed TOML bytes must never panic and must enforce hard invariants on any accepted output.
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.SliceOfN(rapid.Byte(), 0, 256).Draw(t, "raw")
		specs, err := ParseEnvironmentSpecs(raw)
		if err != nil {
			return
		}
		for _, s := range specs {
			if !envSpecNamePattern.MatchString(s.Name) {
				t.Fatalf("accepted invalid environment name %q", s.Name)
			}
			if !envSpecKindPattern.MatchString(s.Kind) {
				t.Fatalf("accepted invalid environment kind %q", s.Kind)
			}
			if s.Port < 0 || s.Port > 65535 {
				t.Fatalf("accepted invalid port %d", s.Port)
			}
			if strings.TrimSpace(s.Command) == "" {
				t.Fatalf("accepted empty command for %q", s.Name)
			}
		}
	})
}

func TestPBTResolveSafeEnvironmentCwdNeverEscapesRoot(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{
		filepath.Join(root, "apps", "web"),
		filepath.Join(root, "server"),
		outside,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	escapeLink := filepath.Join(root, "escape-link")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	realRoot = filepath.Clean(realRoot)

	rapid.Check(t, func(t *rapid.T) {
		candidate := rapid.SampledFrom([]string{
			"", ".", "apps", "apps/web", "server",
			"..", "../outside", "apps/../../outside",
			"escape-link", "escape-link/.",
			outside, filepath.Join(root, "apps", "web"),
			"apps\x00/web", "/etc", "nonexistent/dir",
		}).Draw(t, "candidate")

		resolved, err := resolveSafeEnvironmentCwd(root, candidate)
		if err == nil {
			if _, ok := within(realRoot, resolved); !ok {
				t.Fatalf("resolveSafeEnvironmentCwd(%q) escaped root %q -> %q", candidate, realRoot, resolved)
			}
		}
		if strings.Contains(candidate, "..") || strings.Contains(candidate, "escape-link") || strings.ContainsRune(candidate, 0) || candidate == outside || candidate == "/etc" {
			if err == nil {
				t.Fatalf("resolveSafeEnvironmentCwd(%q) unexpectedly succeeded with %q", candidate, resolved)
			}
		}
	})
}
