package daemon

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"baton/server/pkg/protocol"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

const skillBase = ".pi/skills"

type SkillManager struct{ DataDir string }

type skillManifest struct {
	RunID   uuid.UUID `json:"run_id"`
	WorkDir string    `json:"work_dir"`
	Dirs    []string  `json:"dirs"`
	Files   []string  `json:"files"`
	// Private roots enter this list after exclusive mkdir and before any file writes.
	OwnedRoots []string `json:"owned_roots"`
}

func (m SkillManager) manifestPath(id uuid.UUID) string {
	return filepath.Join(m.DataDir, "manifests", id.String()+".json")
}

func (m SkillManager) Inject(runID uuid.UUID, workDir string, skills []protocol.SkillBundle) ([]string, error) {
	root, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	paths, names, err := repoSkills(root)
	if err != nil || len(skills) == 0 {
		return paths, err
	}
	manifestPath := m.manifestPath(runID)
	if _, err := os.Lstat(manifestPath); err == nil {
		return nil, errors.New("a skill manifest already exists for this run")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	manifest := skillManifest{RunID: runID, WorkDir: workDir, OwnedRoots: []string{}}
	content := make(map[string]string)
	var privateRoots []string
	dirs := make(map[string]bool)
	for i, skill := range skills {
		label := skillSlug(skill.Name)
		name := fmt.Sprintf("baton-%s-%d-%s", uuid.NewString()[:8], i, label)
		for names[name] {
			name += "-x"
		}
		names[name] = true
		dir := path.Join(skillBase, name)
		privateRoots = append(privateRoots, dir)
		dirs[dir] = true
		doc, err := skillDocument(skill, name)
		if err != nil {
			return nil, err
		}
		files := append([]protocol.SkillFileBundle{{RelPath: "SKILL.md", Content: doc}}, skill.Files...)
		for _, file := range files {
			if !fs.ValidPath(file.RelPath) || file.RelPath == "." || strings.ContainsAny(file.RelPath, "\\\x00") {
				return nil, errors.New("invalid skill file path")
			}
			target := path.Join(dir, file.RelPath)
			if _, ok := content[target]; ok {
				return nil, errors.New("duplicate skill file path")
			}
			content[target] = file.Content
			manifest.Files = append(manifest.Files, target)
			for parent := path.Dir(target); parent != dir; parent = path.Dir(parent) {
				dirs[parent] = true
			}
		}
	}
	for dir := range dirs {
		if _, ok := content[dir]; ok {
			return nil, errors.New("skill path is both a file and a directory")
		}
		manifest.Dirs = append(manifest.Dirs, dir)
	}
	slices.Sort(manifest.Dirs)
	save := func() error { return writeJSONAtomic(manifestPath, manifest) }
	if err := save(); err != nil {
		return nil, err
	}
	for _, dir := range []string{".pi", skillBase} {
		if err := root.Mkdir(dir, 0700); err == nil {
			manifest.Dirs = append(manifest.Dirs, dir)
			if err := save(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if err := checkDirs(root, dir); err != nil {
			return nil, err
		}
	}
	for _, dir := range privateRoots {
		if err := root.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		manifest.OwnedRoots = append(manifest.OwnedRoots, dir)
		if err := save(); err != nil {
			return nil, errors.Join(err, root.Remove(dir))
		}
		paths = append(paths, filepath.Join(workDir, filepath.FromSlash(dir)))
	}
	for _, dir := range manifest.Dirs {
		if dir != ".pi" && dir != skillBase && !slices.Contains(privateRoots, dir) {
			if err := root.Mkdir(dir, 0700); err != nil {
				return nil, err
			}
		}
	}
	for _, rel := range slices.Clone(manifest.Files) {
		if err := checkDirs(root, path.Dir(rel)); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, fs.ErrExist) {
			manifest.Files = slices.DeleteFunc(manifest.Files, func(name string) bool { return name == rel })
			return nil, errors.Join(err, save())
		}
		if err != nil {
			return nil, err
		}
		_, err = io.WriteString(f, content[rel])
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func checkDirs(root *os.Root, rel string) error {
	if rel == "." {
		return nil
	}
	if err := checkDirs(root, path.Dir(rel)); err != nil {
		return err
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a real directory at %s", rel)
	}
	return nil
}

func repoSkills(root *os.Root) ([]string, map[string]bool, error) {
	names := make(map[string]bool)
	var paths []string
	if err := checkDirs(root, skillBase); errors.Is(err, fs.ErrNotExist) {
		return paths, names, nil
	} else if err != nil {
		return nil, nil, err
	}
	entries, err := fs.ReadDir(root.FS(), skillBase)
	if err != nil {
		return nil, nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := path.Join(skillBase, entry.Name())
		data, err := readSkillFile(root, path.Join(dir, "SKILL.md"), 1<<20)
		if err != nil {
			continue
		}
		metadata, _, err := parseSkillDocument(data)
		if name, ok := metadata["name"].(string); err == nil && ok && name != "" {
			names[name] = true
			if description, ok := metadata["description"].(string); ok && strings.TrimSpace(description) != "" {
				paths = append(paths, filepath.Join(root.Name(), filepath.FromSlash(dir)))
			}
		}
	}
	return paths, names, nil
}

func readSkillFile(root *os.Root, rel string, limit int64) (string, error) {
	if err := checkDirs(root, path.Dir(rel)); err != nil {
		return "", err
	}
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", errors.New("invalid skill file")
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return "", errors.New("skill file exceeds size limit")
	}
	return string(data), err
}

func parseSkillDocument(content string) (map[string]any, string, error) {
	metadata := make(map[string]any)
	line, rest, _ := strings.Cut(content, "\n")
	if strings.TrimSuffix(line, "\r") != "---" {
		return metadata, content, nil
	}
	header := rest
	for {
		line, next, more := strings.Cut(rest, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			err := yaml.Unmarshal([]byte(header[:len(header)-len(rest)]), &metadata)
			if metadata == nil {
				metadata = make(map[string]any)
			}
			return metadata, next, err
		}
		if !more {
			return nil, "", errors.New("unclosed SKILL.md frontmatter")
		}
		rest = next
	}
}

func skillSlug(name string) string {
	var slug strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			slug.WriteRune(r)
		} else if slug.Len() > 0 && !strings.HasSuffix(slug.String(), "-") {
			slug.WriteByte('-')
		}
		if slug.Len() >= 24 {
			break
		}
	}
	if value := strings.TrimSuffix(slug.String(), "-"); value != "" {
		return value
	}
	return "skill"
}

func skillDocument(skill protocol.SkillBundle, name string) (string, error) {
	metadata, body, err := parseSkillDocument(skill.Content)
	if err != nil {
		return "", fmt.Errorf("invalid SKILL.md frontmatter: %w", err)
	}
	metadata["name"] = name
	if desc, ok := metadata["description"].(string); !ok || strings.TrimSpace(desc) == "" {
		description := strings.TrimSpace(skill.Description)
		if description == "" {
			description = strings.TrimSpace(skill.Name)
		}
		if description == "" {
			description = "Baton skill"
		}
		metadata["description"] = description
	}
	encoded, err := yaml.Marshal(metadata)
	return "---\n" + string(encoded) + "---\n" + body, err
}

func (m SkillManager) Cleanup(runID uuid.UUID) error {
	filename := m.manifestPath(runID)
	var manifest skillManifest
	if err := readJSONFile(filename, &manifest); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if manifest.RunID != runID || !filepath.IsAbs(manifest.WorkDir) {
		return errors.New("invalid skill manifest")
	}
	root, err := os.OpenRoot(manifest.WorkDir)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Remove(filename)
	}
	if err != nil {
		return err
	}
	defer root.Close()
	remove := func(rel string, dir bool) error {
		owned := slices.ContainsFunc(manifest.OwnedRoots, func(base string) bool {
			return path.Dir(base) == skillBase && strings.HasPrefix(path.Base(base), "baton-") &&
				(rel == base || strings.HasPrefix(rel, base+"/"))
		})
		if !fs.ValidPath(rel) || rel == "." || (!owned && !(dir && (rel == ".pi" || rel == skillBase))) {
			return nil
		}
		if err := checkDirs(root, path.Dir(rel)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		info, err := root.Lstat(rel)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if (dir && !info.IsDir()) || (!dir && !info.Mode().IsRegular()) {
			return nil
		}
		err = root.Remove(rel)
		if errors.Is(err, fs.ErrNotExist) || (dir && (errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST))) {
			return nil
		}
		return err
	}
	var cleanupErr error
	for _, rel := range manifest.Files {
		cleanupErr = errors.Join(cleanupErr, remove(rel, false))
	}
	slices.SortFunc(manifest.Dirs, func(a, b string) int { return len(b) - len(a) })
	for _, rel := range manifest.Dirs {
		cleanupErr = errors.Join(cleanupErr, remove(rel, true))
	}
	if cleanupErr != nil {
		return cleanupErr
	}
	return os.Remove(filename)
}

func (m SkillManager) SweepLeftoverManifests() error {
	entries, err := os.ReadDir(filepath.Join(m.DataDir, "manifests"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var sweepErr error
	for _, entry := range entries {
		if id, err := uuid.Parse(strings.TrimSuffix(entry.Name(), ".json")); err == nil && strings.HasSuffix(entry.Name(), ".json") {
			sweepErr = errors.Join(sweepErr, m.Cleanup(id))
		}
	}
	return sweepErr
}
