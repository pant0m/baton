// Package archtest checks the architecture rules of AGENTS.md that the
// compiler cannot: layer imports, engine-agnostic server code, realtime event
// parity with the web client, and the absence of dead SQL queries.
package archtest

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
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

	"baton/server/pkg/agent"
)

const module = "baton/server"

func TestAssistCallsUseOneEntryPoint(t *testing.T) {
	for _, literal := range sourceStringLiterals(t) {
		if literal.test || literal.pkgPath == module+"/pkg/assist" {
			continue
		}
		if strings.Contains(literal.value, "chat/completions") {
			t.Errorf("%s uses a chat completions endpoint outside pkg/assist", literal.position)
		}
		if strings.HasPrefix(literal.value, "BATON_ASSIST_LLM_") && literal.pkgPath != module+"/internal/config" {
			t.Errorf("%s reads assist configuration outside internal/config", literal.position)
		}
	}
}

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

// retiredEngineNames are CLI kinds Baton once considered or supported. They
// stay forbidden outside pkg/agent so a removed engine cannot creep back in
// by name.
var retiredEngineNames []string

// engineNames are the CLI kinds the daemon knows, read from the engine
// registry, plus the retired ones. Only pkg/agent, which owns the registry and
// the adapters, may name them (AGENTS.md: the server never names a specific
// CLI); the daemon and the command line read them from agent.Engines.
func engineNames() []string {
	return append(agent.EngineKinds(), retiredEngineNames...)
}

func TestServerIsEngineAgnostic(t *testing.T) {
	allowed := []string{module + "/pkg/agent"}
	names := engineNames()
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
				if err == nil && slices.Contains(names, value) {
					t.Errorf("%s names CLI %q; engine specifics belong in pkg/agent and its engine registry",
						p.Fset.Position(lit.Pos()), value)
				}
				return true
			})
		}
	}
}

var (
	webKnownKinds = regexp.MustCompile(`KNOWN_CLI_KINDS\s*=\s*\[([^\]]*)\]`)
	webQuoted     = regexp.MustCompile(`"([^"]*)"`)
	webKindEntry  = regexp.MustCompile(`(?m)^\s*(\w+):\s*\{\s*kind:\s*"([^"]*)",\s*label:\s*"([^"]*)"`)
)

// TestCLIKindsMatchWebClient keeps packages/core/runtimes/cli-kinds.ts, the
// web client's list of engines, in step with the engine registry: the same
// kinds in the same order, each labelled with the engine's display name.
func TestCLIKindsMatchWebClient(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(serverRoot, "..", "packages", "core", "runtimes", "cli-kinds.ts"))
	if err != nil {
		t.Fatal(err)
	}
	known := webKnownKinds.FindSubmatch(src)
	if known == nil {
		t.Fatal("KNOWN_CLI_KINDS not found in cli-kinds.ts; update the pattern")
	}
	var webKinds []string
	for _, m := range webQuoted.FindAllSubmatch(known[1], -1) {
		webKinds = append(webKinds, string(m[1]))
	}
	if !slices.Equal(webKinds, agent.EngineKinds()) {
		t.Errorf("cli-kinds.ts KNOWN_CLI_KINDS = %v, want agent.EngineKinds() = %v", webKinds, agent.EngineKinds())
	}
	labels := map[string]string{}
	for _, m := range webKindEntry.FindAllSubmatch(src, -1) {
		key, kind, label := string(m[1]), string(m[2]), string(m[3])
		if key != kind {
			t.Errorf("cli-kinds.ts CLI_KINDS.%s has kind %q", key, kind)
		}
		labels[kind] = label
	}
	if len(labels) != len(agent.Engines()) {
		t.Errorf("cli-kinds.ts CLI_KINDS has %d entries %v, want one per engine (%d)", len(labels), labels, len(agent.Engines()))
	}
	for _, engine := range agent.Engines() {
		if label, ok := labels[engine.Kind]; !ok || label != engine.DisplayName {
			t.Errorf("cli-kinds.ts CLI_KINDS.%s label = %q, want the engine display name %q", engine.Kind, label, engine.DisplayName)
		}
	}
}

// typedPackage is a server package type-checked against its dependencies'
// compiled export data.
type typedPackage struct {
	path  string
	fset  *token.FileSet
	files []*ast.File
	info  *types.Info
}

