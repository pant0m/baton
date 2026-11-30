package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

func injectSkills(t *testing.T, ctx context.Context, manager SkillManager, id uuid.UUID, work string, skills []protocol.SkillBundle) ([]string, error) {
	t.Helper()
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	return manager.inject(ctx, id, root, skills)
}

func TestSkillsStagePrivatelyAndPreserveRepo(t *testing.T) {
	work := t.TempDir()
	manager := SkillManager{DataDir: t.TempDir()}
	repo := filepath.Join(work, skillBase, "existing")
	original := "---\nname: shared\ndescription: Repo skill\n---\nRepo body"
	writeTestFile(t, filepath.Join(repo, "SKILL.md"), original)
	skills := []protocol.SkillBundle{
		{Name: "shared", Content: original, Files: []protocol.SkillFileBundle{{RelPath: "nested/data.txt", Content: "data"}}},
		{Name: "shared", Content: "plain body", Description: "Injected skill"},
	}
	for _, recover := range []bool{false, true} {
		id := uuid.New()
		runDir := filepath.Join(manager.DataDir, "run-skills", id.String())
		paths, err := injectSkills(t, t.Context(), manager, id, work, skills)
		if err != nil || len(paths) != 3 || paths[0] != repo {
			t.Fatalf("injection: %v %v", paths, err)
		}
		names := map[string]bool{"shared": true}
		for _, dir := range paths[1:] {
			if filepath.Dir(dir) != runDir {
				t.Fatalf("skill staged outside private run directory: %s", dir)
			}
			doc, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
			if err != nil {
				t.Fatal(err)
			}
			meta, body, err := parseSkillDocument(string(doc))
			name, _ := meta["name"].(string)
			if err != nil || name != filepath.Base(dir) || names[name] || !strings.Contains(body, "body") {
				t.Fatalf("invalid generated skill: %s %v", doc, err)
			}
			names[name] = true
		}
		for _, dir := range append([]string{runDir}, paths[1:]...) {
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("staging directory %s is not private: %v %v", dir, info, err)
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
		if recover {
			err = manager.sweepStagedSkills()
		} else {
			err = manager.Cleanup(id)
		}
		if err != nil {
			t.Fatal(err)
		}
		assertRepo()
		if _, err := os.Stat(runDir); !os.IsNotExist(err) {
			t.Fatalf("leftover staged run: %v", err)
		}
	}
}

func TestSkillStagingPreservesDistinctFloatAndIntegerKeys(t *testing.T) {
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
	if !strings.Contains(string(doc), "name: "+filepath.Base(paths[0])+"\n") ||
		!strings.Contains(string(doc), "metadata: {!!float 10: a, 10: b}") {
		t.Fatalf("staged skill lost its name or metadata: %s", doc)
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
	work := t.TempDir()
	manager := SkillManager{DataDir: t.TempDir()}
	id := uuid.New()
	run := filepath.Join(manager.DataDir, "run-skills", id.String())
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &cancelWhenStaged{Context: parent, cancel: cancel,
		first: filepath.Join(run, "*", "first.txt"), second: filepath.Join(run, "*", "second.txt")}
	_, err := injectSkills(t, ctx, manager, id, work, []protocol.SkillBundle{{Name: "cancel",
		Files: []protocol.SkillFileBundle{{RelPath: "first.txt", Content: "first"}, {RelPath: "second.txt", Content: "second"}}}})
	if !errors.Is(err, context.Canceled) || !ctx.sawFirst || ctx.sawSecond {
		t.Fatalf("staging failed to stop between files: %v, first=%t second=%t", err, ctx.sawFirst, ctx.sawSecond)
	}
	if _, err := os.Stat(run); !os.IsNotExist(err) {
		t.Fatalf("cancelled staging left a run directory: %v", err)
	}
	if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled staging modified workspace: %v %v", entries, err)
	}
}

func TestSkillDiscoveryRejectsSymlink(t *testing.T) {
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
	work := t.TempDir()
	// Distinct skills across .pi/skills, .agents/skills, and .claude/skills.
	writeTestFile(t, filepath.Join(work, ".pi/skills/pi-only/SKILL.md"), "---\nname: pi-only\ndescription: Pi skill\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/agents-only/SKILL.md"), "---\nname: agents-only\ndescription: Agents skill\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/claude-only/SKILL.md"), "---\nname: claude-only\ndescription: Claude skill\n---\nbody")

	// Duplicate names across roots: .pi/skills wins over .agents/skills and .claude/skills,
	// and .agents/skills wins over .claude/skills (case-insensitive).
	writeTestFile(t, filepath.Join(work, ".pi/skills/shared/SKILL.md"), "---\nname: shared-skill\ndescription: From pi\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/shared-copy/SKILL.md"), "---\nname: shared-skill\ndescription: From agents\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/shared-upper/SKILL.md"), "---\nname: Shared-Skill\ndescription: From claude\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/agents-pref/SKILL.md"), "---\nname: agents-pref\ndescription: Preferred agents\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".claude/skills/agents-pref-dup/SKILL.md"), "---\nname: agents-pref\ndescription: Duplicate claude\n---\nbody")

	// Legacy exclusion applies only to .pi/skills, not .agents/skills or .claude/skills.
	writeTestFile(t, filepath.Join(work, ".pi/skills/baton-legacy/SKILL.md"), "---\nname: baton-legacy\ndescription: Legacy pi\n---\nbody")
	writeTestFile(t, filepath.Join(work, ".agents/skills/baton-legacy/SKILL.md"), "---\nname: agents-not-excluded\ndescription: Agents dir\n---\nbody")

	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	paths, names, err := repoSkills(t.Context(), root, map[string]bool{"baton-legacy": true})
	if err != nil {
		t.Fatalf("repoSkills failed: %v", err)
	}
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
