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
