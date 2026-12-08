package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"baton/server/pkg/agent"
	"baton/server/pkg/protocol"
	"github.com/google/uuid"
)

func writeTestFile(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func injectStagedSkills(t *testing.T, ctx context.Context, manager SkillManager, id uuid.UUID, work string, skills []protocol.SkillBundle) ([]agent.StagedSkill, error) {
	t.Helper()
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	return manager.inject(ctx, id, root, skills)
}

func injectSkills(t *testing.T, ctx context.Context, manager SkillManager, id uuid.UUID, work string, skills []protocol.SkillBundle) ([]string, error) {
	t.Helper()
	staged, err := injectStagedSkills(t, ctx, manager, id, work, skills)
	if err != nil {
		return nil, err
	}
	return skillPathsOf(staged), nil
}

func TestSkillsStagePrivatelyAndPreserveRepo(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	manager := SkillManager{DataDir: t.TempDir()}
	repo := filepath.Join(work, skillBase, "existing")
	original := "---\nname: shared\ndescription: Repo skill\n---\nRepo body"
	writeTestFile(t, filepath.Join(repo, "SKILL.md"), original)
	skills := []protocol.SkillBundle{
		{Name: "shared", Content: original, Files: []protocol.SkillFileBundle{{RelPath: "nested/data.txt", Content: "data"}}},
		{Name: "shared", Content: "plain body", Description: "Injected skill"},
	}

	stagingRoot := filepath.Join(manager.DataDir, "run-skills")
	firstStaged, err := injectStagedSkills(t, t.Context(), manager, uuid.New(), work, skills)
	if err != nil || len(firstStaged) != 3 || firstStaged[0].DirPath != repo || firstStaged[0].Source != "repo" {
		t.Fatalf("first injection: %+v %v", firstStaged, err)
	}

	// Repeated injection with a new runID must reuse the exact same content-addressed paths!
	secondStaged, err := injectStagedSkills(t, t.Context(), manager, uuid.New(), work, skills)
	if err != nil || len(secondStaged) != 3 {
		t.Fatalf("second injection: %+v %v", secondStaged, err)
	}
	for i := range firstStaged {
		if firstStaged[i] != secondStaged[i] {
			t.Fatalf("non-deterministic staging at index %d: %+v vs %+v", i, firstStaged[i], secondStaged[i])
		}
	}

	// Both bundled skills preserve canonical name "shared" and live under distinct <hash12>/shared dirs.
	if firstStaged[1].DirPath == firstStaged[2].DirPath {
		t.Fatalf("distinct skill contents collided on path: %s", firstStaged[1].DirPath)
	}
	for _, s := range firstStaged[1:] {
		hashDir := filepath.Dir(s.DirPath)
		if filepath.Dir(hashDir) != stagingRoot || len(filepath.Base(hashDir)) != 12 || filepath.Base(s.DirPath) != "shared" {
			t.Fatalf("unexpected content-addressed path: %s", s.DirPath)
		}
		if s.Name != "shared" {
			t.Fatalf("canonical skill name not preserved: got %q, want shared", s.Name)
		}
		doc, err := os.ReadFile(filepath.Join(s.DirPath, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		meta, body, err := parseSkillDocument(string(doc))
		name, _ := meta["name"].(string)
		if err != nil || name != "shared" || strings.HasPrefix(name, "baton-") || !strings.Contains(body, "body") {
			t.Fatalf("invalid generated skill: %s %v", doc, err)
		}
		for _, dir := range []string{hashDir, s.DirPath} {
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("staging directory %s is not private: %v %v", dir, info, err)
			}
		}
	}

	assertRepo := func() {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(work, skillBase))
		if err != nil || len(entries) != 1 || entries[0].Name() != "existing" {
			t.Fatalf("changed repo skill directory: %v %v", entries, err)
		}
		if got, err := os.ReadFile(filepath.Join(repo, "SKILL.md")); err != nil || string(got) != original {
			t.Fatalf("changed repo skill: %q %v", got, err)
		}
	}
	assertRepo()

	// Legacy UUID dirs and orphan .tmp-* dirs are swept without deleting content-addressed cache or repo skills.
	legacyID := uuid.New()
	legacyDir := filepath.Join(stagingRoot, legacyID.String())
	orphanTmp := filepath.Join(stagingRoot, ".tmp-orphan")
	writeTestFile(t, filepath.Join(legacyDir, "old.txt"), "old")
	writeTestFile(t, filepath.Join(orphanTmp, "partial.txt"), "partial")
	if err := manager.Cleanup(legacyID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
		t.Fatalf("Cleanup did not remove legacy run dir: %v", err)
	}
	if err := manager.sweepStagedSkills(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphanTmp); !os.IsNotExist(err) {
		t.Fatalf("sweepStagedSkills did not remove orphan tmp dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(firstStaged[1].DirPath, "SKILL.md")); err != nil {
		t.Fatalf("content-addressed skill was removed unexpectedly: %v", err)
	}
	assertRepo()
}

func TestSkillStagingPreservesDistinctFloatAndIntegerKeys(t *testing.T) {
	t.Parallel()
	manager := SkillManager{DataDir: t.TempDir()}
	const content = "---\nname: float-int-distinct\ndescription: Release notes\nmetadata: {!!float 10: a, 10: b}\n---\n"
	paths, err := injectSkills(t, t.Context(), manager, uuid.New(), t.TempDir(), []protocol.SkillBundle{
		{Name: "float-int-distinct", Content: content},
	})
	if err != nil || len(paths) != 1 {
		t.Fatalf("staging: %v %v", paths, err)
	}
	doc, err := os.ReadFile(filepath.Join(paths[0], "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "name: float-int-distinct\n") ||
		!strings.Contains(string(doc), "metadata: {!!float 10: a, 10: b}") {
		t.Fatalf("staged skill lost its canonical name or metadata: %s", doc)
	}
}

func TestDeterministicSkillStagingConcurrency(t *testing.T) {
	t.Parallel()
	manager := SkillManager{DataDir: t.TempDir()}
	work := t.TempDir()
	bundle := []protocol.SkillBundle{
		{
			ID:          uuid.New(),
			Name:        "go-style",
			Description: "Go coding guidelines",
			Content:     "---\nname: go-style\ndescription: Go coding guidelines\n---\nFollow Effective Go.\n",
			Files: []protocol.SkillFileBundle{
				{RelPath: "refs/errors.md", Content: "Always wrap errors with context."},
			},
		},
	}

	const workers = 8
	results := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			root, err := os.OpenRoot(work)
			if err != nil {
				errs[idx] = err
				return
			}
			defer root.Close()
			staged, err := manager.inject(t.Context(), uuid.New(), root, bundle)
			if err != nil {
				errs[idx] = err
				return
			}
			if len(staged) == 1 {
				results[idx] = staged[0].DirPath
			}
		}(i)
	}
	wg.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if results[i] == "" || results[i] != results[0] {
			t.Fatalf("worker %d path = %q, want %q", i, results[i], results[0])
		}
	}
	entries, err := os.ReadDir(filepath.Join(manager.DataDir, "run-skills"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Fatalf("leftover temporary staging directory: %s", entry.Name())
		}
	}
}

func TestPluginStagingPathValidationAndNonNativeFallback(t *testing.T) {
	t.Parallel()
	manager := SkillManager{DataDir: t.TempDir()}
	pluginID := uuid.New()
	plugin := protocol.PluginBundle{
		ID:           pluginID,
		Name:         "code-review-harness",
		Version:      "1.2.0",
		ManifestJSON: json.RawMessage(`{"name":"code-review-harness","version":"1.2.0"}`),
		HooksJSON:    json.RawMessage(`{"hooks":{"Stop":[{"matcher":"*"}]}}`),
		MCPJSON: json.RawMessage(`{"mcpServers":{
			"plugin-stdio":{"type":"stdio","command":"${CLAUDE_PLUGIN_ROOT}/bin/server","args":["--root","${CLAUDE_PLUGIN_ROOT}"],"env":{"API_KEY":"secret-1"}},
			"plugin-sse":{"type":"sse","url":"https://mcp.example.test/sse","headers":{"Authorization":"Bearer sse-token"}}
		}}`),
		Files: []protocol.SkillFile{
			{
				RelPath: "skills/review/SKILL.md",
				Content: "---\nname: review-skill\ndescription: Structured code review checklist\n---\nReview carefully.\n",
			},
			{
				RelPath: "rules/audit.md",
				Content: "# Audit rules\n",
			},
		},
	}

	first, err := manager.stagePlugins(t.Context(), []protocol.PluginBundle{plugin})
	if err != nil || len(first) != 1 {
		t.Fatalf("stagePlugins = %+v, %v", first, err)
	}
	second, err := manager.stagePlugins(t.Context(), []protocol.PluginBundle{plugin})
	if err != nil || len(second) != 1 || second[0].DirPath != first[0].DirPath {
		t.Fatalf("plugin staging not deterministic: %+v vs %+v (%v)", first, second, err)
	}

	pluginDir := first[0].DirPath
	for _, rel := range []string{
		".claude-plugin/plugin.json",
		"hooks/hooks.json",
		".mcp.json",
		"skills/review/SKILL.md",
		"rules/audit.md",
	} {
		if _, err := os.Stat(filepath.Join(pluginDir, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("staged plugin missing %s: %v", rel, err)
		}
	}

	// Non-native fallback extracts skills/*/SKILL.md and .mcp.json servers with ${CLAUDE_PLUGIN_ROOT} expanded.
	extractedSkills, extractedMCP, err := extractPluginFallbackAssets(t.Context(), first)
	if err != nil {
		t.Fatalf("extractPluginFallbackAssets: %v", err)
	}
	if len(extractedSkills) != 1 || extractedSkills[0].Name != "review-skill" ||
		extractedSkills[0].Description != "Structured code review checklist" ||
		extractedSkills[0].DirPath != filepath.Join(pluginDir, "skills", "review") {
		t.Fatalf("extractedSkills = %+v", extractedSkills)
	}
	if len(extractedMCP) != 2 {
		t.Fatalf("extractedMCP = %+v, want 2 servers", extractedMCP)
	}
	if extractedMCP[0].Name != "plugin-sse" || extractedMCP[0].Transport != "sse" || extractedMCP[0].URL != "https://mcp.example.test/sse" {
		t.Fatalf("extractedMCP[0] = %+v", extractedMCP[0])
	}
	if extractedMCP[1].Name != "plugin-stdio" || extractedMCP[1].Transport != "stdio" ||
		extractedMCP[1].Command != filepath.Join(pluginDir, "bin/server") ||
		len(extractedMCP[1].Args) != 2 || extractedMCP[1].Args[1] != pluginDir {
		t.Fatalf("extractedMCP[1] = %+v", extractedMCP[1])
	}

	// Path traversal in plugin.Files is rejected.
	for _, badPath := range []string{"../escape.txt", "/etc/passwd", `nested\win.txt`, "a/../../b"} {
		badPlugin := protocol.PluginBundle{
			ID:      uuid.New(),
			Name:    "bad-plugin",
			Version: "1.0.0",
			Files:   []protocol.SkillFile{{RelPath: badPath, Content: "x"}},
		}
		if _, err := manager.stagePlugins(t.Context(), []protocol.PluginBundle{badPlugin}); err == nil {
			t.Fatalf("accepted invalid plugin file path %q", badPath)
		}
	}
}

type cancelWhenStaged struct {
	context.Context
	cancel              context.CancelFunc
	first, second       string
	sawFirst, sawSecond bool
}

func (c *cancelWhenStaged) Err() error {
	if paths, _ := filepath.Glob(c.second); len(paths) > 0 {
		c.sawSecond = true
	}
	if paths, _ := filepath.Glob(c.first); len(paths) > 0 {
		c.sawFirst = true
		c.cancel()
	}
	return c.Context.Err()
}

func TestSkillStagingStopsBetweenFilesOnCancel(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	manager := SkillManager{DataDir: t.TempDir()}
	id := uuid.New()
	stagingRoot := filepath.Join(manager.DataDir, "run-skills")
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &cancelWhenStaged{
		Context: parent,
		cancel:  cancel,
		first:   filepath.Join(stagingRoot, ".tmp-*", "*", "first.txt"),
		second:  filepath.Join(stagingRoot, ".tmp-*", "*", "second.txt"),
	}
	_, err := injectSkills(t, ctx, manager, id, work, []protocol.SkillBundle{{
		Name: "cancel",
		Files: []protocol.SkillFileBundle{
			{RelPath: "first.txt", Content: "first"},
			{RelPath: "second.txt", Content: "second"},
		},
	}})
	if !errors.Is(err, context.Canceled) || !ctx.sawFirst || ctx.sawSecond {
		t.Fatalf("staging failed to stop between files: %v, first=%t second=%t", err, ctx.sawFirst, ctx.sawSecond)
	}
	if entries, err := os.ReadDir(stagingRoot); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled staging left directories behind: %v %v", entries, err)
	}
	if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled staging modified workspace: %v %v", entries, err)
	}
}