// loadTyped type-checks the named server packages. Dependencies come from the
// go command's export data through the standard library's gc importer, which
// always matches the toolchain (x/tools may lag a newer export format).
func loadTyped(t *testing.T, patterns ...string) []typedPackage {
	t.Helper()
	roots, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedImports | packages.NeedDeps | packages.NeedExportFile,
		Dir:  serverRoot,
	}, patterns...)
	if err != nil {
		t.Fatalf("load %v: %v", patterns, err)
	}
	if len(roots) != len(patterns) {
		t.Fatalf("load %v matched %d packages", patterns, len(roots))
	}
	exports := map[string]string{}
	packages.Visit(roots, nil, func(p *packages.Package) {
		for _, err := range p.Errors {
			t.Fatalf("load %s: %v", p.PkgPath, err)
		}
		exports[p.PkgPath] = p.ExportFile
	})
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok || file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
	out := make([]typedPackage, 0, len(roots))
	for _, root := range roots {
		pkg := typedPackage{path: root.PkgPath, fset: fset, info: &types.Info{Uses: map[*ast.Ident]types.Object{}}}
		for _, name := range root.GoFiles {
			file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			pkg.files = append(pkg.files, file)
		}
		conf := types.Config{Importer: imp}
		if _, err := conf.Check(root.PkgPath, fset, pkg.files, pkg.info); err != nil {
			t.Fatalf("type-check %s: %v", root.PkgPath, err)
		}
		out = append(out, pkg)
	}
	return out
}

// TestHTTPLayersDoNotQueryTheDatabase keeps SQL behind services: handlers and
// middleware never build a *db.Queries (db.New) or call its query methods.
// handler.New only hands Deps.Queries to the service constructors.
func TestHTTPLayersDoNotQueryTheDatabase(t *testing.T) {
	dbPath := module + "/pkg/db/generated"
	for _, p := range loadTyped(t, "./internal/handler", "./internal/middleware") {
		for _, file := range p.files {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				obj := p.info.Uses[sel.Sel]
				fn, ok := obj.(*types.Func)
				if !ok || fn.Pkg() == nil || fn.Pkg().Path() != dbPath {
					return true
				}
				recv := fn.Signature().Recv()
				if recv == nil && fn.Name() == "New" {
					t.Errorf("%s calls db.New; %s reaches the database only through internal/service", p.fset.Position(call.Pos()), p.path)
				}
				if recv != nil && isQueriesType(recv.Type(), dbPath) {
					t.Errorf("%s calls (*db.Queries).%s; %s reaches the database only through internal/service", p.fset.Position(call.Pos()), fn.Name(), p.path)
				}
				return true
			})
		}
	}
}

func isQueriesType(typ types.Type, dbPath string) bool {
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = ptr.Elem()
	}
	named, ok := typ.(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == dbPath && named.Obj().Name() == "Queries"
}

type pathIDParse struct {
	pos token.Position
	msg string
}

// pathIDParses reports every uuid.Parse of a chi.URLParam value in files:
// parsed directly, through a local variable assigned from chi.URLParam, or by
// passing such a value to a function of the same files that parses that
// parameter.
func pathIDParses(fset *token.FileSet, files []*ast.File) []pathIDParse {
	isCall := func(e ast.Expr, pkg, name string) (*ast.CallExpr, bool) {
		call, ok := ast.Unparen(e).(*ast.CallExpr)
		if !ok {
			return nil, false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != name {
			return nil, false
		}
		id, ok := sel.X.(*ast.Ident)
		return call, ok && id.Name == pkg
	}
	calleeName := func(call *ast.CallExpr) string {
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			return fun.Name
		case *ast.SelectorExpr:
			return fun.Sel.Name
		}
		return ""
	}
	// parsedParams[f] lists the parameter indices f passes to uuid.Parse.
	parsedParams := map[string][]int{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			var params []string
			for _, field := range fn.Type.Params.List {
				for _, name := range field.Names {
					params = append(params, name.Name)
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				e, ok := n.(ast.Expr)
				if !ok {
					return true
				}
				if call, ok := isCall(e, "uuid", "Parse"); ok && len(call.Args) == 1 {
					if id, ok := call.Args[0].(*ast.Ident); ok {
						if index := slices.Index(params, id.Name); index >= 0 {
							parsedParams[fn.Name.Name] = append(parsedParams[fn.Name.Name], index)
						}
					}
				}
				return true
			})
		}
	}
	var found []pathIDParse
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			fromURL := map[string]bool{}
			tainted := func(e ast.Expr) bool {
				if _, ok := isCall(e, "chi", "URLParam"); ok {
					return true
				}
				id, ok := ast.Unparen(e).(*ast.Ident)
				return ok && fromURL[id.Name]
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt:
					for i, rhs := range n.Rhs {
						if id, ok := n.Lhs[min(i, len(n.Lhs)-1)].(*ast.Ident); ok && tainted(rhs) {
							fromURL[id.Name] = true
						}
					}
				case *ast.CallExpr:
					if call, ok := isCall(n, "uuid", "Parse"); ok && len(call.Args) == 1 && tainted(call.Args[0]) {
						found = append(found, pathIDParse{fset.Position(n.Pos()), fn.Name.Name + " parses a path parameter"})
					}
					for _, index := range parsedParams[calleeName(n)] {
						if index < len(n.Args) && tainted(n.Args[index]) {
							found = append(found, pathIDParse{fset.Position(n.Pos()), fn.Name.Name + " passes a path parameter to " + calleeName(n) + ", which parses it"})
						}
					}
				}
				return true
			})
		}
	}
	return found
}

