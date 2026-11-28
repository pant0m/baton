// Package archtest checks the architecture rules of AGENTS.md that the
// compiler cannot: layer imports, engine-agnostic server code, realtime event
// parity with the web client, and the absence of dead SQL queries.
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"
)

const module = "baton/server"

// serverRoot is the directory of server/go.mod; tests run in their package
// directory.
var serverRoot = filepath.Join("..", "..")

var (
	loadOnce   sync.Once
	loadedPkgs []*packages.Package
	loadErr    error
)

// load returns every non-test package of the server module with its
// transitive imports and parsed syntax.
func load(t *testing.T) []*packages.Package {
	t.Helper()
	loadOnce.Do(func() {
		cfg := &packages.Config{
			Mode: packages.NeedName | packages.NeedFiles | packages.NeedImports | packages.NeedDeps | packages.NeedSyntax,
			Dir:  serverRoot,
			Fset: token.NewFileSet(),
		}
		loadedPkgs, loadErr = packages.Load(cfg, "./...")
		if loadErr == nil {
			packages.Visit(loadedPkgs, nil, func(p *packages.Package) {
				for _, err := range p.Errors {
					loadErr = err
				}
			})
		}
	})
	if loadErr != nil {
		t.Fatalf("load server packages: %v", loadErr)
	}
	return loadedPkgs
}

func inPackageTree(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

// transitiveImports lists every package p depends on, directly or not.
func transitiveImports(p *packages.Package) []string {
	seen := map[string]bool{}
	var walk func(*packages.Package)
	walk = func(p *packages.Package) {
		for path, dep := range p.Imports {
			if !seen[path] {
				seen[path] = true
				walk(dep)
			}
		}
	}
	walk(p)
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	slices.Sort(out)
	return out
}

func TestLayerImports(t *testing.T) {
	rules := []struct {
		layer      string
		transitive bool
		forbidden  []string
		why        string
	}{
		{
			layer:     module + "/internal/handler",
			forbidden: []string{"github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgconn"},
			why:       "handlers map service sentinel errors; database errors such as pgx.ErrNoRows stay in service",
		},
		{
			layer:     module + "/internal/middleware",
			forbidden: []string{"github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgconn"},
			why:       "middleware maps service sentinel errors; database errors such as pgx.ErrNoRows stay in service",
		},
		{
			layer: module + "/internal/service",
			forbidden: []string{
				module + "/internal/daemonws", module + "/internal/realtime",
				module + "/internal/handler", module + "/internal/middleware",
			},
			why: "services own domain rules; transports (daemon websocket, realtime) and HTTP layers depend on service, never the reverse",
		},
		{
			layer:      module + "/internal/daemon",
			transitive: true,
			forbidden:  []string{module + "/pkg/db", module + "/internal/service", "github.com/jackc/pgx/v5"},
			why:        "the daemon talks to the server only through pkg/protocol and token-authenticated HTTP (AGENTS.md)",
		},
	}
	pkgs := load(t)
	for _, rule := range rules {
		matched := false
		for _, p := range pkgs {
			if !inPackageTree(p.PkgPath, rule.layer) {
				continue
			}
			matched = true
			imports := make([]string, 0, len(p.Imports))
			for path := range p.Imports {
				imports = append(imports, path)
			}
			if rule.transitive {
				imports = transitiveImports(p)
			}
			for _, path := range imports {
				for _, forbidden := range rule.forbidden {
					// Direct rules forbid exact paths so handlers may still use
					// pgtype values; transitive rules forbid whole trees.
					if path == forbidden || (rule.transitive && inPackageTree(path, forbidden)) {
						t.Errorf("%s imports %s: %s", p.PkgPath, path, rule.why)
					}
				}
			}
		}
		if !matched {
			t.Errorf("no package matches layer %s; update this rule", rule.layer)
		}
	}
}

// engineNames are the CLI kinds the daemon knows. Only pkg/agent, which owns
// the engine registry and the adapters, may name them (AGENTS.md: the server
// never names a specific CLI); the daemon and the command line read them
// from agent.Engines.
var engineNames = []string{"claude", "codex", "grok", "opencode", "pi"}

func TestServerIsEngineAgnostic(t *testing.T) {
	allowed := []string{module + "/pkg/agent"}
	for _, p := range load(t) {
		if !inPackageTree(p.PkgPath, module) || slices.ContainsFunc(allowed, func(root string) bool { return inPackageTree(p.PkgPath, root) }) {
			continue
		}
		for _, file := range p.Syntax {
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err == nil && slices.Contains(engineNames, value) {
					t.Errorf("%s names CLI %q; engine specifics belong in pkg/agent and its engine registry",
						p.Fset.Position(lit.Pos()), value)
				}
				return true
			})
		}
	}
}