func TestSkillDiscoveryRejectsSymlink(t *testing.T) {
	t.Parallel()
	manager := SkillManager{DataDir: t.TempDir()}
	work := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(work, ".pi")); err != nil {
		t.Fatal(err)
	}
	if _, err := injectSkills(t, t.Context(), manager, uuid.New(), work, []protocol.SkillBundle{{Name: "test"}}); err == nil {
		t.Fatal("accepted a symlink to a repository skill root")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("modified outside directory: %v %v", entries, err)
	}
}

func TestLegacySkillRecoveryPreservesAndExcludesRoots(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	otherWork := t.TempDir()
	data := t.TempDir()
	id := uuid.New()
	content := "---\ndescription: Ambiguous legacy skill\n---\nEdited"
	legacy := skillBase + "/baton-legacy"
	preWrite := skillBase + "/baton-pre-write"
	files := []string{legacy + "/SKILL.md", preWrite + "/SKILL.md"}
	for _, file := range files {
		writeTestFile(t, filepath.Join(work, file), content)
	}
	writeTestFile(t, filepath.Join(otherWork, legacy, "SKILL.md"), "---\ndescription: Independently maintained\n---\nbody")
	alias := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(work, alias); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(work, skillBase, "legitimate", "SKILL.md"), "---\ndescription: Legitimate\n---\nbody")
	if err := writeJSONAtomic(filepath.Join(data, "manifests", id.String()+".json"), skillManifest{
		RunID: id, WorkDir: alias, Dirs: []string{legacy, preWrite}, Files: files, OwnedRoots: []string{legacy},
	}); err != nil {
		t.Fatal(err)
	}
	if err := (SkillManager{DataDir: data}).sweepStagedSkills(); err != nil {
		t.Fatal(err)
	}
	manager := SkillManager{DataDir: data}
	paths, err := injectSkills(t, t.Context(), manager, uuid.New(), work, nil)
	if err != nil || !slices.Equal(paths, []string{filepath.Join(work, skillBase, "legitimate")}) {
		t.Fatalf("unbound run discovered legacy skills: %v %v", paths, err)
	}
	paths, err = injectSkills(t, t.Context(), manager, uuid.New(), otherWork, nil)
	if err != nil || !slices.Equal(paths, []string{filepath.Join(otherWork, legacy)}) {
		t.Fatalf("excluded an unrelated checkout's skill: %v %v", paths, err)
	}
	for _, file := range files {
		if got, err := os.ReadFile(filepath.Join(work, file)); err != nil || string(got) != content {
			t.Fatalf("modified legacy file: %q %v", got, err)
		}
	}
}

