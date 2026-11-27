package daemon

import (
	"os"
	"path/filepath"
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

func TestSkillsManifestRecoveryAndRepoPreservation(t *testing.T) {
	work := t.TempDir()
	manager := SkillManager{DataDir: t.TempDir()}
	repo := filepath.Join(work, skillBase, "existing")
	original := "---\nname: shared\ndescription: Repo skill\n---\nRepo body"
	writeTestFile(t, filepath.Join(repo, "SKILL.md"), original)
	id := uuid.New()
	paths, err := manager.Inject(id, work, []protocol.SkillBundle{
		{Name: "shared", Content: original, Files: []protocol.SkillFileBundle{{RelPath: "nested/data.txt", Content: "data"}}},
		{Name: "shared", Content: "plain body", Description: "Injected skill"},
	})
	if err != nil || len(paths) != 3 || paths[0] != repo {
		t.Fatalf("injection: %v %v", paths, err)
	}
	names := map[string]bool{"shared": true}
	for _, dir := range paths[1:] {
		doc, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		meta, body, err := parseSkillDocument(string(doc))
		name, _ := meta["name"].(string)
		if err != nil || name == "" || names[name] || !strings.Contains(body, "body") {
			t.Fatalf("invalid generated skill: %s %v", doc, err)
		}
		names[name] = true
	}
	var manifest skillManifest
	if err := readJSONFile(manager.manifestPath(id), &manifest); err != nil ||
		len(manifest.Files) != 3 || len(manifest.Dirs) != 3 || len(manifest.OwnedRoots) != 2 {
		t.Fatalf("unexpected manifest: %+v %v", manifest, err)
	}
	userFile := filepath.Join(paths[1], "user.txt")
	writeTestFile(t, userFile, "keep")
	if err := manager.SweepLeftoverManifests(); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{filepath.Join(repo, "SKILL.md"): original, userFile: "keep"} {
		if got, err := os.ReadFile(file); err != nil || string(got) != content {
			t.Fatalf("changed user file %s: %q %v", file, got, err)
		}
	}
	for _, file := range []string{filepath.Join(paths[1], "SKILL.md"), paths[2], manager.manifestPath(id)} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("leftover file %s: %v", file, err)
		}
	}
}

func TestSkillsRejectAliasAndSweepUnownedPaths(t *testing.T) {
	manager := SkillManager{DataDir: t.TempDir()}
	work := t.TempDir()
	outside := t.TempDir()
	id := uuid.New()
	if err := os.Symlink(outside, filepath.Join(work, ".pi")); err != nil {
		t.Fatal(err)
	}
	skill := []protocol.SkillBundle{{Name: "test", Content: "body"}}
	if _, err := manager.Inject(id, work, skill); err == nil {
		t.Fatal("injected skills through symlink")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("modified outside directory: %v %v", entries, err)
	}
	work = t.TempDir()
	dir := skillBase + "/baton-collision"
	file := dir + "/SKILL.md"
	writeTestFile(t, filepath.Join(work, file), "existing")
	if err := writeJSONAtomic(manager.manifestPath(id), skillManifest{
		RunID: id, WorkDir: work, Dirs: []string{dir}, Files: []string{file}, OwnedRoots: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.SweepLeftoverManifests(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(work, file)); err != nil || string(got) != "existing" {
		t.Fatalf("pre-write manifest removed unowned file: %q %v", got, err)
	}
}

func TestCleanupPreservesChangedManifestFiles(t *testing.T) {
	for _, sweep := range []bool{false, true} {
		work := t.TempDir()
		manager := SkillManager{DataDir: t.TempDir()}
		id := uuid.New()
		paths, err := manager.Inject(id, work, []protocol.SkillBundle{{Name: "test", Content: "body",
			Files: []protocol.SkillFileBundle{{RelPath: "edited.txt", Content: "before"}}}})
		if err != nil {
			t.Fatal(err)
		}
		document := filepath.Join(paths[0], "SKILL.md")
		content, err := os.ReadFile(document)
		if err != nil {
			t.Fatal(err)
		}
		replacement := filepath.Join(work, "replacement")
		writeTestFile(t, replacement, string(content))
		if err := os.Rename(replacement, document); err != nil {
			t.Fatal(err)
		}
		edited := filepath.Join(paths[0], "edited.txt")
		writeTestFile(t, edited, "edited")
		if sweep {
			err = manager.SweepLeftoverManifests()
		} else {
			err = manager.Cleanup(id)
		}
		if err != nil {
			t.Fatal(err)
		}
		for file, want := range map[string]string{document: string(content), edited: "edited"} {
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Fatalf("sweep=%t changed user file %s: %q %v", sweep, file, got, err)
			}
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
	paths, err := manager.Inject(uuid.New(), work, nil)
	if err != nil || len(paths) != len(fixtures) {
		t.Fatalf("discovered %v: %v", paths, err)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	_, names, err := repoSkills(root)
	for _, name := range []string{"skills", "tools", "bom-name", "2026-11-27"} {
		if err != nil || !names[name] {
			t.Errorf("missing effective name %q: %v, %v", name, names, err)
		}
	}
}