// TestOnlyCliprocSpawnsProcesses keeps process handling in one place: every
// adapter runs its CLI through pkg/agent/internal/cliproc, which owns process
// groups, timeouts, stream framing, and redaction.
func TestOnlyCliprocSpawnsProcesses(t *testing.T) {
	root, owner := module+"/pkg/agent", module+"/pkg/agent/internal/cliproc"
	matched := false
	for _, p := range load(t) {
		if !inPackageTree(p.PkgPath, root) || p.PkgPath == owner {
			continue
		}
		matched = true
		for _, forbidden := range []string{"os/exec", "syscall"} {
			if _, ok := p.Imports[forbidden]; ok {
				t.Errorf("%s imports %s; start agent CLIs through %s", p.PkgPath, forbidden, owner)
			}
		}
	}
	if !matched {
		t.Errorf("no package matches %s; update this rule", root)
	}
}

var (
	serverEvent = regexp.MustCompile(`(?m)^\s*Event\w+\s*=\s*"([^"]+)"`)
	clientEvent = regexp.MustCompile(`\bcase\s+"([a-z_]+:[a-z_]+)"\s*:`)
)

func TestRealtimeEventsMatchWebClient(t *testing.T) {
	events, err := os.ReadFile(filepath.Join(serverRoot, "internal", "service", "events.go"))
	if err != nil {
		t.Fatal(err)
	}
	webSync, err := os.ReadFile(filepath.Join(serverRoot, "..", "packages", "core", "realtime", "sync.ts"))
	if err != nil {
		t.Fatal(err)
	}
	collect := func(pattern *regexp.Regexp, src []byte) []string {
		var names []string
		for _, m := range pattern.FindAllSubmatch(src, -1) {
			if name := string(m[1]); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		return names
	}
	server, client := collect(serverEvent, events), collect(clientEvent, webSync)
	if len(server) == 0 || len(client) == 0 {
		t.Fatalf("found %d server and %d client events; update the patterns", len(server), len(client))
	}
	for _, name := range server {
		if !slices.Contains(client, name) {
			t.Errorf("server event %q has no case in packages/core/realtime/sync.ts", name)
		}
	}
	for _, name := range client {
		if !slices.Contains(server, name) {
			t.Errorf("packages/core/realtime/sync.ts handles %q, which internal/service/events.go never sends", name)
		}
	}
}

var queryName = regexp.MustCompile(`(?m)^-- name: (\w+) :`)

func TestEverySQLQueryIsUsed(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(serverRoot, "pkg", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("glob queries = %v, %v", files, err)
	}
	defined := map[string]string{}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range queryName.FindAllSubmatch(body, -1) {
			defined[string(m[1])] = filepath.Base(file)
		}
	}

	// sqlc turns each query into a *Queries method, so a use is a selector
	// with its name anywhere in hand-written code, tests included.
	used := map[string]bool{}
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(serverRoot, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					used[sel.Sel.Name] = true
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, file := range defined {
		if !used[name] {
			t.Errorf("query %s in %s is never called; delete it and run make sqlc", name, file)
		}
	}
}