// TestOnlyRespondParsesPathIDs keeps every UUID path parameter on the
// helpers of internal/handler/respond.go (readResourceID, readValidatedID),
// so malformed and nil IDs get one consistent answer.
func TestOnlyRespondParsesPathIDs(t *testing.T) {
	dir := filepath.Join(serverRoot, "internal", "handler")
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("glob handler files = %v, %v", paths, err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	for _, problem := range pathIDParses(fset, files) {
		if filepath.Base(problem.pos.Filename) == "respond.go" {
			continue
		}
		t.Errorf("%s: %s; read UUID path parameters with readResourceID or readValidatedID (respond.go)", problem.pos, problem.msg)
	}
}

func TestPathIDParsesFindsEveryForm(t *testing.T) {
	src := `package handler

func direct(r *http.Request) { uuid.Parse(chi.URLParam(r, "id")) }

func viaLocal(r *http.Request) {
	raw := chi.URLParam(r, "id")
	uuid.Parse(raw)
}

func viaHelper(r *http.Request) { parseTarget("x", chi.URLParam(r, "id")) }

func parseTarget(kind, item string) { uuid.Parse(item) }

func bodyOnly(item string) { uuid.Parse(item); parseTarget("x", item) }
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := pathIDParses(fset, []*ast.File{file})
	want := []string{"direct parses", "viaLocal parses", "viaHelper passes"}
	if len(found) != len(want) {
		t.Fatalf("found %v, want %d findings", found, len(want))
	}
	for i, w := range want {
		if !strings.Contains(found[i].msg, w) {
			t.Errorf("finding %d = %q, want %q", i, found[i].msg, w)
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

// stringLiteral is one Go string literal (struct tags included) of a server
// source file, test files included.
type stringLiteral struct {
	pkgPath  string
	test     bool
	position token.Position
	value    string
}

// sourceStringLiterals parses every .go file under the server module, test
// files included, and returns its string literals.
func sourceStringLiterals(t *testing.T) []stringLiteral {
	t.Helper()
	var literals []stringLiteral
	fset := token.NewFileSet()
	err := filepath.WalkDir(serverRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name := entry.Name(); path != serverRoot && (strings.HasPrefix(name, ".") || name == "testdata" || name == "bin") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(serverRoot, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkgPath := module
		if rel != "." {
			pkgPath += "/" + filepath.ToSlash(rel)
		}
		test := strings.HasSuffix(path, "_test.go")
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(lit.Value); err == nil {
				literals = append(literals, stringLiteral{pkgPath, test, fset.Position(lit.Pos()), value})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("parse server sources: %v", err)
	}
	return literals
}

// TestNoLegacyValidationErrorCode keeps one wire code for a rejected request:
// every 400 answers "validation". The collaboration routes' former
// "validation_error" code is gone, so no server code or test may name it.
func TestNoLegacyValidationErrorCode(t *testing.T) {
	forbidden := "validation" + "_error"
	for _, lit := range sourceStringLiterals(t) {
		if strings.Contains(lit.value, forbidden) {
			t.Errorf("%s names the retired %q error code; a rejected request answers \"validation\"", lit.position, forbidden)
		}
	}
}

// TestOnlyPiNamesAssistantMessageEvent keeps Pi's streaming wire format inside
// its adapter: pkg/agent/pi translates assistantMessageEvent into canonical
// protocol.RunEvent payloads, and nothing downstream decodes the Pi dialect.
// Tests may name the field only where they feed Pi's native output to an
// adapter (pkg/agent) or insert the stored rows migration 037 rewrites
// (migrations).
func TestOnlyPiNamesAssistantMessageEvent(t *testing.T) {
	forbidden := "assistant" + "MessageEvent"
	for _, lit := range sourceStringLiterals(t) {
		if inPackageTree(lit.pkgPath, module+"/pkg/agent/pi") ||
			lit.test && (inPackageTree(lit.pkgPath, module+"/pkg/agent") || inPackageTree(lit.pkgPath, module+"/migrations")) {
			continue
		}
		if strings.Contains(lit.value, forbidden) {
			t.Errorf("%s names Pi's %q stream field; only pkg/agent/pi decodes it into protocol.RunEvent", lit.position, forbidden)
		}
	}
}