func TestRepoSkillDiscovery(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	fixtures := map[string]string{
		"top.md":                "---\ndescription: Top level\n---\nbody",
		"nested/tools/SKILL.md": "---\ndescription: Nested\n---\nbody",
		"bom/SKILL.md":          "\ufeff---\r\nname: bom-name\r\ndescription: BOM\r\n---\r\nbody",
		"date/SKILL.md":         "---\nname: 2026-11-27\ndescription: 2026-11-28\n---\nbody",
	}
	for file, content := range fixtures {
		writeTestFile(t, filepath.Join(work, skillBase, file), content)
	}
	manager := SkillManager{DataDir: t.TempDir()}
	paths, err := injectSkills(t, t.Context(), manager, uuid.New(), work, nil)
	if err != nil || len(paths) != len(fixtures) {
		t.Fatalf("discovered %v: %v", paths, err)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	_, names, err := repoSkills(t.Context(), root, nil)
	for _, name := range []string{"skills", "tools", "bom-name", "2026-11-27"} {
		if err != nil || !names[name] {
			t.Errorf("missing effective name %q: %v, %v", name, names, err)
		}
	}
}

func TestRepoSkillDiscoveryHonorsScopedIgnores(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	base := filepath.Join(work, skillBase)
	for file, content := range map[string]string{
		".gitignore":             "# archived skills\n/archived/\n**/disabled*/\n",
		".ignore":                "retired/\nretired-[0-9]/\nvariant-[a-z]/\nlegacy-[!a-z]/\nobsolete-[^a-z]/\n*.md\n!top.md\n!other.md\n!SKILL.md\n",
		".fdignore":              "/OTHER.MD\n",
		"nested/.ignore":         "/SKILL.md\n",
		"nested/child/.fdignore": "/skip/\n",
	} {
		writeTestFile(t, filepath.Join(base, file), content)
	}
	for _, file := range []string{
		"archived/SKILL.md", "retired/SKILL.md", "nested/retired/SKILL.md", "nested/SKILL.md",
		"nested/child/skip/SKILL.md", "nested/child/keep/SKILL.md", "nested/disabled-one/SKILL.md",
		"nested/archived/SKILL.md", "retired-2/SKILL.md", "variant-x/SKILL.md", "legacy-_/SKILL.md", "obsolete-9/SKILL.md",
		"retired-a/SKILL.md",
		"top.md", "other.md",
	} {
		writeTestFile(t, filepath.Join(base, file), "---\ndescription: Repository skill\n---\nbody")
	}
	manager := SkillManager{DataDir: t.TempDir()}
	paths, err := injectSkills(t, t.Context(), manager, uuid.New(), work, nil)
	want := []string{filepath.Join(base, "nested/child/keep"), filepath.Join(base, "retired-a"), filepath.Join(base, "top.md")}
	if err != nil || !slices.Equal(paths, want) {
		t.Fatalf("discovered %v, want %v: %v", paths, want, err)
	}
}

func TestRepoSkillDiscoveryMultiCLIAndDedup(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	writeTestFile(t, filepath.Join(work, ".pi/skills/pi-only/SKILL.md"), "---\nname: pi-only\ndescription: Pi skill\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/agents-only/SKILL.md"), "---\nname: agents-only\ndescription: Agents skill\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/claude-only/SKILL.md"), "---\nname: claude-only\ndescription: Claude skill\n---\nbody")

	writeTestFile(t, filepath.Join(work, ".pi/skills/shared/SKILL.md"), "---\nname: shared-skill\ndescription: From pi\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/shared-copy/SKILL.md"), "---\nname: shared-skill\ndescription: From agents\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/shared-upper/SKILL.md"), "---\nname: Shared-Skill\ndescription: From claude\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/agents-pref/SKILL.md"), "---\nname: agents-pref\ndescription: Preferred agents\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/agents-pref-dup/SKILL.md"), "---\nname: agents-pref\ndescription: Duplicate claude\n---\nbody")

	writeTestFile(t, filepath.Join(work, ".pi/skills/baton-legacy/SKILL.md"), "---\nname: baton-legacy\ndescription: Legacy pi\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/baton-legacy/SKILL.md"), "---\nname: agents-not-excluded\ndescription: Agents dir\n---\nbody")

	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	staged, names, err := repoSkills(t.Context(), root, map[string]bool{"baton-legacy": true})
	if err != nil {
		t.Fatalf("repoSkills failed: %v", err)
	}
	paths := skillPathsOf(staged)
	want := []string{
		filepath.Join(work, ".pi/skills/pi-only"),
		filepath.Join(work, ".pi/skills/shared"),
		filepath.Join(work, ".agents/skills/agents-only"),
		filepath.Join(work, ".agents/skills/agents-pref"),
		filepath.Join(work, ".agents/skills/baton-legacy"),
		filepath.Join(work, ".claude/skills/claude-only"),
	}
	if !slices.Equal(paths, want) {
		t.Fatalf("repoSkills paths = %v, want %v", paths, want)
	}
	for _, wantName := range []string{"pi-only", "shared-skill", "agents-only", "agents-pref", "agents-not-excluded", "claude-only"} {
		if !names[wantName] {
			t.Errorf("missing expected skill name %q in %v", wantName, names)
		}
	}
	if names["baton-legacy"] {
		t.Errorf("excluded legacy .pi/skills root appeared in names: %v", names)
	}
}

func TestRepoSkillDiscoveryRejectsAgentsAndClaudeSymlinks(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{".agents", ".claude"} {
		t.Run(dir, func(t *testing.T) {
			manager := SkillManager{DataDir: t.TempDir()}
			work := t.TempDir()
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(work, dir)); err != nil {
				t.Fatal(err)
			}
			if _, err := injectSkills(t, t.Context(), manager, uuid.New(), work, nil); err == nil {
				t.Fatalf("accepted symlink at %s", dir)
			}
		})
	}
}
